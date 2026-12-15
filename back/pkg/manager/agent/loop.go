/**
 * @Time: 2026/12/14 10:00
 * @Author: jzechen
 * @File: loop.go
 * @Software: GoLand toresa
 */

// Package agent 实现 agent 域的 LLM loop（票 #37 / spec §7.5、§8）：
// 基于 openai/openai-go v4 的 OpenAI 兼容协议客户端（选型见 ADR-0008），
// 主控 Primary 端点、后备 Fallback 端点请求级自动切换，
// 支持流式 delta 转发与整轮完成后单 delta 两种形态（实测结论留 T11 定夺）。
// HTTP 调用、SSE 解析与流式 tool-call 按 index 聚合由 SDK（ChatCompletionAccumulator）
// 承担，本包仅保留薄循环与领域类型（消息/工具）在 SDK 边界的互转。
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	openai "github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/openai/openai-go/v4/packages/param"
	"github.com/openai/openai-go/v4/shared"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/contants"
	"k8s.io/klog/v2"
)

// DefaultTimeout 单端点请求超时（含流式响应全程）。
const DefaultTimeout = 5 * time.Minute

// Message 对话消息（OpenAI 兼容 chat message 的最小子集）。
type Message struct {
	// Role system/user/assistant/tool
	Role string `json:"role"`
	// Content 纯文本内容（不涉及多模态内容块）
	Content string `json:"content"`
	// ToolCalls assistant 消息携带的工具调用请求（仅 role=assistant）
	ToolCalls []ToolCall `json:"tool_calls,omitempty"`
	// ToolCallID tool 结果消息对应的调用 ID（仅 role=tool）
	ToolCallID string `json:"tool_call_id,omitempty"`
}

// RoleTool 工具结果消息角色（OpenAI 兼容协议）。
const RoleTool = "tool"

// errDeltaEmitted 哨兵错误：本 round 已经向上层转发过至少一个流式增量。
// 此时再切后备端点整轮重跑会把已发出的内容重复输出，只能直接报错——
// 主备切换语义仅覆盖「尚未产出任何增量」的失败。
var errDeltaEmitted = errors.New("stream deltas already emitted")

// Loop LLM 对话循环：按请求取 config.AgentSnapshot，主控失败自动切备重试一次。
type Loop struct {
	conf *config.CollectorManager

	// stream true 时向上游请求流式响应并逐段转发（连续 delta 形态）；
	// false 时整轮完成后一次性回调（单 delta 形态）。
	// 默认取 contants.AgentStreamDelta（实测结论 T11 定夺前两种形态并存）。
	stream bool

	// timeout 单端点请求超时；0 取 DefaultTimeout
	timeout time.Duration
}

// Option Loop 构造选项（测试注入用；生产装配用默认值）。
type Option func(*Loop)

// WithStream 覆盖流式形态开关。
func WithStream(stream bool) Option {
	return func(l *Loop) { l.stream = stream }
}

// WithTimeout 覆盖单端点请求超时；d<=0 表示用默认值。
func WithTimeout(d time.Duration) Option {
	return func(l *Loop) {
		if d > 0 {
			l.timeout = d
		}
	}
}

// NewLoop 构造对话循环。
func NewLoop(conf *config.CollectorManager, opts ...Option) *Loop {
	l := &Loop{
		conf:    conf,
		stream:  contants.AgentStreamDelta,
		timeout: DefaultTimeout,
	}
	for _, opt := range opts {
		opt(l)
	}
	return l
}

// Run 执行一轮对话：发送消息上下文，经 onDelta 回调增量文本
// （流式形态为连续回调，降级形态仅整轮后回调一次），返回完整回复文本。
// 主控端点请求失败（连接拒绝/超时/5xx/429）且尚未产出任何增量时，
// 自动改走后备端点重试一次；双失败返回错误。
func (l *Loop) Run(ctx context.Context, msgs []Message, onDelta func(string)) (string, error) {
	snap := l.conf.AgentSnapshot()

	text, primaryErr := l.round(ctx, snap.Primary, msgs, onDelta)
	if primaryErr == nil {
		return text, nil
	}
	if errors.Is(primaryErr, errDeltaEmitted) {
		// 流中段失败：增量已发出，切后备重跑会造成输出重复，直接报错
		return "", primaryErr
	}
	klog.Warningf("agent primary endpoint failed, switching to fallback: %v", primaryErr)

	text, err := l.round(ctx, snap.Fallback, msgs, onDelta)
	if err != nil {
		return "", fmt.Errorf("primary and fallback endpoints both failed: primary=%v, fallback=%w", primaryErr, err)
	}
	return text, nil
}

// round 对单个端点执行一轮无工具请求（Run 的单端点形态）。
func (l *Loop) round(ctx context.Context, ep config.AgentEndpoint, msgs []Message, onDelta func(string)) (string, error) {
	text, _, err := l.roundWithTools(ctx, ep, msgs, nil, onDelta)
	return text, err
}

