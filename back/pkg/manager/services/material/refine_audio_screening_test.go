/**
 * @Time: 2026/12/14 11:00
 * @Author: jzechen
 * @File: refine_audio_screening_test.go
 * @Software: GoLand toresa
 */

package material_test

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	managergin "github.com/jzechen/toresa/pkg/manager/server/engine/gin"
	"github.com/jzechen/toresa/pkg/manager/services"
	"github.com/jzechen/toresa/pkg/manager/storage"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// ---------------------------------------------------------------------------
// 音频初筛三件套（#84：本地规则 + 云端 omni 打分 + chromaprint 判重）。
// 数据来自真实流水线：audio 源素材 → audio caption → ACE-Step 生成 → 初筛 →
// 变体入库（缝隙 A，与 #81 的 refineOneSource 编排接驳）。

// 测试音频基准（44.1kHz 单声道 16bit wav，内容确定性）：
const (
	screenRate    = 44100
	screenToneHz  = 440.0
	screenToneAmp = 0.6 // 正常电平：既不静音也不削波
)

// screenWavTone 生成指定时长（秒）与幅值系数的正弦波 wav 字节：
// amp=screenToneAmp 正常电平、0 数字静音、>1 满幅削波。
func screenWavTone(t *testing.T, seconds float64, amp float64) []byte {
	t.Helper()
	n := int(seconds * screenRate)
	data := make([]byte, 0, n*2)
	for i := 0; i < n; i++ {
		s := int32(amp * 32767 * math.Sin(2*math.Pi*screenToneHz*float64(i)/screenRate))
		if s > 32767 {
			s = 32767
		} else if s < -32768 {
			s = -32768
		}
		data = binary.LittleEndian.AppendUint16(data, uint16(int16(s)))
	}
	body := make([]byte, 0, 44+len(data))
	body = append(body, "WAVE"...)
	body = append(body, "fmt "...)
	body = binary.LittleEndian.AppendUint32(body, 16)
	body = binary.LittleEndian.AppendUint16(body, 1) // PCM
	body = binary.LittleEndian.AppendUint16(body, 1) // mono
	body = binary.LittleEndian.AppendUint32(body, screenRate)
	body = binary.LittleEndian.AppendUint32(body, screenRate*2)
	body = binary.LittleEndian.AppendUint16(body, 2)
	body = binary.LittleEndian.AppendUint16(body, 16)
	body = append(body, "data"...)
	body = binary.LittleEndian.AppendUint32(body, uint32(len(data)))
	body = append(body, data...)

	out := append([]byte("RIFF"), binary.LittleEndian.AppendUint32(nil, uint32(len(body)))...)
	return append(out, body...)
}

// fakeAudioScore 云端 omni 音频评分假服务端（OpenAI 兼容 chat/completions）：
// 按调用序返回配置的分数并记录请求体（供请求形状断言）；failAt > 0 时第
// failAt 次调用返回 500（注入云端故障）。
type fakeAudioScore struct {
	mu     sync.Mutex
	server *httptest.Server
	bodies []map[string]interface{}
	scores []float64
	failAt int
	calls  int
}

// newFakeAudioScore 按分数序列构造假评分服务端（调用数超过序列长度时循环取用）。
func newFakeAudioScore(t *testing.T, scores ...float64) *fakeAudioScore {
	t.Helper()
	f := &fakeAudioScore{scores: scores}
	mux := http.NewServeMux()
	mux.HandleFunc("/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		f.mu.Lock()
		call := f.calls
		f.calls++
		f.bodies = append(f.bodies, body)
		failAt := f.failAt
		f.mu.Unlock()

		if failAt > 0 && call+1 == failAt {
			http.Error(w, "injected score failure", http.StatusInternalServerError)
			return
		}
		score := scores[call%len(scores)]
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"choices": []map[string]interface{}{
				{"message": map[string]interface{}{
					"role":    "assistant",
					"content": strconv.FormatFloat(score, 'f', -1, 64),
				}},
			},
		})
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

