/**
 * @Time: 2026/12/15
 * @Author: jzechen
 * @File: comfyui_video_test.go
 * @Software: GoLand toresa
 */

package generation_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/jzechen/toresa/pkg/manager/generation"
	"github.com/stretchr/testify/require"
)

// fakeMP4 视频产物夹具字节（链路断言不比编码，规则层用真容器见 screening 包）。
var fakeMP4 = []byte("fake-mp4-bytes-comfyui-video-output")

// fakeComfyUIVideo ComfyUI workflow 异步协议的视频形态假服务端（#74）：
// 产物记录在 VHS Video Combine 的 gifs（或 videos）键下，/view 返回视频
// 字节；/upload/image 接收 i2v 源视频并记录。outputKey 可切换 gifs/videos
// （两代 VHS 产物键名），验证产物提取两条键都认。
type fakeComfyUIVideo struct {
	mu        sync.Mutex
	server    *httptest.Server
	outputKey string // history outputs 的产物键：gifs / videos
	prompts   []map[string]interface{}
	uploads   [][]byte // /upload/image 收到的文件字节
	uploadNms []string // /upload/image 收到的文件名（确定性断言）
	viewN     int
}

func newFakeComfyUIVideo(t *testing.T, outputKey string) *fakeComfyUIVideo {
	t.Helper()
	f := &fakeComfyUIVideo{outputKey: outputKey}
	mux := http.NewServeMux()

	mux.HandleFunc("/prompt", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Prompt map[string]interface{} `json:"prompt"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		f.mu.Lock()
		f.prompts = append(f.prompts, body.Prompt)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"prompt_id": "pv1", "number": 1}`))
	})

	mux.HandleFunc("/history/", func(w http.ResponseWriter, r *http.Request) {
		promptID := strings.TrimPrefix(r.URL.Path, "/history/")
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"%s": {"status": {"status_str": "success", "completed": true, "messages": []}, "outputs": {"37": {"%s": [{"filename": "toresa_00001_.mp4", "subfolder": "video", "type": "output"}]}}}}`,
			promptID, f.outputKey)
	})

	mux.HandleFunc("/view", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.viewN++
		f.mu.Unlock()
		require.Equal(t, "toresa_00001_.mp4", r.URL.Query().Get("filename"))
		require.Equal(t, "video", r.URL.Query().Get("subfolder"))
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write(fakeMP4)
	})

	// /upload/image ComfyUI 文件上传端点（i2v 源视频注入，multipart 字段
	// image，响应 name/subfolder/type——真机形状按 CODING_STANDARDS 规则 8
	// 落 docs/integrations/comfyui-adapter.md 核对项）
	mux.HandleFunc("/upload/image", func(w http.ResponseWriter, r *http.Request) {
		file, header, err := r.FormFile("image")
		require.NoError(t, err, "upload/image requires multipart field image")
		defer file.Close()
		data, err := io.ReadAll(file)
		require.NoError(t, err)
		f.mu.Lock()
		f.uploads = append(f.uploads, data)
		f.uploadNms = append(f.uploadNms, header.Filename)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name": "src.mp4", "subfolder": "", "type": "input"}`))
	})

	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

