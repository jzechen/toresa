/**
 * @Time: 2026/12/14 11:30
 * @Author: jzechen
 * @File: agent.go
 * @Software: GoLand toresa
 */

package gin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/gin-contrib/sse"
	"github.com/gin-gonic/gin"
	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/jzechen/toresa/pkg/manager/server/engine/gin/response"
	"k8s.io/klog/v2"
)

// agent 域 gin handler（spec §7.5）：会话管理为普通 JSON 端点；
// 发送消息与确认卡为 POST SSE 流（不能用 EventSource，前端以 fetch 流式读取）。

// createAgentChat
//
//	@Summary		创建 agent 会话
//	@Description	新建一个 agent 会话（业务端匿名，会话不挂用户身份）。
//	@Tags			agent
//	@Produce		json
//	@Success		200	{object}	response.Envelope{data=dto.CreateChatRsp}	"新会话 ID"
//	@Failure		429	{object}	response.Envelope	"触发限流"
//	@Router			/v1/collector/manager/agent/chats [post]
func (g *Engine) createAgentChat(ctx *gin.Context) {
	klog.V(4).InfoS("agent/createChat")
	rsp, err := g.services.CreateChat(ctx.Request.Context(), &dto.NullRsp{})
	response.JsonResponse(ctx, "agent/createChat", rsp, err)
}

// listAgentChats
//
//	@Summary		会话列表
//	@Description	分页列出 agent 会话摘要（按更新时间倒序）。
//	@Tags			agent
//	@Produce		json
//	@Param			offset	query		integer							false	"跳过条数"	default(0)
//	@Param			limit	query		integer							false	"单页条数（默认 20，上限 100）"	default(20)
//	@Success		200		{object}	response.Envelope{data=dto.ListChatsRsp}	"会话列表"
//	@Failure		400		{object}	response.Envelope	"参数校验失败"
//	@Failure		429		{object}	response.Envelope	"触发限流"
//	@Router			/v1/collector/manager/agent/chats [get]
func (g *Engine) listAgentChats(ctx *gin.Context) {
	req := dto.ListChatsReq{}
	err := ctx.ShouldBindQuery(&req)
	response.CheckError(ctx, http.StatusBadRequest, "agent/listChats", "validate", err)

	klog.V(4).InfoS("agent/listChats", "req", req)
	rsp, err := g.services.ListChats(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "agent/listChats", rsp, err)
}

// getAgentMessages
//
//	@Summary		会话消息历史
//	@Description	按会话 ID 拉取全部消息历史（user/assistant，按时间正序）。
//	@Tags			agent
//	@Produce		json
//	@Param			chatID	path		string							true	"会话 ID（24 位 ObjectID hex）"
//	@Success		200		{object}	response.Envelope{data=dto.ChatMessagesRsp}	"消息历史"
//	@Failure		400		{object}	response.Envelope	"参数校验失败"
//	@Failure		404		{object}	response.Envelope	"会话不存在"
//	@Failure		429		{object}	response.Envelope	"触发限流"
//	@Router			/v1/collector/manager/agent/chats/{chatID}/messages [get]
func (g *Engine) getAgentMessages(ctx *gin.Context) {
	req := dto.GetChatReq{}
	err := ctx.ShouldBindUri(&req)
	response.CheckError(ctx, http.StatusBadRequest, "agent/getMessages", "validate", err)

	klog.V(4).InfoS("agent/getMessages", "chatID", req.ChatID)
	rsp, err := g.services.GetMessages(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "agent/getMessages", rsp, err)
}

// sendAgentMessage POST SSE：流开始前的失败走统一 JSON 错误壳；
// 流开始后（首帧已写出）的失败一律以 error 帧吐出。
//
//	@Summary		发送消息（POST SSE 流）
//	@Description	用户消息触发 agent 推理，响应为 SSE 流（Content-Type: text/event-stream，前端以 fetch 流式读取，不能用 EventSource）。
//	@Description	帧格式 `event: <type>\ndata: <json>\n\n`，载荷见 dto.AgentEvent：
//	@Description	delta → {text}；pending_confirm → {confirmID, tool, args, summary}（写工具确认卡，10 分钟有效）；
//	@Description	done → {actions, messageID}；error → {code, msg}。流开始前的失败（会话不存在等）走统一 JSON 错误壳。
//	@Tags			agent
//	@Accept			json
//	@Produce		text/event-stream
//	@Param			chatID	path		string							true	"会话 ID（24 位 ObjectID hex）"
//	@Param			body	body		dto.SendAgentMessageReq			true	"消息正文与勾选素材（可省）"
//	@Success		200		{string}	string							"SSE 流（format: text/event-stream），帧类型 delta/pending_confirm/done/error"
//	@Failure		400		{object}	response.Envelope				"参数校验失败或流开始前失败（统一 JSON 错误壳）"
//	@Failure		429		{object}	response.Envelope				"触发限流"
//	@Router			/v1/collector/manager/agent/chats/{chatID}/messages [post]
func (g *Engine) sendAgentMessage(ctx *gin.Context) {
	req := dto.SendAgentMessageReq{}
	err := ctx.ShouldBindJSON(&req)
	response.CheckError(ctx, http.StatusBadRequest, "agent/messages", "validate", err)
	// chatID 从 URI 参数取（dto 注释：ShouldBindUri 连带校验会误报 body 字段）
	req.ChatID = ctx.Param("chatID")
	if len(req.ChatID) != 24 {
		response.CheckError(ctx, http.StatusBadRequest, "agent/messages", "validate",
			fmt.Errorf("chatID must be a 24-char object id"))
	}

	klog.V(4).InfoS("agent/messages", "chatID", req.ChatID)
	startAgentSSE(ctx, "agent/messages", req.ChatID, g.services.AppendAgentMessage, &req)
}

