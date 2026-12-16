/**
 * @Time: 2026/12/14 11:00
 * @Author: jzechen
 * @File: handler.go
 * @Software: GoLand toresa
 */

// Package agent agent 域服务实现（票 #37/#38 / spec §7.5、§8）：
// agent_chats 会话存储（单会话单文档内嵌消息）、消息历史与 SSE 对话，
// 工具循环（读工具直执行、写工具经确认卡）与护栏。
// LLM loop 委托 ADK runner（票 #106/#107，见 adkturn.go：模型层 adk.Failover
// 主备端点自动切换；写工具经 ADK 原生 toolconfirmation 挂起，确认续跑以
// 确认应答回灌同一会话、由框架重派原调用）。
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jzechen/toresa/pkg/manager/agent"
	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/contants"
	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/jzechen/toresa/pkg/manager/services/material"
	"github.com/jzechen/toresa/pkg/manager/utils/errcode"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"k8s.io/klog/v2"
)

// systemPrompt agent 系统提示词（spec §8 三条硬边界，中文）。
const systemPrompt = "你是 toresa 素材工作台的 AI 助手，通过工具帮用户完成素材采集、检索与改造。规则：" +
	"1）只能通过工具感知系统状态，不得编造任务进度或素材内容；没查过就回答「我来查一下」并调用工具。" +
	"2）超出工具能力的请求（管理端配置、素材终审、单文件下载等）要明确说明并拒绝，不变通、不绕路。" +
	"3）触发写操作（创建采集任务、触发改造）前，先用一句话向用户复述将要执行的参数，再发起调用；" +
	"系统会出示确认卡，用户确认后才会执行，取消则不要重试，直接收尾说明。" +
	"工具返回的是 JSON 文本，引用其中数据回答，不要虚构字段。"

// 列表分页默认值与上限
const (
	defaultListLimit = 20
	maxListLimit     = 100
)

// Handler agent 域服务实现。
type Handler struct {
	conf     *config.CollectorManager
	chats    *mongo.Collection // agent_chats 集合
	confirms *mongo.Collection // agent_confirms 集合（确认卡）
	adkSess  *mongo.Collection // agent_adk_sessions 集合（ADK runner 单轮事件流）
	material material.Interface
}

// NewAgentHandler 构造 agent 域服务（集合与索引在构造期初始化，
// mdb.GetCollection 每次调用都会 Ping，不在请求路径反复调用）。
// material 为素材域服务：agent 工具经它触达采集/改造/检索端点
// （进程内直调，不经 HTTP 自环）。
func NewAgentHandler(cfg *config.CollectorManager, mgo mdb.Interface, mat material.Interface) *Handler {
	chats, err := mgo.GetCollection(cfg.Mongo.Database, mdb.AgentChatCollection)
	if err != nil {
		klog.Fatal(err)
	}
	confirms, err := mgo.GetCollection(cfg.Mongo.Database, mdb.AgentConfirmCollection)
	if err != nil {
		klog.Fatal(err)
	}
	adkSess, err := mgo.GetCollection(cfg.Mongo.Database, mdb.AgentSessionCollection)
	if err != nil {
		klog.Fatal(err)
	}

	h := &Handler{conf: cfg, chats: chats, confirms: confirms, adkSess: adkSess, material: mat}
	h.ensureIndexes()
	h.ensureConfirmIndexes()
	h.ensureSessionIndexes()
	return h
}

// ensureIndexes 会话列表按最近更新倒序分页。
func (h *Handler) ensureIndexes() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	_, err := h.chats.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{{Key: "updated_at", Value: -1}},
	})
	if err != nil {
		klog.Fatalf("create agent_chats updated_at index failed with %v", err)
	}
}

// ensureSessionIndexes agent_adk_sessions TTL 兜底索引：确认挂起期间会话保留
// 到卡被处理（resolve 终态即删，见 runADK），确认被废弃（过期未处理/续跑
// 前会话已丢）时残留的会话文档由 TTL 兜底清理——确认卡有效期 10 分钟，
// 24 小时远大于任何在途链路。
func (h *Handler) ensureSessionIndexes() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := h.adkSess.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "updated_at", Value: 1}},
		Options: options.Index().SetExpireAfterSeconds(24 * 3600),
	})
	if err != nil {
		klog.Fatalf("create agent_adk_sessions ttl index failed with %v", err)
	}
}

var _ Interface = (*Handler)(nil)

