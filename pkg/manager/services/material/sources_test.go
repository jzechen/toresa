/**
 * @Time: 2026/12/11 21:00
 * @Author: jzechen
 * @File: sources_test.go
 * @Software: GoLand toresa
 */

package material_test

// 票 #33 素材库改造闭环：源素材分页列表端点（GET /material/sources）、
// 源素材文件端点（缩略图）、选材批量改造与失败同参重发。
// 测试缝隙：缝隙 A（HTTP API 级端到端，复用 material_test.go 全套装配工具）。

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/stretchr/testify/require"
)

// listSources 调用列表端点，返回 data（含 total 与 sources）。
func listSources(t *testing.T, h http.Handler, query string) map[string]interface{} {
	t.Helper()
	return doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources"+query, nil)
}

// TestListSourcesPaginationAndFilter 列表端点：total 全量计数、offset/limit 分页、
// 按采集任务/状态/关键词/媒体类型筛选、按采集时间倒序。
func TestListSourcesPaginationAndFilter(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, _ := newRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	// 两个采集任务：dog 2 页（4 条）、cat 1 页（2 条）
	dogData := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/collections", map[string]interface{}{
		"keyword": "dog", "pages": 2, "licenses": []string{"by", "cc0"},
	})
	dogTaskID, _ := dogData["taskID"].(string)
	waitTaskDone(t, h, dogTaskID)

	catData := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/collections", map[string]interface{}{
		"keyword": "cat", "pages": 1, "licenses": []string{"by", "cc0"},
	})
	catTaskID, _ := catData["taskID"].(string)
	waitTaskDone(t, h, catTaskID)

	// 无筛选：total 为全量 6
	all := listSources(t, h, "")
	require.Equal(t, float64(6), all["total"])
	sources := all["sources"].([]interface{})
	require.Len(t, sources, 6)

	// 分页：limit=2&offset=0 取前 2 条，offset 推进翻页，不重叠
	page1 := listSources(t, h, "?limit=2&offset=0")
	require.Equal(t, float64(6), page1["total"], "total 不随分页变化")
	p1 := page1["sources"].([]interface{})
	require.Len(t, p1, 2)
	page2 := listSources(t, h, "?limit=2&offset=2")
	p2 := page2["sources"].([]interface{})
	require.Len(t, p2, 2)
	for _, a := range p1 {
		for _, b := range p2 {
			require.NotEqual(t, a.(map[string]interface{})["sourceID"], b.(map[string]interface{})["sourceID"],
				"分页不应重叠")
		}
	}
	// 尾页：offset 超出部分截断
	page3 := listSources(t, h, "?limit=2&offset=4")
	require.Len(t, page3["sources"].([]interface{}), 2)

	// 排序：默认按采集时间倒序（cat 任务后采集，排在最前）
	first := p1[0].(map[string]interface{})
	require.Equal(t, catTaskID, first["taskID"], "默认倒序时最新采集的 cat 素材在前")
	// order=asc 时 dog 任务的最先采集条目在前
	asc := listSources(t, h, "?order=asc&limit=2")
	ascFirst := asc["sources"].([]interface{})[0].(map[string]interface{})
	require.Equal(t, dogTaskID, ascFirst["taskID"], "正序时最早采集的 dog 素材在前")

	// 按采集任务筛选
	byTask := listSources(t, h, "?taskID="+dogTaskID)
	require.Equal(t, float64(4), byTask["total"])
	for _, s := range byTask["sources"].([]interface{}) {
		require.Equal(t, dogTaskID, s.(map[string]interface{})["taskID"])
	}

	// 按状态筛选：全部已采集；refining/pending_review 无匹配
	collected := listSources(t, h, "?status=collected")
	require.Equal(t, float64(6), collected["total"])
	require.Equal(t, float64(0), listSources(t, h, "?status=refining")["total"])
	require.Equal(t, float64(0), listSources(t, h, "?status=pending_review")["total"])

	// 按关键词筛选（命中采集关键词或标题）
	require.Equal(t, float64(4), listSources(t, h, "?keyword=dog")["total"])
	require.Equal(t, float64(2), listSources(t, h, "?keyword=cat")["total"])

	// 按媒体类型筛选
	require.Equal(t, float64(6), listSources(t, h, "?mediaType=image")["total"])
	require.Equal(t, float64(0), listSources(t, h, "?mediaType=audio")["total"])

	// 组合筛选：任务 + 关键词
	combo := listSources(t, h, "?taskID="+dogTaskID+"&keyword=cat")
	require.Equal(t, float64(0), combo["total"])
}

