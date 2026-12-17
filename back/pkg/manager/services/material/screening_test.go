/**
 * @Time: 2026/12/11 21:00
 * @Author: jzechen
 * @File: screening_test.go
 * @Software: GoLand toresa
 */

package material_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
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
	"go.mongodb.org/mongo-driver/mongo"
)

// patternPNG 生成一张确定性图案图片：x < split 为白，其余为黑。
// 不同 split 的图案感知指纹不同；相同参数重新编码指纹相同。
func patternPNG(t *testing.T, split int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for x := 0; x < 64; x++ {
		for y := 0; y < 64; y++ {
			if x < split {
				img.Set(x, y, color.RGBA{R: 230, G: 230, B: 230, A: 255})
			} else {
				img.Set(x, y, color.RGBA{R: 20, G: 20, B: 20, A: 255})
			}
		}
	}
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

// screeningFakes 初筛测试的假服务端：假生成服务按调用序返回变体图片，
// 假评分服务按调用序返回美学分（OpenAI 兼容或 Adapter 协议二选一）。
type screeningFakes struct {
	genServer   *httptest.Server
	scoreServer *httptest.Server

	variantAt func(call int) []byte // 第 n 次生成调用返回的图片
	scoreAt   func(call int) float64

	failGenerateAt func(call int) int // >0 时第 n 次生成调用返回该状态码（注入故障）

	mu           sync.Mutex
	genCalls     int
	scoreCalls   int
	scoreBodies  []map[string]interface{}
	scoreAuthHdr []string
	adapterReqs  []map[string]interface{}
}

// generateFailureAt 第 n 次生成调用注入的故障状态码（未注入为 0）。
func (f *screeningFakes) generateFailureAt(call int) int {
	if f.failGenerateAt == nil {
		return 0
	}
	return f.failGenerateAt(call)
}

func newScreeningFakes(t *testing.T, variantAt func(int) []byte, scoreAt func(int) float64) *screeningFakes {
	t.Helper()
	f := &screeningFakes{variantAt: variantAt, scoreAt: scoreAt}

	genMux := http.NewServeMux()
	genMux.HandleFunc("/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"choices": []map[string]interface{}{
				{"message": map[string]interface{}{"role": "assistant", "content": "A split-tone abstract painting."}},
			},
		})
	})
	genMux.HandleFunc("/images/generations", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.genCalls++
		call := f.genCalls
		f.mu.Unlock()
		if status := f.generateFailureAt(call); status > 0 {
			http.Error(w, "injected generate failure", status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"data": []map[string]interface{}{
				{"b64_json": base64.StdEncoding.EncodeToString(f.variantAt(call))},
			},
		})
	})
	f.genServer = httptest.NewServer(genMux)
	t.Cleanup(f.genServer.Close)

	// 假评分服务：同时挂 OpenAI 兼容（/chat/completions）与 Adapter（/score）两种协议
	scoreMux := http.NewServeMux()
	scoreMux.HandleFunc("/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		f.mu.Lock()
		f.scoreCalls++
		call := f.scoreCalls
		f.scoreBodies = append(f.scoreBodies, body)
		f.scoreAuthHdr = append(f.scoreAuthHdr, r.Header.Get("Authorization"))
		f.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"choices": []map[string]interface{}{
				{"message": map[string]interface{}{"role": "assistant", "content": strconv.FormatFloat(f.scoreAt(call), 'f', -1, 64)}},
			},
		})
	})
	scoreMux.HandleFunc("/score", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		f.mu.Lock()
		f.scoreCalls++
		call := f.scoreCalls
		f.adapterReqs = append(f.adapterReqs, body)
		f.scoreAuthHdr = append(f.scoreAuthHdr, r.Header.Get("Authorization"))
		f.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"score": f.scoreAt(call)})
	})
	f.scoreServer = httptest.NewServer(scoreMux)
	t.Cleanup(f.scoreServer.Close)

	return f
}

