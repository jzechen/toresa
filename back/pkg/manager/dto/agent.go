/**
 * @Time: 2026/12/14 11:00
 * @Author: jzechen
 * @File: agent.go
 * @Software: GoLand toresa
 */

package dto

import (
	"encoding/json"
	"time"
)

// agent 域 DTO（spec §7.5）：会话管理、消息历史与 SSE 帧载荷。
// 业务端匿名（ADR-0006），会话不挂用户身份。

// CreateChatRsp POST /agent/chats 的返回。
type CreateChatRsp struct {
	ChatID string `json:"chatID" example:"665f1a2b3c4d5e6f70819555"`
}

// ListChatsReq GET /agent/chats 的查询参数。
type ListChatsReq struct {
	// Offset 跳过条数（默认 0）
	Offset int `form:"offset"`
	// Limit 单页条数（默认 20，上限 100）
	Limit int `form:"limit"`
}

// AgentChatSummary 会话列表项。
type AgentChatSummary struct {
	ChatID    string    `json:"chatID" example:"665f1a2b3c4d5e6f70819555"`
	Summary   string    `json:"summary" example:"找一张可商用的日落照片"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// ListChatsRsp GET /agent/chats 的返回。
type ListChatsRsp struct {
	Total int64              `json:"total"`
	Chats []AgentChatSummary `json:"chats"`
}

// GetChatReq 取会话消息历史 / 发送消息的 URI 参数。
type GetChatReq struct {
	ChatID string `uri:"chatID" binding:"required,len=24"`
}

// AgentSelectionItem 勾选素材带入上下文的单项（spec §8：id+title+prompt）。
type AgentSelectionItem struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Prompt string `json:"prompt"`
}

// AgentSelection 发消息时附带的勾选素材块（可省）：
// 序列化为临时 system 消息注入本轮请求，不持久化。
type AgentSelection struct {
	Sources []AgentSelectionItem `json:"sources,omitempty"`
	Assets  []AgentSelectionItem `json:"assets,omitempty"`
}

// SendAgentMessageReq POST /agent/chats/:chatID/messages 的请求。
// ChatID 由 gin 层从 URI 参数取（不走 binding：ShouldBindUri 会连带对整个
// 结构体跑 validator，body 字段会因未绑定而误报 required 失败）。
type SendAgentMessageReq struct {
	// ChatID URI 参数（24 位 ObjectID hex），由 gin 层从路径注入，不属于请求体字段
	ChatID string
	// Content 用户消息正文
	Content string `json:"content" binding:"required,max=8000" example:"帮我找一张可商用的日落照片"`
	// Selection 勾选素材（可省）
	Selection *AgentSelection `json:"selection,omitempty"`
}

// AgentChatMessage 消息历史的对外形状（GET /agent/chats/:chatID/messages）。
type AgentChatMessage struct {
	ID        string    `json:"id" example:"665f1a2b3c4d5e6f70819666"`
	Role      string    `json:"role" example:"user" enums:"user,assistant"`
	Content   string    `json:"content" example:"帮我找一张可商用的日落照片"`
	CreatedAt time.Time `json:"createdAt"`
}

// ChatMessagesRsp GET /agent/chats/:chatID/messages 的返回。
type ChatMessagesRsp struct {
	Messages []AgentChatMessage `json:"messages"`
}

// SSE 帧类型（spec §7.5）
const (
	AgentEventDelta          = "delta"
	AgentEventPendingConfirm = "pending_confirm"
	AgentEventDone           = "done"
	AgentEventError          = "error"
)

// AgentEvent SSE 帧载荷：gin 层按 Type 选择 `event:` 行并序列化 Data 字段。
// delta → {text}；pending_confirm → {confirmID, tool, args, summary}；
// done → {actions, messageID}；error → {code, msg}。
type AgentEvent struct {
	Type string `json:"-"`
	// Text delta 帧的增量文本（可能一次性整轮）
	Text string `json:"text,omitempty"`
	// Actions done 帧的操作列表（无终审类操作，恒为空数组）
	Actions []interface{} `json:"actions"`
	// MessageID done 帧的助手消息 ID
	MessageID string `json:"messageID,omitempty"`
	// Code error 帧的错误码（errcode 取值）
	Code int `json:"code,omitempty"`
	// Msg error 帧的错误说明
	Msg string `json:"msg,omitempty"`

	// ConfirmID pending_confirm 帧的确认卡 ID（10 分钟有效）
	ConfirmID string `json:"confirmID,omitempty"`
	// Tool pending_confirm 帧的写工具名
	Tool string `json:"tool,omitempty"`
	// Args pending_confirm 帧的工具参数（原始 JSON 对象）
	Args json.RawMessage `json:"args,omitempty"`
	// Summary pending_confirm 帧的参数摘要（确认卡正文）
	Summary string `json:"summary,omitempty"`
}

// ConfirmAgentReq POST /agent/chats/:chatID/confirms 的请求：
// 确认执行或取消 pending_confirm 帧（spec §7.5）。
// ChatID 由 gin 层从 URI 参数取（同 SendAgentMessageReq 的注释）。
type ConfirmAgentReq struct {
	// ChatID URI 参数（24 位 ObjectID hex），由 gin 层从路径注入，不属于请求体字段
	ChatID string
	// ConfirmID 待确认卡 ID
	ConfirmID string `json:"confirmID" binding:"required,max=64" example:"665f1a2b3c4d5e6f70819777"`
	// Action confirm（执行写工具并续跑）| cancel（收尾不执行）
	Action string `json:"action" binding:"required,oneof=confirm cancel" example:"confirm" enums:"confirm,cancel"`
}
