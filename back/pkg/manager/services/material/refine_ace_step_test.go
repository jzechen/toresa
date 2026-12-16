/**
 * @Time: 2026/12/14
 * @Author: jzechen
 * @File: refine_ace_step_test.go
 * @Software: GoLand toresa
 */

package material_test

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
	"time"

	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// fakeACEStep ACE-Step 官方 Gradio（7865）simple API 异步队列协议的最小假
// 服务端（material 链路测试用）：POST /gradio_api/upload 接收 a2a 源音频，
// POST /gradio_api/call/__call__ 受理并记录 data 数组，GET 同路径/{event_id}
// 输出 SSE 事件流，GET /gradio_api/file= 返回音频字节；可注入提交失败/
// 上传失败/任务执行失败。payload 非空时按下载调用序返回自定义音频字节
// （音频初筛 #84：需要可解码、内容可控的变体）。
type fakeACEStep struct {
	mu         sync.Mutex
	server     *httptest.Server
	requests   [][]interface{} // 提交的 data 数组
	uploads    [][]byte        // a2a 上传的源音频字节
	failSubmit int             // >0 时提交返回该状态码（服务不可用/故障）
	failUpload int             // >0 时上传返回该状态码
	sseError   bool            // 事件流返回 event: error（任务执行失败）
	// gate 非空时，第 2 个起的事件流先等 gate 放行再输出（注入时序确定性：
	// 测试先等目标变体的提交落账、再注入 sseError，避免产物先于注入完成
	// 导致故障未生效的竞态）
	gate       chan struct{}
	sseStarted int
	payload    func(call int) []byte // 第 n 次音频下载返回的字节（nil 用默认夹具；音频初筛 #84：需要可解码、内容可控的变体）
	downloads  int                   // 音频下载调用计数
}