// requests 返回已记录的评分请求体副本。
func (f *fakeAudioScore) requests() []map[string]interface{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]map[string]interface{}, len(f.bodies))
	copy(out, f.bodies)
	return out
}

func (f *fakeAudioScore) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// audioScreeningEngine 组装 audio 改造 + 音频初筛完整测试环境：
// 假 omni caption + 假 ACE-Step + 假音频评分 + MinIO，初筛配置由调用方下发。
func audioScreeningEngine(t *testing.T, ace *fakeACEStep, score *fakeAudioScore, screeningCfg config.ScreeningConfig) (http.Handler, mdb.Interface, *storage.Client) {
	t.Helper()
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	mgo := startMongo(t)
	cfg := newTestConfig(fakeOV.baseURL())
	cfg.Generation = config.GenerationConfig{
		Profiles: []config.ProviderProfile{
			{Name: "omni-caption", Type: "audio-caption", BaseURL: fakeGen.server.URL, APIKey: "sk-omni", Model: "qwen3.8-omni-flash"},
			{Name: "ace-step-local", Type: "generate", BaseURL: ace.server.URL, Model: "ACE-Step-v1-3.5B", Adapter: "ace-step"},
			{Name: "audio-score", Type: config.ProviderTypeScore, BaseURL: score.server.URL, APIKey: "sk-score", Model: "qwen3.8-omni-flash"},
		},
		Screening: screeningCfg,
	}
	store, storageCfg := startMinIOStorage(t)
	cfg.Storage = storageCfg
	svc := services.NewHandler(cfg, mgo)
	return managergin.NewGinEngine(svc).CreateHandler(), mgo, store
}

// insertWavAudioSource 直插一条音频源素材，MinIO 对象为可解码的 wav 字节
// （判重"与源素材间"用例：源素材指纹须可本地计算）。
func insertWavAudioSource(t *testing.T, mgo mdb.Interface, store *storage.Client, keyword string, wav []byte) string {
	t.Helper()
	key := "sources/audio-src-" + keyword + ".wav"
	require.NoError(t, store.EnsureBucket(context.Background()))
	require.NoError(t, store.Put(context.Background(), key, wav, "audio/wav"))

	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	sm := mdb.SourceMaterial{
		Id_:         "audio-src-" + keyword,
		MediaType:   mdb.MediaTypeAudio,
		Keyword:     keyword,
		Title:       "Test tone " + keyword,
		SourceURL:   "https://example.org/audio/" + keyword + ".wav",
		License:     "cc0",
		Attribution: "Test tone",
		Duration:    1000,
		Filetype:    "wav",
		StorageKey:  key,
		Status:      mdb.SourceMaterialCollected,
	}
	_, err = coll.InsertOne(context.Background(), sm)
	require.NoError(t, err)
	return sm.Id_
}

// triggerAudioRefinement 对单条音频源素材触发 t2a 再生成并等待任务终态。
func triggerAudioRefinement(t *testing.T, h http.Handler, sourceID string, variantCount int) map[string]interface{} {
	t.Helper()
	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       []string{sourceID},
		"mediaType":       mdb.MediaTypeAudio,
		"mode":            mdb.ModeRegeneration,
		"captionProfile":  "omni-caption",
		"generateProfile": "ace-step-local",
		"variantCount":    variantCount,
	})
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)
	return waitRefinementTerminal(t, h, taskID)
}

// variantsOf 取某源素材全部变体（ListVariants 端点）。
func variantsOf(t *testing.T, h http.Handler, sourceID string) []map[string]interface{} {
	t.Helper()
	variants := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+sourceID+"/variants", nil)
	assets, ok := variants["assets"].([]interface{})
	require.True(t, ok)
	out := make([]map[string]interface{}, 0, len(assets))
	for _, a := range assets {
		out = append(out, a.(map[string]interface{}))
	}
	return out
}