// roundWithTools 对单个端点执行一轮请求（可带工具声明），返回文本与工具调用。
// 流式形态下由 SDK 逐段解码 SSE 并经 ChatCompletionAccumulator 聚合，
// 文本增量按到达顺序转发；中途读失败时返回错误（此时增量已发出，
// 不可重试，由上层直接报错——切换语义仅覆盖出流前的失败）。
func (l *Loop) roundWithTools(ctx context.Context, ep config.AgentEndpoint, msgs []Message, tools []ToolDef, onDelta func(string)) (string, []ToolCall, error) {
	if ep.BaseURL == "" {
		return "", nil, errors.New("agent endpoint base URL is empty")
	}

	params := openai.ChatCompletionNewParams{
		Model:    ep.Model,
		Messages: toParamMessages(msgs),
	}
	if len(tools) > 0 {
		params.Tools = toParamTools(tools)
	}

	timeout := l.timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	opts := []option.RequestOption{
		option.WithBaseURL(ep.BaseURL),
		// 请求级超时（平移自 http.Client.Timeout 语义）：覆盖请求与流式响应全程
		option.WithRequestTimeout(timeout),
		// 关闭 SDK 内建重试（默认 2 次）：单端点内不重试，故障语义由
		// 主备切换承担（重试会放大 429/超时的恢复等待且改变切换语义）
		option.WithMaxRetries(0),
	}
	// 凭证注入下沉到自定义 Doer（ADR-0008 改判，2026-12-14 需求方决定放行任意
	// 明文 HTTP）：SDK 的凭证守卫对带凭证请求强制 HTTPS，WithUnsafeAllowHTTP
	// 也只放行 loopback 且无公开选项可放宽；守卫仅拦"带凭证"请求，故不走
	// WithAPIKey，改由 Doer 在守卫下层注入 Authorization 头——SDK 视角是无
	// 凭证请求，守卫整体跳过，明文 HTTP 与 HTTPS 端点均可直连。
	if ep.APIKey != "" {
		opts = append(opts, option.WithHTTPClient(bearerDoer(ep.APIKey)))
	}
	client := openai.NewClient(opts...)

	klog.V(4).InfoS("agent chat request", "baseURL", ep.BaseURL, "model", ep.Model, "stream", l.stream, "tools", len(tools))

	if l.stream {
		return roundStream(ctx, client, params, onDelta)
	}

	rsp, err := client.Chat.Completions.New(ctx, params)
	if err != nil {
		return "", nil, fmt.Errorf("chat request failed with %w", err)
	}
	if len(rsp.Choices) == 0 {
		return "", nil, errors.New("chat response has no choices")
	}
	msg := rsp.Choices[0].Message
	if onDelta != nil && msg.Content != "" {
		onDelta(msg.Content)
	}
	return msg.Content, toolCallsFromSDK(msg.ToolCalls), nil
}

// roundStream 流式形态：SDK 逐段解码 SSE（`data: {json}` / `data: [DONE]`），
// ChatCompletionAccumulator 聚合增量（含 tool-call 按 index 聚合），
// 文本增量按到达顺序转发给 onDelta。
// emitted 记录是否已向上层转发过增量：此后任何失败都不可再切后备
// （重跑会重复输出），错误以 errDeltaEmitted 哨兵包裹上报。
func roundStream(ctx context.Context, client openai.Client, params openai.ChatCompletionNewParams, onDelta func(string)) (string, []ToolCall, error) {
	stream := client.Chat.Completions.NewStreaming(ctx, params)
	// 必须关闭：openai-go 把请求级超时（WithRequestTimeout）的 cancel func
	// 挂在响应 body 内，仅由 Close 释放；不关则每次流式请求泄漏一个定时器
	// 直至超时到期（见 ADR-0008 SDK 迁移实测）
	defer stream.Close()
	var acc openai.ChatCompletionAccumulator
	emitted := false
	streamErr := func(err error) error {
		if emitted {
			return fmt.Errorf("%w: %v", errDeltaEmitted, err)
		}
		return err
	}
	for stream.Next() {
		chunk := stream.Current()
		if len(chunk.Choices) > 0 && onDelta != nil {
			if content := chunk.Choices[0].Delta.Content; content != "" {
				emitted = true
				onDelta(content)
			}
		}
		acc.AddChunk(chunk)
	}
	if err := stream.Err(); err != nil {
		return "", nil, streamErr(fmt.Errorf("read stream failed with %w", err))
	}
	// 空流（如仅 [DONE]，无任何 chunk）：与手写版行为平价，返回空文本而非报错
	if len(acc.Choices) == 0 {
		return "", nil, nil
	}
	msg := acc.Choices[0].Message
	return msg.Content, toolCallsFromSDK(msg.ToolCalls), nil
}

// bearerDoer SDK 自定义 Doer：在 SDK 凭证守卫下层为每个请求注入
// `Authorization: Bearer <key>`（见 round 选项处的改判说明）。实现 SDK 的
// option.HTTPClient 接口（仅需 Do）；SDK 检查凭证时该请求尚未带
// Authorization，守卫不生效。
type bearerDoer string