// screeningEngine 组装采集 + 改造 + 初筛完整测试环境。
func screeningEngine(t *testing.T, fakeOV *fakeOpenverse, fakes *screeningFakes, screening config.ScreeningConfig, adapterProfile bool) (http.Handler, mdb.Interface, *storage.Client) {
	t.Helper()
	mgo := startMongo(t)
	cfg := newTestConfig(fakeOV.baseURL())
	scoreProfile := config.ProviderProfile{
		Name: "aesthetic", Type: config.ProviderTypeScore,
		BaseURL: fakes.scoreServer.URL, APIKey: "sk-score", Model: "aesthetic-predictor",
	}
	if adapterProfile {
		scoreProfile.Adapter = "local-score"
	}
	cfg.Generation = config.GenerationConfig{
		Profiles: []config.ProviderProfile{
			{Name: "vlm-caption", Type: config.ProviderTypeCaption, BaseURL: fakes.genServer.URL, APIKey: "sk-cap", Model: "qwen-vl"},
			{Name: "image-gen", Type: config.ProviderTypeGenerate, BaseURL: fakes.genServer.URL, APIKey: "sk-gen", Model: "wanx-v1"},
			scoreProfile,
		},
		Screening: screening,
	}
	store, storageCfg := startMinIOStorage(t)
	cfg.Storage = storageCfg
	svc := services.NewHandler(cfg, mgo)
	return managergin.NewGinEngine(svc).CreateHandler(), mgo, store
}

// strOf 从统一响应壳的 data map 中取字符串字段，缺失时返回空串。
func strOf(m map[string]interface{}, key string) string {
	s, _ := m[key].(string)
	return s
}

// firstSource 跑一次采集并返回第一条源素材 ID（假 Openverse 每页 2 条）。
func firstSource(t *testing.T, h http.Handler, mgo mdb.Interface, keyword string) string {
	t.Helper()
	ids := collectSomeSources(t, h, mgo, keyword, 1)
	require.NotEmpty(t, ids)
	return ids[0]
}

// triggerRefinement 对指定源素材触发改造并等待任务终态。
func triggerRefinement(t *testing.T, h http.Handler, sourceIDs []string, variantCount int) map[string]interface{} {
	t.Helper()
	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       sourceIDs,
		"captionProfile":  "vlm-caption",
		"generateProfile": "image-gen",
		"variantCount":    variantCount,
	})
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)
	return waitRefinementTerminal(t, h, taskID)
}

// listVariantsOf 查询源素材的变体列表。
func listVariantsOf(t *testing.T, h http.Handler, sourceID string) []map[string]interface{} {
	t.Helper()
	variants := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+sourceID+"/variants", nil)
	assets, _ := variants["assets"].([]interface{})
	out := make([]map[string]interface{}, 0, len(assets))
	for _, a := range assets {
		out = append(out, a.(map[string]interface{}))
	}
	return out
}

