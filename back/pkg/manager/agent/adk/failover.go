// Package adk 承载 spec #99 ADK 骨架（expand 阶段，票 #105）的可复用组件：
// ADK model.LLM 的主备端点 failover 包装与 session.Service 的 Mongo 适配。
// 本包不接线任何端点（contract 阶段由 agent 域统一装配），agent 包现有代码零改动。
package adk

import (
	"context"
	"fmt"
	"iter"

	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"
)

// Failover ADK model.LLM 的主备端点包装：语义照搬现状 agent/loop.go（票 #37）——
// 主控端点失败（连接拒绝/超时/5xx/429）且尚未产出任何响应时，自动改走后备端点
// 重试一次；已产出响应（流式增量或整轮结果）后的失败直接上报，不切换——
// 切换意味着整轮重跑，会把已发给下游的内容重复输出。双端点失败返回合并错误。
type Failover struct {
	primary  model.LLM
	fallback model.LLM
}

// NewFailover 构造主备包装；两模型应为同一请求面（OpenAI 兼容协议）的不同端点。
func NewFailover(primary, fallback model.LLM) *Failover {
	return &Failover{primary: primary, fallback: fallback}
}

// Name 主控模型的名称（ADK 以它命名请求）。
func (f *Failover) Name() string { return f.primary.Name() }

// Capabilities 主控模型的解析能力（两模型同为 OpenAI 兼容实现，能力一致）。
func (f *Failover) Capabilities() model.Capabilities { return f.primary.Capabilities() }

// RunHTTPOptions 转发主控模型的过滤（若实现）：ADK agent flow 只看包装层本身，
// 不转发会把 run 级 HTTPOptions 原样传给 OpenAI 兼容模型，被其拒绝。
func (f *Failover) RunHTTPOptions(opts *genai.HTTPOptions) *genai.HTTPOptions {
	if m, ok := f.primary.(model.RunHTTPOptionsFilter); ok {
		return m.RunHTTPOptions(opts)
	}
	return opts
}

// RunLabels 转发主控模型的过滤（若实现）：Chat Completions 无请求标签位。
func (f *Failover) RunLabels(labels map[string]string) map[string]string {
	if m, ok := f.primary.(model.RunLabelsFilter); ok {
		return m.RunLabels(labels)
	}
	return labels
}

// GenerateContent 先走主控；仅当失败发生在任何响应产出之前才切换后备重跑一次。
func (f *Failover) GenerateContent(ctx context.Context, req *model.LLMRequest, stream bool) iter.Seq2[*model.LLMResponse, error] {
	return func(yield func(*model.LLMResponse, error) bool) {
		primaryErr := f.round(ctx, f.primary, req, stream, yield)
		if primaryErr == nil {
			return
		}
		if primaryErr.emittedAny {
			// 流中段失败：增量已发出，切后备重跑会造成输出重复，直接报错
			yield(nil, primaryErr.cause)
			return
		}
		fallbackErr := f.round(ctx, f.fallback, req, stream, yield)
		if fallbackErr == nil {
			return
		}
		yield(nil, fmt.Errorf("primary and fallback endpoints both failed: primary=%w, fallback=%w", primaryErr.cause, fallbackErr.cause))
	}
}

// round 单端点一轮：透传产出，返回失败记录（nil = 成功完成）。
func (f *Failover) round(ctx context.Context, llm model.LLM, req *model.LLMRequest, stream bool, yield func(*model.LLMResponse, error) bool) *roundFailure {
	emittedAny := false
	for resp, err := range llm.GenerateContent(ctx, req, stream) {
		if err != nil {
			return &roundFailure{emittedAny: emittedAny, cause: err}
		}
		emittedAny = true
		if !yield(resp, nil) {
			return nil // 下游主动停止：视为完成
		}
	}
	return nil
}

// roundFailure 单端点一轮的失败记录：cause 原始错误，emittedAny 失败前是否已产出响应。
type roundFailure struct {
	emittedAny bool
	cause      error
}
