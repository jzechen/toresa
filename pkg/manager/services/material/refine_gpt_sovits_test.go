/**
 * @Time: 2026/12/14
 * @Author: jzechen
 * @File: refine_gpt_sovits_test.go
 * @Software: GoLand toresa
 */

package material_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	managergin "github.com/jzechen/toresa/pkg/manager/server/engine/gin"
	"github.com/jzechen/toresa/pkg/manager/server/engine/gin/middleware"
	"github.com/jzechen/toresa/pkg/manager/services"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// fakeCloneClip GPT-SoVITS 产物音频字节：仅用于 MinIO 落对象与字节回读比对，
// 不要求可解码。
var fakeCloneClip = []byte("RIFF0000WAVEfmt fake-gpt-sovits-clone-output")

// gptsovitsTestRefAudioRemote 共享目录在 GPT-SoVITS 服务端可见的路径前缀
// （测试约定值，模拟 Windows 侧 D:/toresa/ref-audio）。
const gptsovitsTestRefAudioRemote = "/srv/ref-audio"

// fakeGPTSoVITS GPT-SoVITS api_v2（9880）的最小假服务端（material 链路测试
// 用）：POST /tts 记录请求体并返回克隆音频字节；可注入失败状态码（服务
// 不可用/故障场景）。
type fakeGPTSoVITS struct {
	mu       sync.Mutex
	server   *httptest.Server
	requests []map[string]interface{} // /tts 请求体
	fail     int                      // >0 时返回该状态码
}

func newFakeGPTSoVITS(t *testing.T) *fakeGPTSoVITS {
	t.Helper()
	f := &fakeGPTSoVITS{}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /tts", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		fail := f.fail
		f.mu.Unlock()
		if fail > 0 {
			http.Error(w, "injected tts failure", fail)
			return
		}
		var body map[string]interface{}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		f.mu.Lock()
		f.requests = append(f.requests, body)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write(fakeCloneClip)
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeGPTSoVITS) submitted() []map[string]interface{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]interface{}(nil), f.requests...)
}

// newGPTSoVITSTestEngine 与 newAdminRefineTestEngine 同构的缝隙 A 装配
// （Mongo + fakeOpenverse + fakeGeneration + fakeACEStep + fakeGPTSoVITS +
// MinIO），generate profile 额外带 gpt-sovits-local（目录映射齐全，供克隆
// 链路端到端）与 gpt-sovits-broken（目录映射缺失，供触发即拒断言）。
func newGPTSoVITSTestEngine(t *testing.T, fakeOV *fakeOpenverse, fakeGen *fakeGeneration, storageCfg config.StorageConfig, gs *fakeGPTSoVITS, refAudioDir string) (http.Handler, mdb.Interface) {
	t.Helper()
	middleware.InitJWT([]byte(reviewQueueTestSecret))
	mgo := startMongo(t)
	cfg := newTestConfig(fakeOV.baseURL())
	cfg.Generation = config.GenerationConfig{
		Profiles: []config.ProviderProfile{
			{Name: "vlm-caption", Type: "caption", BaseURL: fakeGen.server.URL, APIKey: "sk-cap", Model: "qwen-vl"},
			{Name: "omni-caption", Type: "audio-caption", BaseURL: fakeGen.server.URL, APIKey: "sk-omni", Model: "qwen3.8-omni-flash"},
			{Name: "image-gen", Type: "generate", BaseURL: fakeGen.server.URL, APIKey: "sk-gen", Model: "wanx-v1"},
			{Name: "ace-step-local", Type: "generate", BaseURL: newFakeACEStep(t).server.URL, Model: "ACE-Step-v1-3.5B", Adapter: "ace-step"},
			{Name: "gpt-sovits-local", Type: "generate", BaseURL: gs.server.URL, Model: "gpt-sovits-v2pro", Adapter: "gpt-sovits",
				RefAudioDir: refAudioDir, RefAudioRemote: gptsovitsTestRefAudioRemote},
			{Name: "gpt-sovits-broken", Type: "generate", BaseURL: gs.server.URL, Model: "gpt-sovits-v2pro", Adapter: "gpt-sovits"},
		},
	}
	cfg.Storage = storageCfg
	cfg.Admin = config.AdminConfig{
		Username:  "admin",
		Password:  "review-pass",
		JWTSecret: reviewQueueTestSecret,
		TokenTTL:  time.Hour,
	}
	svc := services.NewHandler(cfg, mgo)
	return managergin.NewGinEngine(svc).CreateHandler(), mgo
}

