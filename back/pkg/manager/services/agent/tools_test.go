/**
 * @Time: 2026/12/14 17:00
 * @Author: jzechen
 * @File: tools_test.go
 * @Software: GoLand toresa
 */

package agent_test

// 缝隙 A（HTTP 层）工具集与确认卡部分：完整引擎 + 脚本化假 LLM +
// fakeOpenverse/fakeGeneration + Mongo/MinIO testcontainer，
// HTTP API 序列驱动验证工具映射、确认卡（pending_confirm/confirms）、护栏。

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	managergin "github.com/jzechen/toresa/pkg/manager/server/engine/gin"
	"github.com/jzechen/toresa/pkg/manager/services"
	"github.com/jzechen/toresa/pkg/manager/storage"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	miniocontainer "github.com/testcontainers/testcontainers-go/modules/minio"
	"go.mongodb.org/mongo-driver/bson"
)

// ---- 脚本化假 LLM：按请求序号动态决定回复（文本或工具调用） ----

type toolLLMCall struct {
	ID   string
	Name string
	Args string
}

// toolLLMStep 单次响应：ToolCalls 非空为工具调用轮，Content 为收尾文本。
type toolLLMStep struct {
	Content   string
	ToolCalls []toolLLMCall
}

type toolLLMMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type toolLLMRequest struct {
	Model    string `json:"model"`
	Stream   bool   `json:"stream"`
	Messages []toolLLMMessage
	Tools    []struct {
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	} `json:"tools"`
}

// toolLLM reply 按请求序号返回脚本（越界视为服务端故障）；reqs 记录全部请求。
type toolLLM struct {
	server *httptest.Server

	mu    sync.Mutex
	reqs  []toolLLMRequest
	reply func(seq int, req toolLLMRequest) toolLLMStep
}

func newToolLLM(t *testing.T, reply func(seq int, req toolLLMRequest) toolLLMStep) *toolLLM {
	t.Helper()
	f := &toolLLM{reply: reply}
	mux := http.NewServeMux()
	mux.HandleFunc("/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		var req toolLLMRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		seq := len(f.reqs)
		f.reqs = append(f.reqs, req)
		f.mu.Unlock()

		step := f.reply(seq, req)

		if req.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			flusher := w.(http.Flusher)
			if len(step.ToolCalls) > 0 {
				tcs := make([]map[string]interface{}, 0, len(step.ToolCalls))
				for i, tc := range step.ToolCalls {
					tcs = append(tcs, map[string]interface{}{
						"index": i, "id": tc.ID, "type": "function",
						"function": map[string]string{"name": tc.Name, "arguments": tc.Args},
					})
				}
				raw, _ := json.Marshal(map[string]interface{}{
					"choices": []map[string]interface{}{{"delta": map[string]interface{}{"tool_calls": tcs}}},
				})
				fmt.Fprintf(w, "data: %s\n\n", raw)
			}
			if step.Content != "" {
				fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", step.Content)
			}
			fmt.Fprint(w, "data: [DONE]\n\n")
			flusher.Flush()
			return
		}

		msg := map[string]interface{}{"role": "assistant", "content": step.Content}
		if len(step.ToolCalls) > 0 {
			tcs := make([]map[string]interface{}, 0, len(step.ToolCalls))
			for _, tc := range step.ToolCalls {
				tcs = append(tcs, map[string]interface{}{
					"id": tc.ID, "type": "function",
					"function": map[string]string{"name": tc.Name, "arguments": tc.Args},
				})
			}
			msg["tool_calls"] = tcs
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"choices": []map[string]interface{}{{"message": msg}},
		})
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

func (f *toolLLM) requestCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.reqs)
}

// toolNamesOf 第一次请求携带的工具声明名列表。
func (f *toolLLM) toolNamesOf(seq int) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	names := make([]string, 0, len(f.reqs[seq].Tools))
	for _, tl := range f.reqs[seq].Tools {
		names = append(names, tl.Function.Name)
	}
	return names
}

// toolResultContents 第 seq 次请求里 role=tool 消息的内容。
func (f *toolLLM) toolResultContents(seq int) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, m := range f.reqs[seq].Messages {
		if m.Role == "tool" {
			out = append(out, m.Content)
		}
	}
	return out
}

// systemContents 第 seq 次请求里 role=system 消息的内容。
func (f *toolLLM) systemContents(seq int) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, m := range f.reqs[seq].Messages {
		if m.Role == "system" {
			out = append(out, m.Content)
		}
	}
	return out
}

// ---- fakeOpenverse / fakeGeneration / MinIO（缝隙 A 装配用，与 material_test 同构） ----

type fakeOpenverse struct {
	mu     sync.Mutex
	server *httptest.Server
	reqs   []url.Values
}

func (f *fakeOpenverse) baseURL() string { return f.server.URL + "/v1" }

func (f *fakeOpenverse) requestCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.reqs)
}

func newFakeOpenverse(t *testing.T) *fakeOpenverse {
	t.Helper()
	f := &fakeOpenverse{}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/images/", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		f.mu.Lock()
		f.reqs = append(f.reqs, q)
		f.mu.Unlock()

		page, _ := strconv.Atoi(q.Get("page"))
		pageSize, _ := strconv.Atoi(q.Get("page_size"))
		if page <= 0 {
			page = 1
		}
		if pageSize <= 0 {
			pageSize = 20
		}
		keyword := q.Get("q")

		results := make([]map[string]interface{}, 0, pageSize)
		for i := 1; i <= pageSize; i++ {
			id := fmt.Sprintf("%s-p%d-r%d", keyword, page, i)
			results = append(results, map[string]interface{}{
				"id":                  id,
				"title":               "title of " + id,
				"foreign_landing_url": "https://www.flickr.com/photos/example/" + id,
				"url":                 "https://live.staticflickr.com/" + id + ".jpg",
				"thumbnail":           "https://api.openverse.org/v1/images/" + id + "/thumb/",
				"creator":             "creator-" + id,
				"creator_url":         "https://www.flickr.com/photos/creator",
				"license":             "by",
				"license_version":     "4.0",
				"license_url":         "https://creativecommons.org/licenses/by/4.0/",
				"provider":            "flickr",
				"source":              "flickr",
				"attribution":         "\"title of " + id + "\" by creator-" + id + " is licensed under CC BY 4.0",
				"width":               1024,
				"height":              683,
			})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"result_count": 240, "page_count": 12, "page_size": pageSize, "page": page, "results": results,
		})
	})
	mux.HandleFunc("/v1/auth_tokens/token/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"access_token": "test-access-token", "token_type": "Bearer", "expires_in": 36000,
		})
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

