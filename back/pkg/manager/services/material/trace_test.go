/**
 * @Time: 2026/12/11 21:30
 * @Author: jzechen
 * @File: trace_test.go
 * @Software: GoLand toresa
 */

package material_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// ---------------------------------------------------------------------------
// 全过程详情聚合（spec §7.4）：GET /material/trace/:sourceID 一次返回
// 源素材 → 采集任务 → 涉及该源的改造任务 → 全部变体（含被拒）。
// 待审/裁决数据来自真实流水线（采集 → 改造 → 终审 publish/reject，缝隙 A）。

// TestMaterialTraceFullPipeline 端到端：采集 → 改造 → 终审裁决后，
// 聚合端点单请求返回全过程；含被裁决素材；变体不含 phash 指纹字段。
func TestMaterialTraceFullPipeline(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	// 终审裁决端点已迁入 JWT 组（票 #39），故用管理端引擎 + 登录取 token
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	// 采集：pageSize=2、1 页 → 2 条源素材
	sourceIDs := collectSomeSources(t, h, mgo, "sea", 1)
	require.Len(t, sourceIDs, 2)

	// 改造前的聚合：collect 已可反查，改造任务与变体为空
	before := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/trace/"+sourceIDs[0], nil)
	src := before["source"].(map[string]interface{})
	require.Equal(t, sourceIDs[0], src["sourceID"])
	require.Equal(t, mdb.SourceMaterialCollected, src["status"])
	collect, ok := before["collect"].(map[string]interface{})
	require.True(t, ok, "collected source should resolve its collect task")
	require.Equal(t, collectTaskIDOfSource(t, mgo, sourceIDs[0]), collect["taskID"])
	require.Equal(t, "sea", collect["keyword"])
	require.Equal(t, mdb.CollectTaskSucceeded, collect["status"])
	require.Empty(t, before["refinements"].([]interface{}))
	require.Empty(t, before["assets"].([]interface{}))

	// 触发改造（两条源素材同一任务），等终态
	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       sourceIDs,
		"captionProfile":  "vlm-caption",
		"generateProfile": "image-gen",
		"variantCount":    4,
	})
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)
	terminal := waitRefinementTerminal(t, h, taskID)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)

	// 终审裁决：第 1 个变体通过（上架）、第 2 个淘汰
	variants := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+sourceIDs[0]+"/variants", nil)
	assets := variants["assets"].([]interface{})
	require.Len(t, assets, 4)
	assetIDs := make([]string, 0, len(assets))
	for _, a := range assets {
		assetIDs = append(assetIDs, a.(map[string]interface{})["assetID"].(string))
	}
	token := reviewQueueLogin(t, h)
	require.Equal(t, http.StatusOK, postDecision(t, h, token, assetIDs[0], "publish", "json"))
	require.Equal(t, http.StatusOK, postDecision(t, h, token, assetIDs[1], "reject", "json"))

	// 聚合：单请求覆盖全过程
	trace := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/trace/"+sourceIDs[0], nil)

	// source 本体（待审 + Caption + 署名义务字段）
	src = trace["source"].(map[string]interface{})
	require.Equal(t, sourceIDs[0], src["sourceID"])
	require.Equal(t, mdb.SourceMaterialPendingReview, src["status"])
	require.Equal(t, "A watercolor painting of a golden retriever running in a sunny meadow.", src["caption"])
	require.Equal(t, "by", src["license"])
	require.NotEmpty(t, src["attribution"])
	require.NotEmpty(t, src["sourceURL"])

	// collect：由 source.task_id 反查，与库内采集任务一致
	collect, ok = trace["collect"].(map[string]interface{})
	require.True(t, ok, "collect should be present for a collected source")
	require.Equal(t, "sea", collect["keyword"])
	require.Equal(t, mdb.CollectTaskSucceeded, collect["status"])
	require.Equal(t, float64(2), collect["savedCount"])

	// refinements：涉及该源素材的改造任务（恰好本次这一个）
	refinements := trace["refinements"].([]interface{})
	require.Len(t, refinements, 1)
	ref := refinements[0].(map[string]interface{})
	require.Equal(t, taskID, ref["taskID"])
	require.Equal(t, mdb.RefineTaskSucceeded, ref["status"])
	require.Equal(t, "vlm-caption", ref["captionProfile"])
	require.Equal(t, "image-gen", ref["generateProfile"])

	// assets：全部变体（含被终审淘汰的），裁决状态如实呈现
	traceAssets := trace["assets"].([]interface{})
	require.Len(t, traceAssets, 4)
	statuses := map[string]int{}
	for i, a := range traceAssets {
		asset := a.(map[string]interface{})
		require.Equal(t, assetIDs[i], asset["assetID"], "assets should be ordered by variantNo")
		require.Equal(t, float64(i+1), asset["variantNo"])
		require.Equal(t, taskID, asset["taskID"])
		require.NotEmpty(t, asset["prompt"])
		// 票 #113：变体带媒体类型与路由层补全的预览地址（原字段不破坏）
		require.Equal(t, mdb.MediaTypeImage, asset["mediaType"], "image task variants carry their media type")
		require.Equal(t, "/v1/collector/manager/material/assets/"+assetIDs[i]+"/file", asset["fileURL"])
		require.Equal(t, "/v1/collector/manager/material/assets/"+assetIDs[i]+"/snapshot", asset["snapshotURL"])
		statuses[asset["status"].(string)]++
	}
	require.Equal(t, 1, statuses[mdb.AssetPublished], "exactly one published variant")
	require.Equal(t, 1, statuses[mdb.AssetRejected], "exactly one rejected variant")
	require.Equal(t, 2, statuses[mdb.AssetPendingReview], "undecided variants stay pending")

	// 指纹字段不外露：phash 只在库内，不出现在响应
	raw := rawBody(t, h, http.MethodGet, "/v1/collector/manager/material/trace/"+sourceIDs[0])
	require.NotContains(t, raw, "phash", "perception fingerprint must not leak into trace response")
}

