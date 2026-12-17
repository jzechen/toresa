/**
 * @Time: 2026/12/14 11:00
 * @Author: jzechen
 * @File: export_size_internal_test.go
 * @Software: GoLand toresa
 */

package material

// 批量导出体积上限的内部用例：上限常量 1 GiB 无法在测试里用真实对象构造，
// 同包驱动以便临时收口 exportSizeLimit，直接调 Handler.CreateExport 验证
// 「请求期 Head 实际对象大小求和」语义（不能用外部测试包：exportSizeLimit
// 与 Handler 字段均未导出；也不能 import services/managergin，会造成环）。

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/jzechen/toresa/pkg/manager/storage"
	"github.com/jzechen/toresa/pkg/manager/utils/errcode"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	miniocontainer "github.com/testcontainers/testcontainers-go/modules/minio"
	"github.com/testcontainers/testcontainers-go/modules/mongodb"
	"go.mongodb.org/mongo-driver/bson"
)

// newInternalTestStores 启动 Mongo + MinIO 容器，返回装配了 asset/expo/source
// 集合与对象存储客户端的最小 Handler（不初始化索引/openverse，导出请求路径用不到）。
func newInternalTestStores(t *testing.T) *Handler {
	t.Helper()
	ctx := context.Background()

	mongoC, err := mongodb.RunContainer(ctx, testcontainers.WithImage("mongo:6"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = mongoC.Terminate(ctx) })
	uri, err := mongoC.ConnectionString(ctx)
	require.NoError(t, err)
	mgo, err := mdb.NewMongoDBImpl(ctx, &config.MongoConfig{
		Addr:        uri,
		Database:    "toresa_test",
		DialTimeout: 10 * time.Second,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = mgo.Close() })

	minioC, err := miniocontainer.RunContainer(ctx, testcontainers.WithImage("minio/minio:RELEASE.2024-01-16T16-07-38Z"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = minioC.Terminate(ctx) })
	endpoint, err := minioC.ConnectionString(ctx)
	require.NoError(t, err)
	store, err := storage.NewClient(&config.StorageConfig{
		Endpoint:  endpoint,
		AccessKey: minioC.Username,
		SecretKey: minioC.Password,
		Bucket:    "toresa-test",
		UseSSL:    false,
	})
	require.NoError(t, err)
	require.NoError(t, store.EnsureBucket(ctx))

	db := "toresa_test"
	assetColl, err := mgo.GetCollection(db, mdb.AssetCollection)
	require.NoError(t, err)
	expoColl, err := mgo.GetCollection(db, mdb.ExportCollection)
	require.NoError(t, err)
	sourceColl, err := mgo.GetCollection(db, mdb.SourceMaterialCollection)
	require.NoError(t, err)
	attemptColl, err := mgo.GetCollection(db, mdb.SourceAttemptCollection)
	require.NoError(t, err)
	refineColl, err := mgo.GetCollection(db, mdb.RefineTaskCollection)
	require.NoError(t, err)
	eventColl, err := mgo.GetCollection(db, mdb.MaterialEventCollection)
	require.NoError(t, err)
	return &Handler{store: store, asset: assetColl, expo: expoColl, source: sourceColl, attempt: attemptColl, refine: refineColl, events: eventColl}
}

