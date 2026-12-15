/**
 * @Time: 2026/12/15
 * @Author: jzechen
 * @File: generation_video_test.go
 * @Software: GoLand toresa
 */

package generation_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/jzechen/toresa/pkg/manager/generation"
	"github.com/stretchr/testify/require"
)

// TestCaptionVideoContentBlock 视频 caption（#74）：源视频字节以 video_url
// data URI 内容块内嵌下发（与音频 input_audio 同一「不依赖外部 URL 可达性」
// 取舍），MIME 段携带容器格式、缺省 mp4。
func TestCaptionVideoContentBlock(t *testing.T) {
	fake := newFakeOpenAI(t)
	var gotBody map[string]interface{}
	fake.server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, json.NewDecoder(r.Body).Decode(&gotBody))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"choices": []map[string]interface{}{
				{"message": map[string]interface{}{"role": "assistant", "content": "黄昏海边，浪花翻涌。"}},
			},
		})
	})

	client := generation.NewClient(fake.profile())
	_, err := client.Caption(context.Background(), &generation.CaptionRequest{
		VideoData:   []byte("fake-video-bytes"),
		VideoFormat: "webm",
		Prompt:      "请描述这段视频",
	})
	require.NoError(t, err)

	content := gotBody["messages"].([]interface{})[0].(map[string]interface{})["content"].([]interface{})
	require.Len(t, content, 2)
	require.Equal(t, "text", content[0].(map[string]interface{})["type"])
	videoPart := content[1].(map[string]interface{})
	require.Equal(t, "video_url", videoPart["type"])
	url := videoPart["video_url"].(map[string]interface{})["url"].(string)
	require.Contains(t, url, "data:video/webm;base64,")

	// 互斥：视频与图像混给是调用方错误
	_, err = client.Caption(context.Background(), &generation.CaptionRequest{
		VideoData: []byte("v"), ImageURL: "https://x/y.jpg", Prompt: "p",
	})
	require.ErrorContains(t, err, "not both")
}

// TestScoreVideoContentBlock 视频评分（#74 初筛打分层）与视频 caption 同款
// video_url 形态；三媒体类型互斥。
func TestScoreVideoContentBlock(t *testing.T) {
	fake := newFakeOpenAI(t)
	var gotBody map[string]interface{}
	fake.server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, json.NewDecoder(r.Body).Decode(&gotBody))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"choices": []map[string]interface{}{
				{"message": map[string]interface{}{"role": "assistant", "content": "6.5"}},
			},
		})
	})

	client := generation.NewClient(generation.ProviderProfile{
		Name: "video-score", Type: "score", BaseURL: fake.server.URL, APIKey: "sk-test", Model: "qwen-vl",
	})
	rsp, err := client.Score(context.Background(), &generation.ScoreRequest{
		VideoData:   []byte("fake-video-bytes"),
		VideoFormat: "mp4",
	})
	require.NoError(t, err)
	require.InDelta(t, 6.5, rsp.Score, 1e-9)

	content := gotBody["messages"].([]interface{})[0].(map[string]interface{})["content"].([]interface{})
	require.Equal(t, "text", content[0].(map[string]interface{})["type"])
	videoPart := content[1].(map[string]interface{})
	require.Equal(t, "video_url", videoPart["type"])
	url := videoPart["video_url"].(map[string]interface{})["url"].(string)
	require.Contains(t, url, "data:video/mp4;base64,")

	// 互斥：视频与音频混给是调用方错误
	_, err = client.Score(context.Background(), &generation.ScoreRequest{
		VideoData: []byte("v"), AudioData: []byte("a"),
	})
	require.ErrorContains(t, err, "not both")
}

// TestVideoPayloadTooLarge 视频 base64 载荷超上限时客户端即报错，不发出请求。
func TestVideoPayloadTooLarge(t *testing.T) {
	require.True(t, generation.VideoPayloadTooLarge(make([]byte, generation.MaxCaptionVideoRaw+1)))
	require.False(t, generation.VideoPayloadTooLarge([]byte("small")))
}