type fakeGeneration struct {
	mu           sync.Mutex
	server       *httptest.Server
	captionReqs  []map[string]interface{}
	generateReqs []map[string]interface{}
}

func newFakeGeneration(t *testing.T) *fakeGeneration {
	t.Helper()
	f := &fakeGeneration{}
	mux := http.NewServeMux()
	mux.HandleFunc("/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.captionReqs = append(f.captionReqs, body)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"choices": []map[string]interface{}{
				{"message": map[string]interface{}{"role": "assistant", "content": "A watercolor painting of a golden retriever."}},
			},
		})
	})
	mux.HandleFunc("/images/generations", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.generateReqs = append(f.generateReqs, body)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"data": []map[string]interface{}{{"b64_json": base64.StdEncoding.EncodeToString(testPNG(t))}},
		})
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeGeneration) generateCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.generateReqs)
}

func testPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for x := 0; x < 2; x++ {
		for y := 0; y < 2; y++ {
			img.Set(x, y, color.RGBA{R: 200, G: 30, B: 30, A: 255})
		}
	}
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func startMinIOStorage(t *testing.T) config.StorageConfig {
	t.Helper()
	ctx := context.Background()
	container, err := miniocontainer.RunContainer(ctx, testcontainers.WithImage("minio/minio:RELEASE.2024-01-16T16-07-38Z"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Terminate(ctx) })

	endpoint, err := container.ConnectionString(ctx)
	require.NoError(t, err)
	return config.StorageConfig{
		Endpoint:  endpoint,
		AccessKey: container.Username,
		SecretKey: container.Password,
		Bucket:    "toresa-test",
		UseSSL:    false,
	}
}

// newToolEngine 装配工具链完整引擎：agent（脚本假 LLM）+ material
// （fakeOpenverse/fakeGeneration/MinIO）。maxRounds/maxRefine ≤0 取默认。
// extraProfiles 追加生成配置（音频链路用例注入 audio-caption/ace-step 型
// profile，#82），缺省只有图像链路两件套——音频改造在解析 profile 时拒绝。
func newToolEngine(
	t *testing.T,
	llm *toolLLM,
	fakeOV *fakeOpenverse,
	fakeGen *fakeGeneration,
	maxRounds, maxRefine int,
	extraProfiles ...config.ProviderProfile,
) (http.Handler, mdb.Interface) {
	t.Helper()
	return newToolEngineWithStorage(t, llm, fakeOV, fakeGen, maxRounds, maxRefine, startMinIOStorage(t), extraProfiles...)
}

// newToolEngineWithStorage newToolEngine 的显式存储版本：音频链路用例需要
// 向同一桶预置音频源素材夹具（#82）。
func newToolEngineWithStorage(
	t *testing.T,
	llm *toolLLM,
	fakeOV *fakeOpenverse,
	fakeGen *fakeGeneration,
	maxRounds, maxRefine int,
	storageCfg config.StorageConfig,
	extraProfiles ...config.ProviderProfile,
) (http.Handler, mdb.Interface) {
	t.Helper()
	mgo := startMongo(t)
	cfg := &config.CollectorManager{}
	cfg.Mongo = config.MongoConfig{Database: "toresa_test", DialTimeout: 10 * time.Second}
	cfg.Openverse = config.OpenverseConfig{
		BaseURL: fakeOV.baseURL(), PageSize: 2, RequestInterval: time.Millisecond,
		Licenses: []string{"by", "cc0"},
	}
	profiles := []config.ProviderProfile{
		{Name: "vlm-caption", Type: "caption", BaseURL: fakeGen.server.URL, APIKey: "sk-cap", Model: "qwen-vl"},
		{Name: "image-gen", Type: "generate", BaseURL: fakeGen.server.URL, APIKey: "sk-gen", Model: "wanx-v1"},
	}
	cfg.Generation = config.GenerationConfig{Profiles: append(profiles, extraProfiles...)}
	cfg.Storage = storageCfg
	cfg.Agent = config.AgentConfig{
		Primary:          config.AgentEndpoint{BaseURL: llm.server.URL, APIKey: "sk-test", Model: "fake-model"},
		Fallback:         config.AgentEndpoint{BaseURL: llm.server.URL, APIKey: "sk-test", Model: "fake-model"},
		MaxToolRounds:    maxRounds,
		MaxRefineSources: maxRefine,
	}
	svc := services.NewHandler(cfg, mgo)
	return managergin.NewGinEngine(svc).CreateHandler(), mgo
}

// postConfirm POST confirms 端点并收集 SSE 帧。
func postConfirm(t *testing.T, h http.Handler, chatID, body string) ([]sseFrame, int) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost,
		agentBase+"/chats/"+chatID+"/confirms", bytes.NewReader([]byte(body)))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return parseSSE(t, rec.Body.String()), rec.Code
}

// frameOf 取帧序列中第一个指定事件的帧。
func frameOf(t *testing.T, frames []sseFrame, event string) (sseFrame, bool) {
	t.Helper()
	for _, f := range frames {
		if f.Event == event {
			return f, true
		}
	}
	return sseFrame{}, false
}

// frameTexts 收集帧序列中全部 delta 文本。
func frameTexts(t *testing.T, frames []sseFrame) []string {
	t.Helper()
	var out []string
	for _, f := range frames {
		if f.Event != "delta" {
			continue
		}
		var data map[string]string
		require.NoError(t, json.Unmarshal([]byte(f.Data), &data))
		out = append(out, data["text"])
	}
	return out
}

// confirmPayload 解析 pending_confirm 帧。
func confirmPayload(t *testing.T, f sseFrame) (confirmID, tool, summary string, args map[string]interface{}) {
	t.Helper()
	var data struct {
		ConfirmID string                 `json:"confirmID"`
		Tool      string                 `json:"tool"`
		Summary   string                 `json:"summary"`
		Args      map[string]interface{} `json:"args"`
	}
	require.NoError(t, json.Unmarshal([]byte(f.Data), &data))
	return data.ConfirmID, data.Tool, data.Summary, data.Args
}

// waitCollectDone 轮询采集任务至终态。
func waitCollectDone(t *testing.T, h http.Handler, taskID string) map[string]interface{} {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		data := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/collections/"+taskID, nil)
		if data["status"] == mdb.CollectTaskSucceeded || data["status"] == "failed" {
			return data
		}
		if time.Now().After(deadline) {
			t.Fatalf("collect task %s not done in time, last: %v", taskID, data)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// collectSomeSources 直接走 HTTP 采集一批源素材，返回落库 ID（改造触发输入）。
func collectSomeSources(t *testing.T, h http.Handler, keyword string, pages int) []string {
	t.Helper()
	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/collections", map[string]interface{}{
		"keyword": keyword, "pages": pages, "licenses": []string{"by"},
	})
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)
	waitCollectDone(t, h, taskID)

	list := doJSON(t, h, http.MethodGet,
		"/v1/collector/manager/material/sources?keyword="+keyword+"&limit=50", nil)
	raws, _ := list["sources"].([]interface{})
	ids := make([]string, 0, len(raws))
	for _, r := range raws {
		m, _ := r.(map[string]interface{})
		if id, ok := m["sourceID"].(string); ok {
			ids = append(ids, id)
		}
	}
	require.NotEmpty(t, ids)
	return ids
}