// profile 返回视频 workflow 模板的 comfyui profile：VHS_VideoCombine 产出
// 记录在 gifs/videos 键（不叫 images），t2v/i2v 共用（i2v 另含 LoadVideo
// 的 ${source} 注入点）。
func (f *fakeComfyUIVideo) profile(withSource bool) generation.ProviderProfile {
	if withSource {
		return generation.ProviderProfile{
			Name:    "comfyui-video",
			Type:    "generate",
			BaseURL: f.server.URL,
			Model:   "wan2.2_ti2v_5b_fp16.safetensors",
			Adapter: "comfyui",
			Workflow: `{
  "4": {"class_type": "CheckpointLoaderSimple", "inputs": {"ckpt_name": "${model}"}},
  "6": {"class_type": "CLIPTextEncode", "inputs": {"text": "${prompt}", "clip": ["4", 1]}},
  "7": {"class_type": "VHS_LoadVideo", "inputs": {"video": "${source}"}},
  "5": {"class_type": "EmptyHunyuanLatentVideo", "inputs": {"width": "${width}", "height": "${height}", "length": 121, "batch_size": 1}},
  "3": {"class_type": "KSampler", "inputs": {"seed": "${seed}", "steps": 4, "cfg": 1.0, "denoise": 1,
         "model": ["4", 0], "positive": ["6", 0], "negative": ["6", 0], "latent_image": ["5", 0]}},
  "8": {"class_type": "VAEDecode", "inputs": {"samples": ["3", 0], "vae": ["4", 2]}},
  "37": {"class_type": "VHS_VideoCombine", "inputs": {"frame_rate": 24, "images": ["8", 0], "format": "video/h264-mp4"}}
}`,
		}
	}
	return generation.ProviderProfile{
		Name:    "comfyui-video",
		Type:    "generate",
		BaseURL: f.server.URL,
		Model:   "wan2.2_ti2v_5b_fp16.safetensors",
		Adapter: "comfyui",
		Workflow: `{
  "4": {"class_type": "CheckpointLoaderSimple", "inputs": {"ckpt_name": "${model}"}},
  "6": {"class_type": "CLIPTextEncode", "inputs": {"text": "${prompt}", "clip": ["4", 1]}},
  "5": {"class_type": "EmptyHunyuanLatentVideo", "inputs": {"width": "${width}", "height": "${height}", "length": 121, "batch_size": 1}},
  "3": {"class_type": "KSampler", "inputs": {"seed": "${seed}", "steps": 4, "cfg": 1.0, "denoise": 1,
         "model": ["4", 0], "positive": ["6", 0], "negative": ["6", 0], "latent_image": ["5", 0]}},
  "8": {"class_type": "VAEDecode", "inputs": {"samples": ["3", 0], "vae": ["4", 2]}},
  "37": {"class_type": "VHS_VideoCombine", "inputs": {"frame_rate": 24, "images": ["8", 0], "format": "video/h264-mp4"}}
}`,
	}
}

func (f *fakeComfyUIVideo) submitted() []map[string]interface{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]interface{}(nil), f.prompts...)
}

func (f *fakeComfyUIVideo) uploaded() [][]byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]byte(nil), f.uploads...)
}

// uploadNames 记录的上传文件名（副本）。
func (f *fakeComfyUIVideo) uploadNames() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.uploadNms...)
}

// TestComfyUITextToVideo 文生视频（t2v，#74）：VideoGenerator 能力接缝贯通——
// 提交 workflow（占位符注入、视频缺省尺寸）→ 轮询 history（产物在 VHS 的
// gifs 键，不是 images）→ /view 下载视频字节，产物容器格式随文件名推导。
func TestComfyUITextToVideo(t *testing.T) {
	fake := newFakeComfyUIVideo(t, "gifs")
	gen, err := generation.NewGenerator(fake.profile(false))
	require.NoError(t, err)

	vg, ok := gen.(generation.VideoGenerator)
	require.True(t, ok, "comfyui adapter 必须实现 VideoGenerator（视频/生图同走 ComfyUI 实例）")

	video, err := vg.TextToVideo(context.Background(), &generation.GenerateVideoRequest{
		Prompt: "黄昏海边浪花慢镜头",
		Seed:   7,
	})
	require.NoError(t, err)
	require.Equal(t, fakeMP4, video.Data)
	require.EqualValues(t, 7, video.Seed)
	require.Equal(t, "mp4", video.Format, "产物容器格式随 history 文件名扩展推导")

	prompt := fake.submitted()
	require.Len(t, prompt, 1)
	latent := prompt[0]["5"].(map[string]interface{})["inputs"].(map[string]interface{})
	require.EqualValues(t, 832, latent["width"], "视频未下发 Size 时用 480P 级缺省尺寸")
	require.EqualValues(t, 480, latent["height"])
	ks := prompt[0]["3"].(map[string]interface{})["inputs"].(map[string]interface{})
	require.EqualValues(t, 7, ks["seed"], "seed 占位符必须替换为数字")
	ckpt := prompt[0]["4"].(map[string]interface{})["inputs"].(map[string]interface{})
	require.Equal(t, "wan2.2_ti2v_5b_fp16.safetensors", ckpt["ckpt_name"])
	text := prompt[0]["6"].(map[string]interface{})["inputs"].(map[string]interface{})
	require.Equal(t, "黄昏海边浪花慢镜头", text["text"])

	// 显式 Size 下发时注入宽高
	_, err = vg.TextToVideo(context.Background(), &generation.GenerateVideoRequest{
		Prompt: "p", Seed: 1, Size: "832x480",
	})
	require.NoError(t, err)
	latent = fake.submitted()[1]["5"].(map[string]interface{})["inputs"].(map[string]interface{})
	require.EqualValues(t, 832, latent["width"])
	require.EqualValues(t, 480, latent["height"])
}

