// @Time: 2026/12/16
// @Author: jzechen
// @File: main.go
// @Software: toresa devllm

// devllm：AI 助手真机冒烟用的假 LLM 端点（OpenAI 兼容 Chat Completions，脚本化两轮）。
//
// 用法：go run ./cmd/devllm [-addr 127.0.0.1:9311]
//
// 冒烟剧本（两轮）：
//   - 第 1 轮（messages 中无 role=tool）：流式返回一句确认前文案，随后流式发出
//     一个 create_collect_task 工具调用（参数为合法最小 JSON，最小必填集只有
//     keyword，取用户首条消息文本）——管理端把 agent 端点指到本服务后，业务端
//     发消息应先收到 pending_confirm 确认卡。
//   - 第 2 轮（检测到 role=tool 的工具结果）：流式返回纯文本收尾「采集任务已创建」。
//
// 工具调用参数按 index 分片流式下发，与 openai-go v3 流式聚合（ADK openaimodel
// 走的路径）兼容；实现后的聚合验证见 docs/development.md「AI 助手真机冒烟」。
//
// 本命令是纯开发工具，不进任何生产部署路径（PR #110 Merge Danger 提到的
// 「真机冒烟 fixture」项）。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
)

// 冒烟剧本常量：与 services/agent/tools.go 的工具面对齐
const (
	toolCreateCollect = "create_collect_task" // ToolCreateCollect
	toolCallID        = "call_devllm_001"
	// 确认前文案（第 1 轮 content）
	round1Text = "好的，收到。我将按你的要求创建一个源素材采集任务，请在确认卡上确认后执行。"
	// 收尾文案（第 2 轮，检测到工具结果后）
	round2Text = "采集任务已创建，稍后可在素材库查看采集产出。"
	// keyword 上限与工具 Schema 的 maxLength 一致
	keywordMaxRunes = 200
)

// chatMessage 请求消息（content 可能是 string 或分段数组，仅取文本做剧本判断）
type chatMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

type chatRequest struct {
	Model    string        `json:"model"`
	Stream   bool          `json:"stream"`
	Messages []chatMessage `json:"messages"`
}

// ---- 流式 chunk 形状（OpenAI 兼容 Chat Completions chunk）----

type sseChunk struct {
	ID      string      `json:"id"`
	Object  string      `json:"object"`
	Created int64       `json:"created"`
	Model   string      `json:"model"`
	Choices []sseChoice `json:"choices"`
	Usage   *sseUsage   `json:"usage,omitempty"`
}

type sseChoice struct {
	Index        int      `json:"index"`
	Delta        sseDelta `json:"delta"`
	FinishReason *string  `json:"finish_reason"`
}

type sseDelta struct {
	Role      string         `json:"role,omitempty"`
	Content   string         `json:"content,omitempty"`
	ToolCalls []sseToolDelta `json:"tool_calls,omitempty"`
}

type sseToolDelta struct {
	Index    int        `json:"index"`
	ID       string     `json:"id,omitempty"`
	Type     string     `json:"type,omitempty"`
	Function *sseToolFn `json:"function,omitempty"`
}

type sseToolFn struct {
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
}

type sseUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// ---- 阻塞（stream=false）响应形状 ----

type chatResponse struct {
	ID      string           `json:"id"`
	Object  string           `json:"object"`
	Created int64            `json:"created"`
	Model   string           `json:"model"`
	Choices []chatRespChoice `json:"choices"`
	Usage   sseUsage         `json:"usage"`
}

type chatRespChoice struct {
	Index        int             `json:"index"`
	Message      chatRespMessage `json:"message"`
	FinishReason string          `json:"finish_reason"`
}

type chatRespMessage struct {
	Role      string             `json:"role"`
	Content   string             `json:"content"`
	ToolCalls []chatRespToolCall `json:"tool_calls,omitempty"`
}

type chatRespToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// textOf 尽力从消息 content（string 或分段数组）提取纯文本。
func textOf(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var parts []struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parts); err == nil {
		texts := make([]string, 0, len(parts))
		for _, p := range parts {
			if p.Text != "" {
				texts = append(texts, p.Text)
			}
		}
		return strings.Join(texts, " ")
	}
	return ""
}

// keywordOf 用户首条消息文本（截到工具 Schema 的 maxLength），空则给个占位词。
func keywordOf(req *chatRequest) string {
	for _, m := range req.Messages {
		if m.Role != "user" {
			continue
		}
		kw := strings.TrimSpace(textOf(m.Content))
		if kw == "" {
			continue
		}
		runes := []rune(kw)
		if len(runes) > keywordMaxRunes {
			kw = string(runes[:keywordMaxRunes])
		}
		return kw
	}
	return "晚霞"
}

// isRound2 检测到工具结果（role=tool）即进入第 2 轮收尾。
func isRound2(req *chatRequest) bool {
	for _, m := range req.Messages {
		if m.Role == "tool" {
			return true
		}
	}
	return false
}

// newChunk 构造一个流式 chunk（choices 恒为数组，不出 null）。
func newChunk(id, model string, choices []sseChoice, usage *sseUsage) sseChunk {
	if choices == nil {
		choices = []sseChoice{}
	}
	return sseChunk{
		ID:      id,
		Object:  "chat.completion.chunk",
		Created: time.Now().Unix(),
		Model:   model,
		Choices: choices,
		Usage:   usage,
	}
}

// writeSSE 写一个 data: {...}\n\n 事件并立即 flush（写不出即断开，静默退出）。
func writeSSE(w http.ResponseWriter, flusher http.Flusher, v any) bool {
	data, err := json.Marshal(v)
	if err != nil {
		return false
	}
	if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
		return false
	}
	flusher.Flush()
	return true
}

