/**
 * @Time: 2026/12/14
 * @Author: jzechen
 * @File: gpt_sovits_test.go
 * @Software: GoLand toresa
 */

package generation_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/jzechen/toresa/pkg/manager/generation"
	"github.com/stretchr/testify/require"
)

// fakeGPTSoVITS GPT-SoVITS api_v2（9880）的最小假服务端：POST /tts 记录请求体
// 并返回音频字节流；可注入失败状态码与 400 错误 JSON（缝隙 B）。
type fakeGPTSoVITS struct {
	mu       sync.Mutex
	server   *httptest.Server
	requests []map[string]interface{} // /tts 请求体
	fail     int                      // >0 时返回该状态码（plain text）
}

func newFakeGPTSoVITS(t *testing.T) *fakeGPTSoVITS {
	t.Helper()
	f := &fakeGPTSoVITS{}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /tts", func(w http.ResponseWriter, r *http.Request) {
		if f.failure() > 0 {
			http.Error(w, "injected tts failure", f.failure())
			return
		}
		var body map[string]interface{}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		f.mu.Lock()
		f.requests = append(f.requests, body)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write(fakeWAVBytes)
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeGPTSoVITS) failure() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.fail
}

func (f *fakeGPTSoVITS) submitted() []map[string]interface{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]interface{}(nil), f.requests...)
}

// TestGPTSoVITSDispatch NewGenerator 按 adapter 名分发到 GPT-SoVITS 适配器
// （ADR-0002 注册点）；gpt-sovits 常驻服务不参与模态域互斥（ADR-0010）。
func TestGPTSoVITSDispatch(t *testing.T) {
	gen, err := generation.NewGenerator(generation.ProviderProfile{
		Name: "gpt-sovits-local", Adapter: "gpt-sovits", BaseURL: "http://127.0.0.1:9880",
	})
	require.NoError(t, err)
	require.IsType(t, &generation.GPTSoVITSAdapter{}, gen)
	ag, ok := gen.(generation.AudioGenerator)
	require.True(t, ok, "gpt-sovits 必须实现 AudioGenerator 能力接口")
	_ = ag
	_, local := generation.LocalAdapterDomain("gpt-sovits")
	require.False(t, local, "gpt-sovits 常驻，不占模态域槽")
}

// TestGPTSoVITSCloneAudio 语音克隆调用形状（api_v2.py 源码推导）：POST /tts
// JSON 体，text/prompt_text = 转写文本、ref_audio_path 服务端路径、非流式、
// seed 随请求下发、响应音频字节原样返回。
func TestGPTSoVITSCloneAudio(t *testing.T) {
	fake := newFakeGPTSoVITS(t)
	adapter := generation.NewGPTSoVITSAdapter(generation.ProviderProfile{
		Name: "gpt-sovits-local", BaseURL: fake.server.URL, Model: "gpt-sovits-v2pro",
	})
	out, err := adapter.GenerateAudio(context.Background(), &generation.GenerateAudioRequest{
		Prompt:       "先帝创业未半而中道崩殂。",
		Seed:         42,
		RefAudioPath: "D:/toresa/ref-audio/src-1.wav",
	})
	require.NoError(t, err)
	require.Equal(t, fakeWAVBytes, out.Data)
	require.Equal(t, int64(42), out.Seed)
	require.Equal(t, "wav", out.Format)

	submitted := fake.submitted()
	require.Len(t, submitted, 1)
	body := submitted[0]
	require.Equal(t, "先帝创业未半而中道崩殂。", body["text"])
	require.Equal(t, "先帝创业未半而中道崩殂。", body["prompt_text"], "同转写文本：prompt_text 为参考音频转写")
	require.Equal(t, "D:/toresa/ref-audio/src-1.wav", body["ref_audio_path"])
	require.Equal(t, "auto", body["text_lang"])
	require.Equal(t, "auto", body["prompt_lang"])
	require.Equal(t, "wav", body["media_type"])
	require.Equal(t, false, body["streaming_mode"], "非流式：一次性返回完整音频")
	require.Equal(t, float64(42), body["seed"], "seed 随请求下发（可复现）")
}

