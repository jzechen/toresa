/**
 * @Time: 2026/12/14 11:00
 * @Author: jzechen
 * @File: handler_test.go
 * @Software: GoLand toresa
 */

package agent_test

// 缝隙 A（HTTP 层）：真实 gin 引擎 + agent 域服务 + Mongo testcontainer +
// 假 LLM 装配完整链路，HTTP API 序列驱动。SSE 响应以原始字节断言帧序列。

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	managergin "github.com/jzechen/toresa/pkg/manager/server/engine/gin"
	"github.com/jzechen/toresa/pkg/manager/services"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/mongodb"
)

// ---- 假 LLM（缝隙 A 装配用）：流式/非流式双形态 + 故障注入 ----

type fakeChatLLM struct {
	server *httptest.Server

	mu   sync.Mutex
	reqs []fakeChatRequest
	// failN 剩余故障次数（返回 failStatus）；0 表示正常
	failStatus int
	failN      int
}

type fakeChatRequest struct {
	Model    string `json:"model"`
	Stream   bool   `json:"stream"`
	Messages []struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	} `json:"messages"`
}

// newFakeChatLLM reply 为非流式整段回复；deltas 为流式分段。
func newFakeChatLLM(t *testing.T, reply string, deltas []string) *fakeChatLLM {
	t.Helper()
	f := &fakeChatLLM{}
	mux := http.NewServeMux()
	mux.HandleFunc("/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		var req fakeChatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.reqs = append(f.reqs, req)
		fail, failN := f.failStatus, f.failN
		if f.failN > 0 {
			f.failN--
		}
		f.mu.Unlock()

		if fail != 0 && failN > 0 {
			w.WriteHeader(fail)
			_, _ = w.Write([]byte(`{"error":{"message":"injected"}}`))
			return
		}

		if req.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			flusher := w.(http.Flusher)
			for _, d := range deltas {
				fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", d)
				flusher.Flush()
			}
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"choices": []map[string]interface{}{
				{"message": map[string]string{"role": "assistant", "content": reply}},
			},
		})
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeChatLLM) endpoint() config.AgentEndpoint {
	return config.AgentEndpoint{BaseURL: f.server.URL, APIKey: "sk-test", Model: "fake-model"}
}

func (f *fakeChatLLM) failNext(status, n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failStatus, f.failN = status, n
}

func (f *fakeChatLLM) requestCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.reqs)
}

// lastRequestMessages 最近一次请求的 (role, content) 序列。
func (f *fakeChatLLM) lastRequestMessages() [][2]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	req := f.reqs[len(f.reqs)-1]
	out := make([][2]string, 0, len(req.Messages))
	for _, m := range req.Messages {
		out = append(out, [2]string{m.Role, m.Content})
	}
	return out
}

// lastRequestStream 最近一次请求的 stream 标志。
func (f *fakeChatLLM) lastRequestStream() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reqs[len(f.reqs)-1].Stream
}

// ---- 装配链 ----

func startMongo(t *testing.T) mdb.Interface {
	t.Helper()
	ctx := context.Background()
	container, err := mongodb.RunContainer(ctx, testcontainers.WithImage("mongo:6"))
	if err != nil {
		t.Fatalf("start mongodb testcontainer: %v", err)
	}
	t.Cleanup(func() { _ = container.Terminate(ctx) })

	uri, err := container.ConnectionString(ctx)
	if err != nil {
		t.Fatalf("get mongodb connection string: %v", err)
	}
	mgo, err := mdb.NewMongoDBImpl(ctx, &config.MongoConfig{
		Addr:        uri,
		Database:    "toresa_test",
		DialTimeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatalf("connect mongodb: %v", err)
	}
	t.Cleanup(func() { _ = mgo.Close() })
	return mgo
}

// newAgentEngine 装配 gin 引擎：主备端点都指向假 LLM。
func newAgentEngine(t *testing.T, mgo mdb.Interface, llm *fakeChatLLM) http.Handler {
	t.Helper()
	cfg := &config.CollectorManager{}
	cfg.Mongo = config.MongoConfig{Database: "toresa_test", DialTimeout: 10 * time.Second}
	cfg.Agent = config.AgentConfig{Primary: llm.endpoint(), Fallback: llm.endpoint()}
	svc := services.NewHandler(cfg, mgo)
	return managergin.NewGinEngine(svc).CreateHandler()
}

// doJSON 发起请求并断言 200 + code==0，返回 data。
func doJSON(t *testing.T, h http.Handler, method, path string, body interface{}) map[string]interface{} {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())

	var env struct {
		Code int                    `json:"code"`
		Msg  string                 `json:"msg"`
		Data map[string]interface{} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &env))
	require.Equal(t, 0, env.Code, "body: %s", rec.Body.String())
	return env.Data
}