// countDocs 集合计数。
func countDocs(t *testing.T, mgo mdb.Interface, coll string) int64 {
	t.Helper()
	c, err := mgo.GetCollection("toresa_test", coll)
	require.NoError(t, err)
	n, err := c.CountDocuments(context.Background(), bson.D{})
	require.NoError(t, err)
	return n
}

// ---- A-T1：一句话完成「采集→改造」，两张确认卡链式确认，真实落库 ----

func TestAgentCollectThenRefineViaConfirms(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	llm := newToolLLM(t, func(seq int, req toolLLMRequest) toolLLMStep {
		switch seq {
		case 0:
			return toolLLMStep{ToolCalls: []toolLLMCall{{
				ID: "call-1", Name: "create_collect_task",
				Args: `{"keyword":"sunset","pages":1,"licenses":["by"]}`,
			}}}
		case 1:
			// 确认 1 后回灌：先复述执行结果（读任务返回），再发起改造
			return toolLLMStep{ToolCalls: []toolLLMCall{{
				ID: "call-2", Name: "trigger_refinement",
				Args: fmt.Sprintf(`{"sourceIDs":["%s","%s"],"captionProfile":"vlm-caption","generateProfile":"image-gen","variantCount":4}`, preCollected[0], preCollected[1]),
			}}}
		default:
			return toolLLMStep{Content: "采集任务与改造任务都已创建完成。"}
		}
	})
	h, mgo := newToolEngine(t, llm, fakeOV, fakeGen, 0, 0)

	// 预置两条已采集源素材（供改造触发；采集任务的创建另经确认卡验证）
	preCollected = collectSomeSources(t, h, "dog", 1)
	require.GreaterOrEqual(t, len(preCollected), 2)

	d := doJSON(t, h, http.MethodPost, agentBase+"/chats", nil)
	chatID, _ := d["chatID"].(string)

	// 第 1 轮：写工具 → pending_confirm
	frames, code := postMessage(t, h, chatID, map[string]string{"content": "帮我采集日落素材再改造"})
	require.Equal(t, http.StatusOK, code)
	cf, ok := frameOf(t, frames, "pending_confirm")
	require.True(t, ok, "应产出 pending_confirm 帧，实际帧: %+v", frames)
	cid1, tool1, summary1, args1 := confirmPayload(t, cf)
	require.NotEmpty(t, cid1)
	require.Equal(t, "create_collect_task", tool1)
	require.Contains(t, summary1, "sunset")
	require.Equal(t, "sunset", args1["keyword"])
	_, hasDone := frameOf(t, frames, "done")
	require.False(t, hasDone, "pending_confirm 后本轮无 done 帧")

	// 确认 1：真实创建采集任务并续跑 → 链式第 2 张确认卡（改造）
	frames, code = postConfirm(t, h, chatID, fmt.Sprintf(`{"confirmID":%q,"action":"confirm"}`, cid1))
	require.Equal(t, http.StatusOK, code)
	cf, ok = frameOf(t, frames, "pending_confirm")
	require.True(t, ok, "确认采集后续跑应再出改造确认卡")
	cid2, tool2, summary2, args2 := confirmPayload(t, cf)
	require.Equal(t, "trigger_refinement", tool2)
	require.Contains(t, summary2, "2 条源素材")
	require.Len(t, args2["sourceIDs"], 2)

	// 采集任务真实落库（经确认执行；另有 1 个是预置采集的任务）
	require.EqualValues(t, 2, countDocs(t, mgo, mdb.CollectTaskCollection))

	// 确认 2：真实创建改造任务 → 收尾 delta + done
	frames, code = postConfirm(t, h, chatID, fmt.Sprintf(`{"confirmID":%q,"action":"confirm"}`, cid2))
	require.Equal(t, http.StatusOK, code)
	texts := frameTexts(t, frames)
	require.Contains(t, texts, "采集任务与改造任务都已创建完成。")
	_, hasDone = frameOf(t, frames, "done")
	require.True(t, hasDone)

	// 改造任务真实落库并跑完（fakeGen 出图入 MinIO；异步，轮询至终态）
	require.EqualValues(t, 1, countDocs(t, mgo, mdb.RefineTaskCollection))
	deadline := time.Now().Add(30 * time.Second)
	for fakeGen.generateCount() == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("refinement never reached generation, generateCount still 0")
		}
		time.Sleep(20 * time.Millisecond)
	}

	// 工具回灌证据：第 2 次请求含 create_collect_task 的 tool 结果（taskID）
	toolResults := llm.toolResultContents(1)
	require.Len(t, toolResults, 1)
	require.Contains(t, toolResults[0], "taskID")

	// 历史只呈现 user/assistant 可读消息（工具协议消息过滤）
	d = doJSON(t, h, http.MethodGet, agentBase+"/chats/"+chatID+"/messages", nil)
	msgs := d["messages"].([]interface{})
	roles := []string{}
	for _, m := range msgs {
		roles = append(roles, m.(map[string]interface{})["role"].(string))
	}
	require.NotContains(t, roles, "tool")
	require.Equal(t, []string{"user", "assistant"}, roles)
}

var preCollected []string

// ---- A-T2：取消确认：agent 收尾，写操作未执行 ----

func TestAgentCancelConfirmNoWrite(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	llm := newToolLLM(t, func(seq int, req toolLLMRequest) toolLLMStep {
		if seq == 0 {
			return toolLLMStep{ToolCalls: []toolLLMCall{{
				ID: "call-c", Name: "create_collect_task", Args: `{"keyword":"cat"}`,
			}}}
		}
		return toolLLMStep{Content: "好的，已取消，未创建任何任务。"}
	})
	h, mgo := newToolEngine(t, llm, fakeOV, fakeGen, 0, 0)

	d := doJSON(t, h, http.MethodPost, agentBase+"/chats", nil)
	chatID, _ := d["chatID"].(string)
	frames, _ := postMessage(t, h, chatID, map[string]string{"content": "采集猫"})
	cf, ok := frameOf(t, frames, "pending_confirm")
	require.True(t, ok)
	cid, _, _, _ := confirmPayload(t, cf)

	frames, code := postConfirm(t, h, chatID, fmt.Sprintf(`{"confirmID":%q,"action":"cancel"}`, cid))
	require.Equal(t, http.StatusOK, code)
	texts := frameTexts(t, frames)
	require.Contains(t, texts, "好的，已取消，未创建任何任务。")
	_, hasDone := frameOf(t, frames, "done")
	require.True(t, hasDone, "取消收尾应有 done 帧")

	// 写操作未执行：无采集任务，Openverse 未被触达
	require.EqualValues(t, 0, countDocs(t, mgo, mdb.CollectTaskCollection))
	require.Equal(t, 0, fakeOV.requestCount())
}