// TestGPTSoVITSCloneFormat 容器格式随请求 Format 走（限定 api_v2 合法集）。
func TestGPTSoVITSCloneFormat(t *testing.T) {
	fake := newFakeGPTSoVITS(t)
	adapter := generation.NewGPTSoVITSAdapter(generation.ProviderProfile{BaseURL: fake.server.URL})
	out, err := adapter.GenerateAudio(context.Background(), &generation.GenerateAudioRequest{
		Prompt: "hello", RefAudioPath: "/ref/a.mp3", Format: "ogg",
	})
	require.NoError(t, err)
	require.Equal(t, "ogg", out.Format)
	require.Equal(t, "ogg", fake.submitted()[0]["media_type"])

	_, err = adapter.GenerateAudio(context.Background(), &generation.GenerateAudioRequest{
		Prompt: "hi", RefAudioPath: "/ref/a", Format: "raw",
	})
	require.ErrorContains(t, err, "raw")
	require.Len(t, fake.submitted(), 1, "非法 media_type 不发请求")
}

// TestGPTSoVITSCloneValidation 缺转写文本 / 缺参考音频路径：客户端即报错，
// 不发请求（api_v2 对应 400 "text/ref_audio_path is required"，前置更明确）。
func TestGPTSoVITSCloneValidation(t *testing.T) {
	fake := newFakeGPTSoVITS(t)
	adapter := generation.NewGPTSoVITSAdapter(generation.ProviderProfile{BaseURL: fake.server.URL})

	_, err := adapter.GenerateAudio(context.Background(), &generation.GenerateAudioRequest{
		Seed: 1, RefAudioPath: "/ref/a.wav",
	})
	require.ErrorContains(t, err, "transcription text")

	_, err = adapter.GenerateAudio(context.Background(), &generation.GenerateAudioRequest{
		Prompt: "hi", Seed: 1,
	})
	require.ErrorContains(t, err, "RefAudioPath")

	require.Len(t, fake.submitted(), 0)
}

// TestGPTSoVITSErrorResponse api_v2 失败语义：HTTP 400 + {"message",
// "Exception"}，错误信息带回给调用方定位。
func TestGPTSoVITSErrorResponse(t *testing.T) {
	fake := newFakeGPTSoVITS(t)
	adapter := generation.NewGPTSoVITSAdapter(generation.ProviderProfile{
		Name: "gpt-sovits-local", BaseURL: fake.server.URL,
	})
	fake.mu.Lock()
	fake.fail = http.StatusBadRequest
	fake.mu.Unlock()
	// 用注入 400 的 plain-text 假服务（http.Error）验证非 2xx 路径
	_, err := adapter.GenerateAudio(context.Background(), &generation.GenerateAudioRequest{
		Prompt: "hi", RefAudioPath: "/ref/a.wav",
	})
	require.ErrorContains(t, err, "400")
	require.ErrorContains(t, err, "injected tts failure")
}

// TestGPTSoVITSServiceUnavailable 服务未拉起（连接拒绝）即时失败（#62）：
// 不空等超时，错误带原始连接错误。
func TestGPTSoVITSServiceUnavailable(t *testing.T) {
	server := httptest.NewServer(http.NewServeMux())
	baseURL := server.URL
	server.Close() // 立即关闭，端口无监听

	adapter := generation.NewGPTSoVITSAdapter(generation.ProviderProfile{
		Name: "gpt-sovits-local", BaseURL: baseURL,
	})
	_, err := adapter.GenerateAudio(context.Background(), &generation.GenerateAudioRequest{
		Prompt: "hi", RefAudioPath: "/ref/a.wav",
	})
	require.Error(t, err)
	require.ErrorContains(t, err, "connect")
}

// TestGPTSoVITSUnsupportedMutations GPT-SoVITS 只产出克隆语音：Caption/
// GenerateImage 误配即明确报错（触发即拒语义的兜底）。
func TestGPTSoVITSUnsupportedMutations(t *testing.T) {
	adapter := generation.NewGPTSoVITSAdapter(generation.ProviderProfile{Name: "gpt-sovits-local"})
	_, err := adapter.Caption(context.Background(), &generation.CaptionRequest{ImageURL: "https://example.org/a.png"})
	require.ErrorContains(t, err, "gpt-sovits")
	_, err = adapter.GenerateImage(context.Background(), &generation.GenerateRequest{Prompt: "hi"})
	require.ErrorContains(t, err, "gpt-sovits")
}
