/**
 * @Time: 2026/12/11 20:00
 * @Author: jzechen
 * @File: review_test.go
 * @Software: GoLand toresa
 */

package material_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// ---------------------------------------------------------------------------
// 终审（审核页裁决）与上架浏览/下载。
// 待审数据来自真实流水线（采集 → 改造，变体直接进入待审，见 T2），
// 全部以 HTTP API 序列驱动（缝隙 A）。

// refineOneSource 先采集 1 条源素材并改造出 4 个待审变体，返回变体 assetID 列表
// （按 variantNo 升序，来自既有 ListVariants 端点）。
func refineOneSource(t *testing.T, h http.Handler, mgo mdb.Interface, keyword string) (sourceID string, assetIDs []string) {
	t.Helper()
	sourceIDs := collectSomeSources(t, h, mgo, keyword, 1)

	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       []string{sourceIDs[0]},
		"captionProfile":  "vlm-caption",
		"generateProfile": "image-gen",
		"variantCount":    4,
	})
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)
	terminal := waitRefinementTerminal(t, h, taskID)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)

	variants := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+sourceIDs[0]+"/variants", nil)
	assets := variants["assets"].([]interface{})
	require.Len(t, assets, 4)
	for _, a := range assets {
		asset := a.(map[string]interface{})
		require.Equal(t, mdb.AssetPendingReview, asset["status"])
		assetIDs = append(assetIDs, asset["assetID"].(string))
	}
	return sourceIDs[0], assetIDs
}

// TestDecisionPublishAndBrowse 覆盖：待审 → 上架（终审通过），
// 浏览端点只返回已上架素材且携带许可证与署名信息，待审素材不出现。
func TestDecisionPublishAndBrowse(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)
	token := reviewQueueLogin(t, h)

	sourceID, assetIDs := refineOneSource(t, h, mgo, "dog")

	// 尚无已上架素材
	browse := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/assets", nil)
	require.Equal(t, float64(0), browse["total"])

	// 终审通过：待审 → 上架（裁决端点已挂 JWT，票 #39）
	require.Equal(t, http.StatusOK, postDecision(t, h, token, assetIDs[0], "publish", "json"))

	// 浏览：仅返回该已上架素材，并携带源素材的许可证与署名信息
	browse = doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/assets", nil)
	require.Equal(t, float64(1), browse["total"])
	assets := browse["assets"].([]interface{})
	require.Len(t, assets, 1)
	published := assets[0].(map[string]interface{})
	require.Equal(t, assetIDs[0], published["assetID"])
	require.Equal(t, sourceID, published["sourceID"])
	require.Equal(t, mdb.AssetPublished, published["status"])
	require.Equal(t, "by", published["license"], "license 应来自源素材")
	require.Equal(t, "4.0", published["licenseVersion"])
	require.NotEmpty(t, published["licenseURL"])
	require.NotEmpty(t, published["creator"], "作者应来自源素材（署名义务）")
	require.NotEmpty(t, published["attribution"])
	require.NotEmpty(t, published["sourceURL"], "来源 URL 应来自源素材")
	require.Contains(t, published["downloadURL"], assetIDs[0])

	// 其余待审变体不出现在浏览端点
	require.NotContains(t, browseAssetIDs(browse), assetIDs[1])

	// 变体查询端点上该素材状态已上架（保留记录）
	variants := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+sourceID+"/variants", nil)
	statuses := map[string]bool{}
	for _, a := range variants["assets"].([]interface{}) {
		asset := a.(map[string]interface{})
		statuses[asset["status"].(string)] = true
	}
	require.True(t, statuses[mdb.AssetPublished], "published variant should be listed")
	require.True(t, statuses[mdb.AssetPendingReview], "pending variants should remain")
}

