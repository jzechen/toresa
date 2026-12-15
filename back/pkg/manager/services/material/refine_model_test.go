/**
 * @Time: 2026/12/15
 * @Author: jzechen
 * @File: refine_model_test.go
 * @Software: GoLand toresa
 */

package material_test

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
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
	"github.com/jzechen/toresa/pkg/manager/storage"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// testGLB 最小 glb 载荷（12 字节 header + JSON chunk 头），仅作 MinIO 对象
// 回放断言，不要求可解析。
var testGLB = append([]byte("glTF\x02\x00\x00\x00"), make([]byte, 16)...)

// newFakeSourceImageServer 图片源假服务端：任意路径回放 testPNG（image 源
// 素材实时代理形态，SourceURL 直取）。
func newFakeSourceImageServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(testPNG(t))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// ---------------------------------------------------------------------------
// 图生 3D 改造链路（#75）：image 源素材 → 图生 3D（无 caption 腿，源图直驱）
// → glb 变体 + 快照入 MinIO → 待审。fake ComfyUI 侧协议见 generation 包的
// comfyui_model_test（本文件只做缝隙 A 的编排与契约）。

// fakeLocalComfy3D 图生 3D 假服务端（缝隙 A）：/prompt 受理，/history 按
// gate 放行产出 glb + 快照 PNG，/view 按文件名回放，/upload/image 接受源图。
type fakeLocalComfy3D struct {
	mu        sync.Mutex
	server    *httptest.Server
	workflows []map[string]interface{}
	gate      bool
	viewGLB   []byte
	viewSnap  []byte
	uploads   [][]byte
}

func newFakeLocalComfy3D(t *testing.T) *fakeLocalComfy3D {
	t.Helper()
	f := &fakeLocalComfy3D{viewGLB: testGLB, viewSnap: testPNG(t)}
	mux := http.NewServeMux()
	mux.HandleFunc("/upload/image", func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseMultipartForm(32<<20))
		file, _, err := r.FormFile("image")
		require.NoError(t, err)
		defer file.Close()
		raw, err := io.ReadAll(file)
		require.NoError(t, err)
		f.mu.Lock()
		f.uploads = append(f.uploads, raw)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name": "source.png", "subfolder": ""}`))
	})
	mux.HandleFunc("/prompt", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Prompt map[string]interface{} `json:"prompt"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		f.mu.Lock()
		f.workflows = append(f.workflows, body.Prompt)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"prompt_id": "m1", "number": 1}`))
	})
	mux.HandleFunc("/history/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		gate := f.gate
		f.mu.Unlock()
		if !gate {
			_, _ = w.Write([]byte(`{}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"m1": {"status": {"status_str": "success", "completed": true, "messages": []}, "outputs": {` +
			`"20": {"gltf": [{"filename": "mesh_00001_.glb", "subfolder": "", "type": "output"}]},` +
			`"21": {"images": [{"filename": "toresa3d_00001_.png", "subfolder": "", "type": "output"}]}}}}`))
	})
	mux.HandleFunc("/view", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("filename") {
		case "mesh_00001_.glb":
			_, _ = w.Write(f.viewGLB)
		case "toresa3d_00001_.png":
			_, _ = w.Write(f.viewSnap)
		default:
			http.NotFound(w, r)
		}
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeLocalComfy3D) open() {
	f.mu.Lock()
	f.gate = true
	f.mu.Unlock()
}

func (f *fakeLocalComfy3D) uploaded() [][]byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]byte(nil), f.uploads...)
}

// modelWorkflowTemplate 模型 workflow 模板（与 generation 包测试同构：
// ${image}/${seed} 占位、SaveGLB 出 glb、SaveImage 出快照）。
const modelWorkflow3D = `{
  "10": {"class_type": "LoadImage", "inputs": {"image": "${source}"}},
  "1": {"class_type": "Hunyuan3Dv2", "inputs": {"image": ["10", 0], "seed": "${seed}"}},
  "20": {"class_type": "SaveGLB", "inputs": {"mesh": ["1", 0], "filename_prefix": "toresa3d"}},
  "21": {"class_type": "SaveImage", "inputs": {"filename_prefix": "toresa3d", "images": ["1", 1]}}
}`