// guardLimits 护栏上限：settings/agent 热生效值，留空取默认。
func (h *Handler) guardLimits() (maxRounds, maxRefine int) {
	snap := h.conf.AgentSnapshot()
	maxRounds, maxRefine = snap.MaxToolRounds, snap.MaxRefineSources
	if maxRounds <= 0 {
		maxRounds = contants.DefaultAgentMaxToolRounds
	}
	if maxRefine <= 0 {
		maxRefine = contants.DefaultAgentMaxRefineSources
	}
	return maxRounds, maxRefine
}

// CreateChat 新建空会话（业务端匿名，不挂身份）。
func (h *Handler) CreateChat(ctx context.Context, req *dto.NullRsp) (*dto.CreateChatRsp, error) {
	now := time.Now()
	chat := mdb.AgentChat{
		Id_:       primitive.NewObjectID().Hex(),
		Messages:  []mdb.AgentChatMessage{},
		CreatedAt: now,
		UpdatedAt: now,
	}
	if _, err := h.chats.InsertOne(ctx, chat); err != nil {
		return nil, fmt.Errorf("create agent chat failed with %w", err)
	}
	klog.V(4).InfoS("agent chat created", "chatID", chat.Id_)
	return &dto.CreateChatRsp{ChatID: chat.Id_}, nil
}

// ListChats 会话分页列表：按 updatedAt 倒序，摘要为首条用户消息截断。
func (h *Handler) ListChats(ctx context.Context, req *dto.ListChatsReq) (*dto.ListChatsRsp, error) {
	offset, limit := req.Offset, req.Limit
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 {
		limit = defaultListLimit
	}
	if limit > maxListLimit {
		limit = maxListLimit
	}

	total, err := h.chats.CountDocuments(ctx, bson.D{})
	if err != nil {
		return nil, fmt.Errorf("count agent chats failed with %w", err)
	}

	findOpts := options.Find().
		SetSort(bson.D{{Key: "updated_at", Value: -1}}).
		SetSkip(int64(offset)).
		SetLimit(int64(limit)).
		SetProjection(bson.D{
			{Key: "summary", Value: 1},
			{Key: "updated_at", Value: 1},
		})
	cursor, err := h.chats.Find(ctx, bson.D{}, findOpts)
	if err != nil {
		return nil, fmt.Errorf("list agent chats failed with %w", err)
	}
	defer cursor.Close(ctx)

	rsp := &dto.ListChatsRsp{Total: total, Chats: []dto.AgentChatSummary{}}
	for cursor.Next(ctx) {
		var doc struct {
			Id_       string    `bson:"_id"`
			Summary   string    `bson:"summary"`
			UpdatedAt time.Time `bson:"updated_at"`
		}
		if err := cursor.Decode(&doc); err != nil {
			return nil, fmt.Errorf("decode agent chat summary failed with %w", err)
		}
		rsp.Chats = append(rsp.Chats, dto.AgentChatSummary{
			ChatID:    doc.Id_,
			Summary:   doc.Summary,
			UpdatedAt: doc.UpdatedAt,
		})
	}
	if err := cursor.Err(); err != nil {
		return nil, fmt.Errorf("iterate agent chats failed with %w", err)
	}
	return rsp, nil
}

// GetMessages 会话全部消息历史（库内全量；模型窗口截取在发送时进行）。
// 工具协议消息（role=tool、无文本的 tool_calls assistant）是过程数据，
// 对外只呈现用户可见的 user/assistant 文本消息。
func (h *Handler) GetMessages(ctx context.Context, req *dto.GetChatReq) (*dto.ChatMessagesRsp, error) {
	chat, err := h.loadChat(ctx, req.ChatID)
	if err != nil {
		return nil, err
	}

	rsp := &dto.ChatMessagesRsp{Messages: []dto.AgentChatMessage{}}
	for _, m := range chat.Messages {
		if !userVisible(m) {
			continue
		}
		rsp.Messages = append(rsp.Messages, dto.AgentChatMessage{
			ID:        m.Id_,
			Role:      m.Role,
			Content:   m.Content,
			CreatedAt: m.CreatedAt,
		})
	}
	return rsp, nil
}

// userVisible 消息是否对用户可见：tool 结果与纯工具调用的 assistant 消息隐藏。
func userVisible(m mdb.AgentChatMessage) bool {
	if m.Role == mdb.AgentRoleTool {
		return false
	}
	if m.Role == mdb.AgentRoleAssistant && strings.TrimSpace(m.Content) == "" {
		return false
	}
	return true
}

