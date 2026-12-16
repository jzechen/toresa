/**
 * @Time: 2026/12/16 16:30
 * @Author: jzechen
 * @File: attempt_test.go
 * @Software: GoLand toresa
 */

package material_test

// 改造尝试留史（票 #115，spec material-lineage §2.1/§2.2 / ADR-0013 §2）：
// 同一源素材的每次改造是一次改造尝试（Attempt），只增不覆盖。本文件覆盖
// source_attempt 文档形状（存储契约）与写路径/读取路径行为（端到端）。

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// TestSourceAttemptDocumentShape source_attempt 文档字段（spec §2.2 的存储契约，
// #117 事件关联与 #118 导出按此读取）：字段名与集合定位用 marshal 后的 key 集断言，
// 防止 bson tag 拼写漂移静默写出错位文档。
func TestSourceAttemptDocumentShape(t *testing.T) {
	doc, err := bson.Marshal(mdb.SourceAttempt{})
	if err != nil {
		t.Fatalf("marshal source attempt failed with %v", err)
	}
	var raw bson.M
	if err := bson.Unmarshal(doc, &raw); err != nil {
		t.Fatalf("unmarshal source attempt failed with %v", err)
	}
	want := []string{
		"_id",
		"source_id", "attempt", "task_id",
		"media_type", "mode",
		"caption_profile", "generate_profile", "model",
		"caption", "status", "error",
		"started_at", "finished_at",
	}
	if len(raw) != len(want) {
		t.Fatalf("source attempt document keys = %v, want exactly %v", keys(raw), want)
	}
	for _, k := range want {
		if _, ok := raw[k]; !ok {
			t.Errorf("source attempt document missing key %q (got %v)", k, keys(raw))
		}
	}
}

// TestAssetDocumentCarriesAttempt 变体文档携带 attempt（存量回填 1，spec §2.2）。
func TestAssetDocumentCarriesAttempt(t *testing.T) {
	doc, err := bson.Marshal(mdb.Asset{Attempt: 3})
	if err != nil {
		t.Fatalf("marshal asset failed with %v", err)
	}
	var raw bson.M
	if err := bson.Unmarshal(doc, &raw); err != nil {
		t.Fatalf("unmarshal asset failed with %v", err)
	}
	v, ok := raw["attempt"]
	if !ok {
		t.Fatalf("asset document missing key %q (got %v)", "attempt", keys(raw))
	}
	if v != int32(3) {
		t.Fatalf("asset attempt = %v (%T), want int32(3)", v, v)
	}
}

func keys(m bson.M) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// ---------------------------------------------------------------------------
// 写路径（端到端，spec §2.1 / 验收 §7.3）

// triggerRefinementFor 触发一次图像改造并等待终态，返回任务终态数据。
func triggerRefinementFor(t *testing.T, h http.Handler, sourceIDs []string, count int) map[string]interface{} {
	t.Helper()
	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       sourceIDs,
		"captionProfile":  "vlm-caption",
		"generateProfile": "image-gen",
		"variantCount":    count,
	})
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)
	return waitRefinementTerminal(t, h, taskID)
}

