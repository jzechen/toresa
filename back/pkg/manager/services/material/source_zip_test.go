/**
 * @Time: 2026/12/16 13:00
 * @Author: jzechen
 * @File: source_zip_test.go
 * @Software: GoLand toresa
 */

package material_test

// 票 #114 zip 条目端点（GET /material/sources/{sourceID}/files/*path）：
// 仅对 media_type=model 且 storage_key 为 .zip 的源素材开放，按相对路径直出
// zip 内条目（gltf/贴图）供 model-viewer 加载；路径规范化拒绝 `..` 与绝对路径。
// 测试缝隙：缝隙 A（HTTP API 级端到端，复用 material_test.go 全套装配工具）。

import (
	"archive/zip"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/jzechen/toresa/pkg/manager/storage"
	"github.com/stretchr/testify/require"
)

// putModelZipFile 造一个 Polyhaven 形态的 3D 源素材 zip（gltf + .bin + 贴图，
// 包内相对路径引用）写入对象存储 key sources/polyhaven/{sourceID}.zip，
// 并落库对应 model 源素材，返回包内文件表（条目名 → 内容）。
func putModelZipFile(t *testing.T, store *storage.Client, mgo mdb.Interface, sourceID string, entries map[string][]byte) {
	t.Helper()
	ctx := context.Background()
	require.NoError(t, store.EnsureBucket(ctx))

	buf := &bytes.Buffer{}
	zw := zip.NewWriter(buf)
	for name, data := range entries {
		w, err := zw.Create(name)
		require.NoError(t, err)
		_, err = w.Write(data)
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())

	key := "sources/polyhaven/" + sourceID + ".zip"
	require.NoError(t, store.Put(ctx, key, buf.Bytes(), "application/zip"))

	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	now := time.Now()
	_, err = coll.InsertOne(ctx, mdb.SourceMaterial{
		Id_:         sourceID,
		MediaType:   mdb.MediaTypeModel,
		TaskID:      "task-x",
		Keyword:     "bench",
		Title:       sourceID,
		SourceURL:   "https://polyhaven.com/a/" + sourceID,
		Thumbnail:   "https://polyhaven.com/thumb/" + sourceID + ".png",
		StorageKey:  key,
		FileType:    "application/zip",
		License:     "cc0",
		Filetype:    "zip",
		Status:      mdb.SourceMaterialCollected,
		CollectedAt: now,
		UpdatedAt:   now,
	})
	require.NoError(t, err)
}

// insertModelSourceWithKey 落库一条指定 storage_key 的 model 源素材（异常形态用例；
// source_url 唯一索引要求每条素材带独立来源 URL）。
func insertModelSourceWithKey(t *testing.T, mgo mdb.Interface, sourceID, storageKey string) {
	t.Helper()
	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	now := time.Now()
	_, err = coll.InsertOne(context.Background(), mdb.SourceMaterial{
		Id_:         sourceID,
		MediaType:   mdb.MediaTypeModel,
		TaskID:      "task-x",
		Keyword:     "bench",
		Title:       sourceID,
		SourceURL:   "https://polyhaven.com/a/" + sourceID,
		StorageKey:  storageKey,
		Filetype:    "zip",
		License:     "cc0",
		Status:      mdb.SourceMaterialCollected,
		CollectedAt: now,
		UpdatedAt:   now,
	})
	require.NoError(t, err)
}

// fetchZipEntry 调用 zip 条目端点。
func fetchZipEntry(t *testing.T, h http.Handler, sourceID, entryPath string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet,
		"/v1/collector/manager/material/sources/"+sourceID+"/files"+entryPath, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestSourceZipEntryServesBundle zip 条目端点契约：根路径解析出包内主 gltf，
// 相对路径直出贴图/.bin 条目，Content-Type 按扩展名推断；包内不存在的条目 404。
func TestSourceZipEntryServesBundle(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	store, storageCfg := startMinIOStorage(t)
	h, mgo := newRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	gltf := []byte(`{"asset":{"version":"2.0"}}`)
	bin := []byte{0x00, 0x01, 0x02, 0x03}
	tex := testPNG(t)
	putModelZipFile(t, store, mgo, "wooden-bench", map[string][]byte{
		"wooden_bench_2k.gltf": gltf,
		"wooden_bench_2k.bin":  bin,
		"textures/diffuse.png": tex,
	})

	// 根路径：解析主 gltf（包内唯一 .gltf），Content-Type model/gltf+json
	rec := fetchZipEntry(t, h, "wooden-bench", "/")
	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
	require.Equal(t, "model/gltf+json", rec.Header().Get("Content-Type"))
	require.Equal(t, gltf, rec.Body.Bytes())

	// 显式相对路径直出 gltf 与 .bin
	rec = fetchZipEntry(t, h, "wooden-bench", "/wooden_bench_2k.gltf")
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "model/gltf+json", rec.Header().Get("Content-Type"))
	require.Equal(t, gltf, rec.Body.Bytes())

	rec = fetchZipEntry(t, h, "wooden-bench", "/wooden_bench_2k.bin")
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, bin, rec.Body.Bytes())

	// 子目录贴图：model-viewer 相对解析后的形态
	rec = fetchZipEntry(t, h, "wooden-bench", "/textures/diffuse.png")
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "image/png", rec.Header().Get("Content-Type"))
	require.Equal(t, tex, rec.Body.Bytes())

	// 包内不存在的条目 → 404
	rec = fetchZipEntry(t, h, "wooden-bench", "/textures/missing.png")
	require.Equal(t, http.StatusNotFound, rec.Code)
}

