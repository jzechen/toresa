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
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/jzechen/toresa/pkg/manager/storage"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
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

// insertUnarchivedImageSource 直插一条无本地文件的图片源素材（按需归档用例的夹具）。
func insertUnarchivedImageSource(t *testing.T, mgo mdb.Interface, id, sourceURL, thumbnail string) {
	t.Helper()
	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	now := time.Now()
	_, err = coll.InsertOne(context.Background(), mdb.SourceMaterial{
		Id_:         id,
		MediaType:   mdb.MediaTypeImage,
		TaskID:      "task-x",
		Keyword:     "dog",
		Title:       "image source " + id,
		SourceURL:   sourceURL,
		Thumbnail:   thumbnail,
		License:     "by",
		Status:      mdb.SourceMaterialCollected,
		CollectedAt: now,
		UpdatedAt:   now,
	})
	require.NoError(t, err)
}

// getSourceDoc 读回源素材文档（归档字段断言用）。
func getSourceDoc(t *testing.T, mgo mdb.Interface, id string) mdb.SourceMaterial {
	t.Helper()
	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	var sm mdb.SourceMaterial
	require.NoError(t, coll.FindOne(context.Background(), bson.D{{Key: "_id", Value: id}}).Decode(&sm))
	return sm
}

// resetArchiveState 把源素材置回「未归档」（storage_key 清空，archive_ext 保留）：
// 模拟归档对象已写入对象存储、归档状态未落库的中间态——下次预览会重试归档。
func resetArchiveState(t *testing.T, mgo mdb.Interface, id string) {
	t.Helper()
	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	_, err = coll.UpdateOne(context.Background(), bson.D{{Key: "_id", Value: id}}, bson.D{
		{Key: "$set", Value: bson.D{{Key: "storage_key", Value: ""}, {Key: "archive_error", Value: ""}}},
	})
	require.NoError(t, err)
}

// TestSourceImageArchiveRetryKeepsKey 归档 key 稳定性（#114，CODING_STANDARDS
// 规则 5）：URL 无可信扩展名时归档扩展名回退响应 Content-Type 派生，首次派生
// 结果持久化进 archive_ext——中间态下重试（源站响应类型变化）复用持久化扩展名
// 复写同一对象，不换 key 留孤儿。
func TestSourceImageArchiveRetryKeepsKey(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	store, storageCfg := startMinIOStorage(t)
	h, mgo := newRefineTestEngine(t, fakeOV, fakeGen, storageCfg)
	ctx := context.Background()
	require.NoError(t, store.EnsureBucket(ctx))

	// URL 不带扩展名：归档扩展名只能由响应 Content-Type 派生（重试时类型可变）
	pngPayload := testPNG(t)
	var mu sync.Mutex
	serveJPEG := false
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		jpeg := serveJPEG
		mu.Unlock()
		if jpeg {
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte("second-attempt-bytes"))
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngPayload)
	}))
	t.Cleanup(upstream.Close)
	insertUnarchivedImageSource(t, mgo, "retry-key", upstream.URL+"/original", "")

	// 首次预览归档：key 按响应类型派生为 .png，扩展名随之持久化
	req := httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/sources/retry-key/file", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	sm := getSourceDoc(t, mgo, "retry-key")
	require.Equal(t, "sources/retry-key.png", sm.StorageKey)
	require.Equal(t, "png", sm.ArchiveExt, "首次派生的归档扩展名应持久化进 archive_ext")

	// 中间态重试：置回未归档（archive_ext 保留），源站响应类型变化
	resetArchiveState(t, mgo, "retry-key")
	mu.Lock()
	serveJPEG = true
	mu.Unlock()
	req = httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/sources/retry-key/file", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	sm = getSourceDoc(t, mgo, "retry-key")
	require.Equal(t, "sources/retry-key.png", sm.StorageKey, "重试不得换 key")
	require.Equal(t, "image/jpeg", sm.FileType, "file_type 随最新响应更新")
	require.Equal(t, "png", sm.ArchiveExt)
	stored, err := store.Get(ctx, "sources/retry-key.png")
	require.NoError(t, err)
	require.Equal(t, []byte("second-attempt-bytes"), stored, "重试应复写同一对象")
	_, err = store.Get(ctx, "sources/retry-key.jpg")
	require.True(t, storage.IsNoSuchKey(err), "重试不得留下换名孤儿对象")
}