func newFakeACEStep(t *testing.T) *fakeACEStep {
	t.Helper()
	f := &fakeACEStep{}
	mux := http.NewServeMux()

	mux.HandleFunc("POST /gradio_api/upload", func(w http.ResponseWriter, r *http.Request) {
		if f.failUpload > 0 {
			http.Error(w, "injected upload failure", f.failUpload)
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
		sseError := f.sseError
		f.sseStarted++
		gate := f.gate
		started := f.sseStarted
		f.mu.Unlock()
		if gate != nil && started >= 2 {
			<-gate
			f.mu.Lock()
			sseError = f.sseError
			f.mu.Unlock()
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if sseError {
			_, _ = fmt.Fprint(w, "event: error\ndata: {\"message\":\"CUDA out of memory\"}\n\n")
			return
		}
		data, _ := json.Marshal([]interface{}{map[string]interface{}{
			"path":      "/tmp/gradio/abc/output.wav",
			"url":       fmt.Sprintf("http://%s/gradio_api/file=/tmp/gradio/abc/output.wav", r.Host),
			"orig_name": "output.wav",
			"meta":      map[string]string{"_type": "gradio.FileData"},
		}})
		_, _ = fmt.Fprintf(w, "event: process_starts\ndata: null\n\nevent: complete\ndata: %s\n\n", data)
	})

	// /gradio_api/file={path} 下载（ServeMux 前缀匹配要求以 / 结尾的 pattern，
	// 这里挂 /gradio_api/ 前缀再分流）
	mux.HandleFunc("/gradio_api/", func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/gradio_api/file=") {
			http.NotFound(w, r)
			return
		}
		f.mu.Lock()
		f.downloads++
		call := f.downloads
		payloadFn := f.payload
		f.mu.Unlock()
		body := fakeAudioClip
		if payloadFn != nil {
			body = payloadFn(call)
		}
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write(body)
	})

	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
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

// TestRefinementAudioRegenerationWithACEStep t2a 再生成端到端（票 #81 验收一/
// 二）：audio 源素材 → 云端 audio caption（fake omni）→ ACE-Step t2a 生成
// → 变体音频落 MinIO（assets/{id}/v{n}.wav）→ (source_id, variant_no) 入库
// → 终审队列可见、file 端点可试听（audio/wav）。
func TestRefinementAudioRegenerationWithACEStep(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	ace := newFakeACEStep(t)
	store, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg, ace)
	token := reviewQueueLogin(t, h)

	audioID := insertAudioSource(t, mgo, store, "tune")
	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       []string{audioID},
		"mediaType":       mdb.MediaTypeAudio,
		"mode":            mdb.ModeRegeneration,
		"captionProfile":  "omni-caption",
		"generateProfile": "ace-step-local",
		"variantCount":    4,
	})
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)
	terminal := waitRefinementTerminal(t, h, taskID)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)
	require.Equal(t, mdb.MediaTypeAudio, terminal["mediaType"], "task data: %v", terminal)
	require.Equal(t, mdb.ModeRegeneration, terminal["mode"], "task data: %v", terminal)
	require.EqualValues(t, 1, terminal["doneCount"])
	require.EqualValues(t, 1, terminal["succeededCount"])
	require.EqualValues(t, 0, terminal["failedCount"])

	// 变体入库：4 个音频变体，key 与任务无关（assets/{id}/v{n}.wav，重试幂等），
	// 继承任务 audio 类型；MinIO 对象字节 = ACE-Step 产物
	variants := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+audioID+"/variants", nil)
	assets := variants["assets"].([]interface{})
	require.Len(t, assets, 4)
	var assetIDs []string
	for i, a := range assets {
		asset := a.(map[string]interface{})
		require.Equal(t, mdb.AssetPendingReview, asset["status"])
		require.Equal(t, "ace-step-local", asset["profile"])
		require.Equal(t, "ACE-Step-v1-3.5B", asset["model"])
		require.Equal(t, fmt.Sprintf("assets/%s/v%d.wav", audioID, i+1), asset["storageKey"], "asset: %v", asset)
		stored, err := store.Get(context.Background(), asset["storageKey"].(string))
		require.NoError(t, err)
		require.Equal(t, fakeAudioClip, stored)
		assetIDs = append(assetIDs, asset["assetID"].(string))
	}

	// 提交到 ACE-Step 的 data 数组：prompt = 云端 caption 驱动、seed 数字、wav 容器
	require.Len(t, ace.submitted(), 4, "每变体一次 t2a 提交")
	first := ace.submitted()[0]
	require.Equal(t, "A watercolor painting of a golden retriever running in a sunny meadow.", first[2])
	require.Equal(t, "wav", first[0])
	seed, ok := first[9].(float64)
	require.True(t, ok, "manual_seeds 必须是数字（可复现），got %T", first[9])
	require.Greater(t, seed, float64(0))

	// 终审队列可见（验收四）：4 条 audio 待审项
	queue := authedQueueGET(t, h, token, "")
	require.EqualValues(t, 4, queue["total"])
	items := queue["items"].([]interface{})
	require.Len(t, items, 4)
	for _, it := range items {
		item := it.(map[string]interface{})
		require.Equal(t, mdb.MediaTypeAudio, item["mediaType"], "queue item: %v", item)
		require.Equal(t, mdb.AssetPendingReview, item["status"], "queue item: %v", item)
	}

	// file 端点可试听（验收二）：原字节 + audio/wav
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/assets/"+assetIDs[0]+"/file", nil)
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
	require.Equal(t, "audio/wav", rec.Header().Get("Content-Type"))
	require.Equal(t, fakeAudioClip, rec.Body.Bytes())

	// 源素材描述落 Caption，mediaType=audio 过滤命中
	detail := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+audioID, nil)
	require.Equal(t, "A watercolor painting of a golden retriever running in a sunny meadow.", detail["caption"])
	sources := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources?mediaType=audio", nil)
	require.Equal(t, float64(1), sources["total"])

	// trace 可区分音频再生成任务
	trace := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/trace/"+audioID, nil)
	refinements := trace["refinements"].([]interface{})
	require.Len(t, refinements, 1)
	require.Equal(t, mdb.MediaTypeAudio, refinements[0].(map[string]interface{})["mediaType"])
	require.Equal(t, mdb.ModeRegeneration, refinements[0].(map[string]interface{})["mode"])
}

