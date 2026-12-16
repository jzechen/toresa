/**
 * @Time: 2026/12/14 10:00
 * @Author: jzechen
 * @File: types.go
 * @Software: GoLand toresa
 */

// Package agent 提供 agent 域的协议领域类型（消息/工具/回合终态）。
// 手写的工具循环与 LLM 请求层已退役（spec #99 / 票 #108）：对话主链路由
// google/adk-go v2 runner 承担（services/agent/adkturn.go，模型层与 failover
// 在 agent/adk 包），本包只剩领域类型在 handler 缝与 ADK 适配层之间的共享
// 定义，不含任何行为。
package agent

import (
	"encoding/json"
	"fmt"
	"time"
)

// DefaultTimeout 单端点请求超时（含流式响应全程）；ADK RunConfig 沿用。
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

// 消息角色常量（OpenAI 兼容协议；与 Message.Role 注释一致）。
const (
	// RoleSystem 系统提示词消息角色。
	RoleSystem = "system"
	// RoleUser 用户消息角色。
	RoleUser = "user"
	// RoleAssistant 模型消息角色。
	RoleAssistant = "assistant"
	// RoleTool 工具结果消息角色。
	RoleTool = "tool"
)

// ToolCall 模型发起的一次工具调用。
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

// ToolOutcome 工具执行器对一次工具调用的处置结果（写工具护栏后挂起，
// 见 services/agent turnState.dispatch）。
type ToolOutcome struct {
	// Result 回灌给模型的工具结果文本（JSON 或错误说明）
	Result string
	// Pause 非 nil 表示这是写工具、需用户确认后才能执行：
	// 经 ADK 原生 toolconfirmation 挂起，确认卡交给上层（services/agent）。
	Pause *PendingWrite
}

// PendingWrite 待用户确认的写工具调用。
type PendingWrite struct {
	// Call 待执行的调用（确认后由上层执行并以 role=tool 回灌）
	Call ToolCall
	// Summary 给用户看的参数摘要（确认卡正文）
	Summary string
}

// RunResult 一次对话回合的收尾信息（ADK 回合终态的落库/出帧所需子集）。
type RunResult struct {
	// Text 最终回复文本（ForcedFinish 时为固定收尾文案）
	Text string
	// ForcedFinish true 表示因轮数超限被强制收尾（未让模型再发言）
	ForcedFinish bool
}

// ForcedFinishText 强制收尾文案（超 maxRounds 轮后不再调用模型）。
func ForcedFinishText(maxRounds int) string {
	return fmt.Sprintf(
		"本轮工具调用已达次数上限（%d 轮），我先停在这里，避免继续占用资源。"+
			"请把剩余需求拆成几条消息发给我，我们一步步来。", maxRounds)
}
