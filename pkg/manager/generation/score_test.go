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
