/**
 * @Time: 2026/12/11 20:30
 * @Author: jzechen
 * @File: score_test.go
 * @Software: GoLand toresa
 */

package generation_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jzechen/toresa/pkg/manager/generation"
	"github.com/stretchr/testify/require"
)

// TestScoreOpenAICompatible score 类 profile 走 OpenAI 兼容协议：以 chat/completions
// 携带图片请求美学评分，从回复中解析出分数。
func TestScoreOpenAICompatible(t *testing.T) {
	fake := newFakeOpenAI(t)
	fake.server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/chat/completions", r.URL.Path)
		require.Equal(t, "Bearer sk-test", r.Header.Get("Authorization"))

		var body map[string]interface{}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		require.Equal(t, "aesthetic-model", body["model"])

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"choices": []map[string]interface{}{
				{"message": map[string]interface{}{"role": "assistant", "content": "6.5"}},
			},
		})
	})

	client := generation.NewClient(generation.ProviderProfile{
		Name: "aesthetic", Type: "score",
		BaseURL: fake.server.URL, APIKey: "sk-test", Model: "aesthetic-model",
	})
	rsp, err := client.Score(context.Background(), &generation.ScoreRequest{
		ImageData: fakePNG,
	})
	require.NoError(t, err)
	require.InDelta(t, 6.5, rsp.Score, 1e-9)
}

// TestScoreVideoOpenAICompatible 视频初筛评分（#74）：视频字节以 video_url
// 内容块（data URI 内嵌 base64）随 chat/completions 下发，解析出分数。
func TestScoreVideoOpenAICompatible(t *testing.T) {
	fake := newFakeOpenAI(t)
	fake.server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/chat/completions", r.URL.Path)
		require.Equal(t, "Bearer sk-test", r.Header.Get("Authorization"))

		var body map[string]interface{}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		messages := body["messages"].([]interface{})
		content := messages[0].(map[string]interface{})["content"].([]interface{})
		require.Len(t, content, 2)
		videoPart := content[1].(map[string]interface{})
		require.Equal(t, "video_url", videoPart["type"], "provider 扩展内容块，OpenAI 规范外的键")
		videoURL := videoPart["video_url"].(map[string]interface{})
		require.Equal(t, "data:video/mp4;base64,"+base64.StdEncoding.EncodeToString(fakeVideoBytes), videoURL["url"])

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"choices": []map[string]interface{}{
				{"message": map[string]interface{}{"role": "assistant", "content": "7.5"}},
			},
		})
	})

	client := generation.NewClient(generation.ProviderProfile{
		Name: "vl-score", Type: "score",
		BaseURL: fake.server.URL, APIKey: "sk-test", Model: "vl-model",
	})
	rsp, err := client.Score(context.Background(), &generation.ScoreRequest{
		VideoData:   fakeVideoBytes,
		VideoFormat: "mp4",
	})
	require.NoError(t, err)
	require.InDelta(t, 7.5, rsp.Score, 1e-9)
}

// fakeVideoBytes 假视频字节，作为视频型请求载荷。
var fakeVideoBytes = []byte("fake-mp4-bytes")

// TestScoreAdapter 评分模型不走 OpenAI 协议时按 Adapter 接入（ADR-0002）：
// Adapter 从同一套 profile 配置读参数（baseURL/apiKey/model），
// 以非标 JSON 协议请求评分。
func TestScoreAdapter(t *testing.T) {
	var gotPath, gotAuth string
	var gotBody map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		require.NoError(t, json.NewDecoder(r.Body).Decode(&gotBody))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"score": 5.5})
	}))
	defer server.Close()

	adapter := generation.NewScoreAdapter(generation.ProviderProfile{
		Name: "laion-local", Type: "score",
		BaseURL: server.URL, APIKey: "sk-local", Model: "aesthetic-predictor-v2",
	})
	var _ generation.Scorer = adapter

	rsp, err := adapter.Score(context.Background(), &generation.ScoreRequest{
		ImageData: fakePNG,
	})
	require.NoError(t, err)
	require.InDelta(t, 5.5, rsp.Score, 1e-9)

	// 非标协议：POST {baseURL}/score，请求体携带模型名与 base64 图片
	require.Equal(t, "/score", gotPath)
	require.Equal(t, "Bearer sk-local", gotAuth)
	require.Equal(t, "aesthetic-predictor-v2", gotBody["model"])
	imageB64, ok := gotBody["image"].(string)
	require.True(t, ok, "adapter request should carry the image")
	decoded, err := base64.StdEncoding.DecodeString(imageB64)
	require.NoError(t, err)
	require.Equal(t, fakePNG, decoded)
}