// TestRefineAttemptsKeptOnRetry 验收 §7.3：同一源素材连续改造两次，两批变体
// 与 caption 均保留；旧尝试的待审变体变 superseded（不进待审），已上架/已淘汰
// 保持原状态；对象键按 attempt 区分且确定性；source_material.caption 保持最新值。
func TestRefineAttemptsKeptOnRetry(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	store, storageCfg := startMinIOStorage(t)
	h, mgo := newRefineTestEngine(t, fakeOV, fakeGen, storageCfg)
	ctx := context.Background()

	sourceIDs := collectSomeSources(t, h, mgo, "attempt-history", 1)
	require.Len(t, sourceIDs, 2)
	sourceID := sourceIDs[0]

	// 第一次改造：成功（4 变体，caption v1）
	terminal := triggerRefinementFor(t, h, sourceIDs, 4)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task: %v", terminal)
	firstTaskID, _ := terminal["taskID"].(string)
	const captionV1 = "A watercolor painting of a golden retriever running in a sunny meadow."

	// 第二次改造（同参数重发）：caption 换文案，attempt 2
	fakeGen.setCaptionText("A second-attempt watercolor of a golden retriever in the park.")
	terminal = triggerRefinementFor(t, h, sourceIDs, 4)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "retry: %v", terminal)
	secondTaskID, _ := terminal["taskID"].(string)
	const captionV2 = "A second-attempt watercolor of a golden retriever in the park."

	// 尝试文档：两条（1/2），caption 按尝试留存，参数与归属完整
	attemptColl, err := mgo.GetCollection("toresa_test", mdb.SourceAttemptCollection)
	require.NoError(t, err)
	cur, err := attemptColl.Find(ctx, bson.D{{Key: "source_id", Value: sourceID}},
		options.Find().SetSort(bson.D{{Key: "attempt", Value: 1}}))
	require.NoError(t, err)
	var attempts []mdb.SourceAttempt
	require.NoError(t, cur.All(ctx, &attempts))
	require.Len(t, attempts, 2, "each refinement of the source is its own attempt")

	a1, a2 := attempts[0], attempts[1]
	require.Equal(t, int32(1), a1.Attempt)
	require.Equal(t, firstTaskID, a1.TaskID)
	require.Equal(t, mdb.AttemptSucceeded, a1.Status)
	require.Equal(t, captionV1, a1.Caption, "caption preserved per attempt")
	require.Equal(t, int32(2), a2.Attempt)
	require.Equal(t, secondTaskID, a2.TaskID)
	require.Equal(t, mdb.AttemptSucceeded, a2.Status)
	require.Equal(t, captionV2, a2.Caption)
	require.False(t, a1.StartedAt.IsZero())
	require.False(t, a1.FinishedAt.IsZero())
	require.False(t, a2.FinishedAt.Before(a2.StartedAt))
	require.Equal(t, mdb.MediaTypeImage, a2.MediaType)
	require.Equal(t, mdb.ModeRegeneration, a2.Mode)
	require.Equal(t, "vlm-caption", a2.CaptionProfile)
	require.Equal(t, "image-gen", a2.GenerateProfile)
	require.Equal(t, "wanx-v1", a2.Model, "model resolved from the generate profile snapshot")

	// source_material.caption 保持最新值（列表与再次改造复用）
	var sm mdb.SourceMaterial
	sourceColl, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	require.NoError(t, sourceColl.FindOne(ctx, bson.D{{Key: "_id", Value: sourceID}}).Decode(&sm))
	require.Equal(t, captionV2, sm.Caption)

	// 变体留史：两批各 4 条；旧尝试待审变体 superseded，新尝试 pending_review
	assetColl, err := mgo.GetCollection("toresa_test", mdb.AssetCollection)
	require.NoError(t, err)
	cur, err = assetColl.Find(ctx, bson.D{{Key: "source_id", Value: sourceID}},
		options.Find().SetSort(bson.D{{Key: "attempt", Value: 1}, {Key: "variant_no", Value: 1}}))
	require.NoError(t, err)
	var assets []mdb.Asset
	require.NoError(t, cur.All(ctx, &assets))
	require.Len(t, assets, 8, "both batches are retained")
	for i, a := range assets {
		wantAttempt := int32(1 + i/4)
		require.Equal(t, wantAttempt, a.Attempt, "asset %d attempt", i)
		require.Equal(t, int32(i%4+1), a.VariantNo, "asset %d variant_no", i)
		if a.Attempt == 1 {
			// 旧尝试：待审变体被新尝试取代，记录与对象都保留（留史不删除）
			require.Equal(t, firstTaskID, a.TaskID, "asset %d belongs to the first attempt", i)
			require.Equal(t, mdb.AssetSuperseded, a.Status, "stale pending variants are superseded, asset %d", i)
			require.Equal(t, fmt.Sprintf("assets/%s/v%d.png", sourceID, i+1), a.StorageKey, "attempt 1 keeps the legacy object layout")
			require.Equal(t, captionV1, a.Prompt, "attempt 1 variants keep their own caption as prompt")
		} else {
			require.Equal(t, secondTaskID, a.TaskID, "asset %d belongs to the retry attempt", i)
			require.Equal(t, mdb.AssetPendingReview, a.Status, "asset %d", i)
			require.Equal(t, fmt.Sprintf("assets/%s/a2/v%d.png", sourceID, i%4+1), a.StorageKey, "attempt 2 object keys are attempt-scoped")
			require.Equal(t, captionV2, a.Prompt, "attempt 2 variants carry their own caption")
		}
	}

	// 两个尝试的 MinIO 对象全部真实存在（历史对象不删除，无孤儿）
	for _, a := range assets {
		stored, err := store.Get(ctx, a.StorageKey)
		require.NoError(t, err, "object %s should exist", a.StorageKey)
		require.NotEmpty(t, stored)
	}

	// 待审队列不收旧尝试：仅新尝试的 4 条待审变体
	pending, err := assetColl.CountDocuments(ctx, bson.D{
		{Key: "source_id", Value: sourceID}, {Key: "status", Value: mdb.AssetPendingReview}})
	require.NoError(t, err)
	require.Equal(t, int64(4), pending, "only the latest attempt sits in the review queue")
	superseded, err := assetColl.CountDocuments(ctx, bson.D{
		{Key: "source_id", Value: sourceID}, {Key: "status", Value: mdb.AssetSuperseded}})
	require.NoError(t, err)
	require.Equal(t, int64(4), superseded, "previous attempt's pending variants are superseded")
}

