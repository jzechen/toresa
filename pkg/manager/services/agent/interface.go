/**
 * @Time: 2026/12/14 11:00
 * @Author: jzechen
 * @File: interface.go
 * @Software: GoLand toresa
 */

package agent

import (
	"context"

	"github.com/jzechen/toresa/pkg/manager/dto"
)

// Interface agent 域服务接口：会话管理、消息历史与 SSE 对话（spec §7.5）。
// 业务端匿名（ADR-0006）。本票（#37）为无工具纯对话骨架，无 pending_confirm。
type Interface interface {
	// CreateChat 新建空会话
	CreateChat(ctx context.Context, req *dto.NullRsp) (*dto.CreateChatRsp, error)
	// ListChats 会话分页列表（按最近更新倒序）
	ListChats(ctx context.Context, req *dto.ListChatsReq) (*dto.ListChatsRsp, error)
	// GetMessages 会话全部消息历史（库内全量，非模型窗口）
	GetMessages(ctx context.Context, req *dto.GetChatReq) (*dto.ChatMessagesRsp, error)
	// AppendAgentMessage 发送用户消息并跑一轮 LLM 对话：
	// 持久化用户消息 → 取最近窗口消息调用模型 → 持久化助手回复。
	// 增量与终态经 emit 吐出（gin 层负责 SSE 序列化与写出）。
	// 返回 error 仅表示流开始前的失败（会话不存在/用户消息落库失败）；
	// 流开始后的失败（模型双端失败/落库失败）经 error 帧吐出并返回 nil。
	AppendAgentMessage(ctx context.Context, req *dto.SendAgentMessageReq, emit func(*dto.AgentEvent)) error
}