// TestScoreMissingImage 未提供图片时评分请求直接报错。
func TestScoreMissingImage(t *testing.T) {
	fake := newFakeOpenAI(t)
	client := generation.NewClient(generation.ProviderProfile{
		Name: "aesthetic", Type: "score", BaseURL: fake.server.URL, Model: "m",
	})
	_, err := client.Score(context.Background(), &generation.ScoreRequest{})
	require.Error(t, err)

	adapter := generation.NewScoreAdapter(generation.ProviderProfile{BaseURL: fake.server.URL})
	_, err = adapter.Score(context.Background(), &generation.ScoreRequest{})
	require.Error(t, err)
}

// fakeAudioPCM 测试音频字节：仅断言请求回放，不要求可解码。
var fakeAudioPCM = []byte("RIFF0000WAVEfmt fake-audio-pcm-bytes")

// TestScoreAudioOpenAICompatible 音频初筛评分（#84）：AudioData 走 input_audio
// 内容块（裸 base64 + 容器格式标记），与音频 caption 同款模型形态，
// 同样受 base64 载荷上限约束。
func TestScoreAudioOpenAICompatible(t *testing.T) {
	fake := newFakeOpenAI(t)
	var gotContent []interface{}
	fake.server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/chat/completions", r.URL.Path)
		var body map[string]interface{}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		gotContent = body["messages"].([]interface{})[0].(map[string]interface{})["content"].([]interface{})

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"choices": []map[string]interface{}{
				{"message": map[string]interface{}{"role": "assistant", "content": "评分：7.2 分"}},
			},
		})
	})

	client := generation.NewClient(generation.ProviderProfile{
		Name: "audio-score", Type: "score",
		BaseURL: fake.server.URL, APIKey: "sk-test", Model: "qwen3.8-omni-flash",
	})
	rsp, err := client.Score(context.Background(), &generation.ScoreRequest{
		AudioData:   fakeAudioPCM,
		AudioFormat: "wav",
	})
	require.NoError(t, err)
	require.InDelta(t, 7.2, rsp.Score, 1e-9)

	// 内容块形状：text（音频评分指令）+ input_audio（data URI 内嵌 base64 + format，
	// #66 真机核对：DashScope omni 拒收裸 base64）
	require.Len(t, gotContent, 2)
	text := gotContent[0].(map[string]interface{})
	require.Contains(t, text["text"], "音频")
	audio := gotContent[1].(map[string]interface{})
	require.Equal(t, "input_audio", audio["type"])
	block := audio["input_audio"].(map[string]interface{})
	require.Equal(t, "wav", block["format"])
	require.Equal(t, "data:audio/wav;base64,"+base64.StdEncoding.EncodeToString(fakeAudioPCM), block["data"], "data URI 内嵌（#66 真机核对形态）")
}

// TestScoreAudioPayloadTooLarge 音频载荷超 provider 10MB 上限时客户端即报错，
// 不发出请求。
func TestScoreAudioPayloadTooLarge(t *testing.T) {
	fake := newFakeOpenAI(t)
	called := false
	fake.server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	})

	client := generation.NewClient(generation.ProviderProfile{
		Name: "audio-score", Type: "score", BaseURL: fake.server.URL, Model: "omni",
	})
	_, err := client.Score(context.Background(), &generation.ScoreRequest{
		AudioData: make([]byte, 10<<20), // base64 后必超 10MB
	})
	require.Error(t, err)
	require.False(t, called)
}