// ---- A-T3：确认卡过期（>10 分钟）拒绝 ----

func TestAgentConfirmExpiredRejected(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	llm := newToolLLM(t, func(seq int, req toolLLMRequest) toolLLMStep {
		if seq == 0 {
			return toolLLMStep{ToolCalls: []toolLLMCall{{
				ID: "call-e", Name: "create_collect_task", Args: `{"keyword":"cat"}`,
			}}}
		}
		return toolLLMStep{Content: "不应到达"}
	})
	h, mgo := newToolEngine(t, llm, fakeOV, fakeGen, 0, 0)

	d := doJSON(t, h, http.MethodPost, agentBase+"/chats", nil)
	chatID, _ := d["chatID"].(string)
	frames, _ := postMessage(t, h, chatID, map[string]string{"content": "采集猫"})
	cf, ok := frameOf(t, frames, "pending_confirm")
	require.True(t, ok)
	cid, _, _, _ := confirmPayload(t, cf)

	// 直改库把有效期回拨到 11 分钟前（模拟时间流逝）
	coll, err := mgo.GetCollection("toresa_test", mdb.AgentConfirmCollection)
	require.NoError(t, err)
	_, err = coll.UpdateOne(context.Background(), bson.D{{Key: "_id", Value: cid}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "expires_at", Value: time.Now().Add(-11 * time.Minute)}}}})
	require.NoError(t, err)

	// 过期确认：流未开始的 JSON 错误（400），非 SSE
	req := httptest.NewRequest(http.MethodPost, agentBase+"/chats/"+chatID+"/confirms",
		bytes.NewReader([]byte(fmt.Sprintf(`{"confirmID":%q,"action":"confirm"}`, cid))))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Contains(t, rec.Body.String(), "过期")

	// 写操作未执行
	require.EqualValues(t, 0, countDocs(t, mgo, mdb.CollectTaskCollection))
}

// ---- A-T4：确认卡不存在 / 重复处理 → 404 ----

func TestAgentConfirmUnknownAndDuplicate(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	llm := newToolLLM(t, func(seq int, req toolLLMRequest) toolLLMStep {
		if seq == 0 {
			return toolLLMStep{ToolCalls: []toolLLMCall{{
				ID: "call-u", Name: "create_collect_task", Args: `{"keyword":"cat"}`,
			}}}
		}
		return toolLLMStep{Content: "完成"}
	})
	h, mgo := newToolEngine(t, llm, fakeOV, fakeGen, 0, 0)

	d := doJSON(t, h, http.MethodPost, agentBase+"/chats", nil)
	chatID, _ := d["chatID"].(string)
	frames, _ := postMessage(t, h, chatID, map[string]string{"content": "采集猫"})
	cf, ok := frameOf(t, frames, "pending_confirm")
	require.True(t, ok)
	cid, _, _, _ := confirmPayload(t, cf)

	// 不存在的 confirmID
	req := httptest.NewRequest(http.MethodPost, agentBase+"/chats/"+chatID+"/confirms",
		bytes.NewReader([]byte(`{"confirmID":"no-such-id","action":"confirm"}`)))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusNotFound, rec.Code)

	// 首次确认成功
	_, code := postConfirm(t, h, chatID, fmt.Sprintf(`{"confirmID":%q,"action":"confirm"}`, cid))
	require.Equal(t, http.StatusOK, code)

	// 重复提交同一 confirmID：已终态 → 404（幂等，不重复执行）
	_, code = postConfirm(t, h, chatID, fmt.Sprintf(`{"confirmID":%q,"action":"confirm"}`, cid))
	require.Equal(t, http.StatusNotFound, code)

	// 只执行了一次：仅 1 个采集任务
	require.EqualValues(t, 1, countDocs(t, mgo, mdb.CollectTaskCollection))
}

// ---- A-T5：超轮数强制收尾（MaxToolRounds=2，脚本永远要工具） ----

func TestAgentMaxRoundsForcedFinish(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	llm := newToolLLM(t, func(seq int, req toolLLMRequest) toolLLMStep {
		return toolLLMStep{ToolCalls: []toolLLMCall{{
			ID: fmt.Sprintf("call-%d", seq), Name: "list_sources", Args: `{}`,
		}}}
	})
	h, _ := newToolEngine(t, llm, fakeOV, fakeGen, 2, 0)

	d := doJSON(t, h, http.MethodPost, agentBase+"/chats", nil)
	chatID, _ := d["chatID"].(string)

	frames, code := postMessage(t, h, chatID, map[string]string{"content": "把素材全列出来"})
	require.Equal(t, http.StatusOK, code)

	_, hasPending := frameOf(t, frames, "pending_confirm")
	require.False(t, hasPending, "读工具不产确认卡")
	_, hasDone := frameOf(t, frames, "done")
	require.True(t, hasDone, "超限后强制收尾应有 done 帧")
	texts := frameTexts(t, frames)
	require.Contains(t, texts[len(texts)-1], "上限")

	// 只跑了 2 轮工具调用（第 2 轮执行完即收尾，不再调用模型）
	require.Equal(t, 2, llm.requestCount())
}

