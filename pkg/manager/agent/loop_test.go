/**
 * @Time: 2026/12/14 10:00
 * @Author: jzechen
 * @File: loop_test.go
 * @Software: GoLand toresa
 */

package agent_test

// 缝隙 B（provider 边界）：httptest 假 LLM 服务 + 故障注入，
// 验证 OpenAI 兼容 loop 的主备切换与两种流式形态。无容器、无 Mongo。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/jzechen/toresa/pkg/manager/agent"
	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/stretchr/testify/require"
)

// chatRequest 假服务端视角的请求体（与 OpenAI 兼容协议的最小子集对应）。
type chatRequest struct {
	Model    string `json:"model"`
	Stream   bool   `json:"stream"`
	Messages []struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	} `json:"messages"`
}

// fakeLLM OpenAI 兼容假服务端：
//   - 按 recvStream 决定响应形态：true 回 SSE（多段 delta），false 回整段 JSON；
//   - failStatus 非 0 时所有 /chat/completions 请求返回该状态码（故障注入）；
//   - 记录全部请求体与 Authorization 头供断言。
type fakeLLM struct {
	t *testing.T

	server *httptest.Server

	mu       sync.Mutex
	reqs     []chatRequest
	authHdrs []string
	// failStatus 故障注入：非 0 时返回该状态码；恢复传 0
	failStatus int
	// failCount 剩余故障次数；-1 表示不限次
	failCount int
	// slow 每次请求前的人为延迟（超时故障注入）
	slow time.Duration
	// midStreamGarbage 流式形态下发出全部 delta 后追加一段非法 SSE 载荷，
	// 模拟「流中段读/解码失败」（此时增量已发出，不可切后备重跑）。
	midStreamGarbage bool
	// recvStream 由测试在断言时按请求体 stream 字段核对，此处不设
}

func newFakeLLM(t *testing.T, reply string, deltas []string) *fakeLLM {
	t.Helper()
	f := &fakeLLM{t: t}
	mux := http.NewServeMux()
	mux.HandleFunc("/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		if f.slow > 0 {
			time.Sleep(f.slow)
		}
		var req chatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		f.mu.Lock()
		f.reqs = append(f.reqs, req)
		f.authHdrs = append(f.authHdrs, r.Header.Get("Authorization"))
		switch {
		case f.failCount > 0:
			f.failCount--
		case f.failCount == 0:
			// 指定次数的故障已用尽，恢复正常
			f.failStatus = 0
		}
		fail := f.failStatus
		f.mu.Unlock()

		if fail != 0 {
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
			if f.midStreamGarbage {
				// 已发出增量后注入非法 SSE 载荷，模拟流中段解码失败
				fmt.Fprint(w, "data: {{{not-json}}\n\n")
				flusher.Flush()
				return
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

// failOnce 注入 n 次指定状态码故障（之后恢复正常）。
func (f *fakeLLM) failNTimes(status, n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failStatus, f.failCount = status, n
}

// failAlways 注入不限次故障（恢复用 failNTimes(status, 0)）。
func (f *fakeLLM) failAlways(status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failStatus, f.failCount = status, -1
}

func (f *fakeLLM) requestCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.reqs)
}

func (f *fakeLLM) lastRequest() chatRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reqs[len(f.reqs)-1]
}

// endpoint 以该假服务端构造 agent 端点配置。
func (f *fakeLLM) endpoint() config.AgentEndpoint {
	return config.AgentEndpoint{BaseURL: f.server.URL, APIKey: "sk-test", Model: "fake-model"}
}

// lastReqAuth 最近一次请求的 Authorization 头。
func (f *fakeLLM) lastReqAuth(t *testing.T) string {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.authHdrs[len(f.authHdrs)-1]
}

// newTestLoop 构造指定主备端点与流式形态的 loop。
func newTestLoop(primary, fallback config.AgentEndpoint, stream bool, opts ...agent.Option) *agent.Loop {
	cfg := &config.CollectorManager{}
	cfg.Agent = config.AgentConfig{Primary: primary, Fallback: fallback}
	return agent.NewLoop(cfg, append([]agent.Option{agent.WithStream(stream)}, opts...)...)
}

func TestNonStreamPrimarySuccess(t *testing.T) {
	primary := newFakeLLM(t, "你好，我是主控模型", nil)
	fallback := newFakeLLM(t, "你好，我是后备模型", nil)
	loop := newTestLoop(primary.endpoint(), fallback.endpoint(), false)

	var deltas []string
	text, err := loop.Run(context.Background(), []agent.Message{
		{Role: "user", Content: "打个招呼"},
	}, func(delta string) { deltas = append(deltas, delta) })

	require.NoError(t, err)
	require.Equal(t, "你好，我是主控模型", text)
	// 非流式降级形态：整轮完成后单 delta
	require.Equal(t, []string{"你好，我是主控模型"}, deltas)

	// 主控被调用且未触达后备；Bearer 头随请求下发
	require.Equal(t, 1, primary.requestCount())
	require.Equal(t, 0, fallback.requestCount())
	require.Equal(t, "Bearer sk-test", primary.lastReqAuth(t))
}