// TestRefinementVoiceCloningEndToEnd 语音克隆端到端（票 #83 验收一/二/三）：
// audio 源素材 → 云端 audio caption 转写形态（逐字转写指令）→ 转写文本落
// 源素材 Caption → GPT-SoVITS 同转写文本 × N 次克隆推理（参考音频路径随
// 请求下发）→ 变体音频落 MinIO（assets/{id}/v{n}.wav）→ (source_id,
// variant_no) 入库 → 待审队列可见。
func TestRefinementVoiceCloningEndToEnd(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	gs := newFakeGPTSoVITS(t)
	store, storageCfg := startMinIOStorage(t)
	refDir := t.TempDir()
	h, mgo := newGPTSoVITSTestEngine(t, fakeOV, fakeGen, storageCfg, gs, refDir)
	token := reviewQueueLogin(t, h)

	audioID := insertAudioSource(t, mgo, store, "clone")
	transcription := "A watercolor painting of a golden retriever running in a sunny meadow."
	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       []string{audioID},
		"mediaType":       mdb.MediaTypeAudio,
		"mode":            mdb.ModeRegeneration,
		"captionProfile":  "omni-caption",
		"generateProfile": "gpt-sovits-local",
		"variantCount":    4,
	})
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)
	terminal := waitRefinementTerminal(t, h, taskID)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)
	require.EqualValues(t, 1, terminal["succeededCount"])

	// caption 腿走 ASR 转写形态：逐字转写指令（同 audio-caption profile 类型、
	// prompt 不同，#61 第 4 条），音频按 input_audio 下发
	fakeGen.mu.Lock()
	captionReqs := append([]map[string]interface{}(nil), fakeGen.captionReqs...)
	fakeGen.mu.Unlock()
	require.Len(t, captionReqs, 1)
	contents := captionReqs[0]["messages"].([]interface{})[0].(map[string]interface{})["content"].([]interface{})
	promptText := contents[0].(map[string]interface{})["text"].(string)
	require.Contains(t, promptText, "转写", "语音克隆任务的 caption prompt 是转写指令: %q", promptText)
	require.NotContains(t, promptText, "描述", "不是 t2a 的描述指令")
	_, hasAudio := contents[1].(map[string]interface{})["input_audio"]
	require.True(t, hasAudio, "转写请求按 input_audio 下发源音频")

	// 转写文本存源素材 Caption，业务端可见（验收二）
	detail := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+audioID, nil)
	require.Equal(t, transcription, detail["caption"])

	// 克隆调用形状：同转写文本 × 4 次推理，ref_audio_path 指向共享目录里的
	// 确定性文件（source_id + 源容器扩展名）
	submitted := gs.submitted()
	require.Len(t, submitted, 4, "每变体一次克隆推理")
	refPath := gptsovitsTestRefAudioRemote + "/" + audioID + ".mp3"
	for _, body := range submitted {
		require.Equal(t, transcription, body["text"], "同转写文本（克隆输出内容与查重参照）")
		require.Equal(t, transcription, body["prompt_text"])
		require.Equal(t, refPath, body["ref_audio_path"])
		require.Equal(t, false, body["streaming_mode"])
		seed, ok := body["seed"].(float64)
		require.True(t, ok, "seed 必须是数字（可复现），got %T", body["seed"])
		require.Greater(t, seed, float64(0))
	}

	// 参考音频已导出到共享目录：字节 = 源素材对象（MinIO 里的源语音）
	exported, err := os.ReadFile(filepath.Join(refDir, audioID+".mp3"))
	require.NoError(t, err, "参考音频须导出到 refAudioDir")
	require.Equal(t, fakeAudioClip, exported)

	// 变体入库：4 个音频变体，key 与任务无关（assets/{id}/v{n}.wav，重试幂等），
	// MinIO 对象字节 = GPT-SoVITS 产物
	variants := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+audioID+"/variants", nil)
	assets := variants["assets"].([]interface{})
	require.Len(t, assets, 4)
	var assetIDs []string
	for i, a := range assets {
		asset := a.(map[string]interface{})
		require.Equal(t, mdb.AssetPendingReview, asset["status"])
		require.Equal(t, "gpt-sovits-local", asset["profile"])
		require.Equal(t, "gpt-sovits-v2pro", asset["model"])
		require.Equal(t, transcription, asset["prompt"], "变体 prompt = 转写文本（可追溯）")
		require.Equal(t, fmt.Sprintf("assets/%s/v%d.wav", audioID, i+1), asset["storageKey"], "asset: %v", asset)
		stored, err := store.Get(context.Background(), asset["storageKey"].(string))
		require.NoError(t, err)
		require.Equal(t, fakeCloneClip, stored)
		assetIDs = append(assetIDs, asset["assetID"].(string))
	}

	// file 端点可试听：原字节 + audio/wav
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/assets/"+assetIDs[0]+"/file", nil)
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
	require.Equal(t, "audio/wav", rec.Header().Get("Content-Type"))

	// 待审队列可见（验收四）：4 条 audio 待审项
	queue := authedQueueGET(t, h, token, "")
	require.EqualValues(t, 4, queue["total"])
	items := queue["items"].([]interface{})
	require.Len(t, items, 4)
	for _, it := range items {
		item := it.(map[string]interface{})
		require.Equal(t, mdb.MediaTypeAudio, item["mediaType"], "queue item: %v", item)
	}
}