// TestListSourcesPaginationInvalid 非法分页参数返回 400。
func TestListSourcesPaginationInvalid(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, _ := newRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	// limit=0 与缺省一致（走缺省页大小，与 BrowseAssets 约定相同），其余非法值拒绝
	for _, query := range []string{"?limit=201", "?offset=-1", "?order=side", "?status=unknown"} {
		req := httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/sources"+query, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		require.Equal(t, http.StatusBadRequest, rec.Code, "query %s should be rejected", query)
	}
}

// TestListSourcesDTO 列表 DTO：裁剪长文本（Caption 不出现在列表）、
// 携带缩略图地址（指向 file 端点）。
func TestListSourcesDTO(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	sourceIDs := collectSomeSources(t, h, mgo, "dog", 1)
	require.Len(t, sourceIDs, 2)

	data := listSources(t, h, "")
	require.Equal(t, float64(2), data["total"])
	sources := data["sources"].([]interface{})
	require.Len(t, sources, 2)

	for _, raw := range sources {
		s := raw.(map[string]interface{})
		id, _ := s["sourceID"].(string)
		require.Contains(t, sourceIDs, id)

		// 缩略图地址指向源素材 file 端点
		require.Equal(t, "/v1/collector/manager/material/sources/"+id+"/file", s["thumbnailURL"])

		// 列表展示所需字段齐全
		require.Equal(t, "image", s["mediaType"])
		require.Equal(t, "collected", s["status"])
		require.Equal(t, "title of "+id, s["title"])
		require.Equal(t, "by", s["license"])
		require.NotEmpty(t, s["creator"])
		require.NotEmpty(t, s["collectedAt"])

		// 长文本裁剪：Caption 不在列表 DTO
		require.NotContains(t, s, "caption")
		require.NotContains(t, s, "sourceURL")
	}
}

// TestSourceFileEndpoint 源素材 file 端点：代理返回源站图片字节，
// 不存在的源素材返回 404。
func TestSourceFileEndpoint(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	// 本地图片源：file 端点代理的目标
	img := testPNG(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(img)
	}))
	t.Cleanup(upstream.Close)

	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	now := time.Now()
	_, err = coll.InsertOne(t.Context(), mdb.SourceMaterial{
		Id_:         "file-test-source",
		MediaType:   "image",
		TaskID:      "task-x",
		Keyword:     "dog",
		Title:       "with thumbnail",
		SourceURL:   upstream.URL + "/full.jpg",
		Thumbnail:   upstream.URL + "/thumb.jpg",
		License:     "by",
		Status:      mdb.SourceMaterialCollected,
		CollectedAt: now,
		UpdatedAt:   now,
	})
	require.NoError(t, err)

	// 缩略图优先
	req := httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/sources/file-test-source/file", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "image/png", rec.Header().Get("Content-Type"))
	require.Equal(t, img, rec.Body.Bytes())

	// 无缩略图时回退原图
	_, err = coll.InsertOne(t.Context(), mdb.SourceMaterial{
		Id_:         "file-test-no-thumb",
		MediaType:   "image",
		TaskID:      "task-x",
		Keyword:     "dog",
		Title:       "no thumbnail",
		SourceURL:   upstream.URL + "/full2.jpg",
		License:     "by",
		Status:      mdb.SourceMaterialCollected,
		CollectedAt: now,
		UpdatedAt:   now,
	})
	require.NoError(t, err)
	req = httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/sources/file-test-no-thumb/file", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, img, rec.Body.Bytes())

	// 不存在的源素材 → 404
	req = httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/sources/no-such-source/file", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusNotFound, rec.Code)
}