// AppendAgentMessage 实现见接口注释。工具循环（spec §8）：
// 读工具直接执行、结果回灌；写工具经确认卡暂停（pending_confirm 帧），
// 确认/取消走 ResolveConfirm 续跑。超轮数强制收尾（固定文案 + done）。
func (h *Handler) AppendAgentMessage(ctx context.Context, req *dto.SendAgentMessageReq, emit func(*dto.AgentEvent)) error {
	chat, err := h.loadChat(ctx, req.ChatID)
	if err != nil {
		return err
	}

	// 持久化用户消息（先落库再调模型：模型失败不丢用户输入）
	now := time.Now()
	userMsg := mdb.AgentChatMessage{
		Id_:       primitive.NewObjectID().Hex(),
		Role:      mdb.AgentRoleUser,
		Content:   req.Content,
		CreatedAt: now,
	}
	set := bson.D{{Key: "updated_at", Value: now}}
	if chat.Summary == "" {
		set = append(set, bson.E{Key: "summary", Value: summarize(req.Content)})
	}
	if _, err := h.chats.UpdateByID(ctx, chat.Id_, bson.D{
		{Key: "$push", Value: bson.D{{Key: "messages", Value: userMsg}}},
		{Key: "$set", Value: set},
	}); err != nil {
		return fmt.Errorf("save agent user message failed with %w", err)
	}

	// 组装模型上下文：系统提示词 + 勾选素材临时块 + 最近窗口消息（spec §8）
	window := h.contextWindow(chat.Messages, userMsg, selectionSystemMessage(req.Selection))

	maxRounds, maxRefine := h.guardLimits()
	state := &turnState{h: h, maxRefine: maxRefine}

	// 工具循环经 ADK runner（票 #106）：流式 delta、读工具直执行回灌、
	// 写工具经 ADK 原生 toolconfirmation 挂起、超轮数强制收尾。
	// LLM 请求层与主备 failover 在 adk.Failover（语义照搬原 loop 层）。
	turn, err := h.runADKTurn(ctx, window, state, maxRounds, emit)
	if err != nil {
		klog.Warningf("agent round failed: %v", err)
		emitError(emit, errcode.ServerErr, "模型服务暂不可用，请稍后重试")
		return nil
	}

	// 过程消息（assistant tool_calls / tool 结果）入库保全过程；
	// 终轮 assistant 文本由 finishTurn 单独持久化
	h.appendChatMessages(ctx, chat.Id_, turn.procMsgs)

	if turn.Paused {
		// 写工具待确认：落确认卡（含 ADK 续跑锚点）→ pending_confirm 帧 →
		// 本轮流结束（无 done）
		confirmID, err := h.saveConfirm(ctx, chat.Id_, turn.Pause, turn.snapshot(window), state, turn.Rounds,
			confirmAdkAnchor{sessionID: turn.SessionID, confirmCallID: turn.ConfirmCallID, windowLen: len(window)})
		if err != nil {
			klog.Errorf("save agent confirm failed: %v", err)
			emitError(emit, errcode.DBErr, "确认卡创建失败，请重试")
			return nil
		}
		klog.V(4).InfoS("agent pending confirm", "chatID", chat.Id_, "confirmID", confirmID,
			"tool", turn.Pause.Call.Function.Name)
		emit(&dto.AgentEvent{
			Type:      dto.AgentEventPendingConfirm,
			ConfirmID: confirmID,
			Tool:      turn.Pause.Call.Function.Name,
			Args:      jsonRaw(turn.Pause.Call.Function.Arguments),
			Summary:   turn.Pause.Summary,
		})
		return nil
	}

	h.finishTurn(ctx, chat.Id_, &agent.RunResult{Text: turn.Text, ForcedFinish: turn.ForcedFinish}, maxRounds, emit)
	return nil
}