// assetDoc 按 assetID 直查变体集合文档（断言 afp 等未入 API 的字段）。
func assetDoc(t *testing.T, mgo mdb.Interface, assetID string) map[string]interface{} {
	t.Helper()
	coll, err := mgo.GetCollection("toresa_test", mdb.AssetCollection)
	require.NoError(t, err)
	var doc bson.M
	require.NoError(t, coll.FindOne(context.Background(), bson.M{"_id": assetID}).Decode(&doc))
	return doc
}

// TestAudioScreeningRulesRejectVariants 规则层（#84 验收一/三）：时长范围/
// 静音占比/削波占比超阈的变体被淘汰，原因 score_below_threshold、分数 0、
// 无指纹，且不再消耗云端评分调用。
func TestAudioScreeningRulesRejectVariants(t *testing.T) {
	ace := newFakeACEStep(t)
	// 按调用序分段（每源 4 变体，同源同载荷）：超时长 / 静音 / 削波 /
	// 低于时长下限 / 正常
	segment := func(call int) int { return (call - 1) / 4 }
	ace.payload = func(call int) []byte {
		switch segment(call) {
		case 0:
			return screenWavTone(t, 8.0, screenToneAmp) // 8s，超过 4s 上限
		case 1:
			return screenWavTone(t, 3.0, 0) // 数字静音
		case 2:
			return screenWavTone(t, 3.0, 1.5) // 满幅削波
		case 3:
			return screenWavTone(t, 0.2, screenToneAmp) // 0.2s，低于 0.5s 下限
		default:
			return screenWavTone(t, 3.0, screenToneAmp) // 正常：全部阈值内
		}
	}
	score := newFakeAudioScore(t, 8)
	h, mgo, store := audioScreeningEngine(t, ace, score, config.ScreeningConfig{
		Audio: config.AudioScreeningConfig{
			Profile:         "audio-score",
			MinDurationMs:   500,
			MaxDurationMs:   4000,
			MaxSilenceRatio: 0.5,
			MaxClipRatio:    0.01,
			DedupDistance:   6,
		},
	})

	var ids []string
	for _, kw := range []string{"long", "silent", "clipped", "short", "normal"} {
		ids = append(ids, insertAudioSource(t, mgo, store, kw))
	}
	for _, id := range ids {
		terminal := triggerAudioRefinement(t, h, id, 4)
		require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "source %s task: %v", id, terminal)
	}

	wantStatus := map[string]string{
		ids[0]: mdb.AssetRejected, // 超时长
		ids[1]: mdb.AssetRejected, // 静音
		ids[2]: mdb.AssetRejected, // 削波
		ids[3]: mdb.AssetRejected, // 低于时长下限
		ids[4]: mdb.AssetPendingReview,
	}
	for i, id := range ids {
		variants := variantsOf(t, h, id)
		require.Len(t, variants, 4, "source %s", id)
		for j, v := range variants {
			status := wantStatus[id]
			if i == 4 && j > 0 {
				// 正常源的变体载荷彼此相同：首个过筛，其余判重淘汰
				status = mdb.AssetRejected
				require.Equal(t, mdb.AssetRejectDuplicate, v["rejectReason"], "source %s variant %d: %v", id, j+1, v)
				require.Equal(t, float64(8), v["score"], "判重淘汰保留评分")
				continue
			}
			require.Equal(t, status, v["status"], "source %s variant %d: %v", id, j+1, v)
			if status != mdb.AssetRejected {
				require.Empty(t, v["rejectReason"], "source %s variant %d: %v", id, j+1, v)
				require.Equal(t, float64(8), v["score"], "正常变体过初筛并携带评分")
				// chromaprint 指纹随变体持久化（验收二）
				afp, ok := assetDoc(t, mgo, v["assetID"].(string))["afp"].(int64)
				require.True(t, ok, "afp 应以 int64 落库")
				require.NotZero(t, afp)
				continue
			}
			require.Equal(t, mdb.AssetRejectLowScore, v["rejectReason"], "source %s variant %d: %v", id, j+1, v)
			require.Equal(t, float64(0), v["score"], "规则淘汰不消耗云端评分，分数为 0")
			// 规则短路在指纹计算之前：无指纹可存
			require.Equal(t, int64(0), assetDoc(t, mgo, v["assetID"].(string))["afp"], "source %s", id)
		}
	}
	// 被规则淘汰的变体不触发云端评分：正常源 4 个变体各评一次分
	//（打分先于判重执行，与图像初筛同序）
	require.Equal(t, 4, score.callCount(), "只有未被规则淘汰的变体调用云端评分")
}

