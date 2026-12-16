package adk

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"
)

// 首日验证（票 #105）：ADK 内置 OpenAI 兼容模型（openaimodel，Chat Completions
// API 面）对明文 HTTP 自定义端点的兼容性。
//
// 历史（原 agent/loop.go + openai-go v4，该层已随 #108 退役）：SDK 凭证守卫强制"带凭证请求走 HTTPS"，
// 需自定义 Doer 在守卫下层注入 Authorization（bearerDoer）才能放行明文 HTTP。
// 本验证确认：ADK 依赖的 openai-go v3（v3.69.0 起已回退该守卫，WithUnsafeAllowHTTP
// 成 no-op）+ ADK openaimodel 直接支持带 APIKey 请求明文 HTTP 端点，无需自定义
// Doer，凭证照常以 Authorization: Bearer 头到达端点。

const openaiVerificationKey = "test-key-123"

// newOpenAIFake 起一个最小 OpenAI Chat Completions 假端点（明文 HTTP），
// 返回 (server, 记录到的 Authorization 头)。
func newOpenAIFake(t *testing.T) (*httptest.Server, *authCapture) {
	t.Helper()
	cap := &authCapture{}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		cap.set(r.Header.Get("Authorization"))
		var body struct {
			Stream bool `json:"stream"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		if !body.Stream {
			fmt.Fprint(w, `{"id":"c1","object":"chat.completion","created":1,"model":"fake",`+
				`"choices":[{"index":0,"message":{"role":"assistant","content":"Hello"},"finish_reason":"stop"}],`+
				`"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
			return
		}
		// 流式：两个文本增量 + 收尾 stop + usage + [DONE]
		w.Header().Set("Content-Type", "text/event-stream")
		fl := w.(http.Flusher)
		for _, d := range []string{"Hel", "lo"} {
			fmt.Fprintf(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"content\":%q}}]}\n\n", d)
			fl.Flush()
		}
		fmt.Fprint(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
		fl.Flush()
		fmt.Fprint(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"choices\":[],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":2,\"total_tokens\":3}}\n\n")
		fl.Flush()
		fmt.Fprint(w, "data: [DONE]\n\n")
		fl.Flush()
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, cap
}

type authCapture struct {
	mu   sync.Mutex
	auth string
}

func (c *authCapture) set(v string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.auth = v
}

func (c *authCapture) get() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.auth
}

// 验证 1（基线）：明文 HTTP（httptest 默认 127.0.0.1）+ APIKey，流式与非流式
// 全通，凭证以 Bearer 头到达端点——等价于原 loop 层 bearerDoer（已退役）的放行 + 注入语义，
// 无需自定义 Doer。
func TestADKOpenAIModelPlaintextHTTPLoopback(t *testing.T) {
	srv, cap := newOpenAIFake(t)
	m, err := NewOpenAIModel(OpenAIEndpoint{BaseURL: srv.URL + "/v1", APIKey: openaiVerificationKey, Model: "fake"})
	require.NoError(t, err)
	ctx := context.Background()
	req := &model.LLMRequest{Contents: []*genai.Content{genai.NewContentFromText("hi", genai.RoleUser)}}

	// 非流式
	got := drainLLM(t, m, ctx, req, false)
	require.Nil(t, got.err)
	require.Equal(t, 1, got.finals)
	require.Equal(t, "Bearer "+openaiVerificationKey, cap.get())

	// 流式：增量按到达序转发，最终聚合快照收尾
	cap.set("")
	got = drainLLM(t, m, ctx, req, true)
	require.Nil(t, got.err)
	require.Equal(t, "Hello", got.deltas)
	require.Positive(t, got.finals)
	require.Equal(t, "Bearer "+openaiVerificationKey, cap.get())
}

// 验证 2（守卫路径）：非环回地址的明文 HTTP + APIKey。openai-go v4 的守卫只放行
// 环回，这正是原 loop 层需要 bearerDoer 的原因；本验证直接打非环回明文端点确认 v3
// 下守卫确已回退。环境无非环回 IPv4 时跳过。
func TestADKOpenAIModelPlaintextHTTPNonLoopback(t *testing.T) {
	ip := nonLoopbackIPv4(t)
	if ip == "" {
		t.Skip("no non-loopback IPv4 address available")
	}
	srv, cap := newOpenAIFake(t)
	// 把 httptest 的环回监听换成绑在非环回地址上的等价监听（复用同一 handler）
	ln, err := net.Listen("tcp", net.JoinHostPort(ip, "0"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	go func() { _ = srv.Config.Serve(ln) }()

	m, err := NewOpenAIModel(OpenAIEndpoint{BaseURL: "http://" + ln.Addr().String() + "/v1", APIKey: openaiVerificationKey, Model: "fake"})
	require.NoError(t, err)

	got := drainLLM(t, m, context.Background(), &model.LLMRequest{
		Contents: []*genai.Content{genai.NewContentFromText("hi", genai.RoleUser)},
	}, true)
	require.Nil(t, got.err)
	require.Equal(t, "Hello", got.deltas)
	require.Equal(t, "Bearer "+openaiVerificationKey, cap.get())
}

// nonLoopbackIPv4 返回本机一个非环回 IPv4 地址（无则空串）。
func nonLoopbackIPv4(t *testing.T) string {
	t.Helper()
	addrs, err := net.InterfaceAddrs()
	require.NoError(t, err)
	for _, a := range addrs {
		ipnet, ok := a.(*net.IPNet)
		if !ok || ipnet.IP.To4() == nil || ipnet.IP.IsLoopback() || ipnet.IP.IsLinkLocalUnicast() {
			continue
		}
		return ipnet.IP.String()
	}
	return ""
}

// drainLLM 消费一个 model.LLM 的全部产出。
func drainLLM(t *testing.T, llm model.LLM, ctx context.Context, req *model.LLMRequest, stream bool) drained {
	t.Helper()
	var sb strings.Builder
	out := drained{}
	for resp, err := range llm.GenerateContent(ctx, req, stream) {
		if err != nil {
			out.err = err
			out.deltas = sb.String()
			return out
		}
		out.count++
		if resp.Partial {
			if resp.Content != nil {
				for _, p := range resp.Content.Parts {
					if p != nil && p.Text != "" {
						sb.WriteString(p.Text)
					}
				}
			}
			continue
		}
		out.finals++
	}
	out.deltas = sb.String()
	return out
}

// 空流平价（票 #106）：上游只回 `data: [DONE]`、无任何 chunk 时，原 loop 层
// （agent/loop.go roundStream）返回空文本而非报错（「空流与手写版行为平价」）。
// ADK openaimodel 对无 choices 的快照报 ErrNoChoices——模型层须吸收该错误，
// 产出零内容的完成回合，行为与原 loop 对齐。
func TestADKOpenAIModelEmptyStreamIsEmptyTurn(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: [DONE]\n\n")
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	m, err := NewOpenAIModel(OpenAIEndpoint{BaseURL: srv.URL + "/v1", APIKey: "sk-test", Model: "fake"})
	require.NoError(t, err)

	ctx := context.Background()
	req := &model.LLMRequest{Contents: []*genai.Content{genai.NewContentFromText("hi", genai.RoleUser)}}
	got := drainLLM(t, m, ctx, req, true)
	require.Nil(t, got.err, "空流不应报错")
	require.Equal(t, 1, got.finals, "空流吸收为零内容的完成回合")
	require.Empty(t, got.deltas)
}