// TestDownloadPublishedAssetWithAttribution 覆盖：下载已上架素材返回文件本体，
// 响应携带许可证与署名信息（来源 URL、作者、license，ADR-0001）；
// 待审与淘汰素材不可下载。
func TestDownloadPublishedAssetWithAttribution(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)
	token := reviewQueueLogin(t, h)

	sourceID, assetIDs := refineOneSource(t, h, mgo, "rain")

	download := func(assetID string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/assets/"+assetID+"/download", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 待审素材不可下载
	require.Equal(t, http.StatusNotFound, download(assetIDs[0]).Code)

	// 上架后可下载：文件本体 + 许可证/署名响应头
	require.Equal(t, http.StatusOK, postDecision(t, h, token, assetIDs[0], "publish", "json"))
	rec := download(assetIDs[0])
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, testPNG(t), rec.Body.Bytes(), "downloaded bytes should be the stored object")
	require.Contains(t, rec.Header().Get("Content-Type"), "image/png")
	require.NotEmpty(t, rec.Header().Get("Content-Disposition"))
	require.Equal(t, "by", rec.Header().Get("X-License"), "license header should come from the source material")
	require.Equal(t, "4.0", rec.Header().Get("X-License-Version"))
	require.NotEmpty(t, rec.Header().Get("X-License-URL"))
	require.NotEmpty(t, rec.Header().Get("X-Creator"), "author header should come from the source material")
	require.NotEmpty(t, rec.Header().Get("X-Source-URL"), "source URL header should point at the origin image")
	require.NotEmpty(t, rec.Header().Get("X-Attribution"))
	require.Contains(t, rec.Header().Get("X-Attribution"), rec.Header().Get("X-Creator"))

	// 淘汰素材不可下载（保留记录但不通过下载端点访问）
	require.Equal(t, http.StatusOK, postDecision(t, h, token, assetIDs[1], "reject", "json"))
	require.Equal(t, http.StatusNotFound, download(assetIDs[1]).Code)

	// 源素材信息确实来自落库的源素材（对照 mdb 记录）
	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	var sm mdb.SourceMaterial
	require.NoError(t, coll.FindOne(context.Background(), bson.D{{Key: "_id", Value: sourceID}}).Decode(&sm))
	require.Equal(t, sm.Creator, rec.Header().Get("X-Creator"))
	require.Equal(t, sm.SourceURL, rec.Header().Get("X-Source-URL"))
	require.Equal(t, sm.License, rec.Header().Get("X-License"))
}

// TestReviewPageRemoved HTML 审核页下线（票 #39）：路由与模板一并移除，
// 旧路由 404，终审唯一入口是 shop 终审页（review-queue JSON 端点）。
func TestReviewPageRemoved(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, _ := newRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	req := httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/review", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusNotFound, rec.Code, "body: %s", rec.Body.String())
}

// TestAssetFileEndpoint 文件端点返回落库对象本体（匿名可访问，网格/详情 <img> 直引，
// 不随裁决端点一起挂 JWT）；不存在素材 404；淘汰素材可预览（票 #113：谱系页
// 需要展示已淘汰变体，仅下载端点维持上架门槛）；MinIO 对象缺失返回 404 而非 500。
func TestAssetFileEndpoint(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	store, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)
	token := reviewQueueLogin(t, h)

	sourceID, assetIDs := refineOneSource(t, h, mgo, "lake")

	req := httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/assets/"+assetIDs[0]+"/file", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, testPNG(t), rec.Body.Bytes())
	require.Contains(t, rec.Header().Get("Content-Type"), "image/png")

	req = httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/assets/no-such/file", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusNotFound, rec.Code)

	// 淘汰素材可预览（票 #113）：文件端点放开，谱系页展示已淘汰变体；
	// 下载端点维持上架门槛（见 TestDownloadPublishedAssetWithAttribution）
	require.Equal(t, http.StatusOK, postDecision(t, h, token, assetIDs[0], "reject", "json"))
	req = httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/assets/"+assetIDs[0]+"/file", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, "rejected variant should stay previewable, body: %s", rec.Body.String())
	require.Equal(t, testPNG(t), rec.Body.Bytes())
	require.Contains(t, rec.Header().Get("Content-Type"), "image/png")

	// MinIO 对象缺失：404 而非 500
	variants := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+sourceID+"/variants", nil)
	var pendingKey string
	for _, a := range variants["assets"].([]interface{}) {
		asset := a.(map[string]interface{})
		if asset["assetID"] == assetIDs[1] {
			pendingKey = asset["storageKey"].(string)
		}
	}
	require.NotEmpty(t, pendingKey)
	require.NoError(t, store.Delete(context.Background(), pendingKey))
	req = httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/assets/"+assetIDs[1]+"/file", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusNotFound, rec.Code, "missing object should be 404, body: %s", rec.Body.String())
}