// TestAudioScreeningScoreRejectsLowScore 打分层（#84 验收一）：评分低于阈值的
// 变体被淘汰（score_below_threshold），评分请求为云端 omni 的 input_audio 形态。
func TestAudioScreeningScoreRejectsLowScore(t *testing.T) {
	ace := newFakeACEStep(t)
	variant := screenWavTone(t, 3.0, screenToneAmp)
	ace.payload = func(int) []byte { return variant }
	score := newFakeAudioScore(t, 3.5)
	h, mgo, store := audioScreeningEngine(t, ace, score, config.ScreeningConfig{
		Audio: config.AudioScreeningConfig{
			Profile:        "audio-score",
			ScoreThreshold: 6.0,
			DedupDistance:  6,
		},
	})

	audioID := insertAudioSource(t, mgo, store, "lowscore")
	terminal := triggerAudioRefinement(t, h, audioID, 4)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task: %v", terminal)

	variants := variantsOf(t, h, audioID)
	require.Len(t, variants, 4)
	for _, v := range variants {
		require.Equal(t, mdb.AssetRejected, v["status"], "variant: %v", v)
		require.Equal(t, mdb.AssetRejectLowScore, v["rejectReason"], "variant: %v", v)
		require.Equal(t, 3.5, v["score"], "评分持久化供终审对照")
	}

	// 评分请求形状：text（音频评分指令）+ input_audio（data URI 内嵌 base64 + 格式，
	// #66 真机核对：DashScope omni 拒收裸 base64）
	reqs := score.requests()
	require.Len(t, reqs, 4)
	first := reqs[0]["messages"].([]interface{})[0].(map[string]interface{})["content"].([]interface{})
	require.Len(t, first, 2)
	require.Contains(t, first[0].(map[string]interface{})["text"], "音频")
	block := first[1].(map[string]interface{})["input_audio"].(map[string]interface{})
	require.Equal(t, "wav", block["format"])
	require.Equal(t, "data:audio/wav;base64,"+base64.StdEncoding.EncodeToString(variant), block["data"], "data URI 内嵌（#66 真机核对形态）")
}

// TestAudioScreeningDedupAmongVariants 判重层·变体间（#84 验收一）：
// 内容雷同的变体从第二个起被淘汰（duplicate），首个正常进入待审；
// 判重淘汰的分数保留。
func TestAudioScreeningDedupAmongVariants(t *testing.T) {
	ace := newFakeACEStep(t)
	variant := screenWavTone(t, 3.0, screenToneAmp)
	ace.payload = func(int) []byte { return variant }
	score := newFakeAudioScore(t, 8)
	h, mgo, store := audioScreeningEngine(t, ace, score, config.ScreeningConfig{
		Audio: config.AudioScreeningConfig{
			Profile:       "audio-score",
			DedupDistance: 6,
		},
	})

	audioID := insertAudioSource(t, mgo, store, "dupv")
	terminal := triggerAudioRefinement(t, h, audioID, 4)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task: %v", terminal)

	variants := variantsOf(t, h, audioID)
	require.Len(t, variants, 4)
	for i, v := range variants {
		if i == 0 {
			require.Equal(t, mdb.AssetPendingReview, v["status"], "variant %d: %v", i+1, v)
			require.Empty(t, v["rejectReason"])
			continue
		}
		require.Equal(t, mdb.AssetRejected, v["status"], "variant %d: %v", i+1, v)
		require.Equal(t, mdb.AssetRejectDuplicate, v["rejectReason"], "variant %d: %v", i+1, v)
		require.Equal(t, float64(8), v["score"], "判重淘汰保留评分")
	}
}