// TestRefineAttemptFailedRecorded 失败尝试如实记录：caption 成功后生成失败，
// 尝试停留 failed 并带错误与终态时间；caption 已按尝试留存（状态随执行推进）。
func TestRefineAttemptFailedRecorded(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	fakeGen.setFailures(0, http.StatusInternalServerError) // 生成腿故障
	h, mgo := newRefineTestEngine(t, fakeOV, fakeGen, storageCfg)
	ctx := context.Background()

	sourceIDs := collectSomeSources(t, h, mgo, "attempt-failed", 1)
	require.NotEmpty(t, sourceIDs)

	terminal := triggerRefinementFor(t, h, sourceIDs, 4)
	require.Equal(t, mdb.RefineTaskFailed, terminal["status"], "task: %v", terminal)

	attemptColl, err := mgo.GetCollection("toresa_test", mdb.SourceAttemptCollection)
	require.NoError(t, err)
	var a1 mdb.SourceAttempt
	require.NoError(t, attemptColl.FindOne(ctx, bson.D{
		{Key: "source_id", Value: sourceIDs[0]}, {Key: "attempt", Value: 1},
	}).Decode(&a1))
	require.Equal(t, mdb.AttemptFailed, a1.Status)
	require.Contains(t, a1.Error, "generate variant 1", "failure reason recorded on the attempt")
	require.Equal(t, "A watercolor painting of a golden retriever running in a sunny meadow.", a1.Caption,
		"caption succeeded before the generation leg and stays on the attempt")
	require.False(t, a1.FinishedAt.IsZero())

	// 故障恢复后重试：新尝试 succeeded，旧尝试保持 failed 留史
	fakeGen.setFailures(0, 0)
	terminal = triggerRefinementFor(t, h, sourceIDs, 4)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "retry: %v", terminal)

	cur, err := attemptColl.Find(ctx, bson.D{{Key: "source_id", Value: sourceIDs[0]}},
		options.Find().SetSort(bson.D{{Key: "attempt", Value: 1}}))
	require.NoError(t, err)
	var attempts []mdb.SourceAttempt
	require.NoError(t, cur.All(ctx, &attempts))
	require.Len(t, attempts, 2)
	require.Equal(t, mdb.AttemptFailed, attempts[0].Status, "failed attempt keeps its state")
	require.Equal(t, mdb.AttemptSucceeded, attempts[1].Status)
}