// TestAssetFileRange 素材文件端点按 Range 读取对象：合法范围返回 206 +
// Content-Range 与精确字节切片；非法/越界范围回退整文件 200（不 500）；
// 无 Range 行为不变。
func TestAssetFileRange(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	_, assetIDs := refineOneSource(t, h, mgo, "reef")
	data := testPNG(t)
	total := len(data)

	getFile := func(rangeHeader string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/assets/"+assetIDs[0]+"/file", nil)
		if rangeHeader != "" {
			req.Header.Set("Range", rangeHeader)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 无 Range：整文件 200，既有行为不变
	rec := getFile("")
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, data, rec.Body.Bytes())
	require.Equal(t, "bytes", rec.Header().Get("Accept-Ranges"))
	require.Empty(t, rec.Header().Get("Content-Range"))

	// 合法 Range：206 + Content-Range + 精确切片
	rec = getFile("bytes=0-9")
	require.Equal(t, http.StatusPartialContent, rec.Code, "body: %s", rec.Body.String())
	require.Equal(t, data[:10], rec.Body.Bytes())
	require.Equal(t, "bytes 0-9/"+strconv.Itoa(total), rec.Header().Get("Content-Range"))
	require.Contains(t, rec.Header().Get("Content-Type"), "image/png")

	// 后缀 Range：末尾 8 字节
	rec = getFile("bytes=-8")
	require.Equal(t, http.StatusPartialContent, rec.Code)
	require.Equal(t, data[total-8:], rec.Body.Bytes())
	require.Equal(t, fmt.Sprintf("bytes %d-%d/%d", total-8, total-1, total), rec.Header().Get("Content-Range"))

	// 非法语法与越界起点：回退整文件 200，不 500
	for _, header := range []string{"bytes=abc", "bytes=0-1,4-5", fmt.Sprintf("bytes=%d-", total)} {
		rec = getFile(header)
		require.Equal(t, http.StatusOK, rec.Code, header)
		require.Equal(t, data, rec.Body.Bytes(), header)
		require.Empty(t, rec.Header().Get("Content-Range"), header)
	}
}

// TestAssetSnapshotEndpoint 3D 变体快照端点（票 #113）：snapshot_key 指向的
// 对象按 image/png 返回（model-viewer 加载失败时的回退图）；未产快照、素材
// 不存在、快照对象缺失均 404，不 500。
func TestAssetSnapshotEndpoint(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	store, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	sourceID, assetIDs := refineOneSource(t, h, mgo, "cliff")

	// 给第 1 个变体落 snapshot_key + 快照对象（模拟 3D 工作流产出的预览帧）
	assetColl, err := mgo.GetCollection("toresa_test", mdb.AssetCollection)
	require.NoError(t, err)
	snapshotKey := "assets/" + sourceID + "/v1.snapshot.png"
	require.NoError(t, store.Put(context.Background(), snapshotKey, testPNG(t), "image/png"))
	_, err = assetColl.UpdateOne(context.Background(),
		bson.D{{Key: "_id", Value: assetIDs[0]}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "snapshot_key", Value: snapshotKey}}}})
	require.NoError(t, err)

	// 有快照：200 + image/png + 对象字节
	getSnapshot := func(assetID string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/assets/"+assetID+"/snapshot", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := getSnapshot(assetIDs[0])
	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
	require.Equal(t, testPNG(t), rec.Body.Bytes())
	require.Contains(t, rec.Header().Get("Content-Type"), "image/png")

	// 未产快照的变体：404（snapshot_key 为空）
	require.Equal(t, http.StatusNotFound, getSnapshot(assetIDs[1]).Code)

	// 不存在的素材：404
	require.Equal(t, http.StatusNotFound, getSnapshot("no-such-asset").Code)

	// 快照对象缺失（存储侧被清）：404 而非 500
	require.NoError(t, store.Delete(context.Background(), snapshotKey))
	require.Equal(t, http.StatusNotFound, getSnapshot(assetIDs[0]).Code)
}

func browseAssetIDs(browse map[string]interface{}) []string {
	var ids []string
	if assets, ok := browse["assets"].([]interface{}); ok {
		for _, a := range assets {
			asset := a.(map[string]interface{})
			ids = append(ids, asset["assetID"].(string))
		}
	}
	return ids
}

// postDecision 发起终审裁决请求（管理端 JWT 端点，票 #39）：token 为空则不发
// Authorization 头。encoding 为 json 或 form。返回 HTTP 状态码（不要求成功）。
func postDecision(t *testing.T, h http.Handler, token, assetID, decision, encoding string) int {
	t.Helper()
	return postDecisionWithNote(t, h, token, assetID, decision, "", encoding)
}