// TestAudioScreeningDedupAgainstSource 判重层·与源素材间（#84 验收二）：
// 源素材可解码时其指纹作为对照基线，与源雷同的变体直接判 duplicate。
func TestAudioScreeningDedupAgainstSource(t *testing.T) {
	ace := newFakeACEStep(t)
	variant := screenWavTone(t, 3.0, screenToneAmp)
	ace.payload = func(int) []byte { return variant }
	score := newFakeAudioScore(t, 8)
	h, mgo, store := audioScreeningEngine(t, ace, score, config.ScreeningConfig{
		Audio: config.AudioScreeningConfig{
			Profile:       "audio-score",
			DedupDistance: 6,
		},
	})

	audioID := insertWavAudioSource(t, mgo, store, "dupsrc", variant)
	terminal := triggerAudioRefinement(t, h, audioID, 4)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task: %v", terminal)

	variants := variantsOf(t, h, audioID)
	require.Len(t, variants, 4)
	for _, v := range variants {
		require.Equal(t, mdb.AssetRejected, v["status"], "与源素材雷同: %v", v)
		require.Equal(t, mdb.AssetRejectDuplicate, v["rejectReason"], "variant: %v", v)
	}
}

// TestAudioScreeningDisabledKeepsChainUnbroken 未配音频 score profile
// （#84 验收四）：音频初筛整体关闭，变体直接进入待审，链路不中断；
// 图像初筛配置（Screening.Profile）不外溢到音频任务（#81 分流保持）。
func TestAudioScreeningDisabledKeepsChainUnbroken(t *testing.T) {
	ace := newFakeACEStep(t)
	ace.payload = func(int) []byte { return screenWavTone(t, 3.0, screenToneAmp) }
	score := newFakeAudioScore(t, 8)
	h, mgo, store := audioScreeningEngine(t, ace, score, config.ScreeningConfig{
		Profile:            "audio-score", // 仅图像初筛取用；音频不取用
		AestheticThreshold: 5.0,
		// Screening.Audio.Profile 为空 → 音频初筛整体关闭
	})

	audioID := insertAudioSource(t, mgo, store, "off")
	terminal := triggerAudioRefinement(t, h, audioID, 4)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task: %v", terminal)

	variants := variantsOf(t, h, audioID)
	require.Len(t, variants, 4)
	for _, v := range variants {
		require.Equal(t, mdb.AssetPendingReview, v["status"], "variant: %v", v)
		require.Empty(t, v["rejectReason"], "variant: %v", v)
		require.Equal(t, float64(0), v["score"], "variant: %v", v)
		require.Zero(t, assetDoc(t, mgo, v["assetID"].(string))["afp"], "未启用初筛不计算指纹")
	}
	require.Zero(t, score.callCount(), "初筛关闭不触发云端评分")
}

