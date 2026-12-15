/**
 * @Time: 2026/12/14 16:00
 * @Author: jzechen
 * @File: toolloop_test.go
 * @Software: GoLand toresa
 */

package agent_test

// 缝隙 B（provider 边界）工具循环部分：脚本化假 LLM 按序吐 tool_calls，
// 验证 tool-call 协议解析（流式/非流式）、读工具结果回灌、写工具暂停上报
// 与超轮数强制收尾。无容器、无 Mongo。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/jzechen/toresa/pkg/manager/agent"
	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/stretchr/testify/require"
)

// scriptStep 假 LLM 单次响应脚本：要么吐文本（终轮），要么吐工具调用。
type scriptStep struct {
	Content   string
	ToolCalls []scriptToolCall
}

type scriptToolCall struct {
	ID   string
	Name string
	Args string // JSON 字符串
}

// scriptedLLM 按 scripts[i] 响应第 i 次 /chat/completions 请求；
// 流式与非流式形态都按同一脚本产出（tool_calls 单 delta 全量下发）。
// 记录全部请求体供断言（tools 声明、消息序列）。
type scriptedLLM struct {
	server *httptest.Server

	mu      sync.Mutex
	scripts []scriptStep
	reqs    []scriptedRequest
}

type scriptedRequest struct {
	Model  string `json:"model"`
	Stream bool   `json:"stream"`
	Tools  []struct {
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	} `json:"tools"`
	Messages []struct {
		Role      string `json:"role"`
		Content   string `json:"content"`
		ToolCalls []struct {
			ID       string `json:"id"`
			Function struct {
				Name      string `json:"name"`
				Arguments string `json:"arguments"`
			} `json:"function"`
		} `json:"tool_calls"`
		ToolCallID string `json:"tool_call_id"`
	} `json:"messages"`
}

func newScriptedLLM(t *testing.T, steps []scriptStep) *scriptedLLM {
	t.Helper()
	f := &scriptedLLM{scripts: steps}
	mux := http.NewServeMux()
	mux.HandleFunc("/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		var req scriptedRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		idx := len(f.reqs)
		f.reqs = append(f.reqs, req)
		f.mu.Unlock()

		if idx >= len(f.scripts) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":{"message":"script exhausted"}}`))
			return
		}
		step := f.scripts[idx]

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
				chunk := map[string]interface{}{
					"choices": []map[string]interface{}{
						{"delta": map[string]interface{}{"tool_calls": tcs}},
					},
				}
				raw, _ := json.Marshal(chunk)
				fmt.Fprintf(w, "data: %s\n\n", raw)
				flusher.Flush()
			}
			if step.Content != "" {
				fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", step.Content)
				flusher.Flush()
			}
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}

		// 非流式：整段 JSON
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
			msg["content"] = step.Content // 允许调用工具的同时带复述文本
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"choices": []map[string]interface{}{{"message": msg}},
		})
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

// requestCount 已收到的请求次数。
func (f *scriptedLLM) requestCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.reqs)
}

// lastRequest 最近一次请求体。
func (f *scriptedLLM) lastRequest() scriptedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reqs[len(f.reqs)-1]
}

func (f *scriptedLLM) endpoint() config.AgentEndpoint {
	return config.AgentEndpoint{BaseURL: f.server.URL, APIKey: "sk-test", Model: "fake-model"}
}

// newToolLoop 构造指向脚本 LLM 的 loop（流式形态跟随 contants.AgentStreamDelta）。
func newToolLoop(t *testing.T, llm *scriptedLLM) *agent.Loop {
	t.Helper()
	conf := &config.CollectorManager{}
	conf.Agent = config.AgentConfig{Primary: llm.endpoint(), Fallback: llm.endpoint()}
	return agent.NewLoop(conf)
}

const toolCallListSources = "list_sources"
const toolCallCreateCollect = "create_collect_task"

// recordingHandler 记录收到的工具调用，按序回放预置结果。
type recordingHandler struct {
	mu    sync.Mutex
	calls []agent.ToolCall
	// results[i] 为第 i 次调用的回包；越界时回 "ok"
	results []string
}

