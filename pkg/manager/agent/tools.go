/**
 * @Time: 2026/12/14 16:00
 * @Author: jzechen
 * @File: tools.go
 * @Software: GoLand toresa
 */

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"k8s.io/klog/v2"
)

// OpenAI 兼容 tool-calling 协议类型与工具循环（spec §8，票 #38）。
// 循环语义：
//   - 每次产出 tool_calls 的模型响应计 1 轮；读工具由 ToolHandler 直接执行、
//     结果以 role=tool 消息回灌继续；写工具由 ToolHandler 以 Pause 上报，
//     循环立即暂停（pending_confirm 交给上层走确认卡流程，见 services/agent）。
//   - 轮数达 maxRounds 后不再继续调用模型：由循环生成固定收尾文案
//     （ForcedFinish=true）。不用「再调一次模型但不带工具」收尾：护栏的意义
//     在于兜底失控循环，此时不应再消耗一次模型调用。

// ToolCall 模型发起的一次工具调用（assistant 消息内嵌 / 协议请求体两用）。
type ToolCall struct {
	ID       string   `json:"id"`
	Type     string   `json:"type"` // 恒为 "function"
	Function ToolFunc `json:"function"`
}

// ToolFunc 被调用函数名与参数（arguments 为 JSON 字符串，协议如此）。
type ToolFunc struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// ToolDef 随请求发送的工具声明。
type ToolDef struct {
	Type     string      `json:"type"` // "function"
	Function ToolDefFunc `json:"function"`
}

// ToolDefFunc 工具声明体。
type ToolDefFunc struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"` // JSON Schema
}

// ToolOutcome ToolHandler 对一次工具调用的处置结果。
type ToolOutcome struct {
	// Result 回灌给模型的工具结果文本（JSON 或错误说明）
	Result string
	// Pause 非 nil 表示这是写工具、需用户确认后才能执行：
	// 循环暂停并把待执行调用上报给上层（确认卡流程）。
	Pause *PendingWrite
}

// PendingWrite 待用户确认的写工具调用。
type PendingWrite struct {
	// Call 待执行的调用（确认后由上层执行并以 role=tool 回灌）
	Call ToolCall
	// Summary 给用户看的参数摘要（确认卡正文）
	Summary string
}

// ToolHandler 工具执行器：读工具直接执行并返回 Result；
// 写工具不做执行，返回带 Pause 的结果（参数校验失败等拒绝场景仍返回 Result，
// 由模型据此调整或向用户说明）。
type ToolHandler func(ctx context.Context, call ToolCall) ToolOutcome

// RunResult 一次工具循环的终态。
type RunResult struct {
	// Text 最终回复文本（无工具调用轮的模型输出；ForcedFinish 时为固定收尾文案）
	Text string
	// Messages 全程消息序列（含工具调用与结果），供上层持久化与续跑
	Messages []Message
	// Pause 非nil：循环以等待写工具确认暂停（见 PendingWrite）
	Pause *PendingWrite
	// Paused 与 Pause 联动的便捷判定位
	Paused bool
	// ForcedFinish true 表示因轮数超限被强制收尾（未让模型再发言）
	ForcedFinish bool
	// Rounds 实际执行的 tool-call 轮数
	Rounds int
}

// ForcedFinishText 强制收尾文案（超 maxRounds 轮后不再调用模型）。
func ForcedFinishText(maxRounds int) string {
	return fmt.Sprintf(
		"本轮工具调用已达次数上限（%d 轮），我先停在这里，避免继续占用资源。"+
			"请把剩余需求拆成几条消息发给我，我们一步步来。", maxRounds)
}

// RunToolLoop 执行带工具的对话循环（spec §8：单条用户消息 tool-call ≤ maxRounds 轮）。
// msgs 为含系统提示词与历史的完整请求消息；handler 负责全部工具的执行与暂停上报。
// 流式形态下模型的 delta 文本经 onDelta 转发；工具调用轮的复述文本同样转发。
func (l *Loop) RunToolLoop(
	ctx context.Context,
	msgs []Message,
	tools []ToolDef,
	handler ToolHandler,
	maxRounds int,
	onDelta func(string),
) (*RunResult, error) {
	if maxRounds <= 0 {
		maxRounds = 1
	}
	conv := append([]Message(nil), msgs...)

	rounds := 0
	for {
		text, calls, err := l.chatWithTools(ctx, conv, tools, onDelta)
		if err != nil {
			return nil, err
		}
		conv = append(conv, Message{Role: "assistant", Content: text, ToolCalls: calls})

		if len(calls) == 0 {
			return &RunResult{Text: text, Messages: conv, Rounds: rounds}, nil
		}

		rounds++
		// 顺序执行本轮全部调用；遇到写工具（Pause）即暂停，
		// 其后未执行的调用在确认续跑时由上层补「未执行」结果。
		for _, call := range calls {
			out := handler(ctx, call)
			if out.Pause != nil {
				return &RunResult{
					Messages: conv,
					Pause:    out.Pause,
					Paused:   true,
					Rounds:   rounds,
				}, nil
			}
			conv = append(conv, Message{
				Role:       RoleTool,
				Content:    out.Result,
				ToolCallID: call.ID,
			})
		}

		if rounds >= maxRounds {
			return &RunResult{
				Text:         ForcedFinishText(maxRounds),
				Messages:     conv,
				ForcedFinish: true,
				Rounds:       rounds,
			}, nil
		}
	}
}

// chatWithTools 发起一次带工具声明的请求，返回文本与工具调用。
func (l *Loop) chatWithTools(ctx context.Context, msgs []Message, tools []ToolDef, onDelta func(string)) (string, []ToolCall, error) {
	snap := l.conf.AgentSnapshot()

	text, calls, primaryErr := l.roundWithTools(ctx, snap.Primary, msgs, tools, onDelta)
	if primaryErr == nil {
		return text, calls, nil
	}
	if errors.Is(primaryErr, errDeltaEmitted) {
		// 流中段失败：增量已发出，切后备重跑会造成输出重复，直接报错
		return "", nil, primaryErr
	}
	klog.Warningf("agent primary endpoint failed, switching to fallback: %v", primaryErr)

	text, calls, err := l.roundWithTools(ctx, snap.Fallback, msgs, tools, onDelta)
	if err != nil {
		return "", nil, fmt.Errorf("primary and fallback endpoints both failed: primary=%v, fallback=%w", primaryErr, err)
	}
	return text, calls, nil
}