// ---------------------------------------------------------------------------
// 读取路径（trace 聚合，spec §3.1）

// TestMaterialTraceAttemptsListed trace 响应携带 attempts（按时间倒序，最新在前）
// 且 assets 带 attempt：两次改造后历次尝试可切换，原字段不破坏。
func TestMaterialTraceAttemptsListed(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	sourceIDs := collectSomeSources(t, h, mgo, "attempt-trace", 1)
	require.Len(t, sourceIDs, 2)

	terminal := triggerRefinementFor(t, h, sourceIDs, 4)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task: %v", terminal)
	firstTaskID, _ := terminal["taskID"].(string)
	const captionV1 = "A watercolor painting of a golden retriever running in a sunny meadow."

	fakeGen.setCaptionText("A second-attempt watercolor of a golden retriever in the park.")
	terminal = triggerRefinementFor(t, h, sourceIDs, 4)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "retry: %v", terminal)
	secondTaskID, _ := terminal["taskID"].(string)
	const captionV2 = "A second-attempt watercolor of a golden retriever in the park."

	trace := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/trace/"+sourceIDs[0], nil)

	// attempts 按时间倒序：最新尝试在前，caption/mode/profile 随条目给出
	attempts, ok := trace["attempts"].([]interface{})
	require.True(t, ok, "trace should carry attempts")
	require.Len(t, attempts, 2)
	latest := attempts[0].(map[string]interface{})
	oldest := attempts[1].(map[string]interface{})
	require.Equal(t, float64(2), latest["attempt"], "attempts sorted newest first")
	require.Equal(t, secondTaskID, latest["taskID"])
	require.Equal(t, captionV2, latest["caption"])
	require.Equal(t, mdb.AttemptSucceeded, latest["status"])
	require.Equal(t, mdb.MediaTypeImage, latest["mediaType"])
	require.Equal(t, mdb.ModeRegeneration, latest["mode"])
	require.Equal(t, "image-gen", latest["generateProfile"])
	require.Equal(t, float64(1), oldest["attempt"])
	require.Equal(t, firstTaskID, oldest["taskID"])
	require.Equal(t, captionV1, oldest["caption"])

	// assets 带 attempt（原字段不破坏）
	assets := trace["assets"].([]interface{})
	require.Len(t, assets, 8)
	byAttempt := map[float64]int{}
	for _, a := range assets {
		asset := a.(map[string]interface{})
		at, ok := asset["attempt"].(float64)
		require.True(t, ok, "asset should carry attempt: %v", asset)
		byAttempt[at]++
	}
	require.Equal(t, 4, byAttempt[1], "attempt 1 keeps its 4 variants")
	require.Equal(t, 4, byAttempt[2], "attempt 2 has its own 4 variants")

	// 已取代变体仍可预览（spec §3.1：superseded 开放 file 端点）
	var supersededID string
	for _, a := range assets {
		asset := a.(map[string]interface{})
		if asset["status"] == mdb.AssetSuperseded {
			supersededID, _ = asset["assetID"].(string)
			break
		}
	}
	require.NotEmpty(t, supersededID, "attempt 1 pending variants are superseded")
	code := rawStatusCode(t, h, http.MethodGet, "/v1/collector/manager/material/assets/"+supersededID+"/file")
	require.Equal(t, http.StatusOK, code, "superseded variants stay previewable")

	// 指纹字段不外露（原契约不破坏）
	raw := rawBody(t, h, http.MethodGet, "/v1/collector/manager/material/trace/"+sourceIDs[0])
	require.NotContains(t, raw, "phash")
}

// rawStatusCode 发起请求并返回 HTTP 状态码（文件端点等非 JSON 响应用）。
func rawStatusCode(t *testing.T, h http.Handler, method, path string) int {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}