// newModelRefineEngine 组装 3D 改造链路测试环境：comfyui-3d profile（模型
// workflow 模板）+ 可选快照评分 profile（scoreURL 非空时配 model-score）；
// 无评分时初筛关闭（变体直接待审）。
func newModelRefineEngine(t *testing.T, comfy *fakeLocalComfy3D, scoreURL string) (http.Handler, mdb.Interface, *storage.Client) {
	t.Helper()
	fakeOV := newFakeOpenverse(t)
	mgo := startMongo(t)
	cfg := newTestConfig(fakeOV.baseURL())
	profiles := []config.ProviderProfile{
		{Name: "vlm-caption", Type: "caption", BaseURL: fakeOV.server.URL, Model: "qwen-vl"},
		{Name: "comfyui-3d", Type: "generate", BaseURL: comfy.server.URL, Model: "hunyuan3d-2mini", Adapter: "comfyui", Workflow: modelWorkflow3D, WaitTimeout: 1800},
		// OpenAI 兼容生图主干（无 ModelGenerator 能力）：model 任务触发即拒用例用
		{Name: "image-gen", Type: "generate", BaseURL: fakeOV.server.URL, Model: "wanx-v1"},
	}
	screeningCfg := config.ScreeningConfig{}
	if scoreURL != "" {
		profiles = append(profiles, config.ProviderProfile{
			Name: "model-score", Type: config.ProviderTypeScore, BaseURL: scoreURL, Model: "qwen3.8-omni-flash",
		})
		screeningCfg.Model = config.ModelScreeningConfig{Profile: "model-score", ScoreThreshold: 6, MinTriangles: 1}
	}
	cfg.Generation = config.GenerationConfig{Profiles: profiles, Screening: screeningCfg}
	store, storageCfg := startMinIOStorage(t)
	cfg.Storage = storageCfg
	svc := services.NewHandler(cfg, mgo)
	return managergin.NewGinEngine(svc).CreateHandler(), mgo, store
}

// insertImageSource 直插一条 image 类型源素材（实时代理形态：无 MinIO
// 对象，SourceURL 指向可用的图片服务）。
func insertImageSource(t *testing.T, mgo mdb.Interface, sourceURL, keyword string) string {
	t.Helper()
	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	now := time.Now()
	sm := mdb.SourceMaterial{
		Id_:         "img-src-" + keyword,
		MediaType:   mdb.MediaTypeImage,
		Keyword:     keyword,
		Title:       "Test photo " + keyword,
		SourceURL:   sourceURL,
		Thumbnail:   sourceURL,
		License:     "by",
		Attribution: "Test photo",
		Status:      mdb.SourceMaterialCollected,
		CollectedAt: now,
		UpdatedAt:   now,
	}
	_, err = coll.InsertOne(context.Background(), sm)
	require.NoError(t, err)
	return sm.Id_
}

// triggerModel3D 对单条 image 源素材触发 3D 改造（缺省契约：无 captionProfile、
// mode=transform），等待任务终态并返回终态 data。
func triggerModel3D(t *testing.T, h http.Handler, sourceID string, overrides map[string]interface{}) map[string]interface{} {
	t.Helper()
	body := map[string]interface{}{
		"sourceIDs":       []string{sourceID},
		"mediaType":       mdb.MediaTypeModel,
		"mode":            mdb.ModeTransform,
		"generateProfile": "comfyui-3d",
		"variantCount":    4,
	}
	for k, v := range overrides {
		if v == nil {
			delete(body, k)
		} else {
			body[k] = v
		}
	}
	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", body)
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)
	return waitRefinementTerminal(t, h, taskID)
}

// TestRefinementFlowModel3D 端到端（票面完成标准）：一条 image 源素材产出
// 3D 变体入库（待审）——glb 变体 + 快照对象入 MinIO、Asset 落库
// media_type=model、无 caption 腿（源素材 Caption 保持为空）。
func TestRefinementFlowModel3D(t *testing.T) {
	comfy := newFakeLocalComfy3D(t)
	comfy.open()
	imgSrv := newFakeSourceImageServer(t)
	h, mgo, store := newModelRefineEngine(t, comfy, "")

	sourceID := insertImageSource(t, mgo, imgSrv.URL+"/source.png", "dog")
	terminal := triggerModel3D(t, h, sourceID, nil)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)
	require.Equal(t, mdb.MediaTypeModel, terminal["mediaType"])
	require.Equal(t, mdb.ModeTransform, terminal["mode"])

	ctx := context.Background()
	variants := variantsOf(t, h, sourceID)
	require.Len(t, variants, 4)
	for i, a := range variants {
		require.Equal(t, mdb.AssetPendingReview, a["status"])
		// 变体落库 media_type=model（AssetRsp 不外露 mediaType，直查文档）
		doc := assetDoc(t, mgo, a["assetID"].(string))
		require.Equal(t, mdb.MediaTypeModel, doc["media_type"])
		require.Equal(t, "comfyui-3d", a["profile"])
		// glb 对象真实存在，key 形如 assets/{src}/v{n}.glb
		key, _ := a["storageKey"].(string)
		require.Contains(t, key, ".glb")
		stored, err := store.Get(ctx, key)
		require.NoError(t, err)
		require.Equal(t, testGLB, stored)
		// 快照随产物入 MinIO：Asset.snapshot_key 仅打分用与备查（#71）
		snapKey, _ := doc["snapshot_key"].(string)
		require.NotEmpty(t, snapKey)
		require.Contains(t, snapKey, ".snapshot.png")
		snap, err := store.Get(ctx, snapKey)
		require.NoError(t, err)
		require.Equal(t, testPNG(t), snap)
		_ = i
	}

	// 无 caption 腿：源素材 Caption 保持为空、状态进待审
	var sm mdb.SourceMaterial
	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	require.NoError(t, coll.FindOne(ctx, bson.M{"_id": sourceID}).Decode(&sm))
	require.Empty(t, sm.Caption)
	require.Equal(t, mdb.SourceMaterialPendingReview, sm.Status)

	// 源图经 /upload/image 上传进 ComfyUI（每变体一次）
	require.Len(t, comfy.uploaded(), 4)
}