// ResolveConfirm 确认卡确认/取消（spec §7.5）：
// confirm/cancel 以 ADK 原生确认应答回灌挂起轮会话（票 #107，见 resumeAnchor），
// 框架重派原写工具调用（confirm 执行 / cancel 回灌取消文本），续跑经同一
// runner 继续（SSE 续流，可能再出下一张链式确认卡）→ 收尾说明。
// 流开始前的失败（卡不存在/已处理/过期）返回 error 走 JSON 错误壳。
func (h *Handler) ResolveConfirm(ctx context.Context, req *dto.ConfirmAgentReq, emit func(*dto.AgentEvent)) error {
	doc, err := h.claimConfirm(ctx, req.ChatID, req.ConfirmID)
	if err != nil {
		if errors.Is(err, errcode.NotFound) || errors.Is(err, errcode.ConfirmExpired) {
			return err
		}
		return err
	}
	if req.Action != "confirm" && req.Action != "cancel" { // binding 已挡，双保险
		return errcode.InvalidArgument
	}

	maxRounds, maxRefine := h.guardLimits()
	state := &turnState{h: h, maxRefine: maxRefine, collects: doc.CollectsUsed, refines: doc.RefinesUsed}

	// 续跑模型调用预算 = 本条用户消息总预算 - 暂停前已用
	remaining := maxRounds - doc.RoundsUsed
	if remaining <= 0 {
		// 暂停在最后一轮：确认动作仍执行（与原语义一致），不再调用模型直接收尾
		if req.Action == "confirm" {
			state.executeConfirmed(ctx, doc.Tool, doc.Args)
		}
		h.emitForcedFinish(ctx, doc.ChatID, maxRounds, emit)
		return nil
	}

	turn, err := h.resumeADKTurn(ctx, doc, state, remaining, req.Action == "confirm", emit)
	if err != nil {
		klog.Warningf("agent resume failed: %v", err)
		emitError(emit, errcode.ServerErr, "模型服务暂不可用，请稍后重试")
		return nil
	}

	// 续跑产生的新过程消息入库（确认调用结果与「未执行」补齐只落确认卡
	// 快照；终轮文本由 finishTurn 落库）
	h.appendChatMessages(ctx, doc.ChatID, turn.procMsgs)

	if turn.Paused {
		// 续跑中又触发写工具：链式确认卡（如「采集→改造」一句话场景）。
		// 快照续接本卡：确认结果 + 未执行补齐 + 续跑新过程消息（与原
		// res.Messages 同构）；会话与窗口锚点原样传递。
		conv := mdbMsgsToAgent(doc.Messages)
		snapshot := conv
		if turn.outcomeResult != "" {
			snapshot = append(snapshot, agent.Message{Role: mdb.AgentRoleTool, Content: turn.outcomeResult, ToolCallID: doc.CallID})
		}
		snapshot = append(snapshot, skippedToolResults(conv, doc.CallID)...)
		snapshot = append(snapshot, turn.procMsgs...)
		confirmID, err := h.saveConfirm(ctx, doc.ChatID, turn.Pause, snapshot, state,
			doc.RoundsUsed+turn.Rounds,
			confirmAdkAnchor{sessionID: turn.SessionID, confirmCallID: turn.ConfirmCallID, windowLen: doc.WindowLen})
		if err != nil {
			klog.Errorf("save agent confirm failed: %v", err)
			emitError(emit, errcode.DBErr, "确认卡创建失败，请重试")
			return nil
		}
		klog.V(4).InfoS("agent pending confirm", "chatID", doc.ChatID, "confirmID", confirmID,
			"tool", turn.Pause.Call.Function.Name)
		emit(&dto.AgentEvent{
			Type:      dto.AgentEventPendingConfirm,
			ConfirmID: confirmID,
			Tool:      turn.Pause.Call.Function.Name,
			Args:      jsonRaw(turn.Pause.Call.Function.Arguments),
			Summary:   turn.Pause.Summary,
		})
		return nil
	}

	h.finishTurn(ctx, doc.ChatID, &agent.RunResult{Text: turn.Text, ForcedFinish: turn.ForcedFinish}, maxRounds, emit)
	return nil
}

// finishTurn 收尾：落最终 assistant 消息 + done 帧。
// ForcedFinish（超轮数）时文本未经过模型，需主动补发 delta。
func (h *Handler) finishTurn(ctx context.Context, chatID string, res *agent.RunResult, maxRounds int, emit func(*dto.AgentEvent)) {
	text := res.Text
	if res.ForcedFinish {
		text = agent.ForcedFinishText(maxRounds)
		emit(&dto.AgentEvent{Type: dto.AgentEventDelta, Text: text})
	}
	if strings.TrimSpace(text) == "" {
		text = "（模型未返回内容）"
	}

	assistantMsg := mdb.AgentChatMessage{
		Id_:       primitive.NewObjectID().Hex(),
		Role:      mdb.AgentRoleAssistant,
		Content:   text,
		CreatedAt: time.Now(),
	}
	if _, err := h.chats.UpdateByID(ctx, chatID, bson.D{
		{Key: "$push", Value: bson.D{{Key: "messages", Value: assistantMsg}}},
		{Key: "$set", Value: bson.D{{Key: "updated_at", Value: assistantMsg.CreatedAt}}},
	}); err != nil {
		klog.Errorf("save agent assistant message failed: %v", err)
		emitError(emit, errcode.DBErr, "回复保存失败")
		return
	}

	emit(&dto.AgentEvent{Type: dto.AgentEventDone, Actions: []interface{}{}, MessageID: assistantMsg.Id_})
}