// TestCreateExportRejectsOversizedVariantObjects 源图小、变体大仍被拒：
// 请求期对每个素材对象 Head 真实大小求和，不再按源图宽高估算——
// 实际打包的是生成变体文件，尺寸与源图无关，按源图估算可被绕过
// （500 张 1024×1024 变体配 100×100 源图 ≈ 估算 20MB → 放行 → 打包超 1 GiB）。
func TestCreateExportRejectsOversizedVariantObjects(t *testing.T) {
	h := newInternalTestStores(t)

	// 临时收口上限到 1 KiB：真实对象 2 KiB，而源图尺寸按 1×1（旧估算 4 字节
	// 远小于上限）——只有 Head 真实大小才会触发拒绝
	oldLimit := exportSizeLimit
	exportSizeLimit = 1 << 10
	defer func() { exportSizeLimit = oldLimit }()

	now := time.Now()
	bigObject := make([]byte, 2<<10)
	err := h.store.Put(context.Background(), "assets/big-variant.png", bigObject, "image/png")
	require.NoError(t, err)

	// 源素材 1×1（极小）；变体已上架、指向 2 KiB 对象
	_, err = h.source.InsertOne(context.Background(), mdb.SourceMaterial{
		Id_:         "src-tiny",
		MediaType:   "image",
		Keyword:     "dog",
		Title:       "tiny source",
		SourceURL:   "https://example.org/tiny.jpg",
		Width:       1,
		Height:      1,
		License:     "by",
		Status:      mdb.SourceMaterialCollected,
		CollectedAt: now,
		UpdatedAt:   now,
	})
	require.NoError(t, err)
	_, err = h.asset.InsertOne(context.Background(), mdb.Asset{
		Id_:        "asset-big-variant",
		MediaType:  "image",
		SourceID:   "src-tiny",
		Status:     mdb.AssetPublished,
		StorageKey: "assets/big-variant.png",
		Profile:    "image-gen",
		Model:      "wanx-v1",
		Prompt:     "big variant",
		Seed:       1,
		CreatedAt:  now,
	})
	require.NoError(t, err)

	_, err = h.CreateExport(context.Background(), &dto.CreateExportReq{AssetIDs: []string{"asset-big-variant"}})
	require.Equal(t, errcode.InvalidArgument, err, "源图小、变体对象大仍应超限拒绝")

	// 对照：小对象（远小于收口后的上限）照常创建
	smallObject := []byte("tiny png bytes")
	err = h.store.Put(context.Background(), "assets/small-variant.png", smallObject, "image/png")
	require.NoError(t, err)
	_, err = h.asset.InsertOne(context.Background(), mdb.Asset{
		Id_:        "asset-small-variant",
		MediaType:  "image",
		SourceID:   "src-tiny",
		Status:     mdb.AssetPublished,
		StorageKey: "assets/small-variant.png",
		Profile:    "image-gen",
		Model:      "wanx-v1",
		Prompt:     "small variant",
		Seed:       2,
		CreatedAt:  now,
	})
	require.NoError(t, err)

	rsp, err := h.CreateExport(context.Background(), &dto.CreateExportReq{AssetIDs: []string{"asset-small-variant"}})
	require.NoError(t, err)
	require.NotEmpty(t, rsp.ExportID)
}

// TestCreateExportMissingObjectAtRequest 请求期对象缺失：404（与素材不存在
// 同语义），不创建导出包、不进入异步打包。
func TestCreateExportMissingObjectAtRequest(t *testing.T) {
	h := newInternalTestStores(t)

	now := time.Now()
	// 源素材已归档（本地对象在）：让 404 精确落在缺失的变体对象上，
	// 而非上游解析的源素材缺失
	err := h.store.Put(context.Background(), "sources/tiny.jpg", []byte("tiny jpg"), "image/jpeg")
	require.NoError(t, err)
	_, err = h.source.InsertOne(context.Background(), mdb.SourceMaterial{
		Id_:         "src-tiny",
		MediaType:   "image",
		Keyword:     "dog",
		Title:       "tiny source",
		SourceURL:   "https://example.org/tiny.jpg",
		StorageKey:  "sources/tiny.jpg",
		License:     "by",
		Status:      mdb.SourceMaterialCollected,
		CollectedAt: now,
		UpdatedAt:   now,
	})
	require.NoError(t, err)
	_, err = h.asset.InsertOne(context.Background(), mdb.Asset{
		Id_:        "asset-no-object",
		MediaType:  "image",
		SourceID:   "src-tiny",
		Status:     mdb.AssetPublished,
		StorageKey: "assets/never-put.png",
		CreatedAt:  now,
	})
	require.NoError(t, err)

	_, err = h.CreateExport(context.Background(), &dto.CreateExportReq{AssetIDs: []string{"asset-no-object"}})
	require.Equal(t, errcode.NotFound, err)

	// 未创建导出包记录
	var exp mdb.Export
	findErr := h.expo.FindOne(context.Background(), bson.D{{Key: "asset_ids", Value: "asset-no-object"}}).Decode(&exp)
	require.Error(t, findErr, "对象缺失时不应创建导出包")
}