// streamScript 按剧本分片下发：content 分片 → （可选）tool_call 参数分片 →
// finish_reason → usage 空 choices 收尾 → [DONE]。keyword 非空表示第 1 轮，
// 发出 create_collect_task 调用（参数 {"keyword":<keyword>}）；空表示第 2 轮
// 纯文本收尾。分片间小睡，让真机冒烟能看到真实的渐进流式。
func streamScript(w http.ResponseWriter, flusher http.Flusher, id, model, text, keyword string) bool {
	// 文本分片（按 rune 均分三段，避免拆坏多字节字符）
	runes := []rune(text)
	third := (len(runes) + 2) / 3
	shards := []string{string(runes[:third]), string(runes[third : 2*third]), string(runes[2*third:])}
	for i, s := range shards {
		if s == "" {
			continue
		}
		delta := sseDelta{Content: s}
		if i == 0 {
			delta.Role = "assistant"
		}
		chunk := newChunk(id, model, []sseChoice{{Index: 0, Delta: delta}}, nil)
		if !writeSSE(w, flusher, chunk) {
			return false
		}
		time.Sleep(20 * time.Millisecond)
	}
	if keyword != "" {
		// tool_call 首片带 id/type/name，随后参数按 index 分片——
		// 与 openai-go v3 聚合器兼容的标准形态
		first := sseToolDelta{Index: 0, ID: toolCallID, Type: "function",
			Function: &sseToolFn{Name: toolCreateCollect}}
		if !writeSSE(w, flusher, newChunk(id, model, []sseChoice{{Index: 0,
			Delta: sseDelta{ToolCalls: []sseToolDelta{first}}}}, nil)) {
			return false
		}
		// 参数分片：前缀 + 关键字值（JSON 字符串字面量）+ 收尾，拼接即完整合法 JSON
		argShards := []string{`{"keyword":`, quoteJSON(keyword), `}`}
		for _, shard := range argShards {
			chunk := newChunk(id, model, []sseChoice{{Index: 0,
				Delta: sseDelta{ToolCalls: []sseToolDelta{{Index: 0,
					Function: &sseToolFn{Arguments: shard}}}}}}, nil)
			if !writeSSE(w, flusher, chunk) {
				return false
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	finish := "stop"
	if keyword != "" {
		finish = "tool_calls"
	}
	if !writeSSE(w, flusher, newChunk(id, model, []sseChoice{{Index: 0,
		Delta: sseDelta{}, FinishReason: &finish}}, nil)) {
		return false
	}
	// 收尾 usage（ADK 请求 StreamOptions.IncludeUsage，空 choices 的 usage chunk）
	if !writeSSE(w, flusher, newChunk(id, model, nil, &sseUsage{
		PromptTokens: 10, CompletionTokens: 8, TotalTokens: 18})) {
		return false
	}
	_, err := fmt.Fprint(w, "data: [DONE]\n\n")
	if err == nil {
		flusher.Flush()
	}
	return err == nil
}

// quoteJSON 把字符串编码为 JSON 字符串字面量（含两侧引号）。
func quoteJSON(s string) string {
	data, err := json.Marshal(s)
	if err != nil {
		return `""`
	}
	return string(data)
}

func handleChatCompletions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req chatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad request body: "+err.Error(), http.StatusBadRequest)
		return
	}
	round := 1
	if isRound2(&req) {
		round = 2
	}
	log.Printf("chat/completions round=%d stream=%v model=%q messages=%d",
		round, req.Stream, req.Model, len(req.Messages))

	id := fmt.Sprintf("chatcmpl-devllm-%d", time.Now().UnixNano())
	model := req.Model
	if model == "" {
		model = "devllm"
	}

	if round == 1 {
		kw := keywordOf(&req)
		if !req.Stream {
			writeBlocking(w, id, model, round1Text, `{"keyword":`+quoteJSON(kw)+`}`, "tool_calls")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		flusher := w.(http.Flusher)
		flusher.Flush()
		streamScript(w, flusher, id, model, round1Text, kw)
		return
	}

	// 第 2 轮：纯文本收尾
	if !req.Stream {
		writeBlocking(w, id, model, round2Text, "", "stop")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flusher := w.(http.Flusher)
	flusher.Flush()
	streamScript(w, flusher, id, model, round2Text, "")
}

// writeBlocking stream=false 的阻塞响应（便于 curl 直接核对话术）。
func writeBlocking(w http.ResponseWriter, id, model, text, toolArgs, finish string) {
	msg := chatRespMessage{Role: "assistant", Content: text}
	if toolArgs != "" {
		var tc chatRespToolCall
		tc.ID = toolCallID
		tc.Type = "function"
		tc.Function.Name = toolCreateCollect
		tc.Function.Arguments = toolArgs
		msg.ToolCalls = []chatRespToolCall{tc}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(chatResponse{
		ID: id, Object: "chat.completion", Created: time.Now().Unix(), Model: model,
		Choices: []chatRespChoice{{Index: 0, Message: msg, FinishReason: finish}},
		Usage:   sseUsage{PromptTokens: 10, CompletionTokens: 8, TotalTokens: 18},
	})
}

func main() {
	addr := flag.String("addr", "127.0.0.1:9311", "监听地址")
	flag.Parse()

	mux := http.NewServeMux()
	mux.HandleFunc("/v1/chat/completions", handleChatCompletions)
	mux.HandleFunc("/v1/models", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "list",
			"data":   []any{map[string]any{"id": "devllm", "object": "model"}},
		})
	})
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})

	log.Printf("devllm 假 LLM 端点启动：http://%s/v1（剧本：第 1 轮 create_collect_task 确认卡 → 第 2 轮收尾）", *addr)
	if err := http.ListenAndServe(*addr, mux); err != nil {
		log.Fatalf("devllm 退出：%v", err)
	}
}