// TestMaterialTraceRefinementsAcrossRetries 改造失败后重试：
// 同一源素材的聚合应列出涉及它的全部改造任务（按创建时间升序）。
func TestMaterialTraceRefinementsAcrossRetries(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	fakeGen.setFailures(0, http.StatusInternalServerError) // 生成服务故障
	h, mgo := newRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	sourceIDs := collectSomeSources(t, h, mgo, "lake", 1)
	require.NotEmpty(t, sourceIDs)

	first := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       sourceIDs,
		"captionProfile":  "vlm-caption",
		"generateProfile": "image-gen",
		"variantCount":    4,
	})
	firstTaskID, _ := first["taskID"].(string)
	require.NotEmpty(t, firstTaskID)
	terminal := waitRefinementTerminal(t, h, firstTaskID)
	require.Equal(t, mdb.RefineTaskFailed, terminal["status"], "task data: %v", terminal)

	// 故障恢复后同参重试
	fakeGen.setFailures(0, 0)
	retry := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       sourceIDs,
		"captionProfile":  "vlm-caption",
		"generateProfile": "image-gen",
		"variantCount":    4,
	})
	retryTaskID, _ := retry["taskID"].(string)
	require.NotEmpty(t, retryTaskID)
	retryTerminal := waitRefinementTerminal(t, h, retryTaskID)
	require.Equal(t, mdb.RefineTaskSucceeded, retryTerminal["status"], "retry data: %v", retryTerminal)

	trace := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/trace/"+sourceIDs[0], nil)

	refinements := trace["refinements"].([]interface{})
	require.Len(t, refinements, 2, "both the failed run and the retry should be listed")
	firstRef := refinements[0].(map[string]interface{})
	retryRef := refinements[1].(map[string]interface{})
	require.Equal(t, firstTaskID, firstRef["taskID"])
	require.Equal(t, mdb.RefineTaskFailed, firstRef["status"])
	require.Equal(t, retryTaskID, retryRef["taskID"])
	require.Equal(t, mdb.RefineTaskSucceeded, retryRef["status"])

	// 重试成功的变体全部呈现（4 个，均为待审）
	traceAssets := trace["assets"].([]interface{})
	require.Len(t, traceAssets, 4)
	for _, a := range traceAssets {
		require.Equal(t, mdb.AssetPendingReview, a.(map[string]interface{})["status"])
	}
}

// TestMaterialTraceNotFound 不存在的源素材 → 404。
func TestMaterialTraceNotFound(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, _ := newRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	req := httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/trace/no-such-source", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusNotFound, rec.Code)
}

// rawBody 发起请求并返回原始响应体（用于响应壳之外的字段级断言）。
func rawBody(t *testing.T, h http.Handler, method, path string) string {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	return rec.Body.String()
}

// collectTaskIDOfSource 直查库内源素材的采集任务 ID（反查一致性的对照值）。
func collectTaskIDOfSource(t *testing.T, mgo mdb.Interface, sourceID string) string {
	t.Helper()
	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	var sm mdb.SourceMaterial
	require.NoError(t, coll.FindOne(context.Background(), bson.D{{Key: "_id", Value: sourceID}}).Decode(&sm))
	return sm.TaskID
}