// TestRunExportMarksFailedWhenObjectMissing 打包期对象缺失：状态机走
// pending → packing → failed，错误原因落库（可重新发起导出）。
// 直接同步调 runExport，避免「创建后删对象」的竞态。
func TestRunExportMarksFailedWhenObjectMissing(t *testing.T) {
	h := newInternalTestStores(t)

	now := time.Now()
	// 源素材已归档（本地对象在），排除按需归档的网络路径——本用例只钉
	// 「打包期变体对象缺失」分支
	err := h.store.Put(context.Background(), "sources/tiny.jpg", []byte("tiny jpg"), "image/jpeg")
	require.NoError(t, err)
	_, err = h.source.InsertOne(context.Background(), mdb.SourceMaterial{
		Id_:         "src-tiny",
		MediaType:   "image",
		Keyword:     "dog",
		Title:       "tiny source",
		SourceURL:   "https://example.org/tiny.jpg",
		StorageKey:  "sources/tiny.jpg",
		License:     "by",
		Status:      mdb.SourceMaterialCollected,
		CollectedAt: now,
		UpdatedAt:   now,
	})
	require.NoError(t, err)
	_, err = h.asset.InsertOne(context.Background(), mdb.Asset{
		Id_:        "asset-vanished",
		MediaType:  "image",
		SourceID:   "src-tiny",
		Status:     mdb.AssetPublished,
		StorageKey: "assets/vanished.png",
		CreatedAt:  now,
	})
	require.NoError(t, err)

	exp := mdb.Export{
		Id_:       "export-missing-object",
		AssetIDs:  []string{"asset-vanished"},
		Status:    mdb.ExportPending,
		CreatedAt: now,
		UpdatedAt: now,
	}
	_, err = h.expo.InsertOne(context.Background(), exp)
	require.NoError(t, err)

	h.runExport(exp)

	var got mdb.Export
	require.NoError(t, h.expo.FindOne(context.Background(),
		bson.D{{Key: "_id", Value: exp.Id_}}).Decode(&got))
	require.Equal(t, mdb.ExportFailed, got.Status)
	require.NotEmpty(t, got.Error, "失败原因应落库")
	require.Contains(t, got.Error, "get asset")

	// 流程事件（spec §5，票 #118）：按涉及源落 export.failed（error 级）
	var evt mdb.MaterialEvent
	require.NoError(t, h.events.FindOne(context.Background(), bson.D{
		{Key: "source_id", Value: "src-tiny"},
		{Key: "event", Value: mdb.EventExportFailed},
	}).Decode(&evt))
	require.Equal(t, mdb.EventStageExport, evt.Stage)
	require.Equal(t, mdb.EventLevelError, evt.Level)
	require.Contains(t, evt.Detail.Error, "get asset")
}

// TestRunExportFailsWhenArchiveBlowsSizeLimit 打包期体积二次校验（票 #118）：
// 未归档图片源的请求期体积无法计量（对象尚不存在），归档后按实际字节累计，
// 超过上限整包置 failed（明确报错、不静默截断）。
func TestRunExportFailsWhenArchiveBlowsSizeLimit(t *testing.T) {
	h := newInternalTestStores(t)

	// 收口上限到 1 KiB；归档目标 2 KiB（请求期无法 Stat，打包期归档后超限）
	oldLimit := exportSizeLimit
	exportSizeLimit = 1 << 10
	defer func() { exportSizeLimit = oldLimit }()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(make([]byte, 2<<10))
	}))
	t.Cleanup(upstream.Close)

	now := time.Now()
	_, err := h.source.InsertOne(context.Background(), mdb.SourceMaterial{
		Id_:         "src-unarchived",
		MediaType:   "image",
		Keyword:     "dog",
		Title:       "unarchived source",
		SourceURL:   upstream.URL + "/original.png",
		License:     "by",
		Status:      mdb.SourceMaterialCollected,
		CollectedAt: now,
		UpdatedAt:   now,
	})
	require.NoError(t, err)
	err = h.store.Put(context.Background(), "assets/small.png", []byte("small png"), "image/png")
	require.NoError(t, err)
	_, err = h.asset.InsertOne(context.Background(), mdb.Asset{
		Id_:        "asset-small",
		MediaType:  "image",
		SourceID:   "src-unarchived",
		Status:     mdb.AssetPublished,
		StorageKey: "assets/small.png",
		CreatedAt:  now,
	})
	require.NoError(t, err)

	exp := mdb.Export{
		Id_: "export-size-overflow",
		Items: []mdb.ExportItem{
			{Kind: mdb.ExportKindSource, ID: "src-unarchived"},
			{Kind: mdb.ExportKindVariant, ID: "asset-small"},
		},
		IncludeUpstream: false,
		IncludeLogs:     false,
		Status:          mdb.ExportPending,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	_, err = h.expo.InsertOne(context.Background(), exp)
	require.NoError(t, err)

	h.runExport(exp)

	var got mdb.Export
	require.NoError(t, h.expo.FindOne(context.Background(),
		bson.D{{Key: "_id", Value: exp.Id_}}).Decode(&got))
	require.Equal(t, mdb.ExportFailed, got.Status)
	require.Contains(t, got.Error, "bytes limit", "超限应明确报错")
}