// TestScreeningScoreThreshold 评分→阈值淘汰：进入待审前自动评分并持久化，
// 低于美学阈值的变体自动淘汰，保留记录（含分数）但不出现在待审队列。
func TestScreeningScoreThreshold(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	// 变体图片互不相同（不同 split 图案），评分按调用序 7.5/6.5/4.5/3.5
	fakes := newScreeningFakes(t,
		func(call int) []byte { return patternPNG(t, call*8) },
		func(call int) float64 { return []float64{7.5, 6.5, 4.5, 3.5}[call-1] })
	h, mgo, _ := screeningEngine(t, fakeOV, fakes, config.ScreeningConfig{
		Profile:            "aesthetic",
		AestheticThreshold: 5.0,
		DedupDistance:      0, // 仅完全相同指纹判重，互不相同的图案不受影响
	}, false)

	sourceID := firstSource(t, h, mgo, "dog")
	terminal := triggerRefinement(t, h, []string{sourceID}, 4)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)

	assets := listVariantsOf(t, h, sourceID)
	require.Len(t, assets, 4, "rejected variants keep their records")

	// 按变体序号断言：过线的进入待审，低分淘汰但保留分数与原因
	expect := []struct {
		status string
		score  float64
		reason string
	}{
		{mdb.AssetPendingReview, 7.5, ""},
		{mdb.AssetPendingReview, 6.5, ""},
		{mdb.AssetRejected, 4.5, mdb.AssetRejectLowScore},
		{mdb.AssetRejected, 3.5, mdb.AssetRejectLowScore},
	}
	for i, want := range expect {
		asset := assets[i]
		require.Equal(t, want.status, asset["status"], "variant %d: %v", i+1, asset)
		score, ok := asset["score"].(float64)
		require.True(t, ok, "variant %d should have a persisted score", i+1)
		require.InDelta(t, want.score, score, 1e-9, "variant %d score", i+1)
		require.Equal(t, want.reason, strOf(asset, "rejectReason"), "variant %d rejectReason", i+1)
	}
}

// TestScreeningDedup 感知指纹判重：雷同变体判重淘汰，保留记录但不进入待审队列；
// 淘汰记录不作为判重基准（低分雷同不连坐挡住后来的高分同图案变体）。
func TestScreeningDedup(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	// 图案：每批源素材的第 1 个变体是图案 A（split 16），其余都是图案 B（split 32）
	// （调用序：第一批 v1~v4 = 1~4，第二批 v1~v4 = 5~8）；
	// 评分：第 1 次调用 3 分（低于阈值 5 淘汰），其余 8 分
	fakes := newScreeningFakes(t,
		func(call int) []byte {
			if call == 1 || call == 5 {
				return patternPNG(t, 16)
			}
			return patternPNG(t, 32)
		},
		func(call int) float64 {
			if call == 1 {
				return 3.0
			}
			return 8.0
		},
	)
	h, mgo, _ := screeningEngine(t, fakeOV, fakes, config.ScreeningConfig{
		Profile:            "aesthetic",
		AestheticThreshold: 5.0,
		DedupDistance:      0, // 仅完全相同指纹判重
	}, false)

	first := firstSource(t, h, mgo, "cat")
	terminal := triggerRefinement(t, h, []string{first}, 4)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)

	// 第一批：v1 低分淘汰（图案 A），v2~v4 图案 B 中第一个进入待审，其余判重淘汰
	assertStatuses := func(sourceID string, want []string, label string) {
		t.Helper()
		assets := listVariantsOf(t, h, sourceID)
		require.Len(t, assets, len(want), label)
		for i, asset := range assets {
			require.Equal(t, want[i], asset["status"], "%s variant %d: %v", label, i+1, asset)
		}
	}
	assertStatuses(first, []string{
		mdb.AssetRejected,      // v1：低分淘汰（图案 A）
		mdb.AssetPendingReview, // v2：图案 B 第一个进入待审
		mdb.AssetRejected,      // v3：与 v2 雷同
		mdb.AssetRejected,      // v4：与 v2 雷同
	}, "first source")

	// 第二批：图案 A（分数 8）不应被低分淘汰的 v1 连坐判重，应进入待审；
	// 图案 B 与第一批待审的 v2 雷同，判重淘汰
	second := firstSource(t, h, mgo, "tree")
	terminal = triggerRefinement(t, h, []string{second}, 4)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)

	assertStatuses(second, []string{
		mdb.AssetPendingReview, // 与被淘汰的 v1 雷同，但淘汰记录不作为判重基准
		mdb.AssetRejected,      // 与待审中的图案 B 雷同
		mdb.AssetRejected,      // 与待审中的图案 B 雷同
		mdb.AssetRejected,      // 与待审中的图案 B 雷同
	}, "second source")

	// 淘汰记录保留完整：分数与淘汰原因可查
	assets := listVariantsOf(t, h, first)
	require.InDelta(t, 3.0, assets[0]["score"].(float64), 1e-9)
	require.Equal(t, mdb.AssetRejectLowScore, strOf(assets[0], "rejectReason"))
	require.InDelta(t, 8.0, assets[1]["score"].(float64), 1e-9)
	require.Equal(t, mdb.AssetRejectDuplicate, strOf(assets[2], "rejectReason"))
}