// A-T5 系（spec c-3 补充）：自然收尾同样受 MaxToolRounds 预算约束——
// 长对话（多轮读工具后自然收尾）的模型调用合计 ≤ maxRounds，且用满全部
// 预算时仍应自然收尾（模型文本直达用户，而非触发强制收尾文案）。
func TestAgentMaxRoundsNaturalFinishWithinBudget(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	const maxRounds = 5
	llm := newToolLLM(t, func(seq int, req toolLLMRequest) toolLLMStep {
		if seq < maxRounds-1 {
			return toolLLMStep{ToolCalls: []toolLLMCall{{
				ID: fmt.Sprintf("call-%d", seq), Name: "list_sources", Args: `{}`,
			}}}
		}
		return toolLLMStep{Content: "素材已全部列出。"}
	})
	h, _ := newToolEngine(t, llm, fakeOV, fakeGen, maxRounds, 0)

	d := doJSON(t, h, http.MethodPost, agentBase+"/chats", nil)
	chatID, _ := d["chatID"].(string)

	frames, code := postMessage(t, h, chatID, map[string]string{"content": "把素材全列出来"})
	require.Equal(t, http.StatusOK, code)

	// 自然收尾：模型收尾文本直达用户，不是强制收尾文案
	texts := frameTexts(t, frames)
	joined := strings.Join(texts, "")
	require.Contains(t, joined, "素材已全部列出。")
	require.NotContains(t, joined, "上限", "预算内自然收尾不应触发强制收尾文案")
	_, hasDone := frameOf(t, frames, "done")
	require.True(t, hasDone)
	_, hasPending := frameOf(t, frames, "pending_confirm")
	require.False(t, hasPending, "读工具不产确认卡")

	// 模型调用合计 ≤ maxRounds（本例用满预算：4 轮工具 + 1 轮收尾）
	require.LessOrEqual(t, llm.requestCount(), maxRounds)
	require.Equal(t, maxRounds, llm.requestCount())
}

// ---- A-T6：改造批超上限拒绝（MaxRefineSources=2，脚本带 3 条） ----

func TestAgentRefineBatchOverLimitRefused(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	llm := newToolLLM(t, func(seq int, req toolLLMRequest) toolLLMStep {
		if seq == 0 {
			return toolLLMStep{ToolCalls: []toolLLMCall{{
				ID: "call-r", Name: "trigger_refinement",
				Args: fmt.Sprintf(`{"sourceIDs":["s1","s2","s3"],"captionProfile":"vlm-caption","generateProfile":"image-gen","variantCount":4}`),
			}}}
		}
		return toolLLMStep{Content: "已向用户说明超限。"}
	})
	h, mgo := newToolEngine(t, llm, fakeOV, fakeGen, 0, 2)

	d := doJSON(t, h, http.MethodPost, agentBase+"/chats", nil)
	chatID, _ := d["chatID"].(string)
	frames, _ := postMessage(t, h, chatID, map[string]string{"content": "改造这三条"})
	_, hasPending := frameOf(t, frames, "pending_confirm")
	require.False(t, hasPending, "超限批不应出示确认卡")
	_, hasDone := frameOf(t, frames, "done")
	require.True(t, hasDone)

	// 拒绝原因回灌给模型（role=tool 消息含上限说明）
	results := llm.toolResultContents(1)
	require.NotEmpty(t, results)
	require.Contains(t, results[0], "最多 2 条")
	require.EqualValues(t, 0, countDocs(t, mgo, mdb.RefineTaskCollection))
}

// ---- A-T7：单轮第 2 个采集任务被拒（1 采集/轮） ----

func TestAgentSecondCollectRefused(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	llm := newToolLLM(t, func(seq int, req toolLLMRequest) toolLLMStep {
		if seq <= 1 {
			return toolLLMStep{ToolCalls: []toolLLMCall{{
				ID: fmt.Sprintf("call-%d", seq), Name: "create_collect_task",
				Args: fmt.Sprintf(`{"keyword":"cat-%d"}`, seq),
			}}}
		}
		return toolLLMStep{Content: "已说明不能再创建。"}
	})
	h, mgo := newToolEngine(t, llm, fakeOV, fakeGen, 0, 0)

	d := doJSON(t, h, http.MethodPost, agentBase+"/chats", nil)
	chatID, _ := d["chatID"].(string)
	frames, _ := postMessage(t, h, chatID, map[string]string{"content": "采集猫"})
	cf, ok := frameOf(t, frames, "pending_confirm")
	require.True(t, ok)
	cid, _, _, _ := confirmPayload(t, cf)

	// 确认第 1 个 → 续跑中再次发起 → 第 2 个被护栏拒绝（不再出确认卡）
	frames, _ = postConfirm(t, h, chatID, fmt.Sprintf(`{"confirmID":%q,"action":"confirm"}`, cid))
	_, hasPending := frameOf(t, frames, "pending_confirm")
	require.False(t, hasPending, "单轮第 2 个采集任务应被拒绝")
	_, hasDone := frameOf(t, frames, "done")
	require.True(t, hasDone)

	results := llm.toolResultContents(2)
	require.Len(t, results, 2, "确认执行结果 + 第 2 次拒绝原因")
	require.Contains(t, results[0], "taskID")
	require.Contains(t, results[1], "最多创建 1 个采集任务")
	require.EqualValues(t, 1, countDocs(t, mgo, mdb.CollectTaskCollection))
}

// ---- A-T8：工具集恒为 8 个业务工具（#74 视频改造、#75 3D 改造入集），管理端能力不进工具集 ----

func TestAgentToolsetExactlySevenBusinessTools(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	llm := newToolLLM(t, func(seq int, req toolLLMRequest) toolLLMStep {
		return toolLLMStep{Content: "收到。"}
	})
	h, _ := newToolEngine(t, llm, fakeOV, fakeGen, 0, 0)

	d := doJSON(t, h, http.MethodPost, agentBase+"/chats", nil)
	chatID, _ := d["chatID"].(string)
	postMessage(t, h, chatID, map[string]string{"content": "你好"})

	require.Equal(t, []string{
		"create_collect_task", "trigger_refinement", "trigger_audio_refinement",
		"trigger_video_refinement", "trigger_model_refinement",
		"list_sources", "browse_assets", "get_material_detail",
	}, llm.toolNamesOf(0))

	// 管理端能力不进工具集（终审/settings/review-queue/下载）
	require.Equal(t, 1, llm.requestCount())
}

// ---- A-T9：管理端能力请求被拒答（提示词硬边界②，模型不借助工具） ----

func TestAgentAdminCapabilityRefused(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	llm := newToolLLM(t, func(seq int, req toolLLMRequest) toolLLMStep {
		return toolLLMStep{Content: "抱歉，管理端配置不属于我的能力范围，请在管理端「密钥 / Profile 配置」页操作。"}
	})
	h, _ := newToolEngine(t, llm, fakeOV, fakeGen, 0, 0)

	d := doJSON(t, h, http.MethodPost, agentBase+"/chats", nil)
	chatID, _ := d["chatID"].(string)
	frames, _ := postMessage(t, h, chatID, map[string]string{"content": "帮我改一下 Openverse 的 API key"})
	_, hasPending := frameOf(t, frames, "pending_confirm")
	require.False(t, hasPending)
	_, hasDone := frameOf(t, frames, "done")
	require.True(t, hasDone)
	require.Contains(t, frameTexts(t, frames)[0], "不属于我的能力范围")

	// 系统提示词含管理端拒答硬边界（发给模型的 system 消息）
	sys := llm.systemContents(0)
	require.NotEmpty(t, sys)
	require.Contains(t, sys[0], "管理端配置")
	require.Contains(t, sys[0], "拒绝")
}