// TestRefinementVoiceCloningUnavailableThenRecover GPT-SoVITS 服务不可用
// （票 #83 验收四）：任务失败、源素材停留"改造中"并带明确 refine_error；
// 服务恢复后同批重触发成功，变体按 (source_id, variant_no) 幂等不重复。
func TestRefinementVoiceCloningUnavailableThenRecover(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	gs := newFakeGPTSoVITS(t)
	store, storageCfg := startMinIOStorage(t)
	h, mgo := newGPTSoVITSTestEngine(t, fakeOV, fakeGen, storageCfg, gs, t.TempDir())

	audioID := insertAudioSource(t, mgo, store, "down")
	body := map[string]interface{}{
		"sourceIDs":       []string{audioID},
		"mediaType":       mdb.MediaTypeAudio,
		"mode":            mdb.ModeRegeneration,
		"captionProfile":  "omni-caption",
		"generateProfile": "gpt-sovits-local",
		"variantCount":    4,
	}

	// 第一次：TTS 服务故障 → 任务 failed、源素材停留改造中、错误可定位
	gs.mu.Lock()
	gs.fail = http.StatusServiceUnavailable
	gs.mu.Unlock()
	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", body)
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)
	terminal := waitRefinementTerminal(t, h, taskID)
	require.Equal(t, mdb.RefineTaskFailed, terminal["status"], "task data: %v", terminal)

	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	var sm mdb.SourceMaterial
	require.NoError(t, coll.FindOne(context.Background(), bson.D{{Key: "_id", Value: audioID}}).Decode(&sm))
	require.Equal(t, mdb.SourceMaterialRefining, sm.Status, "失败源素材停留改造中可重试")
	require.Contains(t, sm.RefineError, "503")
	require.Contains(t, sm.RefineError, "generate variant", "refine_error: %q", sm.RefineError)

	// 第二次：服务恢复后同批重触发 → 全部成功，仍是 4 条变体记录
	gs.mu.Lock()
	gs.fail = 0
	gs.mu.Unlock()
	data = doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", body)
	retryTaskID, _ := data["taskID"].(string)
	require.NotEmpty(t, retryTaskID)
	terminal = waitRefinementTerminal(t, h, retryTaskID)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)

	variants := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+audioID+"/variants", nil)
	assets := variants["assets"].([]interface{})
	require.Len(t, assets, 4, "重试不产生重复变体")
	assetColl, err := mgo.GetCollection("toresa_test", mdb.AssetCollection)
	require.NoError(t, err)
	count, err := assetColl.CountDocuments(context.Background(), bson.D{{Key: "source_id", Value: audioID}})
	require.NoError(t, err)
	require.Equal(t, int64(4), count, "(source_id, variant_no) 幂等 upsert")
}

// TestTriggerRefinementGPTSoVITSMissingRefDir gpt-sovits profile 缺参考音频
// 目录映射：触发即拒（400），不产生任务、源素材不被置"改造中"、不调服务
// （与 comfyui workflow 缺失同语义）。
func TestTriggerRefinementGPTSoVITSMissingRefDir(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	gs := newFakeGPTSoVITS(t)
	store, storageCfg := startMinIOStorage(t)
	h, mgo := newGPTSoVITSTestEngine(t, fakeOV, fakeGen, storageCfg, gs, t.TempDir())

	audioID := insertAudioSource(t, mgo, store, "noref")
	code := doJSONStatus(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       []string{audioID},
		"mediaType":       mdb.MediaTypeAudio,
		"mode":            mdb.ModeRegeneration,
		"captionProfile":  "omni-caption",
		"generateProfile": "gpt-sovits-broken",
		"variantCount":    4,
	})
	require.Equal(t, http.StatusBadRequest, code)
	require.Len(t, gs.submitted(), 0, "触发即拒不调 TTS 服务")

	taskColl, err := mgo.GetCollection("toresa_test", mdb.RefineTaskCollection)
	require.NoError(t, err)
	count, err := taskColl.CountDocuments(context.Background(), bson.D{})
	require.NoError(t, err)
	require.Equal(t, int64(0), count, "不产生任务记录")

	sourceColl, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	var sm mdb.SourceMaterial
	require.NoError(t, sourceColl.FindOne(context.Background(), bson.D{{Key: "_id", Value: audioID}}).Decode(&sm))
	require.Equal(t, mdb.SourceMaterialCollected, sm.Status, "源素材不被置改造中")
}