// TestSourceImageOnDemandArchive 图片源首次预览按需抓取并归档（#114，spec §3.1）：
// 下载远端原文件入 MinIO（sources/{id}.{ext}），回写 storage_key/file_type/
// archived_at；此后复用归档对象——源站下线后仍可预览。
func TestSourceImageOnDemandArchive(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	store, storageCfg := startMinIOStorage(t)
	h, mgo := newRefineTestEngine(t, fakeOV, fakeGen, storageCfg)
	ctx := context.Background()
	require.NoError(t, store.EnsureBucket(ctx))

	img := testPNG(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(img)
	}))
	insertUnarchivedImageSource(t, mgo, "archive-me", upstream.URL+"/original.png", "")

	// 首次预览：200 + 图片字节，同时完成归档
	req := httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/sources/archive-me/file", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "image/png", rec.Header().Get("Content-Type"))
	require.Equal(t, img, rec.Body.Bytes())

	// 归档对象入库，文档回写归档字段
	stored, err := store.Get(ctx, "sources/archive-me.png")
	require.NoError(t, err, "archived object should exist at sources/{sourceID}.{ext}")
	require.Equal(t, img, stored)
	sm := getSourceDoc(t, mgo, "archive-me")
	require.Equal(t, "sources/archive-me.png", sm.StorageKey)
	require.Equal(t, "image/png", sm.FileType)
	require.False(t, sm.ArchivedAt.IsZero(), "archived_at should be set")
	require.Empty(t, sm.ArchiveError)

	// 详情 DTO 透出归档状态与来源缩略图（前端预览/回退用）
	detail := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/archive-me", nil)
	require.NotEmpty(t, detail["archivedAt"], "detail should expose archivedAt")
	require.Empty(t, detail["archiveError"])
	require.NotContains(t, detail, "thumbnailURL", "未落缩略图的来源不序列化该字段")

	// 源站下线：仍从归档对象取流（缓存复用，不再依赖源站）
	upstream.Close()
	req = httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/sources/archive-me/file", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, "archived copy should keep serving after upstream dies")
	require.Equal(t, img, rec.Body.Bytes())
}

// TestSourceImageArchiveFailureFallsBack 抓取失败回退现有代理行为并记录归档错误：
// 原文件抓取失败（源站 500）→ 代理路径取缩略图照常返回，文档记录
// archive_error，不落 storage_key/archived_at。
func TestSourceImageArchiveFailureFallsBack(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	store, storageCfg := startMinIOStorage(t)
	h, mgo := newRefineTestEngine(t, fakeOV, fakeGen, storageCfg)
	ctx := context.Background()
	require.NoError(t, store.EnsureBucket(ctx))

	thumb := testPNG(t)
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "gone", http.StatusInternalServerError)
	}))
	t.Cleanup(bad.Close)
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(thumb)
	}))
	t.Cleanup(good.Close)

	insertUnarchivedImageSource(t, mgo, "archive-fail", bad.URL+"/original.png", good.URL+"/thumb.png")

	req := httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/sources/archive-fail/file", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, "抓取失败应回退代理（缩略图）而非报错")
	require.Equal(t, "image/png", rec.Header().Get("Content-Type"))
	require.Equal(t, thumb, rec.Body.Bytes())

	// 归档失败落文档：archive_error 有值，归档字段保持空值（下次预览重试归档）
	sm := getSourceDoc(t, mgo, "archive-fail")
	require.NotEmpty(t, sm.ArchiveError)
	require.Empty(t, sm.StorageKey)
	require.True(t, sm.ArchivedAt.IsZero())
	_, err := store.Get(ctx, "sources/archive-fail.png")
	require.True(t, storage.IsNoSuchKey(err), "失败不应产生归档对象")

	// 详情 DTO 透出归档错误（业务端可见「仅外链」状态）
	detail := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/archive-fail", nil)
	require.NotEmpty(t, detail["archiveError"])
	require.NotContains(t, detail, "archivedAt", "未归档不序列化 archivedAt")
	require.Equal(t, good.URL+"/thumb.png", detail["thumbnailURL"])
}

// TestSourceFileRangeOnStored 已落本地对象的源素材（音频/视频/3D，#112/#114）
// 文件端点支持 Range：合法片段 206 + Content-Range，无 Range 头整文件 200
// 并声明 Accept-Ranges。
func TestSourceFileRangeOnStored(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	store, storageCfg := startMinIOStorage(t)
	h, mgo := newRefineTestEngine(t, fakeOV, fakeGen, storageCfg)
	ctx := context.Background()
	require.NoError(t, store.EnsureBucket(ctx))

	payload := []byte("0123456789")
	key := "sources/range-audio.mp3"
	require.NoError(t, store.Put(ctx, key, payload, "audio/mpeg"))

	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	now := time.Now()
	_, err = coll.InsertOne(ctx, mdb.SourceMaterial{
		Id_:         "range-audio",
		MediaType:   mdb.MediaTypeAudio,
		TaskID:      "task-x",
		Keyword:     "dog",
		Title:       "stored audio",
		License:     "by",
		StorageKey:  key,
		Filetype:    "mp3",
		Status:      mdb.SourceMaterialCollected,
		CollectedAt: now,
		UpdatedAt:   now,
	})
	require.NoError(t, err)

	// 无 Range 头：整文件 200，声明 Range 能力
	req := httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/sources/range-audio/file", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "bytes", rec.Header().Get("Accept-Ranges"))
	require.Equal(t, payload, rec.Body.Bytes())
	require.Equal(t, "audio/mpeg", rec.Header().Get("Content-Type"))

	// 合法片段：206 + Content-Range，只回请求的字节段
	req = httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/sources/range-audio/file", nil)
	req.Header.Set("Range", "bytes=2-5")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusPartialContent, rec.Code)
	require.Equal(t, "bytes 2-5/10", rec.Header().Get("Content-Range"))
	require.Equal(t, payload[2:6], rec.Body.Bytes())
}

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