func (h *recordingHandler) Handle(_ context.Context, call agent.ToolCall) agent.ToolOutcome {
	h.mu.Lock()
	i := len(h.calls)
	h.calls = append(h.calls, call)
	h.mu.Unlock()
	if i < len(h.results) {
		return agent.ToolOutcome{Result: h.results[i]}
	}
	return agent.ToolOutcome{Result: "ok"}
}

func (h *recordingHandler) recorded() []agent.ToolCall {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]agent.ToolCall(nil), h.calls...)
}

var testTools = []agent.ToolDef{
	{Type: "function", Function: agent.ToolDefFunc{
		Name:        toolCallListSources,
		Description: "列出源素材",
		Parameters:  json.RawMessage(`{"type":"object","properties":{}}`),
	}},
}

// ---- 读工具：直接执行，结果以 role=tool 消息回灌，继续下一轮 ----

func TestToolLoopReadToolFeedsResultBack(t *testing.T) {
	llm := newScriptedLLM(t, []scriptStep{
		{ToolCalls: []scriptToolCall{{ID: "call-1", Name: toolCallListSources, Args: `{"limit":5}`}}},
		{Content: "共查到 3 条源素材"},
	})
	loop := newToolLoop(t, llm)
	handler := &recordingHandler{results: []string{`{"total":3}`}}

	res, err := loop.RunToolLoop(context.Background(),
		[]agent.Message{{Role: "user", Content: "查一下素材"}}, testTools, handler.Handle, 8, nil)
	require.NoError(t, err)
	require.False(t, res.Paused)
	require.Equal(t, "共查到 3 条源素材", res.Text)
	require.Equal(t, 1, res.Rounds)
	require.Len(t, handler.recorded(), 1)
	require.Equal(t, "list_sources", handler.recorded()[0].Function.Name)

	// 第二次请求的消息序列：user → assistant(tool_calls) → tool(result)
	// （终轮回复是本轮响应，不在请求里）
	req := llm.lastRequest()
	require.Len(t, req.Messages, 3)
	require.Equal(t, "assistant", req.Messages[1].Role)
	require.Len(t, req.Messages[1].ToolCalls, 1)
	require.Equal(t, "call-1", req.Messages[1].ToolCalls[0].ID)
	require.Equal(t, "tool", req.Messages[2].Role)
	require.Equal(t, "call-1", req.Messages[2].ToolCallID)
	require.Equal(t, `{"total":3}`, req.Messages[2].Content)

	// 终态消息序列含最终 assistant 回复
	require.Len(t, res.Messages, 4)
	require.Equal(t, "assistant", res.Messages[3].Role)
	require.Equal(t, "共查到 3 条源素材", res.Messages[3].Content)

	// tools 声明随请求发送
	require.Len(t, req.Tools, 1)
	require.Equal(t, toolCallListSources, req.Tools[0].Function.Name)
}

// ---- 写工具：不执行，暂停上报待确认 ----

func TestToolLoopWriteToolPausesForConfirm(t *testing.T) {
	llm := newScriptedLLM(t, []scriptStep{
		{ToolCalls: []scriptToolCall{{ID: "call-w", Name: toolCallCreateCollect, Args: `{"keyword":"cat"}`}}},
	})
	loop := newToolLoop(t, llm)

	var pausedCall agent.ToolCall
	handler := func(_ context.Context, call agent.ToolCall) agent.ToolOutcome {
		pausedCall = call
		return agent.ToolOutcome{Pause: &agent.PendingWrite{Call: call, Summary: "创建采集任务：cat"}}
	}

	res, err := loop.RunToolLoop(context.Background(),
		[]agent.Message{{Role: "user", Content: "建个采集任务"}}, testTools, handler, 8, nil)
	require.NoError(t, err)
	require.True(t, res.Paused)
	require.NotNil(t, res.Pause)
	require.Equal(t, "创建采集任务：cat", res.Pause.Summary)
	require.Equal(t, "call-w", pausedCall.ID)
	require.Equal(t, toolCallCreateCollect, pausedCall.Function.Name)

	// 假 LLM 只收到 1 次请求：写工具未回灌、未继续调用模型
	require.Equal(t, 1, llm.requestCount())
	// 暂停时消息序列停在 assistant(tool_calls)，无 tool 结果
	require.Len(t, res.Messages, 2)
	require.Equal(t, "assistant", res.Messages[1].Role)
	require.Len(t, res.Messages[1].ToolCalls, 1)
}