// TestScreeningDedupAcrossSources 跨源素材判重：雷同变体即使来自不同源素材，
// 与已进入待审的变体指纹冲突时同样判重淘汰。
func TestScreeningDedupAcrossSources(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakes := newScreeningFakes(t,
		func(int) []byte { return patternPNG(t, 32) }, // 所有变体同一图案
		func(int) float64 { return 8.0 },
	)
	h, mgo, _ := screeningEngine(t, fakeOV, fakes, config.ScreeningConfig{
		Profile:       "aesthetic",
		DedupDistance: 0,
	}, false)

	first := firstSource(t, h, mgo, "river")
	terminal := triggerRefinement(t, h, []string{first}, 4)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"])

	second := firstSource(t, h, mgo, "lake")
	terminal = triggerRefinement(t, h, []string{second}, 4)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"])

	// 第二个源素材的变体与第一批待审变体指纹相同，全部判重淘汰
	for _, asset := range listVariantsOf(t, h, second) {
		require.Equal(t, mdb.AssetRejected, asset["status"], "source %s", second)
		require.Equal(t, mdb.AssetRejectDuplicate, strOf(asset, "rejectReason"), "source %s", second)
	}
}

// TestScreeningAdapter 评分模型不走 OpenAI 协议时按 Adapter 接入（ADR-0002）：
// 请求打到 profile 指定的非标端点，连接参数（地址/密钥/模型）从同一套 profile 读取。
func TestScreeningAdapter(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakes := newScreeningFakes(t,
		func(call int) []byte { return patternPNG(t, call*8) },
		func(call int) float64 {
			if call == 2 {
				return 3.5 // v2 低于阈值淘汰
			}
			return 7.5
		},
	)
	h, mgo, _ := screeningEngine(t, fakeOV, fakes, config.ScreeningConfig{
		Profile:            "aesthetic",
		AestheticThreshold: 5.0,
		DedupDistance:      0,
	}, true)

	sourceID := firstSource(t, h, mgo, "mount")
	terminal := triggerRefinement(t, h, []string{sourceID}, 4)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)

	// Adapter 协议请求：Bearer 密钥来自 profile，模型名来自 profile
	fakes.mu.Lock()
	require.NotEmpty(t, fakes.adapterReqs, "scoring should go through the adapter protocol")
	for _, body := range fakes.adapterReqs {
		require.Equal(t, "aesthetic-predictor", body["model"])
	}
	for _, auth := range fakes.scoreAuthHdr {
		require.Equal(t, "Bearer sk-score", auth)
	}
	fakes.mu.Unlock()

	assets := listVariantsOf(t, h, sourceID)
	require.Len(t, assets, 4)
	require.Equal(t, mdb.AssetPendingReview, assets[0]["status"])
	require.InDelta(t, 7.5, assets[0]["score"].(float64), 1e-9)
	require.Equal(t, mdb.AssetRejected, assets[1]["status"])
	require.Equal(t, mdb.AssetRejectLowScore, strOf(assets[1], "rejectReason"))
	require.InDelta(t, 3.5, assets[1]["score"].(float64), 1e-9)
	require.Equal(t, mdb.AssetPendingReview, assets[2]["status"])
	require.Equal(t, mdb.AssetPendingReview, assets[3]["status"])
}

