/**
 * @Time: 2026/12/14 11:00
 * @Author: jzechen
 * @File: handler.go
 * @Software: GoLand toresa
 */

// Package agent agent 域服务实现（票 #37 / spec §7.5、§8）：
// agent_chats 会话存储（单会话单文档内嵌消息）、消息历史与 SSE 对话。
// LLM loop 委托 pkg/manager/agent（主备端点请求级自动切换）。
package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jzechen/toresa/pkg/manager/agent"
	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/contants"
	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/jzechen/toresa/pkg/manager/utils/errcode"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"k8s.io/klog/v2"
)

// systemPrompt agent 系统提示词（spec §8 硬边界，中文）：
// 本票（#37）为无工具纯对话骨架，工具集与确认卡由后续票引入。
const systemPrompt = "你是 toresa 素材工作台的 AI 助手。" +
	"你只能基于对话中用户提供的信息回答，不得编造任务进度或素材内容；" +
	"超出你能力范围的请求（管理端配置、素材终审、单文件下载）要明确说明并拒绝，不变通；" +
	"与素材采集、改造、检索相关的问题，给出清晰可执行的建议。"

// 列表分页默认值与上限
const (
	defaultListLimit = 20
	maxListLimit     = 100
)

// Handler agent 域服务实现。
type Handler struct {
	conf  *config.CollectorManager
	chats *mongo.Collection // agent_chats 集合
}

// NewAgentHandler 构造 agent 域服务（集合与索引在构造期初始化，
// mdb.GetCollection 每次调用都会 Ping，不在请求路径反复调用）。
func NewAgentHandler(cfg *config.CollectorManager, mgo mdb.Interface) *Handler {
	chats, err := mgo.GetCollection(cfg.Mongo.Database, mdb.AgentChatCollection)
	if err != nil {
		klog.Fatal(err)
	}

	h := &Handler{conf: cfg, chats: chats}
	h.ensureIndexes()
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

var _ Interface = (*Handler)(nil)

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
func (h *Handler) GetMessages(ctx context.Context, req *dto.GetChatReq) (*dto.ChatMessagesRsp, error) {
	chat, err := h.loadChat(ctx, req.ChatID)
	if err != nil {
		return nil, err
	}

	rsp := &dto.ChatMessagesRsp{Messages: []dto.AgentChatMessage{}}
	for _, m := range chat.Messages {
		rsp.Messages = append(rsp.Messages, dto.AgentChatMessage{
			ID:        m.Id_,
			Role:      m.Role,
			Content:   m.Content,
			CreatedAt: m.CreatedAt,
		})
	}
	return rsp, nil
}

// AppendAgentMessage 实现见接口注释。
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

	loop := agent.NewLoop(h.conf)
	reply, err := loop.Run(ctx, window, func(delta string) {
		emit(&dto.AgentEvent{Type: dto.AgentEventDelta, Text: delta})
	})
	if err != nil {
		klog.Warningf("agent round failed: %v", err)
		emitError(emit, errcode.ServerErr, "模型服务暂不可用，请稍后重试")
		return nil
	}

	// 持久化助手回复；失败经 error 帧吐出（流已开始，不走 HTTP 错误）
	assistantMsg := mdb.AgentChatMessage{
		Id_:       primitive.NewObjectID().Hex(),
		Role:      mdb.AgentRoleAssistant,
		Content:   reply,
		CreatedAt: time.Now(),
	}
	if _, err := h.chats.UpdateByID(ctx, chat.Id_, bson.D{
		{Key: "$push", Value: bson.D{{Key: "messages", Value: assistantMsg}}},
		{Key: "$set", Value: bson.D{{Key: "updated_at", Value: assistantMsg.CreatedAt}}},
	}); err != nil {
		klog.Errorf("save agent assistant message failed: %v", err)
		emitError(emit, errcode.DBErr, "回复保存失败")
		return nil
	}

	emit(&dto.AgentEvent{Type: dto.AgentEventDone, Actions: []interface{}{}, MessageID: assistantMsg.Id_})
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
func (h *Handler) contextWindow(history []mdb.AgentChatMessage, userMsg mdb.AgentChatMessage, selection string) []agent.Message {
	conv := make([]agent.Message, 0, len(history)+1)
	for _, m := range history {
		conv = append(conv, agent.Message{Role: m.Role, Content: m.Content})
	}
	conv = append(conv, agent.Message{Role: userMsg.Role, Content: userMsg.Content})
	if len(conv) > contants.AgentContextWindow {
		conv = conv[len(conv)-contants.AgentContextWindow:]
	}

	head := []agent.Message{{Role: mdb.AgentRoleSystem, Content: systemPrompt}}
	if selection != "" {
		head = append(head, agent.Message{Role: mdb.AgentRoleSystem, Content: selection})
	}
	return append(head, conv...)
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