// TestRefinementAudioRegenerationIdempotentRetry 失败重试留史（票 #115，
// 评审规则 5 在尝试维度下的语义）：首次部分失败（第 2 个变体生成失败）后
// 重新触发成为新尝试——旧尝试的待审变体标 superseded（记录与对象保留），
// 新尝试按 (source_id, attempt, variant_no) 另起新记录，不产生重复变体记录，
// 待审队列恰好一套。
func TestRefinementAudioRegenerationIdempotentRetry(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	ace := newFakeACEStep(t)
	store, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg, ace)

	audioID := insertAudioSource(t, mgo, store, "retry")
	body := map[string]interface{}{
		"sourceIDs":       []string{audioID},
		"mediaType":       mdb.MediaTypeAudio,
		"mode":            mdb.ModeRegeneration,
		"captionProfile":  "omni-caption",
		"generateProfile": "ace-step-local",
		"variantCount":    4,
	}

	// 第一次：任务执行中打挂（SSE 执行失败）→ 任务 failed、源素材停留改造中。
	// gate 先挂上：第 2 个变体的事件流阻塞，等测试确认提交落账并注入
	// sseError 后放行，保证「第 1 变体成功 + 第 2 变体失败」的部分产出状态
	// 可靠复现（注入晚于产物完成是时序竞态）
	ace.mu.Lock()
	ace.gate = make(chan struct{})
	ace.mu.Unlock()
	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", body)
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)
	deadline := time.Now().Add(10 * time.Second)
	for len(ace.submitted()) < 2 {
		require.True(t, time.Now().Before(deadline), "ace-step not called in time")
		time.Sleep(10 * time.Millisecond)
	}
	ace.mu.Lock()
	ace.sseError = true
	close(ace.gate)
	ace.mu.Unlock()
	terminal := waitRefinementTerminal(t, h, taskID)
	require.Equal(t, mdb.RefineTaskFailed, terminal["status"], "task data: %v", terminal)

	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	var sm mdb.SourceMaterial
	require.NoError(t, coll.FindOne(context.Background(), bson.D{{Key: "_id", Value: audioID}}).Decode(&sm))
	require.Equal(t, mdb.SourceMaterialRefining, sm.Status, "失败源素材停留改造中可重试")
	require.Contains(t, sm.RefineError, "generate variant")

	// 第二次：恢复正常后同批重触发 → 新尝试全部成功；旧尝试 v1 留史为 superseded
	ace.mu.Lock()
	ace.sseError = false
	ace.mu.Unlock()
	data = doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", body)
	retryTaskID, _ := data["taskID"].(string)
	require.NotEmpty(t, retryTaskID)
	terminal = waitRefinementTerminal(t, h, retryTaskID)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)

	variants := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+audioID+"/variants", nil)
	assets := variants["assets"].([]interface{})
	require.Len(t, assets, 5, "旧尝试 v1 留史 + 新尝试 4 条（重试不产生重复记录）")
	for i := range assets {
		asset := assets[i].(map[string]interface{})
		status := asset["status"].(string)
		if i == 0 {
			// 旧尝试唯一产出的 v1：标 superseded，不进待审
			require.Equal(t, mdb.AssetSuperseded, status, "旧尝试待审变体应被取代: %v", asset)
			continue
		}
		require.Equal(t, mdb.AssetPendingReview, status, "variant %d: %v", i, asset)
	}

	assetColl, err := mgo.GetCollection("toresa_test", mdb.AssetCollection)
	require.NoError(t, err)
	count, err := assetColl.CountDocuments(context.Background(), bson.D{{Key: "source_id", Value: audioID}})
	require.NoError(t, err)
	require.Equal(t, int64(5), count, "(source_id, attempt, variant_no) 唯一：旧尝试 1 + 新尝试 4")

	for i := range assets {
		asset := assets[i].(map[string]interface{})
		stored, err := store.Get(context.Background(), asset["storageKey"].(string))
		require.NoError(t, err, "留史不删除：两批对象都在")
		require.Equal(t, fakeAudioClip, stored)
	}
}