// TestScreeningDisabled 未配置初筛 profile 时初筛整体关闭，
// 变体不经评分与判重直接进入待审（保持 T2 既有行为）。
func TestScreeningDisabled(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakes := newScreeningFakes(t,
		func(int) []byte { return patternPNG(t, 32) }, // 全部雷同
		func(int) float64 { return 1.0 },
	)
	h, mgo, _ := screeningEngine(t, fakeOV, fakes, config.ScreeningConfig{}, false)

	sourceID := firstSource(t, h, mgo, "sky")
	terminal := triggerRefinement(t, h, []string{sourceID}, 4)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"])

	fakes.mu.Lock()
	require.Equal(t, 0, fakes.scoreCalls, "no scoring calls when screening is disabled")
	fakes.mu.Unlock()

	for _, asset := range listVariantsOf(t, h, sourceID) {
		require.Equal(t, mdb.AssetPendingReview, asset["status"])
		require.InDelta(t, 0.0, asset["score"].(float64), 1e-9)
	}
}

// countPendingAssetsOf 统计某源素材处于待审的变体数（审核队列重复检查）。
func countPendingAssetsOf(t *testing.T, mgo mdb.Interface, sourceID string) int64 {
	t.Helper()
	coll, err := mgo.GetCollection("toresa_test", mdb.AssetCollection)
	require.NoError(t, err)
	n, err := coll.CountDocuments(context.Background(), bson.D{
		{Key: "source_id", Value: sourceID},
		{Key: "status", Value: mdb.AssetPendingReview},
	})
	require.NoError(t, err)
	return n
}