// confirmAgentMessage POST /agent/chats/:chatID/confirms SSE：
// 确认 → 执行写工具 → 结果回灌续跑；取消 → 收尾不执行。
// 确认卡不存在/已处理/过期为流开始前失败，走统一 JSON 错误壳。
//
//	@Summary		确认卡裁决（POST SSE 流）
//	@Description	对 pending_confirm 帧的写工具确认卡做出裁决：confirm（执行写工具并续跑）或 cancel（收尾不执行）。
//	@Description	响应为 SSE 流（Content-Type: text/event-stream），帧格式与载荷同 POST /agent/chats/{chatID}/messages（见 dto.AgentEvent）。
//	@Description	确认卡不存在/已处理/过期（10 分钟有效）为流开始前失败，走统一 JSON 错误壳。
//	@Tags			agent
//	@Accept			json
//	@Produce		text/event-stream
//	@Param			chatID	path		string							true	"会话 ID（24 位 ObjectID hex）"
//	@Param			body	body		dto.ConfirmAgentReq				true	"确认卡 ID 与裁决动作（confirm | cancel）"
//	@Success		200		{string}	string							"SSE 流（format: text/event-stream），帧类型 delta/pending_confirm/done/error"
//	@Failure		400		{object}	response.Envelope				"参数校验失败或流开始前失败（统一 JSON 错误壳）"
//	@Failure		400		{object}	response.Envelope				"确认卡已过期（errcode.ConfirmExpired，经 ErrorHandler 归为 400）"
//	@Failure		429		{object}	response.Envelope				"触发限流"
//	@Router			/v1/collector/manager/agent/chats/{chatID}/confirms [post]
func (g *Engine) confirmAgentMessage(ctx *gin.Context) {
	req := dto.ConfirmAgentReq{}
	err := ctx.ShouldBindJSON(&req)
	response.CheckError(ctx, http.StatusBadRequest, "agent/confirms", "validate", err)
	req.ChatID = ctx.Param("chatID")
	if len(req.ChatID) != 24 {
		response.CheckError(ctx, http.StatusBadRequest, "agent/confirms", "validate",
			fmt.Errorf("chatID must be a 24-char object id"))
	}

	klog.V(4).InfoS("agent/confirms", "chatID", req.ChatID, "confirmID", req.ConfirmID, "action", req.Action)
	startAgentSSE(ctx, "agent/confirms", req.ChatID, g.services.ResolveConfirm, &req)
}

// startAgentSSE SSE 端点公共骨架：首帧前失败走 JSON 错误壳，首帧后走 error 帧。
func startAgentSSE[P any](
	ctx *gin.Context,
	module, chatID string,
	run func(ctx context.Context, req *P, emit func(*dto.AgentEvent)) error,
	req *P,
) {
	started := false
	emit := func(ev *dto.AgentEvent) {
		if !started {
			started = true
			ctx.Writer.Header().Set("Content-Type", "text/event-stream")
			ctx.Writer.Header().Set("Cache-Control", "no-cache")
			ctx.Writer.Header().Set("X-Accel-Buffering", "no")
			ctx.Writer.WriteHeader(http.StatusOK)
		}
		writeSSEFrame(ctx, ev)
	}

	if err := run(ctx.Request.Context(), req, emit); err != nil {
		if !started {
			// 流尚未开始（会话/确认卡不存在、过期等）：统一错误壳（由 ErrorHandler 映射状态码）
			response.JsonResponse(ctx, module, nil, err)
			return
		}
		klog.Errorf("%s round ended with error after stream started: %v", module, err)
	}
}

// writeSSEFrame 按 spec §7.5 写出一帧 SSE（event 行 + data 行 + 空行）并即刷。
// 帧协议交给 gin-contrib/sse.Encode；载荷仍由本层 json.Marshal（与原实现同一
// 序列化路径，HTML 转义一致）。sse 原生输出冒号后无空格的 `event:<type>`，
// 而现网契约（docs/specs/shop-mvp.md、swag 注释、前端 web/src/api/agent.ts）为
// `event: <type>\ndata: <json>\n\n`；SSE 规范解析时至多剥离字段值前一个空格，
// 故在 event/data 字段值前带上该空格，复现逐字节等价的线格式。
func writeSSEFrame(ctx *gin.Context, ev *dto.AgentEvent) {
	var data interface{}
	switch ev.Type {
	case dto.AgentEventDelta:
		data = map[string]string{"text": ev.Text}
	case dto.AgentEventPendingConfirm:
		data = map[string]interface{}{
			"confirmID": ev.ConfirmID, "tool": ev.Tool, "args": ev.Args, "summary": ev.Summary,
		}
	case dto.AgentEventDone:
		data = map[string]interface{}{"actions": ev.Actions, "messageID": ev.MessageID}
	case dto.AgentEventError:
		data = map[string]interface{}{"code": ev.Code, "msg": ev.Msg}
	default:
		klog.Errorf("unknown agent event type %q", ev.Type)
		return
	}

	raw, err := json.Marshal(data)
	if err != nil {
		klog.Errorf("marshal agent sse frame failed: %v", err)
		return
	}
	if err := sse.Encode(ctx.Writer, sse.Event{Event: " " + ev.Type, Data: " " + string(raw)}); err != nil {
		klog.Errorf("write agent sse frame failed: %v", err)
	}
	ctx.Writer.Flush()
}