func (d bearerDoer) Do(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+string(d))
	return http.DefaultClient.Do(req)
}

// toParamMessages 领域消息序列 → SDK 消息参数（system/user/assistant/tool）。
func toParamMessages(msgs []Message) []openai.ChatCompletionMessageParamUnion {
	out := make([]openai.ChatCompletionMessageParamUnion, 0, len(msgs))
	for _, m := range msgs {
		switch m.Role {
		case "system":
			out = append(out, openai.ChatCompletionMessageParamUnion{
				OfSystem: &openai.ChatCompletionSystemMessageParam{
					Content: openai.ChatCompletionSystemMessageParamContentUnion{OfString: param.NewOpt(m.Content)},
				},
			})
		case "user":
			out = append(out, openai.ChatCompletionMessageParamUnion{
				OfUser: &openai.ChatCompletionUserMessageParam{
					Content: openai.ChatCompletionUserMessageParamContentUnion{OfString: param.NewOpt(m.Content)},
				},
			})
		case "assistant":
			am := openai.ChatCompletionAssistantMessageParam{}
			if m.Content != "" {
				am.Content.OfString = param.NewOpt(m.Content)
			}
			for _, tc := range m.ToolCalls {
				am.ToolCalls = append(am.ToolCalls, openai.ChatCompletionMessageToolCallUnionParam{
					OfFunction: &openai.ChatCompletionMessageFunctionToolCallParam{
						ID: tc.ID,
						Function: openai.ChatCompletionMessageFunctionToolCallFunctionParam{
							Name:      tc.Function.Name,
							Arguments: tc.Function.Arguments,
						},
					},
				})
			}
			out = append(out, openai.ChatCompletionMessageParamUnion{OfAssistant: &am})
		case RoleTool:
			out = append(out, openai.ChatCompletionMessageParamUnion{
				OfTool: &openai.ChatCompletionToolMessageParam{
					Content:    openai.ChatCompletionToolMessageParamContentUnion{OfString: param.NewOpt(m.Content)},
					ToolCallID: m.ToolCallID,
				},
			})
		default:
			// 未知角色按 user 透传（协议层不感知业务角色）
			out = append(out, openai.ChatCompletionMessageParamUnion{
				OfUser: &openai.ChatCompletionUserMessageParam{
					Content: openai.ChatCompletionUserMessageParamContentUnion{OfString: param.NewOpt(m.Content)},
				},
			})
		}
	}
	return out
}

// toParamTools 领域工具声明 → SDK 工具参数（function 类型）。
func toParamTools(tools []ToolDef) []openai.ChatCompletionToolUnionParam {
	out := make([]openai.ChatCompletionToolUnionParam, 0, len(tools))
	for _, t := range tools {
		fd := shared.FunctionDefinitionParam{
			Name: t.Function.Name,
			// Parameters 为 JSON Schema：原始 JSON 反序列化为通用 map 交给 SDK
			Parameters:  jsonToFunctionParameters(t.Function.Parameters),
			Description: param.NewOpt(t.Function.Description),
		}
		out = append(out, openai.ChatCompletionToolUnionParam{
			OfFunction: &openai.ChatCompletionFunctionToolParam{Function: fd},
		})
	}
	return out
}

// jsonToFunctionParameters JSON Schema 原始文本 → SDK 参数 map。
// SDK 的 shared.FunctionParameters 为 map[string]any，仅承载 JSON object 形态；
// 非 object 的合法 JSON（布尔 true、数组等，旧客户端原样透传）与非法 JSON
// 都无法经 SDK 转发，只能降级为空参数——必须 klog 告警，保证行为回归可观测
// （静默丢弃会让模型拿不到参数说明，tool 调用静默失真）。
func jsonToFunctionParameters(raw json.RawMessage) shared.FunctionParameters {
	if len(raw) == 0 {
		return nil
	}
	m := map[string]any{}
	if err := json.Unmarshal(raw, &m); err != nil {
		if json.Valid(raw) {
			klog.Warningf("tool parameter schema is valid JSON but not an object, dropped (SDK FunctionParameters only accepts objects): %s", raw)
		} else {
			klog.Warningf("tool parameter schema is not valid JSON, dropped: %s", raw)
		}
		return nil
	}
	return m
}

// toolCallsFromSDK SDK 工具调用（union 变体）→ 领域 ToolCall。
// custom 工具非本域声明（协议层只声明 function 工具），防御性跳过。
func toolCallsFromSDK(tcs []openai.ChatCompletionMessageToolCallUnion) []ToolCall {
	if len(tcs) == 0 {
		return nil
	}
	out := make([]ToolCall, 0, len(tcs))
	for _, tc := range tcs {
		if tc.Type == "custom" {
			continue
		}
		out = append(out, ToolCall{
			ID:   tc.ID,
			Type: "function",
			Function: ToolFunc{
				Name:      tc.Function.Name,
				Arguments: tc.Function.Arguments,
			},
		})
	}
	return out
}