// sseFrame 解析出的一帧 SSE。
type sseFrame struct {
	Event string
	Data  string
}

// postMessage 发送消息并收集全部 SSE 帧（阻塞至流结束）。
func postMessage(t *testing.T, h http.Handler, chatID string, body interface{}) ([]sseFrame, int) {
	t.Helper()
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/v1/collector/manager/agent/chats/"+chatID+"/messages", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	return parseSSE(t, rec.Body.String()), rec.Code
}

// parseSSE 把 SSE 文本解析为帧序列（event 行 + data 行）。
func parseSSE(t *testing.T, raw string) []sseFrame {
	t.Helper()
	var frames []sseFrame
	var cur *sseFrame
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimRight(line, "\r")
		switch {
		case strings.HasPrefix(line, "event:"):
			require.Nil(t, cur, "event 行前残留未闭合帧")
			cur = &sseFrame{Event: strings.TrimSpace(strings.TrimPrefix(line, "event:"))}
		case strings.HasPrefix(line, "data:"):
			require.NotNil(t, cur, "data 行缺少 event 前缀")
			cur.Data = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		case line == "":
			if cur != nil {
				frames = append(frames, *cur)
				cur = nil
			}
		}
	}
	require.Nil(t, cur, "流以未闭合帧结束")
	return frames
}

const agentBase = "/v1/collector/manager/agent"

// ---- A1：会话创建 / 列表 / 历史持久化 ----

func TestCreateAndListChats(t *testing.T) {
	llm := newFakeChatLLM(t, "回复", nil)
	mgo := startMongo(t)
	h := newAgentEngine(t, mgo, llm)

	// 新建两个会话
	d1 := doJSON(t, h, http.MethodPost, agentBase+"/chats", nil)
	chat1, _ := d1["chatID"].(string)
	require.Len(t, chat1, 24)
	d2 := doJSON(t, h, http.MethodPost, agentBase+"/chats", nil)
	chat2, _ := d2["chatID"].(string)
	require.NotEqual(t, chat1, chat2)

	// 各发一条消息，摘要取首条用户消息
	_, code := postMessage(t, h, chat1, map[string]string{"content": "帮我建一个采集任务"})
	require.Equal(t, http.StatusOK, code)
	postMessage(t, h, chat2, map[string]string{"content": "第二会话的问题"})

	d := doJSON(t, h, http.MethodGet, agentBase+"/chats?offset=0&limit=20", nil)
	require.Equal(t, float64(2), d["total"])
	chats := d["chats"].([]interface{})
	require.Len(t, chats, 2)
	first := chats[0].(map[string]interface{})
	// 最近更新在前
	require.Equal(t, chat2, first["chatID"])
	require.Equal(t, "第二会话的问题", first["summary"])

	// 分页：offset=1 limit=1 只剩较早的会话
	d = doJSON(t, h, http.MethodGet, agentBase+"/chats?offset=1&limit=1", nil)
	require.Equal(t, float64(2), d["total"])
	chats = d["chats"].([]interface{})
	require.Len(t, chats, 1)
	require.Equal(t, chat1, chats[0].(map[string]interface{})["chatID"])
}

func TestChatHistoryPersistAcrossRestart(t *testing.T) {
	// 同一 Mongo 下重建服务（模拟重启），会话与全部消息完整
	llm := newFakeChatLLM(t, "重启后仍在的回复", []string{"重启后仍在的回复"})
	mgo := startMongo(t)
	h := newAgentEngine(t, mgo, llm)

	d := doJSON(t, h, http.MethodPost, agentBase+"/chats", nil)
	chatID, _ := d["chatID"].(string)

	frames, code := postMessage(t, h, chatID, map[string]string{"content": "第一问"})
	require.Equal(t, http.StatusOK, code)
	require.NotEmpty(t, frames)
	postMessage(t, h, chatID, map[string]string{"content": "第二问"})

	// "重启"：同库重新装配
	h2 := newAgentEngine(t, mgo, llm)
	d = doJSON(t, h2, http.MethodGet, agentBase+"/chats/"+chatID+"/messages", nil)
	msgs := d["messages"].([]interface{})
	require.Len(t, msgs, 4) // 2 问 + 2 答
	m0 := msgs[0].(map[string]interface{})
	require.Equal(t, "user", m0["role"])
	require.Equal(t, "第一问", m0["content"])
	m1 := msgs[1].(map[string]interface{})
	require.Equal(t, "assistant", m1["role"])
	require.Equal(t, "重启后仍在的回复", m1["content"])
}