// TestRefinementAudioTransformWithACEStep a2a 变换端到端（票 #82 验收一/二）：
// audio 源素材 → 云端 audio caption（fake omni）→ ACE-Step a2a（源音频上传 +
// audio2audio 入参，Caption 驱动变换方向）→ 变体音频落 MinIO → (source_id,
// variant_no) 入库 → 任务记录 mode=transform 与 t2a 再生成可区分。
func TestRefinementAudioTransformWithACEStep(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	ace := newFakeACEStep(t)
	store, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg, ace)
	token := reviewQueueLogin(t, h)

	audioID := insertAudioSource(t, mgo, store, "transform")
	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       []string{audioID},
		"mediaType":       mdb.MediaTypeAudio,
		"mode":            mdb.ModeTransform,
		"captionProfile":  "omni-caption",
		"generateProfile": "ace-step-local",
		"variantCount":    4,
	})
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)
	terminal := waitRefinementTerminal(t, h, taskID)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)
	require.Equal(t, mdb.MediaTypeAudio, terminal["mediaType"], "task data: %v", terminal)
	require.Equal(t, mdb.ModeTransform, terminal["mode"], "任务记录按 mode 与再生成区分（验收二）")

	// a2a 提交形状：每变体先上传源音频（MinIO 原字节），data[19] 打开
	// audio2audio、[21] FileData 引用服务端路径、时长取源音频时长（毫秒→秒）
	require.Len(t, ace.submitted(), 4, "每变体一次 a2a 提交")
	require.Len(t, ace.uploaded(), 4, "每变体一次源音频上传")
	for i, submitted := range ace.submitted() {
		require.Len(t, submitted, 24)
		require.Equal(t, true, submitted[19], "第 %d 次提交 audio2audio_enable 应打开", i+1)
		require.Equal(t, 0.5, submitted[20], "ref_audio_strength 官方默认")
		ref, ok := submitted[21].(map[string]interface{})
		require.True(t, ok, "ref_audio_input 应为 FileData，got %T", submitted[21])
		require.Equal(t, "/tmp/gradio/upload/source.wav", ref["path"])
		require.EqualValues(t, 1.5, submitted[1], "audio_duration 取源素材时长（1500ms→1.5s，保留源结构）")
		require.Equal(t, "A watercolor painting of a golden retriever running in a sunny meadow.", submitted[2],
			"caption 驱动变换方向")
		seed, ok := submitted[9].(float64)
		require.True(t, ok, "manual_seeds 必须是数字（可复现），got %T", submitted[9])
		require.Greater(t, seed, float64(0))
	}
	for _, uploaded := range ace.uploaded() {
		require.Equal(t, fakeAudioClip, uploaded, "源音频按 storage_key 从 MinIO 取流上传")
	}

	// 变体入库：4 个音频变体，key/继承类型与 t2a 同构（同 #81 幂等形状）
	variants := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+audioID+"/variants", nil)
	assets := variants["assets"].([]interface{})
	require.Len(t, assets, 4)
	var assetIDs []string
	for i, a := range assets {
		asset := a.(map[string]interface{})
		require.Equal(t, mdb.AssetPendingReview, asset["status"])
		require.Equal(t, "ace-step-local", asset["profile"])
		require.Equal(t, fmt.Sprintf("assets/%s/v%d.wav", audioID, i+1), asset["storageKey"])
		stored, err := store.Get(context.Background(), asset["storageKey"].(string))
		require.NoError(t, err)
		require.Equal(t, fakeAudioClip, stored)
		assetIDs = append(assetIDs, asset["assetID"].(string))
	}

	// 终审队列与试听（同 t2a 语义）：4 条 audio 待审项
	queue := authedQueueGET(t, h, token, "")
	require.EqualValues(t, 4, queue["total"])

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/assets/"+assetIDs[0]+"/file", nil)
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "audio/wav", rec.Header().Get("Content-Type"))

	// trace 可按 mode 区分 transform 与 regeneration 任务（验收二）
	trace := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/trace/"+audioID, nil)
	refinements := trace["refinements"].([]interface{})
	require.Len(t, refinements, 1)
	require.Equal(t, mdb.ModeTransform, refinements[0].(map[string]interface{})["mode"])
	require.Equal(t, mdb.MediaTypeAudio, refinements[0].(map[string]interface{})["mediaType"])
}