// TestSourceFileOverLimit 源文件超过代理上限（20 MiB）：返回 5xx（明确 errcode），
// 不得把截断数据当图片回给客户端。
func TestSourceFileOverLimit(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	// 源站回一个 20 MiB+1 的超大「图片」
	oversize := bytes.Repeat([]byte{0x89}, maxProxyTestSize)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(oversize)
	}))
	t.Cleanup(upstream.Close)

	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	now := time.Now()
	_, err = coll.InsertOne(t.Context(), mdb.SourceMaterial{
		Id_:         "file-over-limit",
		MediaType:   "image",
		TaskID:      "task-x",
		Keyword:     "dog",
		Title:       "oversized",
		Thumbnail:   upstream.URL + "/big.png",
		License:     "by",
		Status:      mdb.SourceMaterialCollected,
		CollectedAt: now,
		UpdatedAt:   now,
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/sources/file-over-limit/file", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusInternalServerError, rec.Code, "超限应 5xx，body: %s", rec.Body.String())
	require.NotEqual(t, "image/png", rec.Header().Get("Content-Type"), "不得以图片形态返回截断数据")
}

// maxProxyTestSize 比代理上限（20 MiB）大 1 字节，用于超限用例。
const maxProxyTestSize = 20<<20 + 1

// TestSourceRefineLoopFromList 缝隙 A 全流程（列表驱动）：
// 采集 → 列表选材（status=collected）→ 批量触发改造 → 轮询至变体产出
// （列表 status=pending_review）→ 注入故障改造失败（列表可见 refineError）
// → 同参重发成功（无需重新配置）。
func TestSourceRefineLoopFromList(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	store, storageCfg := startMinIOStorage(t)
	h, _ := newRefineTestEngine(t, fakeOV, fakeGen, storageCfg)
	ctx := t.Context()

	dogData := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/collections", map[string]interface{}{
		"keyword": "dog", "pages": 1, "licenses": []string{"by", "cc0"},
	})
	dogTaskID, _ := dogData["taskID"].(string)
	waitTaskDone(t, h, dogTaskID)

	// 列表选材：待采集的 2 条
	collected := listSources(t, h, "?taskID="+dogTaskID+"&status=collected")
	require.Equal(t, float64(2), collected["total"])
	var picked []string
	for _, raw := range collected["sources"].([]interface{}) {
		picked = append(picked, raw.(map[string]interface{})["sourceID"].(string))
	}

	// 批量触发改造：4 变体/源素材
	trigger := func(sourceIDs []string) string {
		data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
			"sourceIDs":       sourceIDs,
			"captionProfile":  "vlm-caption",
			"generateProfile": "image-gen",
			"variantCount":    4,
		})
		taskID, _ := data["taskID"].(string)
		require.NotEmpty(t, taskID)
		return taskID
	}

	// 改造完成：全部进入待审，变体 4 个/源素材落 MinIO
	taskID := trigger(picked)
	terminal := waitRefinementTerminal(t, h, taskID)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)
	require.Equal(t, float64(2), terminal["succeededCount"])
	require.Equal(t, float64(0), terminal["failedCount"])

	pending := listSources(t, h, "?taskID="+dogTaskID+"&status=pending_review")
	require.Equal(t, float64(2), pending["total"])
	for _, id := range picked {
		variants := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+id+"/variants", nil)
		assets := variants["assets"].([]interface{})
		require.Len(t, assets, 4)
		for _, a := range assets {
			key, _ := a.(map[string]interface{})["storageKey"].(string)
			require.NotEmpty(t, key)
			stored, err := store.Get(ctx, key)
			require.NoError(t, err, "object %s should exist", key)
			require.NotEmpty(t, stored)
		}
	}

	// 第二批：注入生成故障后触发改造，失败的源素材停留"改造中"且错误在列表可见
	catData := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/collections", map[string]interface{}{
		"keyword": "cat", "pages": 1, "licenses": []string{"by", "cc0"},
	})
	catTaskID, _ := catData["taskID"].(string)
	waitTaskDone(t, h, catTaskID)
	collected = listSources(t, h, "?taskID="+catTaskID+"&status=collected")
	require.Equal(t, float64(2), collected["total"])
	var batch []string
	for _, raw := range collected["sources"].([]interface{}) {
		batch = append(batch, raw.(map[string]interface{})["sourceID"].(string))
	}

	fakeGen.setFailures(0, http.StatusInternalServerError)
	taskID = trigger(batch)
	terminal = waitRefinementTerminal(t, h, taskID)
	require.Equal(t, mdb.RefineTaskFailed, terminal["status"])
	require.Equal(t, float64(2), terminal["failedCount"])

	failed := listSources(t, h, "?taskID="+catTaskID+"&status=refining")
	require.Equal(t, float64(2), failed["total"])
	for _, raw := range failed["sources"].([]interface{}) {
		require.NotEmpty(t, raw.(map[string]interface{})["refineError"], "失败素材应在列表中带错误信息")
	}

	// 故障恢复后同参重发：与上一次完全相同的参数，无需重新配置
	fakeGen.setFailures(0, 0)
	retryTaskID := trigger(batch)
	retryTerminal := waitRefinementTerminal(t, h, retryTaskID)
	require.Equal(t, mdb.RefineTaskSucceeded, retryTerminal["status"], "retry data: %v", retryTerminal)

	// 重发成功：无残留失败素材，变体 4 个/源素材（重试不产生重复）
	require.Equal(t, float64(0), listSources(t, h, "?taskID="+catTaskID+"&status=refining")["total"])
	for _, id := range batch {
		variants := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+id+"/variants", nil)
		require.Len(t, variants["assets"].([]interface{}), 4)
	}
}