// TestSourceZipEntryRejectsUnsafePath 路径规范化：`..` 与绝对路径一律 400，
// 不得读出包内其他条目（无论原始还是 URL 编码形态）。
func TestSourceZipEntryRejectsUnsafePath(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	store, storageCfg := startMinIOStorage(t)
	h, mgo := newRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	tex := testPNG(t)
	putModelZipFile(t, store, mgo, "unsafe-path", map[string][]byte{
		"model.gltf":         []byte("{}"),
		"secret.txt":         []byte("should not leak"),
		"textures/plain.png": tex,
	})

	for _, path := range []string{
		"/../secret.txt",              // 原始相对上跳
		"/%2e%2e/secret.txt",          // URL 编码的 ..
		"/textures/../../secret.txt",  // 跨目录上跳
		"//etc/passwd",                // 绝对路径
		"/textures\\..\\secret.txt",   // 反斜杠分隔
		"/model.gltf%00.png",          // NUL 截断形态
	} {
		rec := fetchZipEntry(t, h, "unsafe-path", path)
		require.Equal(t, http.StatusBadRequest, rec.Code, "path %s should be rejected, body: %s", path, rec.Body.String())
	}
}

// TestSourceZipEntryScoping 端点开放面：仅 media_type=model 且 storage_key 为
// .zip 的源素材可用；图片源、非 zip storage_key 一律 404；对象缺失 404；
// zip 损坏（非法字节）返回 5xx——前端据此回退缩略图。
func TestSourceZipEntryScoping(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	store, storageCfg := startMinIOStorage(t)
	h, mgo := newRefineTestEngine(t, fakeOV, fakeGen, storageCfg)
	ctx := context.Background()
	require.NoError(t, store.EnsureBucket(ctx))

	putModelZipFile(t, store, mgo, "good-model", map[string][]byte{"model.gltf": []byte("{}")})

	// 图片源没有 zip：端点不开放
	insertUnarchivedImageSource(t, mgo, "plain-image", "https://example.org/a.png", "")
	rec := fetchZipEntry(t, h, "plain-image", "/")
	require.Equal(t, http.StatusNotFound, rec.Code)
	_ = ctx

	// model 源但 storage_key 非 .zip（异常数据）：不开放
	insertModelSourceWithKey(t, mgo, "non-zip-model", "sources/polyhaven/x.gltf")
	rec = fetchZipEntry(t, h, "non-zip-model", "/")
	require.Equal(t, http.StatusNotFound, rec.Code)

	// model 源但对象缺失（存储被清理）：404
	insertModelSourceWithKey(t, mgo, "missing-zip-model", "sources/polyhaven/absent.zip")
	rec = fetchZipEntry(t, h, "missing-zip-model", "/")
	require.Equal(t, http.StatusNotFound, rec.Code)

	// zip 损坏：对象存在但非法字节 → 5xx（数据损坏属服务端故障，前端回退缩略图）
	require.NoError(t, store.Put(ctx, "sources/polyhaven/broken.zip", []byte("not a zip at all"), "application/zip"))
	insertModelSourceWithKey(t, mgo, "broken-model", "sources/polyhaven/broken.zip")
	rec = fetchZipEntry(t, h, "broken-model", "/")
	require.Equal(t, http.StatusInternalServerError, rec.Code, "body: %s", rec.Body.String())

	// 不存在的源素材 → 404
	rec = fetchZipEntry(t, h, "no-such-model", "/")
	require.Equal(t, http.StatusNotFound, rec.Code)
}