// TestRefinementModelTriggerContract 触发即拒契约（#75）：
//   - model 任务不要求 captionProfile（无 caption 腿，契约缺口显式定夺）；
//   - image/audio 任务维持 required 语义（缺 captionProfile 400，向后兼容）；
//   - model 仅支持 transform（regeneration 无意义，400）；
//   - 源类型映射：model 任务接受 image 源、拒绝 audio 源；
//   - 生成端能力断言：非 comfyui（无 ModelGenerator）profile 400。
func TestRefinementModelTriggerContract(t *testing.T) {
	comfy := newFakeLocalComfy3D(t)
	imgSrv := newFakeSourceImageServer(t)
	h, mgo, store := newModelRefineEngine(t, comfy, "")

	imgID := insertImageSource(t, mgo, imgSrv.URL+"/source.png", "cat")
	audioID := insertAudioSource(t, mgo, store, "tone")

	// model 任务不带 captionProfile：受理（200）
	code := doJSONStatus(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       []string{imgID},
		"mediaType":       mdb.MediaTypeModel,
		"mode":            mdb.ModeTransform,
		"generateProfile": "comfyui-3d",
		"variantCount":    4,
	})
	require.Equal(t, http.StatusOK, code)

	// image 任务缺 captionProfile：维持既有 required 语义（400）
	code = doJSONStatus(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       []string{imgID},
		"generateProfile": "comfyui-3d",
		"variantCount":    4,
	})
	require.Equal(t, http.StatusBadRequest, code)

	// model + regeneration：3D 仅图生 3D（transform），400
	code = doJSONStatus(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       []string{imgID},
		"mediaType":       mdb.MediaTypeModel,
		"mode":            mdb.ModeRegeneration,
		"generateProfile": "comfyui-3d",
		"variantCount":    4,
	})
	require.Equal(t, http.StatusBadRequest, code)

	// model 任务混入 audio 源：源类型映射不符，整批拒绝（400）
	code = doJSONStatus(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       []string{imgID, audioID},
		"mediaType":       mdb.MediaTypeModel,
		"mode":            mdb.ModeTransform,
		"generateProfile": "comfyui-3d",
		"variantCount":    4,
	})
	require.Equal(t, http.StatusBadRequest, code)

	// 生成端无 ModelGenerator 能力（OpenAI 兼容生图主干）：触发即拒 400
	code = doJSONStatus(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       []string{imgID},
		"mediaType":       mdb.MediaTypeModel,
		"mode":            mdb.ModeTransform,
		"generateProfile": "image-gen",
		"variantCount":    4,
	})
	require.Equal(t, http.StatusBadRequest, code)
}

// ---------------------------------------------------------------------------
// 3D 初筛（#75：规则层 + 快照 vl 打分，无指纹判重）

// minimalParseableGLB 构造可解析的极小 glb（header + JSON chunk，meshes 空
// → 面数 0）：面数规则用例的受控输入（testGLB 不可解析，只用于回放断言）。
func minimalParseableGLB(t *testing.T) []byte {
	t.Helper()
	js := []byte(`{"asset": {"version": "2.0"}, "meshes": []}`)
	out := make([]byte, 0, 20+len(js))
	out = append(out, "glTF"...)
	out = binary.LittleEndian.AppendUint32(out, 2)
	out = binary.LittleEndian.AppendUint32(out, 0)
	out = binary.LittleEndian.AppendUint32(out, uint32(len(js)))
	out = append(out, "JSON"...)
	out = append(out, js...)
	for len(out)%4 != 0 {
		out = append(out, ' ')
	}
	binary.LittleEndian.PutUint32(out[8:12], uint32(len(out)))
	return out
}

