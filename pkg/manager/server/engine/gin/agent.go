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

	"github.com/gin-gonic/gin"
	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/jzechen/toresa/pkg/manager/server/engine/gin/response"
	"k8s.io/klog/v2"
)

// agent 域 gin handler（spec §7.5）：会话管理为普通 JSON 端点；
// 发送消息与确认卡为 POST SSE 流（不能用 EventSource，前端以 fetch 流式读取）。

func (g *Engine) createAgentChat(ctx *gin.Context) {
	klog.V(4).InfoS("agent/createChat")
	rsp, err := g.services.CreateChat(ctx.Request.Context(), &dto.NullRsp{})
	response.JsonResponse(ctx, "agent/createChat", rsp, err)
}

func (g *Engine) listAgentChats(ctx *gin.Context) {
	req := dto.ListChatsReq{}
	err := ctx.ShouldBindQuery(&req)
	response.CheckError(ctx, http.StatusBadRequest, "agent/listChats", "validate", err)

	klog.V(4).InfoS("agent/listChats", "req", req)
	rsp, err := g.services.ListChats(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "agent/listChats", rsp, err)
}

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
	fmt.Fprintf(ctx.Writer, "event: %s\ndata: %s\n\n", ev.Type, raw)
	ctx.Writer.Flush()
}
