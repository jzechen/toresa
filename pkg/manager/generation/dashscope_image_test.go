/**
 * @Time: 2026/12/11
 * @Author: jzechen
 * @File: dashscope_image_test.go
 * @Software: GoLand toresa
 */

package generation_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jzechen/toresa/pkg/manager/generation"
	"github.com/stretchr/testify/require"
)

// maxProviderBodyTestSize 比 provider 响应/图片读取上限（20 MiB）大 1 字节，
// 用于超限拒绝用例。
const maxProviderBodyTestSize = 20<<20 + 1

// fakeDashscope 按百炼原生 multimodal-generation 协议响应生图请求，并记录
// 请求体供断言（缝隙 B：验证 Adapter 按原生 messages 协议构造请求、解析响应）。
type fakeDashscope struct {
	server      *httptest.Server
	reqs        []map[string]interface{}
	authHdrs    []string
	failStatus  int
	errBody     map[string]interface{} // failStatus > 0 时的响应体（模拟百炼错误结构）
	oversizeRsp bool                   // 生成端点返回超过读取上限的响应体
	oversizeImg bool                   // 临时图片 URL 返回超过下载上限的图片
}

func newFakeDashscope(t *testing.T) *fakeDashscope {
	t.Helper()
	f := &fakeDashscope{}
	mux := http.NewServeMux()

	// 原生生图端点：POST /api/v1/services/aigc/multimodal-generation/generation
	mux.HandleFunc("/api/v1/services/aigc/multimodal-generation/generation", func(w http.ResponseWriter, r *http.Request) {
		if f.failStatus > 0 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(f.failStatus)
			if f.errBody != nil {
				_ = json.NewEncoder(w).Encode(f.errBody)
			} else {
				_, _ = w.Write([]byte("injected failure"))
			}
			return
		}
		var body map[string]interface{}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		f.reqs = append(f.reqs, body)
		f.authHdrs = append(f.authHdrs, r.Header.Get("Authorization"))

		if f.oversizeRsp {
			// 2xx 但响应体超过读取上限（恶意/异常端点）
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(bytes.Repeat([]byte("a"), maxProviderBodyTestSize))
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"request_id": "req-test",
			"output": map[string]interface{}{
				"choices": []map[string]interface{}{
					{
						"finish_reason": "success",
						"message": map[string]interface{}{
							"role": "assistant",
							"content": []map[string]interface{}{
								{"image_url": f.server.URL + "/generated.png"},
							},
						},
					},
				},
			},
			"usage": map[string]interface{}{"image_count": 1},
		})
	})

	// 原生协议只回临时 URL：供下载的固定图片
	mux.HandleFunc("/generated.png", func(w http.ResponseWriter, r *http.Request) {
		if f.oversizeImg {
			// 2xx 但图片超过下载上限（恶意/异常端点）
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(bytes.Repeat([]byte{0x00}, maxProviderBodyTestSize))
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(fakePNG)
	})

	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

// profile 返回 generate 类 profile：adapter 指向 dashscope-image，
// baseURL 为百炼原生协议根地址（非 compatible-mode）。
func (f *fakeDashscope) profile() generation.ProviderProfile {
	return generation.ProviderProfile{
		Name:    "wanx-generate",
		Type:    "generate",
		BaseURL: f.server.URL,
		APIKey:  "sk-test",
		Model:   "z-image-turbo",
		Adapter: "dashscope-image",
	}
}

// TestDashscopeImageGenerate Adapter 按原生 messages 协议构造请求（model/
// input.messages/parameters.seed），解析 image_url 响应并下载图片字节。
func TestDashscopeImageGenerate(t *testing.T) {
	fake := newFakeDashscope(t)
	client, err := generation.NewGenerator(fake.profile())
	require.NoError(t, err)

	img, err := client.GenerateImage(context.Background(), &generation.GenerateRequest{
		Prompt: "A watercolor painting of a dog in a sunny meadow.",
		Seed:   42,
		Size:   "1024x1024",
	})
	require.NoError(t, err)
	require.Equal(t, fakePNG, img.Data)
	require.Equal(t, int64(42), img.Seed)

	require.Len(t, fake.reqs, 1)
	body := fake.reqs[0]
	require.Equal(t, "z-image-turbo", body["model"])

	input := body["input"].(map[string]interface{})
	messages := input["messages"].([]interface{})
	require.Len(t, messages, 1)
	msg := messages[0].(map[string]interface{})
	require.Equal(t, "user", msg["role"])
	content := msg["content"].([]interface{})
	require.Len(t, content, 1)
	require.Equal(t, "A watercolor painting of a dog in a sunny meadow.",
		content[0].(map[string]interface{})["text"])

	// seed 下发到 parameters；size 转为百炼原生「宽*高」格式
	params := body["parameters"].(map[string]interface{})
	require.Equal(t, float64(42), params["seed"])
	require.Equal(t, "1024*1024", params["size"])

	require.Equal(t, []string{"Bearer sk-test"}, fake.authHdrs)
}

// TestDashscopeImageNoSize 未配置尺寸时不给 parameters 携带 size，用服务端默认。
func TestDashscopeImageNoSize(t *testing.T) {
	fake := newFakeDashscope(t)
	client, err := generation.NewGenerator(fake.profile())
	require.NoError(t, err)

	_, err = client.GenerateImage(context.Background(), &generation.GenerateRequest{
		Prompt: "p", Seed: 7,
	})
	require.NoError(t, err)

	params := fake.reqs[0]["parameters"].(map[string]interface{})
	require.Equal(t, float64(7), params["seed"])
	_, has := params["size"]
	require.False(t, has, "size should be omitted when not requested")
}

// TestDashscopeImageErrors 原生服务返回非 2xx 时报错并包含状态码与错误信息。
func TestDashscopeImageErrors(t *testing.T) {
	fake := newFakeDashscope(t)
	fake.failStatus = http.StatusBadRequest
	fake.errBody = map[string]interface{}{
		"code":       "InvalidParameter",
		"message":    "invalid seed",
		"request_id": "req-err",
	}
	client, err := generation.NewGenerator(fake.profile())
	require.NoError(t, err)

	_, err = client.GenerateImage(context.Background(), &generation.GenerateRequest{Prompt: "p", Seed: 1})
	require.ErrorContains(t, err, "400")
	require.ErrorContains(t, err, "InvalidParameter")
}

// TestNewGeneratorDispatch NewGenerator 按 profile.Adapter 分发：未配置走
// OpenAI 兼容主干，未注册的 adapter 名报错（配置问题在构造期即暴露）。
func TestNewGeneratorDispatch(t *testing.T) {
	fake := newFakeDashscope(t)

	// 未注册的 adapter 名：报错且点名 adapter 与 profile
	profile := fake.profile()
	profile.Adapter = "no-such-adapter"
	_, err := generation.NewGenerator(profile)
	require.ErrorContains(t, err, "no-such-adapter")
	require.ErrorContains(t, err, "wanx-generate")

	// 未配 adapter：OpenAI 兼容主干照常工作（用 fakeOpenAI 验证）
	oai := newFakeOpenAI(t)
	mainline := oai.profile()
	mainline.Type = "generate"
	client, err := generation.NewGenerator(mainline)
	require.NoError(t, err)
	img, err := client.GenerateImage(context.Background(), &generation.GenerateRequest{Prompt: "p", Seed: 1})
	require.NoError(t, err)
	require.Equal(t, fakePNG, img.Data)
}

// TestDashscopeImageCaptionUnsupported 生图 Adapter 不承担 caption
// （caption 另配 caption 类 profile 走 OpenAI 兼容主干），误用报错明确。
func TestDashscopeImageCaptionUnsupported(t *testing.T) {
	fake := newFakeDashscope(t)
	client, err := generation.NewGenerator(fake.profile())
	require.NoError(t, err)

	_, err = client.Caption(context.Background(), &generation.CaptionRequest{ImageURL: "http://x/y.jpg", Prompt: "p"})
	require.ErrorContains(t, err, "dashscope-image")
}

// TestDashscopeImageResponseOverLimit 生成响应体超过读取上限：报错，
// 不做无界 ReadAll（防恶意/异常端点打爆内存）。
func TestDashscopeImageResponseOverLimit(t *testing.T) {
	fake := newFakeDashscope(t)
	fake.oversizeRsp = true
	client, err := generation.NewGenerator(fake.profile())
	require.NoError(t, err)

	_, err = client.GenerateImage(context.Background(), &generation.GenerateRequest{Prompt: "p", Seed: 1})
	require.ErrorContains(t, err, "exceeds")
}

// TestDashscopeImageDownloadOverLimit 临时图片超过下载上限：报错，
// 不做无界 ReadAll。
func TestDashscopeImageDownloadOverLimit(t *testing.T) {
	fake := newFakeDashscope(t)
	fake.oversizeImg = true
	client, err := generation.NewGenerator(fake.profile())
	require.NoError(t, err)

	_, err = client.GenerateImage(context.Background(), &generation.GenerateRequest{Prompt: "p", Seed: 1})
	require.ErrorContains(t, err, "exceeds")
}