// TestRefinementAudioGenerateProfileRejected 触发即拒（#81/#82）：
//   - audio + 生图型 generate profile（OpenAI 主干）：regeneration 与 transform
//     都在每个变体上报错，触发时即拒绝；
//   - 被拒触发不残留任务、不置源素材"改造中"、不占本地 GPU 互斥；
//   - 对照组：audio + ace-step + transform（a2a，#82）可正常触发（guard 不误伤）。
func TestRefinementAudioGenerateProfileRejected(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	store, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	audioID := insertAudioSource(t, mgo, store, "reject")
	trigger := func(mode, generateProfile string) map[string]interface{} {
		return map[string]interface{}{
			"sourceIDs":       []string{audioID},
			"mediaType":       mdb.MediaTypeAudio,
			"mode":            mode,
			"captionProfile":  "omni-caption",
			"generateProfile": generateProfile,
			"variantCount":    4,
		}
	}

	// 生图型 profile（OpenAI 主干，无音频能力）：regeneration 触发即拒
	require.Equal(t, http.StatusBadRequest,
		doJSONStatus(t, h, http.MethodPost, "/v1/collector/manager/material/refinements",
			trigger(mdb.ModeRegeneration, "image-gen")))

	// 生图型 profile：transform 同样触发即拒
	require.Equal(t, http.StatusBadRequest,
		doJSONStatus(t, h, http.MethodPost, "/v1/collector/manager/material/refinements",
			trigger(mdb.ModeTransform, "image-gen")))

	// 无任务残留、源素材保持"已采集"、生成端未被调用
	refineColl, err := mgo.GetCollection("toresa_test", mdb.RefineTaskCollection)
	require.NoError(t, err)
	count, err := refineColl.CountDocuments(context.Background(), bson.D{})
	require.NoError(t, err)
	require.Equal(t, int64(0), count, "被拒绝的触发不应残留任务")

	sourceColl, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	var sm mdb.SourceMaterial
	require.NoError(t, sourceColl.FindOne(context.Background(), bson.D{{Key: "_id", Value: audioID}}).Decode(&sm))
	require.Equal(t, mdb.SourceMaterialCollected, sm.Status, "被拒绝的触发不应改动源素材状态")

	// 对照组：audio + ace-step + transform（a2a）可正常触发（guard 不误伤）
	require.Equal(t, http.StatusOK,
		doJSONStatus(t, h, http.MethodPost, "/v1/collector/manager/material/refinements",
			trigger(mdb.ModeTransform, "ace-step-local")))
}

// TestRefinementACEStepUnavailable ACE-Step 服务不可用（验收四）：任务失败并
// 带明确错误信息（源素材 refine_error 可重试，变体级失败不静默吞掉）。
func TestRefinementACEStepUnavailable(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	ace := newFakeACEStep(t)
	store, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg, ace)

	ace.mu.Lock()
	ace.failSubmit = http.StatusServiceUnavailable // 服务不可用（未拉起/换班中）
	ace.mu.Unlock()

	audioID := insertAudioSource(t, mgo, store, "down")
	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       []string{audioID},
		"mediaType":       mdb.MediaTypeAudio,
		"mode":            mdb.ModeRegeneration,
		"captionProfile":  "omni-caption",
		"generateProfile": "ace-step-local",
		"variantCount":    4,
	})
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)
	terminal := waitRefinementTerminal(t, h, taskID)
	require.Equal(t, mdb.RefineTaskFailed, terminal["status"], "task data: %v", terminal)
	require.Contains(t, terminal["error"], "1/1 source materials failed", "task data: %v", terminal)

	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	var sm mdb.SourceMaterial
	require.NoError(t, coll.FindOne(context.Background(), bson.D{{Key: "_id", Value: audioID}}).Decode(&sm))
	require.Equal(t, mdb.SourceMaterialRefining, sm.Status, "失败源素材停留改造中可重试")
	require.Contains(t, sm.RefineError, "generate variant 1")
	require.Contains(t, sm.RefineError, "submit ace-step task failed", "错误信息应可定位到 ACE-Step 调用")

	// 恢复后同批重触发幂等恢复（#62 失败语义：拉起服务 → 重新触发）
	ace.mu.Lock()
	ace.failSubmit = 0
	ace.mu.Unlock()
	data = doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       []string{audioID},
		"mediaType":       mdb.MediaTypeAudio,
		"mode":            mdb.ModeRegeneration,
		"captionProfile":  "omni-caption",
		"generateProfile": "ace-step-local",
		"variantCount":    4,
	})
	retryTaskID, _ := data["taskID"].(string)
	terminal = waitRefinementTerminal(t, h, retryTaskID)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)
}
