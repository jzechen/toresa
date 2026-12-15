/**
 * @Time: 2026/12/14
 * @Author: jzechen
 * @File: ace_step_test.go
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

// fakeWAVBytes 最小 RIFF/WAVE 头字节：仅用于字节回读比对，不要求可解码。
var fakeWAVBytes = []byte("RIFF0000WAVEfmt fake-ace-step-output")

// fakeACEStep 按 ACE-Step 官方 Gradio（7865）simple API 异步队列协议响应：
// POST /gradio_api/call/__call__ 受理并返回 event_id，GET 同路径/{event_id}
// 输出 SSE 事件流（complete 携带 FileData 输出数组），GET /gradio_api/file=
// 返回音频字节；记录提交的 data 数组供断言 24 组件入参形状（缝隙 B）。
type fakeACEStep struct {
	mu         sync.Mutex
	server     *httptest.Server
	requests   [][]interface{} // 提交的 data 数组
	uploads    [][]byte        // a2a 上传的源音频字节
	failSubmit int             // >0 时提交返回该状态码
	failUpload int             // >0 时上传返回该状态码
	sseError   bool            // 事件流返回 event: error
	emptyOut   bool            // complete 载荷为 null（无产物）
	noURL      bool            // FileData 无 url/path
	streamN    int
}

func newFakeACEStep(t *testing.T) *fakeACEStep {
	t.Helper()
	f := &fakeACEStep{}
	mux := http.NewServeMux()

	// /gradio_api/upload：Gradio 文件上传（a2a 源音频），返回服务端路径数组
	mux.HandleFunc("POST /gradio_api/upload", func(w http.ResponseWriter, r *http.Request) {
		if f.failUpload > 0 {
			http.Error(w, "injected upload failure", f.failUpload)
			return
		}
		if err := r.ParseMultipartForm(64 << 20); err != nil {
			http.Error(w, "bad multipart", http.StatusBadRequest)
			return
		}
		file, _, err := r.FormFile("files")
		if err != nil {
			http.Error(w, "missing files field", http.StatusBadRequest)
			return
		}
		defer file.Close()
		audio, err := io.ReadAll(file)
		require.NoError(t, err)
		f.mu.Lock()
		f.uploads = append(f.uploads, audio)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`["/tmp/gradio/upload/source.wav"]`))
	})

	mux.HandleFunc("POST /gradio_api/call/__call__", func(w http.ResponseWriter, r *http.Request) {
		if f.failSubmit > 0 {
			http.Error(w, "injected submit failure", f.failSubmit)
			return
		}
		var body struct {
			Data []interface{} `json:"data"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		f.mu.Lock()
		f.requests = append(f.requests, body.Data)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"event_id": "ev-1"}`))
	})

	mux.HandleFunc("GET /gradio_api/call/__call__/ev-1", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.streamN++
		sseError, emptyOut, noURL := f.sseError, f.emptyOut, f.noURL
		f.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		if sseError {
			_, _ = fmt.Fprint(w, "event: process_starts\ndata: null\n\nevent: error\ndata: {\"message\":\"CUDA out of memory\"}\n\n")
			return
		}
		if emptyOut {
			_, _ = fmt.Fprint(w, "event: complete\ndata: null\n\n")
			return
		}
		file := map[string]interface{}{
			"orig_name": "output.wav",
			"meta":      map[string]string{"_type": "gradio.FileData"},
		}
		if !noURL {
			file["path"] = "/tmp/gradio/abc/output.wav"
			file["url"] = fmt.Sprintf("http://%s/gradio_api/file=/tmp/gradio/abc/output.wav", r.Host)
		}
		data, _ := json.Marshal([]interface{}{file})
		_, _ = fmt.Fprintf(w, "event: process_starts\ndata: null\n\nevent: complete\ndata: %s\n\n", data)
	})

	// /gradio_api/file={path} 下载（ServeMux 前缀匹配要求以 / 结尾的 pattern，
	// 这里挂 /gradio_api/ 前缀再分流）
	mux.HandleFunc("/gradio_api/", func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/gradio_api/file=") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write(fakeWAVBytes)
	})

	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

// profile 返回 ace-step 适配器 profile。
func (f *fakeACEStep) profile() generation.ProviderProfile {
	return generation.ProviderProfile{
		Name:    "ace-step-local",
		Type:    "generate",
		BaseURL: f.server.URL,
		Model:   "ACE-Step-v1-3.5B",
		Adapter: "ace-step",
	}
}

func (f *fakeACEStep) submitted() [][]interface{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]interface{}(nil), f.requests...)
}

func (f *fakeACEStep) uploaded() [][]byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]byte(nil), f.uploads...)
}

// TestACEStepDispatch NewGenerator 按 adapter 名分发到 ACEStepAdapter。
func TestACEStepDispatch(t *testing.T) {
	fake := newFakeACEStep(t)
	gen, err := generation.NewGenerator(fake.profile())
	require.NoError(t, err)
	require.IsType(t, &generation.ACEStepAdapter{}, gen)

	_, err = generation.NewGenerator(generation.ProviderProfile{Name: "x", Adapter: "ace-step-typo"})
	require.ErrorContains(t, err, "unknown generation adapter")
}

// TestACEStepGenerateAudio 全链路：提交 t2a 任务（24 组件入参形状）→ 等 SSE
// complete → 按 FileData url 下载音频字节。
func TestACEStepGenerateAudio(t *testing.T) {
	fake := newFakeACEStep(t)
	gen := generation.NewACEStepAdapter(fake.profile())

	audio, err := gen.GenerateAudio(context.Background(), &generation.GenerateAudioRequest{
		Prompt:   "轻快的电子合成器流行乐，105 BPM",
		Seed:     42,
		Duration: 30,
		Format:   "wav",
	})
	require.NoError(t, err)
	require.Equal(t, fakeWAVBytes, audio.Data)
	require.EqualValues(t, 42, audio.Seed)
	require.Equal(t, "wav", audio.Format)

	// 24 个组件入参：形状与官方 text2music inputs 列表一致
	data := fake.submitted()
	require.Len(t, data, 1)
	require.Len(t, data[0], 24)
	require.Equal(t, "wav", data[0][0], "[0] format 来自请求")
	require.EqualValues(t, 30, data[0][1], "[1] audio_duration 来自请求")
	require.Equal(t, "轻快的电子合成器流行乐，105 BPM", data[0][2], "[2] prompt 来自 Caption 驱动的提示词")
	require.Equal(t, "", data[0][3], "[3] lyrics 恒空（器乐，无歌词条件）")
	require.EqualValues(t, 60, data[0][4], "[4] infer_step 官方默认")
	require.Equal(t, "euler", data[0][6], "[6] scheduler_type 官方推荐")
	require.Equal(t, "apg", data[0][7], "[7] cfg_type 官方推荐")
	require.EqualValues(t, 42, data[0][9], "[9] manual_seeds 来自请求（可复现）")
	require.Equal(t, false, data[0][19], "[19] audio2audio 恒关（t2a 无源音频）")
	require.Equal(t, 0.5, data[0][20], "[20] ref_audio_strength 官方默认")
	require.Equal(t, nil, data[0][21], "[21] ref_audio_input 空（t2a 无源音频）")
	require.Equal(t, "none", data[0][22], "[22] lora 官方默认")
}

// TestACEStepGenerateAudio2Audio a2a 变换（#82）：请求携带 SourceAudio 时先
// 经 /gradio_api/upload 上传源音频，data[19] 打开 audio2audio、[21] 以
// FileData 引用服务端路径，其余入参（prompt/seed/duration）同 t2a 语义
// （duration 由编排层下发源音频时长）。
func TestACEStepGenerateAudio2Audio(t *testing.T) {
	fake := newFakeACEStep(t)
	gen := generation.NewACEStepAdapter(fake.profile())
	source := []byte("RIFF0000WAVEfake-source-audio")

	audio, err := gen.GenerateAudio(context.Background(), &generation.GenerateAudioRequest{
		Prompt:            "轻快的电子合成器流行乐，105 BPM",
		Seed:              42,
		Duration:          96,
		Format:            "wav",
		SourceAudio:       source,
		SourceAudioFormat: "mp3",
	})
	require.NoError(t, err)
	require.Equal(t, fakeWAVBytes, audio.Data)
	require.Equal(t, "wav", audio.Format)

	// 源音频先上传，字节原样到达服务端
	require.Len(t, fake.uploaded(), 1)
	require.Equal(t, source, fake.uploaded()[0])

	// a2a 入参：[19] 开、[20] 官方默认强度、[21] FileData 引用上传路径
	data := fake.submitted()
	require.Len(t, data, 1)
	require.Len(t, data[0], 24)
	require.Equal(t, true, data[0][19], "[19] audio2audio_enable 打开")
	require.Equal(t, 0.5, data[0][20], "[20] ref_audio_strength 官方默认")
	ref, ok := data[0][21].(map[string]interface{})
	require.True(t, ok, "[21] ref_audio_input 必须是 FileData，got %T", data[0][21])
	require.Equal(t, "/tmp/gradio/upload/source.wav", ref["path"])
	require.Equal(t, map[string]interface{}{"_type": "gradio.FileData"}, ref["meta"])
	require.EqualValues(t, 96, data[0][1], "[1] audio_duration 下发源音频时长（保留源结构）")
	require.Equal(t, "轻快的电子合成器流行乐，105 BPM", data[0][2], "[2] prompt 驱动变换方向")
}

// TestACEStepA2AUploadFailure a2a 源音频上传失败：即时报错，不提交生成任务。
func TestACEStepA2AUploadFailure(t *testing.T) {
	failing := newFakeACEStep(t)
	failing.failUpload = http.StatusInternalServerError
	gen := generation.NewACEStepAdapter(failing.profile())
	_, err := gen.GenerateAudio(context.Background(), &generation.GenerateAudioRequest{
		Prompt: "p", Seed: 1, SourceAudio: []byte("audio"),
	})
	require.ErrorContains(t, err, "upload ace-step source audio failed")
	require.Empty(t, failing.submitted(), "上传失败不提交生成任务")

	// 响应无文件路径：同样报错
	mux := http.NewServeMux()
	mux.HandleFunc("/gradio_api/upload", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[]`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	gen = generation.NewACEStepAdapter(generation.ProviderProfile{
		Name: "ace-step-local", Type: "generate", BaseURL: srv.URL, Adapter: "ace-step",
	})
	_, err = gen.GenerateAudio(context.Background(), &generation.GenerateAudioRequest{
		Prompt: "p", Seed: 1, SourceAudio: []byte("audio"),
	})
	require.ErrorContains(t, err, "no file path")
}

// TestACEStepAudioTransformerSeam AudioTransformer 能力接缝（#82）：ACE-Step
// 声明 a2a 支持；能力断言供触发侧拒绝非 a2a profile。
func TestACEStepAudioTransformerSeam(t *testing.T) {
	fake := newFakeACEStep(t)
	gen, err := generation.NewGenerator(fake.profile())
	require.NoError(t, err)
	at, ok := gen.(generation.AudioTransformer)
	require.True(t, ok, "ace-step adapter 应实现 AudioTransformer")
	require.True(t, at.SupportAudio2Audio())
}

// TestACEStepGenerateAudioDefaults 未下发时长/格式时用官方默认（-1 随机
// 时长、wav 容器）。
func TestACEStepGenerateAudioDefaults(t *testing.T) {
	fake := newFakeACEStep(t)
	gen := generation.NewACEStepAdapter(fake.profile())

	audio, err := gen.GenerateAudio(context.Background(), &generation.GenerateAudioRequest{
		Prompt: "雨声与远处的雷，环境音效",
		Seed:   7,
	})
	require.NoError(t, err)
	require.Equal(t, "wav", audio.Format)
	data := fake.submitted()
	require.EqualValues(t, -1, data[0][1], "未下发时长下发给官方随机语义 -1")
}

// TestACEStepErrors 故障路径：提交失败（连接拒绝即时失败语义）、任务执行
// 失败（event: error）、完成但无产物、FileData 缺 url/path。
func TestACEStepErrors(t *testing.T) {
	ctx := context.Background()
	req := &generation.GenerateAudioRequest{Prompt: "p", Seed: 1}

	// 提交 5xx
	failing := newFakeACEStep(t)
	failing.failSubmit = http.StatusInternalServerError
	gen := generation.NewACEStepAdapter(failing.profile())
	_, err := gen.GenerateAudio(ctx, req)
	require.ErrorContains(t, err, "submit ace-step task failed")

	// 任务执行失败（event: error，服务端错误信息透出）
	execFail := newFakeACEStep(t)
	execFail.sseError = true
	gen = generation.NewACEStepAdapter(execFail.profile())
	_, err = gen.GenerateAudio(ctx, req)
	require.ErrorContains(t, err, "ace-step task execution failed")
	require.ErrorContains(t, err, "CUDA out of memory")

	// 完成但无产物（complete data null）：立即报错不空等
	empty := newFakeACEStep(t)
	empty.emptyOut = true
	gen = generation.NewACEStepAdapter(empty.profile())
	_, err = gen.GenerateAudio(ctx, req)
	require.ErrorContains(t, err, "produced no downloadable audio")

	// FileData 缺 url 与 path：同样立即报错
	noURL := newFakeACEStep(t)
	noURL.noURL = true
	gen = generation.NewACEStepAdapter(noURL.profile())
	_, err = gen.GenerateAudio(ctx, req)
	require.ErrorContains(t, err, "neither url nor path")

	// 连接拒绝（服务不可用）：即时失败，错误信息带可定位原因
	closed := newFakeACEStep(t)
	url := closed.server.URL
	closed.server.Close()
	gen = generation.NewACEStepAdapter(generation.ProviderProfile{
		Name: "ace-step-local", Type: "generate", BaseURL: url, Adapter: "ace-step",
	})
	_, err = gen.GenerateAudio(ctx, req)
	require.ErrorContains(t, err, "submit ace-step task failed")

	// Caption / GenerateImage 显式不支持（误配时给出明确错误）
	fake := newFakeACEStep(t)
	gen = generation.NewACEStepAdapter(fake.profile())
	_, err = gen.Caption(ctx, &generation.CaptionRequest{ImageURL: "http://x", Prompt: "p"})
	require.ErrorContains(t, err, "only supports audio generation")
	_, err = gen.GenerateImage(ctx, &generation.GenerateRequest{Prompt: "p", Seed: 1})
	require.ErrorContains(t, err, "only supports audio generation")
}

// TestACEStepSSEIgnoresProgress 事件流中的过程事件（process_starts 等）不
// 提前结束等待，直到 complete。
func TestACEStepSSEIgnoresProgress(t *testing.T) {
	fake := newFakeACEStep(t)
	gen := generation.NewACEStepAdapter(fake.profile())
	_, err := gen.GenerateAudio(context.Background(), &generation.GenerateAudioRequest{Prompt: "p", Seed: 1})
	require.NoError(t, err)
	require.Equal(t, 1, fake.streamN)
}