// postDecisionWithNote 带 note 的终审裁决请求（票 #120，spec material-lineage §6：
// 终审可填理由）：note 为空即旧调用形态。
func postDecisionWithNote(t *testing.T, h http.Handler, token, assetID, decision, note, encoding string) int {
	t.Helper()
	path := "/v1/collector/manager/material/assets/" + assetID + "/decision"
	var req *http.Request
	if encoding == "form" {
		form := "decision=" + decision
		if note != "" {
			form += "&note=" + url.QueryEscape(note)
		}
		req = httptest.NewRequest(http.MethodPost, path, strings.NewReader(form))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		body := map[string]interface{}{"decision": decision}
		if note != "" {
			body["note"] = note
		}
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		req = httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

// TestDecisionRequiresAuth 裁决端点已迁入 JWT 组（票 #39，T4 推迟的收敛）：
// 未登录/无效 token 一律 401（T2 的 401 语义），素材不被误流转；
// 携带合法 token 的 publish/reject 正常裁决。
func TestDecisionRequiresAuth(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)
	token := reviewQueueLogin(t, h)

	_, assetIDs := refineOneSource(t, h, mgo, "river")

	// 未携带 Authorization：401
	require.Equal(t, http.StatusUnauthorized, postDecision(t, h, "", assetIDs[0], "publish", "json"))
	// 无效 token：同样 401
	require.Equal(t, http.StatusUnauthorized, postDecision(t, h, "not-a-jwt", assetIDs[0], "publish", "json"))

	// 两次 401 均未误流转：四个变体仍在待审队列
	data := authedQueueGET(t, h, token, "?limit=100")
	require.Equal(t, float64(4), data["total"])
	require.ElementsMatch(t, assetIDs, queueItemIDs(data))

	// 合法 token：publish / reject 正常
	require.Equal(t, http.StatusOK, postDecision(t, h, token, assetIDs[0], "publish", "json"))
	require.Equal(t, http.StatusOK, postDecision(t, h, token, assetIDs[1], "reject", "json"))

	// 裁决后队列前进：一个上架、一个淘汰，剩余两个待审
	data = authedQueueGET(t, h, token, "?limit=100")
	require.Equal(t, float64(2), data["total"])
	require.ElementsMatch(t, []string{assetIDs[2], assetIDs[3]}, queueItemIDs(data))
}

// TestDecisionRejectExcludedAndValidation 覆盖：待审 → 淘汰（表单 POST），
// 淘汰素材保留记录但不通过浏览端点访问；重复裁决/非法裁决/不存在素材的校验。
func TestDecisionRejectExcludedAndValidation(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)
	token := reviewQueueLogin(t, h)

	sourceID, assetIDs := refineOneSource(t, h, mgo, "cat")

	// 表单编码：待审 → 淘汰
	require.Equal(t, http.StatusOK, postDecision(t, h, token, assetIDs[1], "reject", "form"))

	// 浏览端点：淘汰素材不可见
	browse := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/assets", nil)
	require.Equal(t, float64(0), browse["total"])
	require.NotContains(t, browseAssetIDs(browse), assetIDs[1])

	// 淘汰素材保留记录：变体查询仍可见，状态为 rejected
	variants := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+sourceID+"/variants", nil)
	found := false
	for _, a := range variants["assets"].([]interface{}) {
		asset := a.(map[string]interface{})
		if asset["assetID"] == assetIDs[1] {
			found = true
			require.Equal(t, mdb.AssetRejected, asset["status"])
		}
	}
	require.True(t, found, "rejected variant should be retained in variant listing")

	// 重复裁决（已淘汰再淘汰）：409 冲突
	require.Equal(t, http.StatusConflict, postDecision(t, h, token, assetIDs[1], "reject", "json"))
	// 跨状态再裁决（已淘汰改上架）：409 冲突
	require.Equal(t, http.StatusConflict, postDecision(t, h, token, assetIDs[1], "publish", "json"))

	// 非法裁决取值：400
	require.Equal(t, http.StatusBadRequest, postDecision(t, h, token, assetIDs[2], "maybe", "json"))

	// 不存在的素材：404
	require.Equal(t, http.StatusNotFound, postDecision(t, h, token, "no-such-asset", "publish", "json"))

	// 待审素材仍未被误流转
	variants = doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+sourceID+"/variants", nil)
	for _, a := range variants["assets"].([]interface{}) {
		asset := a.(map[string]interface{})
		if asset["assetID"] == assetIDs[2] {
			require.Equal(t, mdb.AssetPendingReview, asset["status"])
		}
	}
}
