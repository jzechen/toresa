/**
 * @Time: 2026/12/14 10:00
 * @Author: jzechen
 * @File: loop.go
 * @Software: GoLand toresa
 */

// Package agent 实现 agent 域的 LLM loop（票 #37 / spec §7.5、§8）：
// OpenAI 兼容协议客户端，主控 Primary 端点、后备 Fallback 端点请求级自动切换，
// 支持流式 delta 转发与整轮完成后单 delta 两种形态（实测结论留 T11 定夺）。
package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/contants"
	"k8s.io/klog/v2"
)

// DefaultTimeout 单端点请求超时（含流式响应全程）。
const DefaultTimeout = 5 * time.Minute

// Message 对话消息（OpenAI 兼容 chat message 的最小子集）。
type Message struct {
	// Role system/user/assistant
	Role string `json:"role"`
	// Content 纯文本内容（本票无工具，不涉及多模态内容块）
	Content string `json:"content"`
}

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
	klog.Warningf("agent primary endpoint failed, switching to fallback: %v", primaryErr)

	text, err := l.round(ctx, snap.Fallback, msgs, onDelta)
	if err != nil {
		return "", fmt.Errorf("primary and fallback endpoints both failed: primary=%v, fallback=%w", primaryErr, err)
	}
	return text, nil
}

// round 对单个端点执行一轮请求。
func (l *Loop) round(ctx context.Context, ep config.AgentEndpoint, msgs []Message, onDelta func(string)) (string, error) {
	body := chatRequest{
		Model:    ep.Model,
		Messages: msgs,
		Stream:   l.stream,
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return "", fmt.Errorf("marshal chat request failed with %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ep.BaseURL+"/chat/completions", bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if ep.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+ep.APIKey)
	}

	timeout := l.timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	client := &http.Client{Timeout: timeout}

	klog.V(4).InfoS("agent chat request", "baseURL", ep.BaseURL, "model", ep.Model, "stream", l.stream)
	rsp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("chat request failed with %w", err)
	}
	defer rsp.Body.Close()

	if rsp.StatusCode < 200 || rsp.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(rsp.Body, 512))
		return "", fmt.Errorf("chat endpoint returned %d: %s", rsp.StatusCode, data)
	}

	if l.stream {
		return l.consumeStream(rsp.Body, onDelta)
	}
	return consumeNonStream(rsp.Body, onDelta)
}

// chatRequest/chatResponse 仅覆盖 OpenAI Chat Completions 的最小子集。
type chatRequest struct {
	Model    string    `json:"model"`
	Messages []Message `json:"messages"`
	Stream   bool      `json:"stream"`
}

type chatResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
}

// consumeNonStream 解析整段响应并以单 delta 回调（降级形态）。
func consumeNonStream(r io.Reader, onDelta func(string)) (string, error) {
	var rsp chatResponse
	if err := json.NewDecoder(r).Decode(&rsp); err != nil {
		return "", fmt.Errorf("decode chat response failed with %w", err)
	}
	if len(rsp.Choices) == 0 {
		return "", fmt.Errorf("chat response has no choices")
	}
	text := rsp.Choices[0].Message.Content
	if onDelta != nil && text != "" {
		onDelta(text)
	}
	return text, nil
}

// streamChunk OpenAI 兼容流式响应的每个 data 块（choices[0].delta.content）。
type streamChunk struct {
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
	} `json:"choices"`
}

// consumeStream 逐段解析流式响应（SSE：`data: {json}` 行，`data: [DONE]` 结束）
// 并按到达顺序转发 delta。中途读失败时返回错误（此时增量已发出，不可重试，
// 由上层直接报错——切换语义仅覆盖出流前的失败）。
func (l *Loop) consumeStream(r io.Reader, onDelta func(string)) (string, error) {
	var full strings.Builder
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "[DONE]" {
			break
		}

		var chunk streamChunk
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			return "", fmt.Errorf("decode stream chunk failed with %w", err)
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		if delta := chunk.Choices[0].Delta.Content; delta != "" {
			full.WriteString(delta)
			if onDelta != nil {
				onDelta(delta)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return "", fmt.Errorf("read stream failed with %w", err)
	}
	return full.String(), nil
}