// TestPartialFailureRetryKeepsAttemptHistory 部分失败重试（票 #115 尝试留史）：
// 第 3 个变体失败时前 2 个变体已入库待审；重试成为新尝试——旧尝试的待审变体
// 标 superseded（记录与 MinIO 对象保留，不再删除），新尝试产出新的一套待审
// 变体（审核队列恰好一套，无重复），对象键按 attempt 区分。
func TestPartialFailureRetryKeepsAttemptHistory(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakes := newScreeningFakes(t,
		func(call int) []byte { return patternPNG(t, call*8) },
		func(int) float64 { return 8.0 },
	)
	// 第 3 次生成调用注入故障（4 个变体中的第 3 个失败）
	fakes.failGenerateAt = func(call int) int {
		if call == 3 {
			return http.StatusInternalServerError
		}
		return 0
	}
	h, mgo, store := screeningEngine(t, fakeOV, fakes, config.ScreeningConfig{
		Profile:       "aesthetic",
		DedupDistance: 0,
	}, false)

	sourceID := firstSource(t, h, mgo, "stone")
	trigger := func() string {
		t.Helper()
		data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
			"sourceIDs":       []string{sourceID},
			"captionProfile":  "vlm-caption",
			"generateProfile": "image-gen",
			"variantCount":    4,
		})
		taskID, _ := data["taskID"].(string)
		require.NotEmpty(t, taskID)
		return taskID
	}

	// 首次触发：v3 失败，任务 failed，v1/v2 已入库待审
	terminal := waitRefinementTerminal(t, h, trigger())
	require.Equal(t, mdb.RefineTaskFailed, terminal["status"])

	partial := listVariantsOf(t, h, sourceID)
	require.Len(t, partial, 2, "variants produced before the failure stay pending")
	var partialKeys []string
	for i, asset := range partial {
		require.Equal(t, mdb.AssetPendingReview, asset["status"], "variant %d", i+1)
		key := asset["storageKey"].(string)
		require.Equal(t, fmt.Sprintf("assets/%s/v%d.png", sourceID, i+1), key,
			"storage key 应由 source_id + attempt + variant_no 决定")
		partialKeys = append(partialKeys, key)
	}
	require.Equal(t, int64(2), countPendingAssetsOf(t, mgo, sourceID), "失败后审核队列已有部分待审变体")

	// 重试：故障恢复 → 新尝试
	fakes.failGenerateAt = nil
	terminal = waitRefinementTerminal(t, h, trigger())
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "retry data: %v", terminal)

	// 留史：旧尝试 2 条 superseded + 新尝试 4 条 pending = 6 条记录
	variants := listVariantsOf(t, h, sourceID)
	require.Len(t, variants, 6, "old batch is retained (superseded), retry adds its own: %v", variants)
	seenPending := map[float64]bool{}
	for i, asset := range variants {
		no := asset["variantNo"].(float64)
		if i < 2 {
			// 旧尝试：待审 → superseded，对象与记录保留
			require.Equal(t, mdb.AssetSuperseded, asset["status"], "variant %d should be superseded: %v", i+1, asset)
			require.Equal(t, partialKeys[i], asset["storageKey"].(string), "旧尝试对象键保持历史布局")
		} else {
			// 新尝试：恰好一套待审变体，variant_no 1..4 各一次
			require.Equal(t, mdb.AssetPendingReview, asset["status"], "variant %d: %v", i+1, asset)
			require.False(t, seenPending[no], "variant %d appears twice in review queue", int(no))
			seenPending[no] = true
			require.Equal(t, float64(i-1), no, "新尝试变体 variant_no 1..4")
			require.Equal(t, fmt.Sprintf("assets/%s/a2/v%d.png", sourceID, int(no)), asset["storageKey"].(string),
				"新尝试对象键带 attempt 层")
		}
	}
	require.Len(t, seenPending, 4)
	require.Equal(t, int64(4), countPendingAssetsOf(t, mgo, sourceID), "审核队列恰好一套待审变体")

	// 留史不删除：两批变体的 MinIO 对象全部真实存在（无孤儿也无丢失）
	ctx := context.Background()
	for _, asset := range variants {
		stored, err := store.Get(ctx, asset["storageKey"].(string))
		require.NoError(t, err, "object %s should exist", asset["storageKey"])
		require.NotEmpty(t, stored)
	}

	// 唯一索引兜底：同 (source_id, attempt, variant_no) 二次插入被数据库拒绝
	coll, err := mgo.GetCollection("toresa_test", mdb.AssetCollection)
	require.NoError(t, err)
	_, err = coll.InsertOne(ctx, bson.D{
		{Key: "source_id", Value: sourceID},
		{Key: "attempt", Value: int32(1)},
		{Key: "variant_no", Value: int32(1)},
	})
	require.Error(t, err, "(source_id, attempt, variant_no) should be protected by a unique index")
	// 驱动可能以 CommandError 或 WriteException 形态上报 E11000
	isDup := false
	var cmdErr mongo.CommandError
	if errors.As(err, &cmdErr) && cmdErr.Code == 11000 {
		isDup = true
	}
	var wExc mongo.WriteException
	if errors.As(err, &wExc) {
		for _, we := range wExc.WriteErrors {
			if we.Code == 11000 {
				isDup = true
			}
		}
	}
	require.True(t, isDup, "expected duplicate key error, got: %v", err)
}