// TestAudioScreeningNonWavVariantStillScored 非 wav 变体（RIFF 头但不可解码，
// mp3 等压缩格式的本地不可解码形态）：规则层与指纹判重跳过（不误杀），
// 云端打分照常执行并持久化。
func TestAudioScreeningNonWavVariantStillScored(t *testing.T) {
	ace := newFakeACEStep(t) // 默认夹具 fakeAudioClip：RIFF 头但不可解码
	score := newFakeAudioScore(t, 7)
	h, mgo, store := audioScreeningEngine(t, ace, score, config.ScreeningConfig{
		Audio: config.AudioScreeningConfig{
			Profile:         "audio-score",
			ScoreThreshold:  6.0,
			MaxDurationMs:   4000,
			MaxSilenceRatio: 0.1,
			MaxClipRatio:    0.01,
			DedupDistance:   6,
		},
	})

	audioID := insertAudioSource(t, mgo, store, "mp3")
	terminal := triggerAudioRefinement(t, h, audioID, 4)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task: %v", terminal)

	variants := variantsOf(t, h, audioID)
	require.Len(t, variants, 4)
	for _, v := range variants {
		require.Equal(t, mdb.AssetPendingReview, v["status"], "不可解码不误杀: %v", v)
		require.Empty(t, v["rejectReason"], "variant: %v", v)
		require.Equal(t, float64(7), v["score"], "variant: %v", v)
		require.Zero(t, assetDoc(t, mgo, v["assetID"].(string))["afp"], "无指纹不判重")
	}
}

// TestAudioScreeningScoreFailureFailsSource 云端评分调用失败（#84 与图像初筛
// 同语义）：改造失败，源素材停留"改造中"记录 refine_error 可重试。
func TestAudioScreeningScoreFailureFailsSource(t *testing.T) {
	ace := newFakeACEStep(t)
	ace.payload = func(int) []byte { return screenWavTone(t, 3.0, screenToneAmp) }
	score := newFakeAudioScore(t, 8)
	score.failAt = 1 // 第 1 次评分调用注入 500
	h, mgo, store := audioScreeningEngine(t, ace, score, config.ScreeningConfig{
		Audio: config.AudioScreeningConfig{Profile: "audio-score", ScoreThreshold: 6.0},
	})

	audioID := insertAudioSource(t, mgo, store, "fail")
	terminal := triggerAudioRefinement(t, h, audioID, 4)
	require.Equal(t, mdb.RefineTaskFailed, terminal["status"], "task: %v", terminal)

	var sm mdb.SourceMaterial
	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	require.NoError(t, coll.FindOne(context.Background(), bson.M{"_id": audioID}).Decode(&sm))
	require.Equal(t, mdb.SourceMaterialRefining, sm.Status, "停留改造中可重试")
	require.Contains(t, sm.RefineError, "audio scoring failed", "refine_error: %s", sm.RefineError)
}

// TestAudioScreeningRetryAfterScoreFailure 评分恢复后重触发：初筛照常执行，
// 变体不重复（(source_id, variant_no) 幂等，#81 重试语义在初筛下保持）。
func TestAudioScreeningRetryAfterScoreFailure(t *testing.T) {
	ace := newFakeACEStep(t)
	variant := screenWavTone(t, 3.0, screenToneAmp)
	ace.payload = func(int) []byte { return variant }
	score := newFakeAudioScore(t, 8)
	score.failAt = 1
	h, mgo, store := audioScreeningEngine(t, ace, score, config.ScreeningConfig{
		Audio: config.AudioScreeningConfig{Profile: "audio-score", ScoreThreshold: 6.0},
	})

	audioID := insertAudioSource(t, mgo, store, "retry")
	terminal := triggerAudioRefinement(t, h, audioID, 4)
	require.Equal(t, mdb.RefineTaskFailed, terminal["status"], "task: %v", terminal)

	terminal = triggerAudioRefinement(t, h, audioID, 4)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task: %v", terminal)

	variants := variantsOf(t, h, audioID)
	require.Len(t, variants, 4, "重试不产生重复变体（(source_id, variant_no) 幂等）")
	for i, v := range variants {
		if i == 0 {
			require.Equal(t, mdb.AssetPendingReview, v["status"], "variant: %v", v)
			continue
		}
		// 变体载荷彼此相同：判重按既有语义淘汰后续变体
		require.Equal(t, mdb.AssetRejected, v["status"], "variant: %v", v)
		require.Equal(t, mdb.AssetRejectDuplicate, v["rejectReason"], "variant: %v", v)
	}
}