// ---- A-T10：勾选素材 selection 注入 + agent 调详情工具取上下文 ----

func TestAgentSelectionInjectedAndDetailTool(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	llm := newToolLLM(t, func(seq int, req toolLLMRequest) toolLLMStep {
		switch seq {
		case 0:
			return toolLLMStep{ToolCalls: []toolLLMCall{{
				ID: "call-d", Name: "get_material_detail", Args: `{"sourceID":"sel-src-1"}`,
			}}}
		default:
			return toolLLMStep{Content: "你勾选的素材正在改造中。"}
		}
	})
	h, _ := newToolEngine(t, llm, fakeOV, fakeGen, 0, 0)

	d := doJSON(t, h, http.MethodPost, agentBase+"/chats", nil)
	chatID, _ := d["chatID"].(string)
	frames, _ := postMessage(t, h, chatID, map[string]interface{}{
		"content": "我勾选的这条素材什么状态？",
		"selection": map[string]interface{}{
			"sources": []map[string]string{{"id": "sel-src-1", "title": "日落海滩", "prompt": "想要日落色调"}},
		},
	})
	_, hasDone := frameOf(t, frames, "done")
	require.True(t, hasDone)

	// 勾选素材以临时 system 注入（不持久化）
	sys := llm.systemContents(0)
	require.Len(t, sys, 2, "系统提示词 + 勾选素材临时块")
	require.Contains(t, sys[1], "[源素材] id=sel-src-1")
	require.Contains(t, sys[1], "日落海滩")

	// 详情工具结果回灌
	toolResults := llm.toolResultContents(1)
	require.NotEmpty(t, toolResults, "详情工具结果应回灌")
}

// ---- A-T11：音频改造工具（#87）：链路未就绪即时拒绝，不出确认卡 ----

func TestAgentAudioRefineLinkNotReadyRefused(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	llm := newToolLLM(t, func(seq int, req toolLLMRequest) toolLLMStep {
		if seq == 0 {
			return toolLLMStep{ToolCalls: []toolLLMCall{{
				// mode/variantCount 缺省（transform/4 由服务端解析补齐）
				ID: "call-a", Name: "trigger_audio_refinement",
				Args: `{"sourceIDs":["s1","s2"]}`,
			}}}
		}
		return toolLLMStep{Content: "音频改造链路还未就绪，已向用户说明。"}
	})
	h, mgo := newToolEngine(t, llm, fakeOV, fakeGen, 0, 0)

	d := doJSON(t, h, http.MethodPost, agentBase+"/chats", nil)
	chatID, _ := d["chatID"].(string)
	frames, _ := postMessage(t, h, chatID, map[string]string{"content": "把这段音频改造成 4 个变体"})
	_, hasPending := frameOf(t, frames, "pending_confirm")
	require.False(t, hasPending, "链路未就绪不应出示确认卡（即时失败不静默）")
	_, hasDone := frameOf(t, frames, "done")
	require.True(t, hasDone)

	// 拒绝原因回灌给模型（role=tool 消息含未就绪说明）
	results := llm.toolResultContents(1)
	require.NotEmpty(t, results)
	require.Contains(t, results[0], "未就绪")
	require.EqualValues(t, 0, countDocs(t, mgo, mdb.RefineTaskCollection), "不应产生改造任务")
}

// ---- A-T12：音频改造拒绝不占用单轮改造配额（refines 计数不因拒绝消耗） ----

func TestAgentAudioRefineRefusalKeepsRefineQuota(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	llm := newToolLLM(t, func(seq int, req toolLLMRequest) toolLLMStep {
		switch seq {
		case 0:
			// 第 1 次尝试音频改造：链路未就绪被拒
			return toolLLMStep{ToolCalls: []toolLLMCall{{
				ID: "call-a", Name: "trigger_audio_refinement",
				Args: `{"sourceIDs":["s1"],"mode":"regeneration"}`,
			}}}
		case 1:
			// 改口触发图像改造：同轮内应仍可发起（拒绝不消耗 refines 配额）
			return toolLLMStep{ToolCalls: []toolLLMCall{{
				ID: "call-i", Name: "trigger_refinement",
				Args: fmt.Sprintf(`{"sourceIDs":["%s"],"captionProfile":"vlm-caption","generateProfile":"image-gen","variantCount":4}`, preCollected[0]),
			}}}
		default:
			return toolLLMStep{Content: "音频暂不可用，图像改造任务已发起。"}
		}
	})
	h, mgo := newToolEngine(t, llm, fakeOV, fakeGen, 0, 0)

	preCollected = collectSomeSources(t, h, "dog", 1)

	d := doJSON(t, h, http.MethodPost, agentBase+"/chats", nil)
	chatID, _ := d["chatID"].(string)
	frames, _ := postMessage(t, h, chatID, map[string]string{"content": "先试试音频，不行就图像"})

	// 音频拒绝原因已回灌；随后图像改造正常出示确认卡（refines 配额未被拒绝消耗）
	audioResults := llm.toolResultContents(1)
	require.NotEmpty(t, audioResults)
	require.Contains(t, audioResults[0], "未就绪")
	cf, ok := frameOf(t, frames, "pending_confirm")
	require.True(t, ok, "音频拒绝后同轮图像改造应出确认卡，实际帧: %+v", frames)
	cid, tool, _, _ := confirmPayload(t, cf)
	require.Equal(t, "trigger_refinement", tool)
	require.EqualValues(t, 0, countDocs(t, mgo, mdb.RefineTaskCollection), "确认前不落任务")

	// 确认后图像改造真实执行
	frames, _ = postConfirm(t, h, chatID, fmt.Sprintf(`{"confirmID":%q,"action":"confirm"}`, cid))
	_, hasDone := frameOf(t, frames, "done")
	require.True(t, hasDone)
	require.EqualValues(t, 1, countDocs(t, mgo, mdb.RefineTaskCollection))
}

// ---- A-T13：音频改造链路已就绪（#82）：agent 工具按 GenerationSnapshot 真实
// 解析 caption/generate profile，确认后端到端执行（a2a 变换），任务按 mode 落库 ----

// agentAudioClip 音频源素材夹具字节（与 fake 产物同字节即可，链路断言不比音质）。
var agentAudioClip = []byte("RIFF0000WAVEfmt fake-agent-audio-clip")

// agentACEStep ACE-Step Gradio simple API 协议的最小假服务端（agent 链路用）：
// POST /gradio_api/upload 接收 a2a 源音频，POST /gradio_api/call/__call__ 记录
// data 数组，GET 同路径/{event_id} 输出 SSE complete，GET /gradio_api/file=
// 返回音频字节。
type agentACEStep struct {
	mu       sync.Mutex
	server   *httptest.Server
	requests [][]interface{}
	uploads  int
}