func TestGetMessagesUnknownChat(t *testing.T) {
	llm := newFakeChatLLM(t, "回复", nil)
	mgo := startMongo(t)
	h := newAgentEngine(t, mgo, llm)

	req := httptest.NewRequest(http.MethodGet, agentBase+"/chats/"+primitive.NewObjectID().Hex()+"/messages", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusNotFound, rec.Code)
}

var _ = bson.D{}

// ---- A2：SSE 帧序列与消息持久化 ----

func TestSendMessageSSEFrameSequence(t *testing.T) {
	// 流式形态（默认 contants.AgentStreamDelta=true）：假 LLM 分三段回复
	llm := newFakeChatLLM(t, "", []string{"第一段", "第二段", "第三段"})
	mgo := startMongo(t)
	h := newAgentEngine(t, mgo, llm)

	d := doJSON(t, h, http.MethodPost, agentBase+"/chats", nil)
	chatID, _ := d["chatID"].(string)

	frames, code := postMessage(t, h, chatID, map[string]interface{}{
		"content": "介绍一下你自己",
		"selection": map[string]interface{}{
			"sources": []map[string]string{{"id": "src-1", "title": "一只猫", "prompt": "想要猫的图"}},
		},
	})
	require.Equal(t, http.StatusOK, code)

	// 帧序列：3 个 delta（按到达顺序）+ 1 个 done；无 error 帧
	var deltas []string
	var done map[string]interface{}
	for _, f := range frames {
		switch f.Event {
		case "delta":
			var data map[string]string
			require.NoError(t, json.Unmarshal([]byte(f.Data), &data))
			deltas = append(deltas, data["text"])
		case "done":
			require.NoError(t, json.Unmarshal([]byte(f.Data), &done))
		case "error":
			t.Fatalf("unexpected error frame: %s", f.Data)
		default:
			t.Fatalf("unexpected frame event %q", f.Event)
		}
	}
	require.Equal(t, []string{"第一段", "第二段", "第三段"}, deltas)
	require.NotNil(t, done)
	require.Equal(t, []interface{}{}, done["actions"], "done.actions 应为空数组")
	messageID, _ := done["messageID"].(string)
	require.Len(t, messageID, 24)

	// 历史持久化：user + assistant 两条，assistant id == done.messageID
	d = doJSON(t, h, http.MethodGet, agentBase+"/chats/"+chatID+"/messages", nil)
	msgs := d["messages"].([]interface{})
	require.Len(t, msgs, 2)
	assistant := msgs[1].(map[string]interface{})
	require.Equal(t, "assistant", assistant["role"])
	require.Equal(t, "第一段第二段第三段", assistant["content"])
	require.Equal(t, messageID, assistant["id"])

	// 勾选素材作为临时 system 注入了本轮请求，但不在持久化历史里
	sent := llm.lastRequestMessages()
	require.Len(t, sent, 3) // 系统提示词 + 勾选素材 system + 本条 user
	require.Equal(t, "system", sent[0][0])
	require.Contains(t, sent[0][1], "素材工作台")
	require.Contains(t, sent[1][1], "[源素材] id=src-1")
	require.Contains(t, sent[1][1], "一只猫")
	require.Equal(t, [2]string{"user", "介绍一下你自己"}, sent[2])

	// 上游 stream:true（AgentStreamDelta=true）
	require.True(t, llm.lastRequestStream())
}

func TestSendMessageSelectionNotPersisted(t *testing.T) {
	llm := newFakeChatLLM(t, "好", nil)
	mgo := startMongo(t)
	h := newAgentEngine(t, mgo, llm)

	d := doJSON(t, h, http.MethodPost, agentBase+"/chats", nil)
	chatID, _ := d["chatID"].(string)
	_, code := postMessage(t, h, chatID, map[string]interface{}{
		"content": "看看这些",
		"selection": map[string]interface{}{
			"assets": []map[string]string{{"id": "a-1", "title": "图", "prompt": "p"}},
		},
	})
	require.Equal(t, http.StatusOK, code)

	// 历史仅 user+assistant，勾选块不持久化
	d = doJSON(t, h, http.MethodGet, agentBase+"/chats/"+chatID+"/messages", nil)
	msgs := d["messages"].([]interface{})
	require.Len(t, msgs, 2)
	require.NotContains(t, msgs[0].(map[string]interface{})["content"], "a-1")
}