// ---- 护栏：超 maxRounds 轮强制收尾，不再调用模型 ----

func TestToolLoopForcedFinishAfterMaxRounds(t *testing.T) {
	// 3 轮工具调用脚本，maxRounds=2：第 2 轮执行完即强制收尾，第 3 个脚本不被请求
	step := scriptStep{ToolCalls: []scriptToolCall{
		{ID: "call-r", Name: toolCallListSources, Args: `{}`},
	}}
	llm := newScriptedLLM(t, []scriptStep{step, step, step})
	loop := newToolLoop(t, llm)
	handler := &recordingHandler{results: []string{"r1", "r2"}}

	res, err := loop.RunToolLoop(context.Background(),
		[]agent.Message{{Role: "user", Content: "反复查"}}, testTools, handler.Handle, 2, nil)
	require.NoError(t, err)
	require.False(t, res.Paused)
	require.True(t, res.ForcedFinish)
	require.Equal(t, 2, res.Rounds)
	require.Equal(t, 2, len(handler.recorded()))
	require.Equal(t, 2, llm.requestCount(), "超限后不再调用模型")
	require.Contains(t, res.Text, "上限")
	require.Contains(t, res.Text, "2")
}

// ---- 流式形态：tool_calls 参数分片按 index 聚合 ----

func TestToolLoopStreamSplitToolCallArguments(t *testing.T) {
	// 构造流式假 LLM：arguments 分两个 delta 片到达（第二片只带 index+arguments）
	restArgs := `,"pages":1,"licenses":["by"]}`
	fullArgs := `{"keyword":"cat"` + restArgs
	mux := http.NewServeMux()
	var reqCount int
	mux.HandleFunc("/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		var req scriptedRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		reqCount++
		if reqCount == 1 {
			w.Header().Set("Content-Type", "text/event-stream")
			flusher := w.(http.Flusher)
			fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call-s\",\"type\":\"function\",\"function\":{\"name\":%q,\"arguments\":%q}}]}}]}\n\n",
				toolCallCreateCollect, `{"keyword":"cat"`)
			flusher.Flush()
			fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":%q}}]}}]}\n\n", restArgs)
			flusher.Flush()
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		// 第二次：纯文本收尾
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"好的\"}}]}\n\ndata: [DONE]\n\n")
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	conf := &config.CollectorManager{}
	conf.Agent = config.AgentConfig{
		Primary:  config.AgentEndpoint{BaseURL: server.URL, APIKey: "sk-test", Model: "fake-model"},
		Fallback: config.AgentEndpoint{BaseURL: server.URL, APIKey: "sk-test", Model: "fake-model"},
	}
	loop := agent.NewLoop(conf) // AgentStreamDelta 默认 true → 流式

	// 读工具直通：拿到分片聚合后的完整参数
	handler := &recordingHandler{results: []string{`{"ok":true}`}}
	tools := []agent.ToolDef{{Type: "function", Function: agent.ToolDefFunc{
		Name: toolCallCreateCollect, Parameters: json.RawMessage(`{"type":"object"}`),
	}}}
	res, err := loop.RunToolLoop(context.Background(),
		[]agent.Message{{Role: "user", Content: "go"}}, tools, handler.Handle, 8, nil)
	require.NoError(t, err)
	require.Equal(t, 1, len(handler.recorded()))
	require.Equal(t, toolCallCreateCollect, handler.recorded()[0].Function.Name)
	require.Equal(t, fullArgs, handler.recorded()[0].Function.Arguments)
	require.Equal(t, "好的", res.Text)
}