// TestRunExportPacksSnapshotAndLegacyAttempt snapshot 项打包 3D 快照
// （spec §4.2）；attempt 缺失的存量变体路径按 1 规整（回填语义）。
func TestRunExportPacksSnapshotAndLegacyAttempt(t *testing.T) {
	h := newInternalTestStores(t)

	now := time.Now()
	snapshotPNG := []byte("snapshot png bytes") // 快照对象内容（值本身无意义）
	err := h.store.Put(context.Background(), "sources/tiny.jpg", []byte("tiny jpg"), "image/jpeg")
	require.NoError(t, err)
	_, err = h.source.InsertOne(context.Background(), mdb.SourceMaterial{
		Id_:         "src-3d",
		MediaType:   "model",
		Keyword:     "rock",
		Title:       "3d source",
		SourceURL:   "https://example.org/model.zip",
		StorageKey:  "sources/tiny.jpg",
		License:     "cc0",
		Status:      mdb.SourceMaterialCollected,
		CollectedAt: now,
		UpdatedAt:   now,
	})
	require.NoError(t, err)
	err = h.store.Put(context.Background(), "assets/src-3d/v1.snapshot.png", snapshotPNG, "image/png")
	require.NoError(t, err)
	// 存量形状：无 attempt 字段（解码为 0）、快照为其唯一产物对象
	_, err = h.asset.InsertOne(context.Background(), mdb.Asset{
		Id_:         "asset-3d",
		MediaType:   "model",
		SourceID:    "src-3d",
		VariantNo:   1,
		Status:      mdb.AssetPublished,
		SnapshotKey: "assets/src-3d/v1.snapshot.png",
		CreatedAt:   now,
	})
	require.NoError(t, err)

	exp := mdb.Export{
		Id_: "export-snapshot",
		Items: []mdb.ExportItem{
			{Kind: mdb.ExportKindSnapshot, ID: "asset-3d"},
		},
		IncludeUpstream: true,
		IncludeLogs:     true,
		Status:          mdb.ExportPending,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	_, err = h.expo.InsertOne(context.Background(), exp)
	require.NoError(t, err)

	h.runExport(exp)

	var got mdb.Export
	require.NoError(t, h.expo.FindOne(context.Background(),
		bson.D{{Key: "_id", Value: exp.Id_}}).Decode(&got))
	require.Equal(t, mdb.ExportReady, got.Status, "error: %s", got.Error)

	data, err := h.store.Get(context.Background(), got.ObjectKey)
	require.NoError(t, err)
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	require.NoError(t, err)
	files := map[string][]byte{}
	for _, f := range zr.File {
		rc, err := f.Open()
		require.NoError(t, err)
		content, err := io.ReadAll(rc)
		require.NoError(t, rc.Close())
		require.NoError(t, err)
		files[f.Name] = content
	}
	// 快照（存量 attempt 规整为 1）+ 上游源文件 + 每源日志（#119）+ manifest
	require.Contains(t, files, "snapshots/src-3d/a1/v1.png")
	require.Equal(t, snapshotPNG, files["snapshots/src-3d/a1/v1.png"])
	require.Contains(t, files, "sources/src-3d/original.jpg")
	require.Contains(t, files, "logs/src-3d.jsonl", "includeLogs 开时每源一份流程日志（#119）")
	require.Contains(t, files, "manifest.json")
	require.Len(t, files, 4)
}