// ---- A3：故障语义 ----

func TestSendMessageErrorFrameOnDoubleFailure(t *testing.T) {
	// 主备同端点同故障（newAgentEngine 主备指向同一 fake）→ 双失败 → error 帧
	llm := newFakeChatLLM(t, "回复", nil)
	mgo := startMongo(t)
	h := newAgentEngine(t, mgo, llm)

	d := doJSON(t, h, http.MethodPost, agentBase+"/chats", nil)
	chatID, _ := d["chatID"].(string)
	llm.failNext(http.StatusTooManyRequests, 2)

	frames, code := postMessage(t, h, chatID, map[string]string{"content": "hi"})
	require.Equal(t, http.StatusOK, code) // SSE 流本体 200

	require.Len(t, frames, 1)
	require.Equal(t, "error", frames[0].Event)
	var data map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(frames[0].Data), &data))
	require.NotZero(t, data["code"], "error 帧应带错误码")
	require.NotEmpty(t, data["msg"])

	// 用户消息已持久化（先落库再调模型），无 assistant 消息
	d = doJSON(t, h, http.MethodGet, agentBase+"/chats/"+chatID+"/messages", nil)
	msgs := d["messages"].([]interface{})
	require.Len(t, msgs, 1)
	require.Equal(t, "user", msgs[0].(map[string]interface{})["role"])
}

func TestSendMessageUnknownChat(t *testing.T) {
	llm := newFakeChatLLM(t, "回复", nil)
	mgo := startMongo(t)
	h := newAgentEngine(t, mgo, llm)

	raw, err := json.Marshal(map[string]string{"content": "hi"})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, agentBase+"/chats/"+primitive.NewObjectID().Hex()+"/messages", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	// 流未开始：404 JSON
	require.Equal(t, http.StatusNotFound, rec.Code)
	require.Equal(t, 0, llm.requestCount())
}

// ---- A4：上下文窗口 ----

func TestSendMessageContextWindow(t *testing.T) {
	// 库内已有 120 条消息：本轮请求只带系统提示词 + 最近 100 条（含本条用户消息）
	llm := newFakeChatLLM(t, "回复", nil)
	mgo := startMongo(t)
	h := newAgentEngine(t, mgo, llm)

	d := doJSON(t, h, http.MethodPost, agentBase+"/chats", nil)
	chatID, _ := d["chatID"].(string)

	// 直接写库预置 119 条历史（避免 119 次 HTTP 往返）
	coll, err := mgo.GetCollection("toresa_test", mdb.AgentChatCollection)
	require.NoError(t, err)
	var hist []mdb.AgentChatMessage
	for i := 0; i < 119; i++ {
		role := mdb.AgentRoleUser
		if i%2 == 1 {
			role = mdb.AgentRoleAssistant
		}
		hist = append(hist, mdb.AgentChatMessage{
			Id_: primitive.NewObjectID().Hex(), Role: role,
			Content: fmt.Sprintf("历史消息 %03d", i), CreatedAt: time.Now(),
		})
	}
	_, err = coll.UpdateOne(context.Background(), bson.D{{Key: "_id", Value: chatID}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "messages", Value: hist}}}})
	require.NoError(t, err)

	_, code := postMessage(t, h, chatID, map[string]string{"content": "最新一问"})
	require.Equal(t, http.StatusOK, code)

	sent := llm.lastRequestMessages()
	// 1 系统提示词 + 100 窗口（119 历史 + 本条取最近 100）= 101
	require.Len(t, sent, 101)
	require.Equal(t, [2]string{"user", "最新一问"}, sent[len(sent)-1])
	require.Equal(t, [2]string{"user", "历史消息 020"}, sent[1], "窗口起点为第 20 条历史（119+1-100）")

	// 库内全量：历史仍为 121 条
	d = doJSON(t, h, http.MethodGet, agentBase+"/chats/"+chatID+"/messages", nil)
	require.Len(t, d["messages"].([]interface{}), 121)
}