// solidPNG 生成一张纯色 PNG（近纯色图的 pHash 会退化为 0）。
func solidPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for x := 0; x < 64; x++ {
		for y := 0; y < 64; y++ {
			img.Set(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

// TestScreeningDedupIgnoresFingerprintless 无指纹变体不作为判重基准：
// 解码失败的变体没有指纹（入库落 0），纯色图的 pHash 也退化为 0，
// 两者都不应把后来的变体连坐判重淘汰；判重本身仍然生效。
func TestScreeningDedupIgnoresFingerprintless(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	// v1 非法图片字节（解码失败，无指纹）；v2 纯白图（pHash 退化为 0）；
	// v3/v4 同一结构化图案（split 32）
	fakes := newScreeningFakes(t,
		func(call int) []byte {
			switch call {
			case 1:
				return []byte("this is not an image")
			case 2:
				return solidPNG(t)
			default:
				return patternPNG(t, 32)
			}
		},
		func(int) float64 { return 8.0 },
	)
	h, mgo, _ := screeningEngine(t, fakeOV, fakes, config.ScreeningConfig{
		Profile:       "aesthetic",
		DedupDistance: 0, // 仅完全相同指纹判重
	}, false)

	sourceID := firstSource(t, h, mgo, "fog")
	terminal := triggerRefinement(t, h, []string{sourceID}, 4)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)

	assets := listVariantsOf(t, h, sourceID)
	require.Len(t, assets, 4)
	// v1：无指纹（phash 落 0）不参与判重，正常进入待审
	require.Equal(t, mdb.AssetPendingReview, assets[0]["status"], "v1: %v", assets[0])
	// v2：pHash 退化为 0，不得被无指纹变体连坐判重（关键断言）
	require.Equal(t, mdb.AssetPendingReview, assets[1]["status"], "v2: %v", assets[1])
	// v3：与已有待审变体指纹不同，进入待审
	require.Equal(t, mdb.AssetPendingReview, assets[2]["status"], "v3: %v", assets[2])
	// v4：与 v3 雷同，判重仍然生效
	require.Equal(t, mdb.AssetRejected, assets[3]["status"], "v4: %v", assets[3])
	require.Equal(t, mdb.AssetRejectDuplicate, strOf(assets[3], "rejectReason"))
}

// TestScreeningDedupIgnoresSuperseded 已被取代的变体不作为判重基准（票 #115）：
// 旧尝试留史后 superseded 记录仍在库，若进入判重基准集，新尝试产出与旧变体
// 相同图案的变体会被「与已被取代者雷同」连坐淘汰——旧尝试待审变体已被取代、
// 不上架，不应挡住新尝试的同等产物（判重对未取代变体仍然生效）。
func TestScreeningDedupIgnoresSuperseded(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	// 两次改造产出同一图案（同 call 输入），指纹完全相同
	fakes := newScreeningFakes(t,
		func(int) []byte { return patternPNG(t, 32) },
		func(int) float64 { return 8.0 },
	)
	h, mgo, _ := screeningEngine(t, fakeOV, fakes, config.ScreeningConfig{
		Profile:       "aesthetic",
		DedupDistance: 0, // 仅完全相同指纹判重
	}, false)

	sourceID := firstSource(t, h, mgo, "mist")
	terminal := triggerRefinement(t, h, []string{sourceID}, 4)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)

	// 第一次改造：同一图案产出 4 个变体，v1 待审、v2–v4 判重淘汰
	assets := listVariantsOf(t, h, sourceID)
	require.Len(t, assets, 4)
	require.Equal(t, mdb.AssetPendingReview, assets[0]["status"], "v1: %v", assets[0])
	require.Equal(t, mdb.AssetRejected, assets[1]["status"], "v2 应判重淘汰: %v", assets[1])

	// 第二次改造（新尝试）：旧待审变体被取代（已淘汰保持 rejected 原状态）；
	// 同图案的新变体不得被已取代者连坐判重（新尝试内 v1 待审、v2–v4 仍按
	// 变体间判重淘汰）
	terminal = triggerRefinement(t, h, []string{sourceID}, 4)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "retry: %v", terminal)

	assets = listVariantsOf(t, h, sourceID)
	require.Len(t, assets, 8)
	for i, asset := range assets {
		if i < 4 {
			// 旧尝试：原待审的 v1 标 superseded，已淘汰的 v2–v4 保持原状态
			want := mdb.AssetRejected
			if i == 0 {
				want = mdb.AssetSuperseded
			}
			require.Equal(t, want, asset["status"], "旧尝试变体 %d 状态: %v", i+1, asset)
			continue
		}
		// 新尝试：v1 待审（不被已取代者连坐判重——关键断言）；v2–v4 与本尝试
		// 待审的 v1 雷同，判重照常生效
		want := mdb.AssetRejected
		if i == 4 {
			want = mdb.AssetPendingReview
		}
		require.Equal(t, want, asset["status"], "新尝试变体 %d 状态: %v", i-3, asset)
	}
}