// emitForcedFinish 暂停在最后一轮时的收尾：不再调用模型，固定文案 + done。
func (h *Handler) emitForcedFinish(ctx context.Context, chatID string, maxRounds int, emit func(*dto.AgentEvent)) {
	res := &agent.RunResult{ForcedFinish: true}
	h.finishTurn(ctx, chatID, res, maxRounds, emit)
}

// appendChatMessages 批量落库消息并推进 updated_at；失败只记日志
// （流可能已开始，过程消息缺失不应中断对话）。
func (h *Handler) appendChatMessages(ctx context.Context, chatID string, msgs []agent.Message) {
	if len(msgs) == 0 {
		return
	}
	now := time.Now()
	_, err := h.chats.UpdateByID(ctx, chatID, bson.D{
		{Key: "$push", Value: bson.D{{Key: "messages", Value: bson.D{{Key: "$each", Value: agentMsgsToMdb(msgs, now)}}}}},
		{Key: "$set", Value: bson.D{{Key: "updated_at", Value: now}}},
	})
	if err != nil {
		klog.Errorf("append agent chat messages failed: %v", err)
	}
}

// skippedToolResults 找到 toolCallID 所属 assistant 消息中排在它之后的调用，
// 为每个补一条「未执行」的 tool 结果（协议完整性，见 ResolveConfirm 注释）。
func skippedToolResults(conv []agent.Message, toolCallID string) []agent.Message {
	for _, m := range conv {
		if m.Role != mdb.AgentRoleAssistant || len(m.ToolCalls) == 0 {
			continue
		}
		found := -1
		for j, tc := range m.ToolCalls {
			if tc.ID == toolCallID {
				found = j
				break
			}
		}
		if found < 0 {
			continue
		}
		var out []agent.Message
		for _, tc := range m.ToolCalls[found+1:] {
			out = append(out, agent.Message{
				Role:       mdb.AgentRoleTool,
				Content:    "（未执行）该调用随前一个写操作进入用户确认流程被中断，未执行；如需执行请重新发起。",
				ToolCallID: tc.ID,
			})
		}
		return out
	}
	return nil
}

// loadChat 按 chatID 加载会话，不存在返回 NotFound。
func (h *Handler) loadChat(ctx context.Context, chatID string) (*mdb.AgentChat, error) {
	var chat mdb.AgentChat
	err := h.chats.FindOne(ctx, bson.D{{Key: "_id", Value: chatID}}).Decode(&chat)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, errcode.NotFound
	}
	if err != nil {
		return nil, fmt.Errorf("load agent chat failed with %w", err)
	}
	return &chat, nil
}

// contextWindow 组装发送给模型的完整消息序列：
// [系统提示词, 勾选素材临时 system（可省）, 最近窗口消息]。
// 窗口针对对话消息（历史 + 本条用户消息）：超出 contants.AgentContextWindow
// 时取最近 N 条滚动窗口，库内保留全量（spec §8）。系统提示词与临时块不计入窗口。
// 窗口起点对齐到 user 消息（或无工具调用的 assistant），避免截断
// tool_calls/tool 结果的配对关系（OpenAI 协议要求每个 tool 结果紧跟其调用）。
func (h *Handler) contextWindow(history []mdb.AgentChatMessage, userMsg mdb.AgentChatMessage, selection string) []agent.Message {
	conv := make([]agent.Message, 0, len(history)+1)
	for _, m := range history {
		conv = append(conv, agent.Message{Role: m.Role, Content: m.Content,
			ToolCalls: toolCallsFromMdb(m.ToolCalls), ToolCallID: m.ToolCallID})
	}
	conv = append(conv, agent.Message{Role: userMsg.Role, Content: userMsg.Content})
	if len(conv) > contants.AgentContextWindow {
		conv = conv[len(conv)-contants.AgentContextWindow:]
	}
	for len(conv) > 0 && !windowSafeHead(conv[0]) {
		conv = conv[1:]
	}

	head := []agent.Message{{Role: mdb.AgentRoleSystem, Content: systemPrompt}}
	if selection != "" {
		head = append(head, agent.Message{Role: mdb.AgentRoleSystem, Content: selection})
	}
	return append(head, conv...)
}

