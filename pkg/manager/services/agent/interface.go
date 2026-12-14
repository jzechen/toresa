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

// Interface agent 域服务接口：会话管理、消息历史、SSE 对话与确认卡（spec §7.5）。
// 业务端匿名（ADR-0006）。
type Interface interface {
	// CreateChat 新建空会话
	CreateChat(ctx context.Context, req *dto.NullRsp) (*dto.CreateChatRsp, error)
	// ListChats 会话分页列表（按最近更新倒序）
	ListChats(ctx context.Context, req *dto.ListChatsReq) (*dto.ListChatsRsp, error)
	// GetMessages 会话全部消息历史（库内全量，非模型窗口；过滤工具协议消息）
	GetMessages(ctx context.Context, req *dto.GetChatReq) (*dto.ChatMessagesRsp, error)
	// AppendAgentMessage 发送用户消息并跑一轮工具循环：
	// 持久化用户消息 → 系统提示词+勾选块+窗口消息调模型 → 读工具直执行回灌 →
	// 写工具经确认卡暂停（pending_confirm 帧）→ 收尾持久化助手回复。
	// 增量与终态经 emit 吐出（gin 层负责 SSE 序列化与写出）。
	// 返回 error 仅表示流开始前的失败（会话不存在/用户消息落库失败）；
	// 流开始后的失败（模型双端失败/落库失败）经 error 帧吐出并返回 nil。
	AppendAgentMessage(ctx context.Context, req *dto.SendAgentMessageReq, emit func(*dto.AgentEvent)) error
	// ResolveConfirm 确认卡确认/取消（spec §7.5）：确认 → 执行写工具 →
	// 结果回灌 loop 续跑（SSE 续流，可能再出下一张确认卡）；
	// cancel → 以「用户取消」结果回灌，agent 收尾不执行。
	// 返回 error 仅表示流开始前的失败（卡不存在/已处理→NotFound、过期→参数错误）。
	ResolveConfirm(ctx context.Context, req *dto.ConfirmAgentReq, emit func(*dto.AgentEvent)) error
}