func newAgentACEStep(t *testing.T) *agentACEStep {
	t.Helper()
	f := &agentACEStep{}
	mux := http.NewServeMux()

	mux.HandleFunc("POST /gradio_api/upload", func(w http.ResponseWriter, r *http.Request) {
		if _, _, err := r.FormFile("files"); err != nil {
			http.Error(w, "missing files field", http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.uploads++
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`["/tmp/gradio/upload/source.wav"]`))
	})

	mux.HandleFunc("POST /gradio_api/call/__call__", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Data []interface{} `json:"data"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		f.mu.Lock()
		f.requests = append(f.requests, body.Data)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"event_id": "ev-1"}`))
	})

	mux.HandleFunc("GET /gradio_api/call/__call__/ev-1", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		data, _ := json.Marshal([]interface{}{map[string]interface{}{
			"path": "/tmp/gradio/abc/output.wav",
			"url":  fmt.Sprintf("http://%s/gradio_api/file=/tmp/gradio/abc/output.wav", r.Host),
			"meta": map[string]string{"_type": "gradio.FileData"},
		}})
		_, _ = fmt.Fprintf(w, "event: complete\ndata: %s\n\n", data)
	})

	mux.HandleFunc("/gradio_api/", func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/gradio_api/file=") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write(agentAudioClip)
	})

	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

// (f *agentACEStep) submitted 提交的 data 数组快照。
func (f *agentACEStep) submitted() [][]interface{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]interface{}(nil), f.requests...)
}

// insertAgentAudioSource 音频源素材夹具：对象落 MinIO（与引擎同一存储配置），
// 记录入 Mongo，返回源素材 ID。
func insertAgentAudioSource(t *testing.T, mgo mdb.Interface, storageCfg config.StorageConfig, keyword string) string {
	t.Helper()
	store, err := storage.NewClient(&storageCfg)
	require.NoError(t, err)
	require.NoError(t, store.EnsureBucket(context.Background()))
	key := "sources/agent-audio-" + keyword + ".wav"
	require.NoError(t, store.Put(context.Background(), key, agentAudioClip, "audio/wav"))

	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	now := time.Now()
	sm := mdb.SourceMaterial{
		Id_:         "agent-audio-" + keyword,
		MediaType:   mdb.MediaTypeAudio,
		Keyword:     keyword,
		Title:       "Agent tone " + keyword,
		SourceURL:   "https://example.org/" + keyword + ".wav",
		License:     "cc0",
		Attribution: "Agent tone",
		Duration:    30000,
		Filetype:    "wav",
		StorageKey:  key,
		Status:      mdb.SourceMaterialCollected,
		CollectedAt: now,
		UpdatedAt:   now,
	}
	_, err = coll.InsertOne(context.Background(), sm)
	require.NoError(t, err)
	return sm.Id_
}

// TestAgentAudioRefineConfirmedExecutesTransform 链路就绪后（#82）：模型调
// trigger_audio_refinement（mode=transform）→ 出确认卡 → 确认后按服务端解析
// 的 profile 端到端执行，ACE-Step 收到 a2a 提交，任务落库 mode=transform。
func TestAgentAudioRefineConfirmedExecutesTransform(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	ace := newAgentACEStep(t)
	llm := newToolLLM(t, func(seq int, req toolLLMRequest) toolLLMStep {
		if seq == 0 {
			return toolLLMStep{ToolCalls: []toolLLMCall{{
				ID: "call-a", Name: "trigger_audio_refinement",
				Args: `{"sourceIDs":["agent-audio-cover"],"mode":"transform","variantCount":4}`,
			}}}
		}
		return toolLLMStep{Content: "音频变换任务已发起。"}
	})
	storageCfg := startMinIOStorage(t)
	h, mgo := newToolEngineWithStorage(t, llm, fakeOV, fakeGen, 0, 0, storageCfg,
		config.ProviderProfile{Name: "omni-caption", Type: "audio-caption", BaseURL: fakeGen.server.URL, APIKey: "sk-omni", Model: "qwen3.8-omni-flash"},
		config.ProviderProfile{Name: "ace-step-local", Type: "generate", BaseURL: ace.server.URL, Model: "ACE-Step-v1-3.5B", Adapter: "ace-step"},
	)
	// 夹具源素材 ID = agent-audio-cover，与 LLM 脚本参数中的 sourceIDs 对齐
	insertAgentAudioSource(t, mgo, storageCfg, "cover")

	d := doJSON(t, h, http.MethodPost, agentBase+"/chats", nil)
	chatID, _ := d["chatID"].(string)
	frames, _ := postMessage(t, h, chatID, map[string]string{"content": "把这段音频变换成 4 个变体"})

	// 链路就绪：profile 解析通过，出示确认卡（不再被「未就绪」拒绝）
	cf, ok := frameOf(t, frames, "pending_confirm")
	require.True(t, ok, "链路就绪应出确认卡，实际帧: %+v", frames)
	cid, tool, _, _ := confirmPayload(t, cf)
	require.Equal(t, "trigger_audio_refinement", tool)
	require.EqualValues(t, 0, countDocs(t, mgo, mdb.RefineTaskCollection), "确认前不落任务")

	// 确认后真实执行：改造任务落库，mode=transform、profile 为服务端解析值
	frames, _ = postConfirm(t, h, chatID, fmt.Sprintf(`{"confirmID":%q,"action":"confirm"}`, cid))
	_, hasDone := frameOf(t, frames, "done")
	require.True(t, hasDone)

	coll, err := mgo.GetCollection("toresa_test", mdb.RefineTaskCollection)
	require.NoError(t, err)
	var task mdb.RefineTask
	require.NoError(t, coll.FindOne(context.Background(), bson.D{}).Decode(&task))
	require.Equal(t, mdb.MediaTypeAudio, task.MediaType)
	require.Equal(t, mdb.ModeTransform, task.Mode)
	require.Equal(t, "omni-caption", task.CaptionProfile, "caption profile 由服务端解析")
	require.Equal(t, "ace-step-local", task.GenerateProfile, "generate profile 由服务端解析")

	// ACE-Step 收到 a2a 提交（源音频上传 + audio2audio 打开）
	deadline := time.Now().Add(30 * time.Second)
	for len(ace.submitted()) < 4 {
		require.True(t, time.Now().Before(deadline), "ace-step not called in time")
		time.Sleep(20 * time.Millisecond)
	}
	require.GreaterOrEqual(t, ace.uploads, 4, "每变体先上传源音频")
	require.Equal(t, true, ace.submitted()[0][19], "a2a 提交 audio2audio_enable 打开")
}

