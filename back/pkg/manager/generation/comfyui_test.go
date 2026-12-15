/**
 * @Time: 2026/12/14
 * @Author: jzechen
 * @File: comfyui_test.go
 * @Software: GoLand toresa
 */

package generation_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jzechen/toresa/pkg/manager/generation"
	"github.com/stretchr/testify/require"
)

// fakeComfyUI 按 ComfyUI workflow 异步协议响应：POST /prompt 受理并返回
// prompt_id，GET /history/{id} 在输出就绪后返回产物坐标，GET /view 返回
// 图片字节；记录提交的 workflow 供断言占位符注入（缝隙 B）。
type fakeComfyUI struct {
	mu       sync.Mutex
	server   *httptest.Server
	prompts  []map[string]interface{} // 提交的 workflow（prompt 字段内容）
	failP    int                      // >0 时 /prompt 返回该状态码
	nodeErr  bool                     // /prompt 返回非空 node_errors（workflow 校验拒绝）
	execErr  bool                     // history 返回 status_str=error（执行失败）
	emptyOut bool                     // history 返回 success/completed 但无产物图片
	pend     bool                     // history 恒返回空（任务挂起，覆盖等待上限）
	viewN    int
}

func newFakeComfyUI(t *testing.T) *fakeComfyUI {
	t.Helper()
	f := &fakeComfyUI{}
	mux := http.NewServeMux()

	mux.HandleFunc("/prompt", func(w http.ResponseWriter, r *http.Request) {
		if f.failP > 0 {
			http.Error(w, "injected prompt failure", f.failP)
			return
		}
		var body struct {
			Prompt   map[string]interface{} `json:"prompt"`
			ClientID string                 `json:"client_id"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		f.mu.Lock()
		f.prompts = append(f.prompts, body.Prompt)
		f.mu.Unlock()

		if f.nodeErr {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"error": {"type": "prompt_outputs_failed_validation"}, "node_errors": {"3": {"errors": [{"message": "bad seed"}]}}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"prompt_id": "prompt-id-1", "number": 1}`))
	})

	mux.HandleFunc("/history/", func(w http.ResponseWriter, r *http.Request) {
		promptID := strings.TrimPrefix(r.URL.Path, "/history/")
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.pend {
			// 队列中/执行中：条目不出现（覆盖等待上限用）
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
			return
		}
		if f.execErr {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"%s": {"status": {"status_str": "error", "completed": false, "messages": [{"type": "execution_error", "message": {"node_type": "KSampler"}}]}, "outputs": {}}}`, promptID)
			return
		}
		if f.emptyOut {
			// 已完成但无图片产物（模板缺 SaveImage 类输出节点）
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"%s": {"status": {"status_str": "success", "completed": true, "messages": []}, "outputs": {}}}`, promptID)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"%s": {"status": {"status_str": "success", "completed": true, "messages": []}, "outputs": {"9": {"images": [{"filename": "toresa_00001_.png", "subfolder": "", "type": "output"}]}}}}`, promptID)
	})

	mux.HandleFunc("/view", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.viewN++
		f.mu.Unlock()
		require.Equal(t, "toresa_00001_.png", r.URL.Query().Get("filename"))
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(fakePNG)
	})

	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

// profile 返回 comfyui 适配器 profile：workflow 模板含全部占位符。
func (f *fakeComfyUI) profile() generation.ProviderProfile {
	return generation.ProviderProfile{
		Name:     "comfyui-local",
		Type:     "generate",
		BaseURL:  f.server.URL,
		Model:    "flux2_klein_4b_fp8.safetensors",
		Adapter:  "comfyui",
		Workflow: testWorkflowTemplate,
	}
}

func (f *fakeComfyUI) submitted() []map[string]interface{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]interface{}(nil), f.prompts...)
}

// testWorkflowTemplate 最小可用文生图 workflow（经典 checkpoint 图，
// 结构同 ComfyUI 官方 api-examples），占位符覆盖五种注入形态。
const testWorkflowTemplate = `{
  "4": {"class_type": "CheckpointLoaderSimple", "inputs": {"ckpt_name": "${model}"}},
  "6": {"class_type": "CLIPTextEncode", "inputs": {"text": "${prompt}", "clip": ["4", 1]}},
  "5": {"class_type": "EmptyLatentImage", "inputs": {"width": "${width}", "height": "${height}", "batch_size": 1}},
  "3": {"class_type": "KSampler", "inputs": {"seed": "${seed}", "steps": 4, "cfg": 1.0,
         "sampler_name": "euler", "scheduler": "simple", "denoise": 1,
         "model": ["4", 0], "positive": ["6", 0], "negative": ["6", 0], "latent_image": ["5", 0]}},
  "8": {"class_type": "VAEDecode", "inputs": {"samples": ["3", 0], "vae": ["4", 2]}},
  "9": {"class_type": "SaveImage", "inputs": {"filename_prefix": "toresa/${model}", "images": ["8", 0]}}
}`

// TestComfyUIDispatch NewGenerator 按 adapter 名分发到 ComfyUIAdapter；
// 未注册名维持原有报错。
func TestComfyUIDispatch(t *testing.T) {
	fake := newFakeComfyUI(t)
	gen, err := generation.NewGenerator(fake.profile())
	require.NoError(t, err)
	require.IsType(t, &generation.ComfyUIAdapter{}, gen)

	_, err = generation.NewGenerator(generation.ProviderProfile{Name: "x", Adapter: "comfyui-typo"})
	require.ErrorContains(t, err, "unknown generation adapter")
}

// TestComfyUIGenerate 全链路：提交 workflow（占位符注入）→ 轮询 history →
// /view 下载图片字节。
func TestComfyUIGenerate(t *testing.T) {
	fake := newFakeComfyUI(t)
	gen, err := generation.NewGenerator(fake.profile())
	require.NoError(t, err)

	img, err := gen.GenerateImage(context.Background(), &generation.GenerateRequest{
		Prompt: "白色陶瓷咖啡杯，浅色木桌面",
		Seed:   42,
	})
	require.NoError(t, err)
	require.Equal(t, fakePNG, img.Data)
	require.EqualValues(t, 42, img.Seed)

	prompt := fake.submitted()
	require.Len(t, prompt, 1)
	ks := prompt[0]["3"].(map[string]interface{})["inputs"].(map[string]interface{})
	require.EqualValues(t, 42, ks["seed"], "seed 占位符必须替换为数字")
	latent := prompt[0]["5"].(map[string]interface{})["inputs"].(map[string]interface{})
	require.EqualValues(t, 1024, latent["width"], "未下发 Size 时用默认尺寸")
	require.EqualValues(t, 1024, latent["height"])
	ckpt := prompt[0]["4"].(map[string]interface{})["inputs"].(map[string]interface{})
	require.Equal(t, "flux2_klein_4b_fp8.safetensors", ckpt["ckpt_name"], "${model} 来自 profile.Model")
	text := prompt[0]["6"].(map[string]interface{})["inputs"].(map[string]interface{})
	require.Equal(t, "白色陶瓷咖啡杯，浅色木桌面", text["text"], "${prompt} 来自 Caption 驱动的提示词")
	prefix := prompt[0]["9"].(map[string]interface{})["inputs"].(map[string]interface{})
	require.Equal(t, "toresa/flux2_klein_4b_fp8.safetensors", prefix["filename_prefix"], "${model} 可内嵌替换")
}

// TestComfyUISizeExplicit 显式 Size 下发时注入宽高。
func TestComfyUISizeExplicit(t *testing.T) {
	fake := newFakeComfyUI(t)
	gen, err := generation.NewGenerator(fake.profile())
	require.NoError(t, err)

	_, err = gen.GenerateImage(context.Background(), &generation.GenerateRequest{
		Prompt: "p", Seed: 1, Size: "832x1216",
	})
	require.NoError(t, err)
	latent := fake.submitted()[0]["5"].(map[string]interface{})["inputs"].(map[string]interface{})
	require.EqualValues(t, 832, latent["width"])
	require.EqualValues(t, 1216, latent["height"])

	_, err = gen.GenerateImage(context.Background(), &generation.GenerateRequest{Prompt: "p", Seed: 1, Size: "wide"})
	require.ErrorContains(t, err, "invalid generate size")
}

// TestComfyUIErrors 故障路径：模板缺失、提交失败、workflow 校验拒绝、执行失败。
func TestComfyUIErrors(t *testing.T) {
	ctx := context.Background()

	// workflow 模板缺失：构造期不报错，生成时给出明确错误
	noWorkflow := newFakeComfyUI(t)
	p := noWorkflow.profile()
	p.Workflow = ""
	gen, err := generation.NewGenerator(p)
	require.NoError(t, err)
	_, err = gen.GenerateImage(ctx, &generation.GenerateRequest{Prompt: "p", Seed: 1})
	require.ErrorContains(t, err, "requires a workflow template")

	// 提交 5xx
	failing := newFakeComfyUI(t)
	failing.failP = http.StatusInternalServerError
	gen, err = generation.NewGenerator(failing.profile())
	require.NoError(t, err)
	_, err = gen.GenerateImage(ctx, &generation.GenerateRequest{Prompt: "p", Seed: 1})
	require.ErrorContains(t, err, "submit comfyui workflow failed")

	// workflow 校验拒绝（node_errors 非空）
	rejected := newFakeComfyUI(t)
	rejected.nodeErr = true
	gen, err = generation.NewGenerator(rejected.profile())
	require.NoError(t, err)
	_, err = gen.GenerateImage(ctx, &generation.GenerateRequest{Prompt: "p", Seed: 1})
	require.ErrorContains(t, err, "node errors")

	// 执行失败（history status_str=error）
	execFail := newFakeComfyUI(t)
	execFail.execErr = true
	gen, err = generation.NewGenerator(execFail.profile())
	require.NoError(t, err)
	_, err = gen.GenerateImage(ctx, &generation.GenerateRequest{Prompt: "p", Seed: 1})
	require.ErrorContains(t, err, "execution failed")

	// 完成但无产物图片：立即报错，不空等到超时（否则白占本地 GPU 互斥）
	noOut := newFakeComfyUI(t)
	noOut.emptyOut = true
	gen, err = generation.NewGenerator(noOut.profile())
	require.NoError(t, err)
	_, err = gen.GenerateImage(ctx, &generation.GenerateRequest{Prompt: "p", Seed: 1})
	require.ErrorContains(t, err, "produced no output images")

	// 模板残留未知占位符：提交前即失败
	badTemplate := newFakeComfyUI(t)
	p2 := badTemplate.profile()
	p2.Workflow = `{"9": {"class_type": "SaveImage", "inputs": {"images": ["${oops}", 0]}}}`
	gen, err = generation.NewGenerator(p2)
	require.NoError(t, err)
	_, err = gen.GenerateImage(ctx, &generation.GenerateRequest{Prompt: "p", Seed: 1})
	require.ErrorContains(t, err, "unresolved placeholder")
	require.Empty(t, badTemplate.submitted(), "残缺 workflow 不得提交到服务端")

	// Caption 显式不支持
	_, err = gen.Caption(ctx, &generation.CaptionRequest{ImageURL: "http://x", Prompt: "p"})
	require.ErrorContains(t, err, "only supports image generation")
}

// TestComfyUIPromptWithDollarBrace caption 自由文本含 "${...}" 不误判为
// 模板残留占位符。
func TestComfyUIPromptWithDollarBrace(t *testing.T) {
	fake := newFakeComfyUI(t)
	gen, err := generation.NewGenerator(fake.profile())
	require.NoError(t, err)
	_, err = gen.GenerateImage(context.Background(), &generation.GenerateRequest{
		Prompt: "展示价格标签：${价格} 元的促销视觉",
		Seed:   7,
	})
	require.NoError(t, err)
	text := fake.submitted()[0]["6"].(map[string]interface{})["inputs"].(map[string]interface{})
	require.Equal(t, "展示价格标签：${价格} 元的促销视觉", text["text"])
}

// TestComfyUIWaitTimeoutConfigured 等待上限随 profile 配置（ADR-0010）：缺省
// 10 分钟；profile.WaitTimeout（秒）非零时覆盖——视频 profile 配 30–60 分钟，
// 覆盖 ComfyUI 队列等待（单张产物的轮询含域内其他任务的排队耗时）。
func TestComfyUIWaitTimeoutConfigured(t *testing.T) {
	fake := newFakeComfyUI(t)
	gen := generation.NewComfyUIAdapter(fake.profile())
	require.Equal(t, 10*time.Minute, gen.WaitTimeout(), "缺省等待上限维持 10 分钟")

	video := fake.profile()
	video.WaitTimeout = 3600 // 秒：视频 profile 配 60 分钟
	gen = generation.NewComfyUIAdapter(video)
	require.Equal(t, time.Hour, gen.WaitTimeout())
}

// TestComfyUIWaitTimeoutExpires 等待上限生效（行为）：任务一直挂起（队列中/
// 执行中），到上限报错退出，不无限占用本地 GPU 域槽。
func TestComfyUIWaitTimeoutExpires(t *testing.T) {
	fake := newFakeComfyUI(t)
	fake.mu.Lock()
	fake.pend = true
	fake.mu.Unlock()
	profile := fake.profile()
	profile.WaitTimeout = 1 // 1 秒，测试可等待
	gen := generation.NewComfyUIAdapter(profile)

	start := time.Now()
	_, err := gen.GenerateImage(context.Background(), &generation.GenerateRequest{Prompt: "p", Seed: 1})
	require.ErrorContains(t, err, "did not finish within 1s")
	require.Less(t, time.Since(start), 10*time.Second, "到上限即失败，不落缺省 10 分钟")
}

// TestLocalAdapterDomain adapter → 模态域映射（ADR-0010）：comfyui 域
// （生图/视频/3D 同走 ComfyUI 单实例）与 ace-step 域各自成槽；gpt-sovits
// 常驻服务不参与互斥（不映射任何域）；云端主干与百炼不映射。
func TestLocalAdapterDomain(t *testing.T) {
	domain, ok := generation.LocalAdapterDomain("comfyui")
	require.True(t, ok)
	require.Equal(t, generation.DomainComfyUI, domain)

	domain, ok = generation.LocalAdapterDomain("ace-step")
	require.True(t, ok)
	require.Equal(t, generation.DomainACEStep, domain)

	_, ok = generation.LocalAdapterDomain("gpt-sovits")
	require.False(t, ok, "gpt-sovits 常驻（2-4GB），不参与域互斥")
	_, ok = generation.LocalAdapterDomain("")
	require.False(t, ok)
	_, ok = generation.LocalAdapterDomain("dashscope-image")
	require.False(t, ok)
}