// TestComfyUITextToVideoVideosKey 产物键 videos（新版 VHS 命名）同样被产物
// 提取识别——两代键名都不再误判「无产物」。
func TestComfyUITextToVideoVideosKey(t *testing.T) {
	fake := newFakeComfyUIVideo(t, "videos")
	gen, err := generation.NewGenerator(fake.profile(false))
	require.NoError(t, err)
	vg := gen.(generation.VideoGenerator)

	video, err := vg.TextToVideo(context.Background(), &generation.GenerateVideoRequest{Prompt: "p", Seed: 1})
	require.NoError(t, err)
	require.Equal(t, fakeMP4, video.Data)
	require.Equal(t, "mp4", video.Format)
}

// TestComfyUIImageToVideo 图生视频（i2v 变换，#74）：源视频先经 /upload/image
// 上传为服务端输入文件，再以 ${source} 占位符注入 workflow（VHS_LoadVideo 在
// 服务端抽首帧——纯 Go 抽帧不可行下的取舍，见票-resolution），产物走同一
// 提取/下载链路。
func TestComfyUIImageToVideo(t *testing.T) {
	fake := newFakeComfyUIVideo(t, "gifs")
	gen, err := generation.NewGenerator(fake.profile(true))
	require.NoError(t, err)

	vt, ok := gen.(generation.VideoTransformer)
	require.True(t, ok, "comfyui adapter 必须实现 VideoTransformer（i2v 变换能力）")

	src := []byte("fake-source-video-bytes")
	video, err := vt.ImageToVideo(context.Background(), &generation.GenerateVideoRequest{
		Prompt:            "黄昏海边浪花慢镜头",
		Seed:              9,
		SourceVideo:       src,
		SourceVideoFormat: "mp4",
	})
	require.NoError(t, err)
	require.Equal(t, fakeMP4, video.Data)
	require.EqualValues(t, 9, video.Seed)
	require.Equal(t, "mp4", video.Format)

	// 源视频先上传（multipart 字段 image，字节原样），再以服务端文件名注入
	require.Len(t, fake.uploaded(), 1)
	require.Equal(t, src, fake.uploaded()[0])
	load := fake.submitted()[0]["7"].(map[string]interface{})["inputs"].(map[string]interface{})
	require.Equal(t, "src.mp4", load["video"], "${source} 注入上传后的服务端文件名")

	// 未携带源视频的 i2v 请求：立即报错，不提交残缺 workflow
	_, err = vt.ImageToVideo(context.Background(), &generation.GenerateVideoRequest{Prompt: "p", Seed: 1})
	require.ErrorContains(t, err, "source video")
	require.Len(t, fake.submitted(), 1, "残缺请求不得提交到服务端")
	require.Empty(t, fake.uploaded()[1:], "无源视频不触发上传")
}

// TestComfyUIVideoUploadDeterministicName i2v 上传文件名确定性（评审规则 5）：
// 同一源素材的重试上传同名输入文件（服务端覆盖，不残留孤儿），文件名由
// 源素材 ID + 容器扩展名决定。
func TestComfyUIVideoUploadDeterministicName(t *testing.T) {
	fake := newFakeComfyUIVideo(t, "gifs")
	gen, err := generation.NewGenerator(fake.profile(true))
	require.NoError(t, err)
	vt := gen.(generation.VideoTransformer)

	for i := 0; i < 2; i++ {
		_, err := vt.ImageToVideo(context.Background(), &generation.GenerateVideoRequest{
			Prompt:            "p",
			Seed:              int64(i),
			SourceVideo:       []byte("fake-source-video"),
			SourceVideoFormat: "mp4",
			SourceID:          "665f1c0a9d3e2b4c8a7f0123",
		})
		require.NoError(t, err)
	}
	names := fake.uploadNames()
	require.Len(t, names, 2)
	require.Equal(t, names[0], names[1], "同一源素材重试必须复用同一输入文件名（覆盖语义）")
	require.Equal(t, "toresa-665f1c0a9d3e2b4c8a7f0123.mp4", names[0], "确定性文件名 toresa-<sourceID>.<ext>")
}

// TestComfyUIVideoWorkflowTemplateMissing 视频 workflow 模板缺失：与生图同
// 语义，生成时给出明确错误（触发侧另有 workflow 非空断言）。
func TestComfyUIVideoWorkflowTemplateMissing(t *testing.T) {
	fake := newFakeComfyUIVideo(t, "gifs")
	p := fake.profile(false)
	p.Workflow = ""
	gen := generation.NewComfyUIAdapter(p)
	_, err := gen.TextToVideo(context.Background(), &generation.GenerateVideoRequest{Prompt: "p", Seed: 1})
	require.ErrorContains(t, err, "requires a workflow template")
}