func TestFailoverOnPrimaryStatusError(t *testing.T) {
	// 主控 429 → 本轮自动切后备重试一次，返回后备回复
	primary := newFakeLLM(t, "主控回复", nil)
	fallback := newFakeLLM(t, "后备回复", nil)
	loop := newTestLoop(primary.endpoint(), fallback.endpoint(), false)
	primary.failNTimes(http.StatusTooManyRequests, 1)

	var deltas []string
	text, err := loop.Run(context.Background(), []agent.Message{{Role: "user", Content: "hi"}},
		func(delta string) { deltas = append(deltas, delta) })

	require.NoError(t, err)
	require.Equal(t, "后备回复", text)
	require.Equal(t, []string{"后备回复"}, deltas)
	require.Equal(t, 1, primary.requestCount())
	require.Equal(t, 1, fallback.requestCount())
}

func TestFailoverOnPrimaryConnRefused(t *testing.T) {
	// 主控连接拒绝（服务已关停）→ 切后备
	primary := newFakeLLM(t, "主控回复", nil)
	deadURL := primary.endpoint().BaseURL
	primary.server.Close()
	fallback := newFakeLLM(t, "后备回复", nil)
	loop := newTestLoop(
		config.AgentEndpoint{BaseURL: deadURL, APIKey: "sk-test", Model: "fake-model"},
		fallback.endpoint(), false)

	text, err := loop.Run(context.Background(), []agent.Message{{Role: "user", Content: "hi"}}, nil)
	require.NoError(t, err)
	require.Equal(t, "后备回复", text)
}

func TestFailoverOnPrimaryTimeout(t *testing.T) {
	// 主控超时 → 切后备（短超时 + 慢响应）
	primary := newFakeLLM(t, "主控回复", nil)
	primary.slow = 200 * time.Millisecond
	fallback := newFakeLLM(t, "后备回复", nil)
	loop := newTestLoop(primary.endpoint(), fallback.endpoint(), false, agent.WithTimeout(20*time.Millisecond))

	text, err := loop.Run(context.Background(), []agent.Message{{Role: "user", Content: "hi"}}, nil)
	require.NoError(t, err)
	require.Equal(t, "后备回复", text)
}

func TestBothEndpointsFail(t *testing.T) {
	// 双失败：主控 429、后备 500 → 返回错误（由上层发 error 帧）
	primary := newFakeLLM(t, "主控回复", nil)
	fallback := newFakeLLM(t, "后备回复", nil)
	loop := newTestLoop(primary.endpoint(), fallback.endpoint(), false)
	primary.failAlways(http.StatusTooManyRequests)
	fallback.failAlways(http.StatusInternalServerError)

	_, err := loop.Run(context.Background(), []agent.Message{{Role: "user", Content: "hi"}}, nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "429")
	require.Contains(t, err.Error(), "500")
}

func TestFailoverKeepsPrimaryWhenRecovered(t *testing.T) {
	// 主控故障 2 次、恢复后：下一轮请求仍先走主控（请求级切换，不熔断记忆）
	primary := newFakeLLM(t, "主控回复", nil)
	fallback := newFakeLLM(t, "后备回复", nil)
	loop := newTestLoop(primary.endpoint(), fallback.endpoint(), false)
	primary.failNTimes(http.StatusServiceUnavailable, 1)

	msgs := []agent.Message{{Role: "user", Content: "hi"}}
	_, err := loop.Run(context.Background(), msgs, nil)
	require.NoError(t, err)
	require.Equal(t, 1, primary.requestCount())
	require.Equal(t, 1, fallback.requestCount())

	text, err := loop.Run(context.Background(), msgs, nil)
	require.NoError(t, err)
	require.Equal(t, "主控回复", text)
	require.Equal(t, 2, primary.requestCount())
	require.Equal(t, 1, fallback.requestCount())
}

func TestStreamMultiDeltaForwarding(t *testing.T) {
	// 流式形态：上游 SSE 多段 delta 按序转发，拼出完整回复
	primary := newFakeLLM(t, "", []string{"你", "好", "，世界"})
	fallback := newFakeLLM(t, "", nil)
	loop := newTestLoop(primary.endpoint(), fallback.endpoint(), true)

	var deltas []string
	text, err := loop.Run(context.Background(), []agent.Message{{Role: "user", Content: "hi"}},
		func(delta string) { deltas = append(deltas, delta) })

	require.NoError(t, err)
	require.Equal(t, "你好，世界", text)
	require.Equal(t, []string{"你", "好", "，世界"}, deltas)
	require.True(t, primary.lastRequest().Stream, "stream 模式下请求体应带 stream:true")
}