// TestRefinementModelScreeningRules 面数规则（#75 初筛第一层）：glb 可解析
// 但面数低于下限的变体被淘汰（原因 score_below_threshold、分数 0），且不再
// 消耗云端快照评分调用。
func TestRefinementModelScreeningRules(t *testing.T) {
	comfy := newFakeLocalComfy3D(t)
	comfy.open()
	comfy.mu.Lock()
	comfy.viewGLB = minimalParseableGLB(t) // 面数 0
	comfy.mu.Unlock()
	score := newFakeAudioScore(t, 8)
	imgSrv := newFakeSourceImageServer(t)

	// 手工装配：MinTriangles=1 的 3D 初筛配置
	fakeOV := newFakeOpenverse(t)
	mgo := startMongo(t)
	cfg := newTestConfig(fakeOV.baseURL())
	cfg.Generation = config.GenerationConfig{
		Profiles: []config.ProviderProfile{
			{Name: "comfyui-3d", Type: "generate", BaseURL: comfy.server.URL, Model: "hunyuan3d-2mini", Adapter: "comfyui", Workflow: modelWorkflow3D},
			{Name: "model-score", Type: config.ProviderTypeScore, BaseURL: score.server.URL, Model: "qwen3.8-omni-flash"},
		},
		Screening: config.ScreeningConfig{Model: config.ModelScreeningConfig{
			Profile: "model-score", MinTriangles: 1,
		}},
	}
	_, storageCfg := startMinIOStorage(t)
	cfg.Storage = storageCfg
	h := managergin.NewGinEngine(services.NewHandler(cfg, mgo)).CreateHandler()

	sourceID := insertImageSource(t, mgo, imgSrv.URL+"/source.png", "thin")
	terminal := triggerModel3D(t, h, sourceID, nil)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)

	for _, a := range variantsOf(t, h, sourceID) {
		require.Equal(t, mdb.AssetRejected, a["status"])
		require.Equal(t, mdb.AssetRejectLowScore, a["rejectReason"])
		require.InDelta(t, 0, a["score"], 0.0001)
	}
	require.Equal(t, 0, score.callCount(), "规则淘汰的变体不消耗云端评分调用")
}

// TestRefinementModelScreeningSnapshotScoring 快照 vl 打分（#75 初筛第二层）：
// 快照按图像形态（data URL）喂 score 类 profile；低于阈值的变体淘汰、达标
// 的进入待审；快照分数持久化供终审对照。
func TestRefinementModelScreeningSnapshotScoring(t *testing.T) {
	comfy := newFakeLocalComfy3D(t)
	comfy.open()
	comfy.mu.Lock()
	comfy.viewGLB = minimalParseableGLB(t)
	comfy.mu.Unlock()
	// 按调用序：v1 达标 8、v2 低分 3、v3 达标 8、v4 低分 3
	score := newFakeAudioScore(t, 8, 3, 8, 3)
	imgSrv := newFakeSourceImageServer(t)

	fakeOV := newFakeOpenverse(t)
	mgo := startMongo(t)
	cfg := newTestConfig(fakeOV.baseURL())
	cfg.Generation = config.GenerationConfig{
		Profiles: []config.ProviderProfile{
			{Name: "comfyui-3d", Type: "generate", BaseURL: comfy.server.URL, Model: "hunyuan3d-2mini", Adapter: "comfyui", Workflow: modelWorkflow3D},
			{Name: "model-score", Type: config.ProviderTypeScore, BaseURL: score.server.URL, Model: "qwen3.8-omni-flash"},
		},
		Screening: config.ScreeningConfig{Model: config.ModelScreeningConfig{
			Profile: "model-score", ScoreThreshold: 6,
		}},
	}
	_, storageCfg := startMinIOStorage(t)
	cfg.Storage = storageCfg
	h := managergin.NewGinEngine(services.NewHandler(cfg, mgo)).CreateHandler()

	sourceID := insertImageSource(t, mgo, imgSrv.URL+"/source.png", "scored")
	terminal := triggerModel3D(t, h, sourceID, nil)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)

	variants := variantsOf(t, h, sourceID)
	require.Len(t, variants, 4)
	require.Equal(t, mdb.AssetPendingReview, variants[0]["status"])
	require.Equal(t, mdb.AssetRejected, variants[1]["status"])
	require.Equal(t, mdb.AssetPendingReview, variants[2]["status"])
	require.Equal(t, mdb.AssetRejected, variants[3]["status"])
	require.InDelta(t, 8, variants[0]["score"], 0.0001)
	require.InDelta(t, 3, variants[1]["score"], 0.0001)

	// 打分请求形状：快照 PNG 以 image data URL 内嵌（复用图像评分形状）
	reqs := score.requests()
	require.Len(t, reqs, 4)
	content := reqs[0]["messages"].([]interface{})[0].(map[string]interface{})["content"].([]interface{})
	var imageURL string
	for _, block := range content {
		b := block.(map[string]interface{})
		if b["type"] == "image_url" {
			imageURL = b["image_url"].(map[string]interface{})["url"].(string)
		}
	}
	require.True(t, strings.HasPrefix(imageURL, "data:image/png;base64,"), "score input: %q", imageURL)
}