// windowSafeHead 窗口首条是否可安全作为起点（不得是 tool 结果或悬空的工具调用轮）。
func windowSafeHead(m agent.Message) bool {
	if m.Role == mdb.AgentRoleTool {
		return false
	}
	if m.Role == mdb.AgentRoleAssistant && len(m.ToolCalls) > 0 {
		return false
	}
	return true
}

// summarize 会话列表摘要：首条用户消息截断（按字符，非字节）。
func summarize(content string) string {
	runes := []rune(strings.TrimSpace(content))
	if len(runes) <= contants.AgentSummaryRunes {
		return string(runes)
	}
	return string(runes[:contants.AgentSummaryRunes]) + "…"
}

// selectionSystemMessage 勾选素材序列化为临时 system 消息（spec §8：不持久化）。
func selectionSystemMessage(sel *dto.AgentSelection) string {
	if sel == nil || (len(sel.Sources) == 0 && len(sel.Assets) == 0) {
		return ""
	}
	var b strings.Builder
	b.WriteString("用户在素材库勾选了以下内容，供本轮参考：\n")
	for _, s := range sel.Sources {
		fmt.Fprintf(&b, "- [源素材] id=%s title=%s prompt=%s\n", s.ID, s.Title, s.Prompt)
	}
	for _, a := range sel.Assets {
		fmt.Fprintf(&b, "- [素材] id=%s title=%s prompt=%s\n", a.ID, a.Title, a.Prompt)
	}
	return b.String()
}

// emitError 统一吐 error 帧。
func emitError(emit func(*dto.AgentEvent), code errcode.ErrCode, msg string) {
	emit(&dto.AgentEvent{Type: dto.AgentEventError, Code: int(code), Msg: msg})
}

// ---- agent.Message ↔ mdb.AgentChatMessage 互转 ----

// agentMsgsToMdb loop 消息序列 → 入库形态（补消息 ID 与时间戳）。
func agentMsgsToMdb(msgs []agent.Message, now time.Time) []mdb.AgentChatMessage {
	out := make([]mdb.AgentChatMessage, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, mdb.AgentChatMessage{
			Id_:        primitive.NewObjectID().Hex(),
			Role:       m.Role,
			Content:    m.Content,
			ToolCalls:  toolCallsToMdb(m.ToolCalls),
			ToolCallID: m.ToolCallID,
			CreatedAt:  now,
		})
	}
	return out
}

// mdbMsgsToAgent 入库消息 → loop 消息序列（确认卡快照续跑用）。
func mdbMsgsToAgent(msgs []mdb.AgentChatMessage) []agent.Message {
	out := make([]agent.Message, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, agent.Message{Role: m.Role, Content: m.Content,
			ToolCalls: toolCallsFromMdb(m.ToolCalls), ToolCallID: m.ToolCallID})
	}
	return out
}

func toolCallsToMdb(tcs []agent.ToolCall) []mdb.AgentToolCall {
	if len(tcs) == 0 {
		return nil
	}
	out := make([]mdb.AgentToolCall, 0, len(tcs))
	for _, tc := range tcs {
		out = append(out, mdb.AgentToolCall{ID: tc.ID, Name: tc.Function.Name, Arguments: tc.Function.Arguments})
	}
	return out
}

func toolCallsFromMdb(tcs []mdb.AgentToolCall) []agent.ToolCall {
	if len(tcs) == 0 {
		return nil
	}
	out := make([]agent.ToolCall, 0, len(tcs))
	for _, tc := range tcs {
		out = append(out, agent.ToolCall{
			ID: tc.ID, Type: "function",
			Function: agent.ToolFunc{Name: tc.Name, Arguments: tc.Arguments},
		})
	}
	return out
}

// jsonRaw 工具参数字符串 → SSE 帧内嵌 JSON 对象；非法 JSON 退化为字符串值。
func jsonRaw(args string) json.RawMessage {
	if json.Valid([]byte(args)) {
		return json.RawMessage(args)
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return raw
}
