/**
 * @Time: 2026/12/14
 * @Author: jzechen
 * @File: refinement_comfyui_test.go
 * @Software: GoLand toresa
 */

package material_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	managergin "github.com/jzechen/toresa/pkg/manager/server/engine/gin"
	"github.com/jzechen/toresa/pkg/manager/services"
	"github.com/stretchr/testify/require"
)

// fakeLocalComfyUI ComfyUI workflow 异步协议的最小假服务端（material 链路
// 测试用）：/prompt 受理，/history 按 gate 放行产出，可注入执行失败。
type fakeLocalComfyUI struct {
	mu        sync.Mutex
	server    *httptest.Server
	workflows []map[string]interface{}
	gate      bool // false 时 history 不产出（任务挂起，占住 GPU 互斥）
	execErr   bool // true 时 history 返回执行失败
}

func newFakeLocalComfyUI(t *testing.T) *fakeLocalComfyUI {
	t.Helper()
	f := &fakeLocalComfyUI{}
	mux := http.NewServeMux()
	mux.HandleFunc("/prompt", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Prompt map[string]interface{} `json:"prompt"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		f.mu.Lock()
		f.workflows = append(f.workflows, body.Prompt)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"prompt_id": "p1", "number": 1}`))
	})
	mux.HandleFunc("/history/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		gate, execErr := f.gate, f.execErr
		f.mu.Unlock()
		if !gate {
			_, _ = w.Write([]byte(`{}`))
			return
		}
		status := "success"
		if execErr {
			status = "error"
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"p1": {"status": {"status_str": "` + status + `", "completed": true, "messages": []}, "outputs": {"9": {"images": [{"filename": "out.png", "subfolder": "", "type": "output"}]}}}}`))
	})
	mux.HandleFunc("/view", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(testPNG(t))
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeLocalComfyUI) open() {
	f.mu.Lock()
	f.gate = true
	f.mu.Unlock()
}

func (f *fakeLocalComfyUI) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.workflows)
}

// newComfyRefineEngine 组装 comfyui adapter 改造链路测试环境：caption 走
// OpenAI 兼容假服务端，generate 走 comfyui Adapter。
func newComfyRefineEngine(t *testing.T, fakeOV *fakeOpenverse, fakeGen *fakeGeneration, comfy *fakeLocalComfyUI, storageCfg config.StorageConfig) (http.Handler, mdb.Interface) {
	t.Helper()
	mgo := startMongo(t)
	cfg := newTestConfig(fakeOV.baseURL())
	cfg.Generation = config.GenerationConfig{
		Profiles: []config.ProviderProfile{
			{Name: "vlm-caption", Type: "caption", BaseURL: fakeGen.server.URL, APIKey: "sk-cap", Model: "qwen-vl"},
			{Name: "comfyui-local", Type: "generate", BaseURL: comfy.server.URL, Model: "flux2_klein_4b_fp8.safetensors", Adapter: "comfyui", Workflow: comfyWorkflowTemplate},
			// 缺 workflow 模板的 comfyui profile：触发即拒（400），不进异步流程
			{Name: "comfyui-local-nowf", Type: "generate", BaseURL: comfy.server.URL, Model: "flux2_klein_4b_fp8.safetensors", Adapter: "comfyui"},
		},
	}
	cfg.Storage = storageCfg
	svc := services.NewHandler(cfg, mgo)
	return managergin.NewGinEngine(svc).CreateHandler(), mgo
}

const comfyWorkflowTemplate = `{
  "4": {"class_type": "CheckpointLoaderSimple", "inputs": {"ckpt_name": "${model}"}},
  "6": {"class_type": "CLIPTextEncode", "inputs": {"text": "${prompt}", "clip": ["4", 1]}},
  "5": {"class_type": "EmptyLatentImage", "inputs": {"width": "${width}", "height": "${height}", "batch_size": 1}},
  "3": {"class_type": "KSampler", "inputs": {"seed": "${seed}", "steps": 4, "cfg": 1.0, "denoise": 1,
         "model": ["4", 0], "positive": ["6", 0], "negative": ["6", 0], "latent_image": ["5", 0]}},
  "8": {"class_type": "VAEDecode", "inputs": {"samples": ["3", 0], "vae": ["4", 2]}},
  "9": {"class_type": "SaveImage", "inputs": {"filename_prefix": "toresa", "images": ["8", 0]}}
}`

// TestRefinementFlowComfyUIAdapter 改造链路经 comfyui Adapter 端到端：
// Caption（云端 OpenAI 兼容）→ ComfyUI 生成变体 → MinIO 入库 → 待审。
func TestRefinementFlowComfyUIAdapter(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	comfy := newFakeLocalComfyUI(t)
	comfy.open()
	store, storageCfg := startMinIOStorage(t)
	h, mgo := newComfyRefineEngine(t, fakeOV, fakeGen, comfy, storageCfg)
	ctx := context.Background()

	sourceIDs := collectSomeSources(t, h, mgo, "dog", 1)
	require.Len(t, sourceIDs, 2)

	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       sourceIDs,
		"captionProfile":  "vlm-caption",
		"generateProfile": "comfyui-local",
		"variantCount":    4,
	})
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)

	terminal := waitRefinementTerminal(t, h, taskID)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)

	// 变体入库且文件真实存在（comfyui /view 产物）：每源素材 4 个变体
	for _, id := range sourceIDs {
		variants := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+id+"/variants", nil)
		assets := variants["assets"].([]interface{})
		require.Len(t, assets, 4)
		for _, a := range assets {
			asset := a.(map[string]interface{})
			require.Equal(t, mdb.AssetPendingReview, asset["status"])
			require.Equal(t, "comfyui-local", asset["profile"])
			require.Equal(t, "flux2_klein_4b_fp8.safetensors", asset["model"])
			stored, err := store.Get(ctx, asset["storageKey"].(string))
			require.NoError(t, err)
			require.Equal(t, testPNG(t), stored)
		}
	}

	// 提交到 ComfyUI 的 workflow：占位符已注入（seed 数字、prompt 全文、模型名）
	require.Equal(t, 8, comfy.count())
	ks := comfy.workflows[0]["3"].(map[string]interface{})["inputs"].(map[string]interface{})
	seed, ok := ks["seed"].(float64)
	require.True(t, ok, "seed must be a number after rendering, got %T", ks["seed"])
	require.Greater(t, seed, float64(0))
	text := comfy.workflows[0]["6"].(map[string]interface{})["inputs"].(map[string]interface{})
	require.Equal(t, "A watercolor painting of a golden retriever running in a sunny meadow.", text["text"])
}

// TestRefinementLocalGPUBusy 本地 GPU 互斥（#62/#64）：本地 adapter 任务
// 运行中再触发 → 409 Conflict；任务终态后信号量释放可再次触发。
func TestRefinementLocalGPUBusy(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	comfy := newFakeLocalComfyUI(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newComfyRefineEngine(t, fakeOV, fakeGen, comfy, storageCfg)

	sourceIDs := collectSomeSources(t, h, mgo, "dog", 1)

	// 缺 workflow 模板的 comfyui profile：触发即拒（400 InvalidArgument），
	// 不进异步流程、不占本地 GPU 互斥
	codeBad, taskBad := doTrigger(t, h, sourceIDs, "comfyui-local-nowf")
	require.Equal(t, http.StatusBadRequest, codeBad)
	require.Empty(t, taskBad)

	// 任务 1：gate 关闭，ComfyUI 迟迟不产出 → 任务持有本地 GPU 信号量
	_, task1 := doTrigger(t, h, sourceIDs[:1])
	require.NotEmpty(t, task1)
	waitRefineStatus(t, h, task1, mdb.RefineTaskRunning)

	// 任务 2：占用中被拒绝（409 Conflict），不产生新任务
	code2, task2 := doTrigger(t, h, sourceIDs[1:])
	require.Equal(t, http.StatusConflict, code2)
	require.Empty(t, task2)

	// 放行后任务 1 完成，信号量释放：任务 3（另一条源素材）可正常触发并完成
	comfy.open()
	terminal := waitRefinementTerminal(t, h, task1)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"])
	code3, task3 := doTrigger(t, h, sourceIDs[1:])
	require.Equal(t, http.StatusOK, code3)
	require.NotEmpty(t, task3)
	comfy.open()
	waitRefinementTerminal(t, h, task3)
}

// triggerBody 改造触发请求体（generateProfile 可覆盖）。
func triggerBody(ids []string, generateProfile string) string {
	if generateProfile == "" {
		generateProfile = "comfyui-local"
	}
	raw, _ := json.Marshal(map[string]interface{}{
		"sourceIDs":       ids,
		"captionProfile":  "vlm-caption",
		"generateProfile": generateProfile,
		"variantCount":    4,
	})
	return string(raw)
}

// doTrigger 发起改造触发，返回 HTTP 状态码与 taskID（被拒时为空）。
func doTrigger(t *testing.T, h http.Handler, ids []string, generateProfile ...string) (int, string) {
	t.Helper()
	profile := ""
	if len(generateProfile) > 0 {
		profile = generateProfile[0]
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/collector/manager/material/refinements", strings.NewReader(triggerBody(ids, profile)))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var envelope struct {
		Code int `json:"code"`
		Data struct {
			TaskID string `json:"taskID"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &envelope))
	return rec.Code, envelope.Data.TaskID
}

// waitRefineStatus 轮询改造任务直到达到期望状态。
func waitRefineStatus(t *testing.T, h http.Handler, taskID, want string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		data := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/refinements/"+taskID, nil)
		if data["status"] == want {
			return
		}
		require.True(t, time.Now().Before(deadline), "task %s not %s in time, last: %v", taskID, want, data)
		time.Sleep(10 * time.Millisecond)
	}
}
