/**
 * @Time: 2026/12/11 15:10
 * @Author: jzechen
 * @File: generation_test.go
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

// fakeOpenAI 按 OpenAI 兼容协议响应 /chat/completions 与 /images/generations，
// 并记录请求体供断言（缝隙 B：验证客户端按 profile 构造正确请求、解析正确响应）。
type fakeOpenAI struct {
	server       *httptest.Server
	captionReqs  []map[string]interface{}
	generateReqs []map[string]interface{}
	authHdrs     []string
	failStatus   int // >0 时所有端点返回该状态码，模拟故障
}

func newFakeOpenAI(t *testing.T) *fakeOpenAI {
	t.Helper()
	f := &fakeOpenAI{}
	mux := http.NewServeMux()

	// Chat Completions：视觉模型生成 Caption
	mux.HandleFunc("/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		if f.failStatus > 0 {
			http.Error(w, "injected failure", f.failStatus)
			return
		}
		var body map[string]interface{}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		f.captionReqs = append(f.captionReqs, body)
		f.authHdrs = append(f.authHdrs, r.Header.Get("Authorization"))

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"id":     "chatcmpl-test",
			"object": "chat.completion",
			"choices": []map[string]interface{}{
				{
					"index":         0,
					"finish_reason": "stop",
					"message": map[string]interface{}{
						"role":    "assistant",
						"content": "A watercolor painting of a dog in a sunny meadow.",
					},
				},
			},
		})
	})

	// Images：文生图（b64_json 响应）
	mux.HandleFunc("/images/generations", func(w http.ResponseWriter, r *http.Request) {
		if f.failStatus > 0 {
			http.Error(w, "injected failure", f.failStatus)
			return
		}
		var body map[string]interface{}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		f.generateReqs = append(f.generateReqs, body)
		f.authHdrs = append(f.authHdrs, r.Header.Get("Authorization"))

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"created": 1700000000,
			"data": []map[string]interface{}{
				{"b64_json": base64.StdEncoding.EncodeToString(fakePNG)},
			},
		})
	})

	// 供 URL 模式响应下载的固定图片
	mux.HandleFunc("/fixed-image.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(fakePNG)
	})

	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

// fakePNG 1x1 像素 PNG，作为假生成结果。
var fakePNG = []byte{
	0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d,
	0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4, 0x89, 0x00, 0x00, 0x00,
	0x0d, 0x49, 0x44, 0x41, 0x54, 0x78, 0x9c, 0x62, 0x00, 0x01, 0x00, 0x00,
	0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00, 0x00, 0x00, 0x00, 0x49,
	0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82,
}

func (f *fakeOpenAI) profile() generation.ProviderProfile {
	return generation.ProviderProfile{
		Name:    "fake",
		BaseURL: f.server.URL,
		APIKey:  "sk-test",
		Model:   "fake-model",
	}
}

func (f *fakeOpenAI) captionBodies() []map[string]interface{} { return f.captionReqs }
func (f *fakeOpenAI) generateBodies() []map[string]interface{} {
	return f.generateReqs
}

func (f *fakeOpenAI) authorizations() []string { return f.authHdrs }

// TestCaption 按视觉理解 profile 调用 chat/completions，携带图片 URL 与提示词，
// 解析出特征描述文本。
func TestCaption(t *testing.T) {
	fake := newFakeOpenAI(t)
	client := generation.NewClient(fake.profile())

	text, err := client.Caption(context.Background(), &generation.CaptionRequest{
		ImageURL: "https://live.staticflickr.com/example.jpg",
		Prompt:   "请描述这张图片的主体、构图、风格与色调",
	})
	require.NoError(t, err)
	require.Equal(t, "A watercolor painting of a dog in a sunny meadow.", text)

	bodies := fake.captionBodies()
	require.Len(t, bodies, 1)
	require.Equal(t, "fake-model", bodies[0]["model"])
	messages := bodies[0]["messages"].([]interface{})
	require.Len(t, messages, 1)
	msg := messages[0].(map[string]interface{})
	require.Equal(t, "user", msg["role"])
	content := msg["content"].([]interface{})
	require.Len(t, content, 2)

	textPart := content[0].(map[string]interface{})
	require.Equal(t, "text", textPart["type"])
	require.Equal(t, "请描述这张图片的主体、构图、风格与色调", textPart["text"])

	imagePart := content[1].(map[string]interface{})
	require.Equal(t, "image_url", imagePart["type"])
	imageURL := imagePart["image_url"].(map[string]interface{})
	require.Equal(t, "https://live.staticflickr.com/example.jpg", imageURL["url"])

	require.Equal(t, []string{"Bearer sk-test"}, fake.authorizations())
}

// TestCaptionAudio 音频型 caption（#80，#66 真机核对修正）：音频字节以
// input_audio 内容块（data URI 内嵌 base64 + format 容器标记）随
// chat/completions 下发，不携带 image_url。DashScope omni 真机拒收裸
// base64（400 "The provided URL does not appear to be valid"），data URI
// 才被接受。
func TestCaptionAudio(t *testing.T) {
	fake := newFakeOpenAI(t)
	client := generation.NewClient(fake.profile())

	audio := []byte("RIFF0000WAVEfake-audio-bytes")
	text, err := client.Caption(context.Background(), &generation.CaptionRequest{
		AudioData:   audio,
		AudioFormat: "wav",
		Prompt:      "请描述这段音频的主体、风格与情绪",
	})
	require.NoError(t, err)
	require.Equal(t, "A watercolor painting of a dog in a sunny meadow.", text)

	bodies := fake.captionBodies()
	require.Len(t, bodies, 1)
	messages := bodies[0]["messages"].([]interface{})
	msg := messages[0].(map[string]interface{})
	content := msg["content"].([]interface{})
	require.Len(t, content, 2)

	textPart := content[0].(map[string]interface{})
	require.Equal(t, "text", textPart["type"])
	require.Equal(t, "请描述这段音频的主体、风格与情绪", textPart["text"])

	audioPart := content[1].(map[string]interface{})
	require.Equal(t, "input_audio", audioPart["type"])
	inputAudio := audioPart["input_audio"].(map[string]interface{})
	require.Equal(t, "data:audio/wav;base64,"+base64.StdEncoding.EncodeToString(audio), inputAudio["data"], "data URI 内嵌（#66 真机核对形态）")
	require.Equal(t, "wav", inputAudio["format"])
}

// TestCaptionVideo 视频型 caption（#74）：视频字节以 video_url 内容块
// （data URI 内嵌 base64）随 chat/completions 下发，不携带 image_url/input_audio。
func TestCaptionVideo(t *testing.T) {
	fake := newFakeOpenAI(t)
	client := generation.NewClient(fake.profile())

	video := []byte("fake-mp4-bytes")
	text, err := client.Caption(context.Background(), &generation.CaptionRequest{
		VideoData:   video,
		VideoFormat: "mp4",
		Prompt:      "请描述这段视频的主体、运镜与氛围",
	})
	require.NoError(t, err)
	require.Equal(t, "A watercolor painting of a dog in a sunny meadow.", text)

	bodies := fake.captionBodies()
	require.Len(t, bodies, 1)
	messages := bodies[0]["messages"].([]interface{})
	msg := messages[0].(map[string]interface{})
	content := msg["content"].([]interface{})
	require.Len(t, content, 2)

	textPart := content[0].(map[string]interface{})
	require.Equal(t, "text", textPart["type"])
	require.Equal(t, "请描述这段视频的主体、运镜与氛围", textPart["text"])

	videoPart := content[1].(map[string]interface{})
	require.Equal(t, "video_url", videoPart["type"], "provider 扩展内容块，OpenAI 规范外的键")
	videoURL := videoPart["video_url"].(map[string]interface{})
	require.Equal(t, "data:video/mp4;base64,"+base64.StdEncoding.EncodeToString(video), videoURL["url"])
}

// TestCaptionImageData 图像型 caption 字节内嵌（#66）：图像字节以 image_url
// 内容块（data URI 内嵌 base64）随 chat/completions 下发，不依赖外部 URL
// 可达性（Openverse/Flickr 类 CDN chunked 无 Content-Length，云端模型 URL
// 回源被拒收，#66 真机实测）。
func TestCaptionImageData(t *testing.T) {
	fake := newFakeOpenAI(t)
	client := generation.NewClient(fake.profile())

	image := []byte("fake-jpeg-bytes")
	text, err := client.Caption(context.Background(), &generation.CaptionRequest{
		ImageData:   image,
		ImageFormat: "jpeg",
		Prompt:      "请描述这张图片的主体、构图、风格与色调",
	})
	require.NoError(t, err)
	require.Equal(t, "A watercolor painting of a dog in a sunny meadow.", text)

	bodies := fake.captionBodies()
	require.Len(t, bodies, 1)
	messages := bodies[0]["messages"].([]interface{})
	msg := messages[0].(map[string]interface{})
	content := msg["content"].([]interface{})
	require.Len(t, content, 2)

	textPart := content[0].(map[string]interface{})
	require.Equal(t, "text", textPart["type"])
	require.Equal(t, "请描述这张图片的主体、构图、风格与色调", textPart["text"])

	imagePart := content[1].(map[string]interface{})
	require.Equal(t, "image_url", imagePart["type"])
	imageURL := imagePart["image_url"].(map[string]interface{})
	require.Equal(t, "data:image/jpeg;base64,"+base64.StdEncoding.EncodeToString(image), imageURL["url"])
}

// TestCaptionImagePayloadTooLarge 图像字节内嵌超 provider 载荷上限时客户端
// 即报错，不发请求（#66）。
func TestCaptionImagePayloadTooLarge(t *testing.T) {
	fake := newFakeOpenAI(t)
	client := generation.NewClient(fake.profile())

	huge := make([]byte, generation.MaxCaptionImageRaw+1)
	_, err := client.Caption(context.Background(), &generation.CaptionRequest{
		ImageData:   huge,
		ImageFormat: "jpeg",
		Prompt:      "p",
	})
	require.ErrorContains(t, err, "image payload exceeds provider limit")
	require.Empty(t, fake.captionBodies(), "被拒绝的请求不应到达 provider")
}

// TestCaptionInputValidation 请求形状校验（#80）：图像与音频混给、两者都缺
// 都是调用方错误，直接报错不发请求。
func TestCaptionInputValidation(t *testing.T) {
	fake := newFakeOpenAI(t)
	client := generation.NewClient(fake.profile())

	_, err := client.Caption(context.Background(), &generation.CaptionRequest{
		ImageURL:  "https://x/y.jpg",
		AudioData: []byte("audio"),
		Prompt:    "p",
	})
	require.ErrorContains(t, err, "either ImageData/ImageURL, AudioData or VideoData")

	_, err = client.Caption(context.Background(), &generation.CaptionRequest{Prompt: "p"})
	require.ErrorContains(t, err, "requires ImageURL, AudioData or VideoData")

	_, err = client.Caption(context.Background(), &generation.CaptionRequest{
		ImageData: []byte("img"),
		AudioData: []byte("audio"),
		Prompt:    "p",
	})
	require.ErrorContains(t, err, "either ImageData/ImageURL, AudioData or VideoData")

	require.Empty(t, fake.captionBodies(), "被拒绝的请求不应到达 provider")
}

// TestCaptionAudioTooLarge 音频 base64 载荷超过 provider 10MB 上限时客户端
// 即报错（超限音频在触发侧就应被拒，不留到异步任务里报含糊的 provider 错误）。
func TestCaptionAudioTooLarge(t *testing.T) {
	fake := newFakeOpenAI(t)
	client := generation.NewClient(fake.profile())

	// base64 长度 ≈ 4/3 原始长度；8 MiB 原始字节编码后 > 10 MiB
	_, err := client.Caption(context.Background(), &generation.CaptionRequest{
		AudioData:   make([]byte, 8<<20),
		AudioFormat: "wav",
		Prompt:      "p",
	})
	require.ErrorContains(t, err, "exceeds provider limit")
}

// TestGenerateImages 文生图按 profile 构造请求（model/prompt/seed），解析
// b64_json 响应为图片字节。
func TestGenerateImages(t *testing.T) {
	fake := newFakeOpenAI(t)
	client := generation.NewClient(fake.profile())

	img, err := client.GenerateImage(context.Background(), &generation.GenerateRequest{
		Prompt: "A watercolor painting of a dog in a sunny meadow.",
		Seed:   42,
		Size:   "1024x1024",
	})
	require.NoError(t, err)
	require.Equal(t, fakePNG, img.Data)
	require.Equal(t, int64(42), img.Seed)

	bodies := fake.generateBodies()
	require.Len(t, bodies, 1)
	require.Equal(t, "fake-model", bodies[0]["model"])
	require.Equal(t, "A watercolor painting of a dog in a sunny meadow.", bodies[0]["prompt"])
	require.Equal(t, float64(42), bodies[0]["seed"])
	require.Equal(t, "1024x1024", bodies[0]["size"])

	require.Equal(t, []string{"Bearer sk-test"}, fake.authorizations())
}

// TestGenerateImagesURLResponse 生成服务返回 url 而非 b64_json 时，客户端下载图片字节。
func TestGenerateImagesURLResponse(t *testing.T) {
	fake := newFakeOpenAI(t)
	// 用返回 url 的假服务端替换 images 端点
	fake.server.Config.Handler = http.NewServeMux()
	fake.server.Config.Handler.(*http.ServeMux).HandleFunc("/images/generations", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"data": []map[string]interface{}{
				{"url": fake.server.URL + "/fixed-image.png"},
			},
		})
	})
	fake.server.Config.Handler.(*http.ServeMux).HandleFunc("/fixed-image.png", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(fakePNG)
	})

	client := generation.NewClient(fake.profile())
	img, err := client.GenerateImage(context.Background(), &generation.GenerateRequest{Prompt: "p", Seed: 1})
	require.NoError(t, err)
	require.Equal(t, fakePNG, img.Data)
}

// TestProviderErrors 生成服务返回非 2xx 时报错并包含状态码与响应体。
func TestProviderErrors(t *testing.T) {
	fake := newFakeOpenAI(t)
	fake.failStatus = http.StatusInternalServerError
	client := generation.NewClient(fake.profile())

	_, err := client.Caption(context.Background(), &generation.CaptionRequest{ImageURL: "http://x/y.jpg", Prompt: "p"})
	require.ErrorContains(t, err, "500")

	_, err = client.GenerateImage(context.Background(), &generation.GenerateRequest{Prompt: "p", Seed: 1})
	require.ErrorContains(t, err, "500")
}