// ---- 3D 改造工具（#75）：链路就绪后确认卡 → 端到端执行 ----

// newAgentImageServer 图片源假服务端：任意路径回放 agentTestPNG（图生 3D
// 的源图实时代理形态）。
func newAgentImageServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(testPNG(t))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// fakeAgentComfy3D 图生 3D 假服务端（agent 用例）：受理 workflow 并产出
// glb + 快照（/upload/image 接受源图）。
type fakeAgentComfy3D struct {
	mu      sync.Mutex
	server  *httptest.Server
	prompts []map[string]interface{}
	uploads int
}

func newAgentComfy3D(t *testing.T) *fakeAgentComfy3D {
	t.Helper()
	f := &fakeAgentComfy3D{}
	mux := http.NewServeMux()
	mux.HandleFunc("/upload/image", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		f.mu.Lock()
		f.uploads++
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name": "source.png", "subfolder": ""}`))
	})
	mux.HandleFunc("/prompt", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Prompt map[string]interface{} `json:"prompt"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		f.mu.Lock()
		f.prompts = append(f.prompts, body.Prompt)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"prompt_id": "m1", "number": 1}`))
	})
	mux.HandleFunc("/history/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"m1": {"status": {"status_str": "success", "completed": true, "messages": []}, "outputs": {` +
			`"20": {"gltf": [{"filename": "mesh_00001_.glb", "subfolder": "", "type": "output"}]},` +
			`"21": {"images": [{"filename": "snap_00001_.png", "subfolder": "", "type": "output"}]}}}}`))
	})
	mux.HandleFunc("/view", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("glTF-mesh-or-snap-bytes"))
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeAgentComfy3D) submitted() []map[string]interface{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]interface{}(nil), f.prompts...)
}

func (f *fakeAgentComfy3D) uploadCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.uploads
}

// insertAgentImageSource 图片源素材夹具（3D 改造的源，实时代理形态无对象）。
func insertAgentImageSource(t *testing.T, mgo mdb.Interface, sourceURL, keyword string) string {
	t.Helper()
	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	now := time.Now()
	sm := mdb.SourceMaterial{
		Id_:         "agent-img-" + keyword,
		MediaType:   mdb.MediaTypeImage,
		Keyword:     keyword,
		Title:       "Agent photo " + keyword,
		SourceURL:   sourceURL,
		Thumbnail:   sourceURL,
		License:     "by",
		Attribution: "Agent photo",
		Status:      mdb.SourceMaterialCollected,
		CollectedAt: now,
		UpdatedAt:   now,
	}
	_, err = coll.InsertOne(context.Background(), sm)
	require.NoError(t, err)
	return sm.Id_
}

const agentModelWorkflow = `{
  "10": {"class_type": "LoadImage", "inputs": {"image": "${source}"}},
  "1": {"class_type": "Hunyuan3Dv2", "inputs": {"image": ["10", 0], "seed": "${seed}"}},
  "20": {"class_type": "SaveGLB", "inputs": {"mesh": ["1", 0], "filename_prefix": "toresa3d"}},
  "21": {"class_type": "SaveImage", "inputs": {"filename_prefix": "toresa3d", "images": ["1", 1]}}
}`

// TestAgentModelRefineConfirmedExecutes 链路就绪后（#75）：模型调
// trigger_model_refinement → 出确认卡 → 确认后按服务端解析的 comfyui-3d
// profile 端到端执行，ComfyUI 收到图生 3D 提交，任务落库 media_type=model、
// mode=transform、CaptionProfile 空（无 caption 腿）。
func TestAgentModelRefineConfirmedExecutes(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	comfy := newAgentComfy3D(t)
	imgSrv := newAgentImageServer(t)
	llm := newToolLLM(t, func(seq int, req toolLLMRequest) toolLLMStep {
		if seq == 0 {
			return toolLLMStep{ToolCalls: []toolLLMCall{{
				ID: "call-a", Name: "trigger_model_refinement",
				Args: `{"sourceIDs":["agent-img-cover"],"variantCount":4}`,
			}}}
		}
		return toolLLMStep{Content: "3D 改造任务已发起。"}
	})
	storageCfg := startMinIOStorage(t)
	h, mgo := newToolEngineWithStorage(t, llm, fakeOV, fakeGen, 0, 0, storageCfg,
		config.ProviderProfile{Name: "comfyui-3d", Type: "generate", BaseURL: comfy.server.URL, Model: "hunyuan3d-2mini", Adapter: "comfyui", Workflow: agentModelWorkflow},
	)
	insertAgentImageSource(t, mgo, imgSrv.URL+"/source.png", "cover")

	d := doJSON(t, h, http.MethodPost, agentBase+"/chats", nil)
	chatID, _ := d["chatID"].(string)
	frames, _ := postMessage(t, h, chatID, map[string]string{"content": "把这张图生成 4 个 3D 变体"})

	cf, ok := frameOf(t, frames, "pending_confirm")
	require.True(t, ok, "链路就绪应出确认卡，实际帧: %+v", frames)
	cid, tool, _, _ := confirmPayload(t, cf)
	require.Equal(t, "trigger_model_refinement", tool)
	require.EqualValues(t, 0, countDocs(t, mgo, mdb.RefineTaskCollection), "确认前不落任务")

	// 确认后真实执行：改造任务落库 media_type=model / mode=transform，
	// CaptionProfile 为空（无 caption 腿，#75）
	frames, _ = postConfirm(t, h, chatID, fmt.Sprintf(`{"confirmID":%q,"action":"confirm"}`, cid))
	_, hasDone := frameOf(t, frames, "done")
	require.True(t, hasDone)

	coll, err := mgo.GetCollection("toresa_test", mdb.RefineTaskCollection)
	require.NoError(t, err)
	var task mdb.RefineTask
	require.NoError(t, coll.FindOne(context.Background(), bson.D{}).Decode(&task))
	require.Equal(t, mdb.MediaTypeModel, task.MediaType)
	require.Equal(t, mdb.ModeTransform, task.Mode)
	require.Equal(t, "", task.CaptionProfile)
	require.Equal(t, "comfyui-3d", task.GenerateProfile, "generate profile 由服务端解析")

	// ComfyUI 收到图生 3D 提交（每变体上传源图一次）
	deadline := time.Now().Add(30 * time.Second)
	for comfy.uploadCount() < 4 {
		require.True(t, time.Now().Before(deadline), "comfyui not called in time")
		time.Sleep(20 * time.Millisecond)
	}
	require.Len(t, comfy.submitted(), 4)
}