func TestStreamOneShotDeltas(t *testing.T) {
	// 降级形态的另一种实测可能：上游流式但整段一次性到达（单 delta）
	primary := newFakeLLM(t, "", []string{"整轮一次性文本"})
	fallback := newFakeLLM(t, "", nil)
	loop := newTestLoop(primary.endpoint(), fallback.endpoint(), true)

	var deltas []string
	text, err := loop.Run(context.Background(), []agent.Message{{Role: "user", Content: "hi"}},
		func(delta string) { deltas = append(deltas, delta) })

	require.NoError(t, err)
	require.Equal(t, "整轮一次性文本", text)
	require.Equal(t, []string{"整轮一次性文本"}, deltas)
}

func TestStreamFailoverBeforeFirstDelta(t *testing.T) {
	// 流式形态下主控在出流前失败（429）→ 切后备流式续跑
	primary := newFakeLLM(t, "", []string{"主控"})
	fallback := newFakeLLM(t, "", []string{"后", "备"})
	loop := newTestLoop(primary.endpoint(), fallback.endpoint(), true)
	primary.failNTimes(http.StatusTooManyRequests, 1)

	var deltas []string
	text, err := loop.Run(context.Background(), []agent.Message{{Role: "user", Content: "hi"}},
		func(delta string) { deltas = append(deltas, delta) })

	require.NoError(t, err)
	require.Equal(t, "后备", text)
	require.Equal(t, []string{"后", "备"}, deltas)
}

func TestStreamMidStreamFailureDoesNotFallback(t *testing.T) {
	// 流中段失败（已发出增量后的读/解码失败）→ 不切后备整轮重跑，
	// 否则客户端会收到主控与后备两份重复输出；直接报错由上层发 error 帧。
	primary := newFakeLLM(t, "", []string{"你", "好"})
	primary.midStreamGarbage = true
	fallback := newFakeLLM(t, "", []string{"后", "备"})
	loop := newTestLoop(primary.endpoint(), fallback.endpoint(), true)

	var deltas []string
	_, err := loop.Run(context.Background(), []agent.Message{{Role: "user", Content: "hi"}},
		func(delta string) { deltas = append(deltas, delta) })

	require.Error(t, err, "流中段失败应报错而非静默切后备")
	require.Equal(t, []string{"你", "好"}, deltas, "失败前已发出的增量保持原样")
	require.Equal(t, 1, primary.requestCount())
	require.Equal(t, 0, fallback.requestCount(), "已发增量后不得触达后备端点")
}

func TestToolLoopMidStreamFailureDoesNotFallback(t *testing.T) {
	// 工具循环同一契约：chatWithTools 对已发增量的流中失败同样不切后备
	primary := newFakeLLM(t, "", []string{"先吐一半"})
	primary.midStreamGarbage = true
	fallback := newFakeLLM(t, "", []string{"后备整轮"})
	loop := newTestLoop(primary.endpoint(), fallback.endpoint(), true)

	var deltas []string
	_, err := loop.RunToolLoop(context.Background(),
		[]agent.Message{{Role: "user", Content: "hi"}},
		[]agent.ToolDef{{Type: "function", Function: agent.ToolDefFunc{Name: "noop"}}},
		func(ctx context.Context, call agent.ToolCall) agent.ToolOutcome {
			return agent.ToolOutcome{Result: "ok"}
		},
		3,
		func(delta string) { deltas = append(deltas, delta) })

	require.Error(t, err, "工具循环流中段失败应报错而非静默切后备")
	require.Equal(t, []string{"先吐一半"}, deltas)
	require.Equal(t, 1, primary.requestCount())
	require.Equal(t, 0, fallback.requestCount(), "已发增量后不得触达后备端点")
}

func TestNonStreamRequestShape(t *testing.T) {
	// 请求体形状：model/messages 齐全，system 与 user 角色按序传递
	primary := newFakeLLM(t, "ok", nil)
	loop := newTestLoop(primary.endpoint(), primary.endpoint(), false)

	_, err := loop.Run(context.Background(), []agent.Message{
		{Role: "system", Content: "系统提示词"},
		{Role: "user", Content: "第一问"},
		{Role: "assistant", Content: "第一答"},
		{Role: "user", Content: "第二问"},
	}, nil)
	require.NoError(t, err)

	req := primary.lastRequest()
	require.Equal(t, "fake-model", req.Model)
	require.Len(t, req.Messages, 4)
	require.Equal(t, "system", req.Messages[0].Role)
	require.Equal(t, "第二问", req.Messages[3].Content)
}
