/**
 * @Time: 2026/12/16 16:45
 * @Author: jzechen
 * @File: attempt_migration_internal_test.go
 * @Software: GoLand toresa
 */

package material

// 索引迁移演练（票 #115，spec material-lineage §2.2「唯一索引迁移在测试库演练
// 通过」）：存量 asset 集合带 (source_id, variant_no) 唯一索引与无 attempt 的
// 历史文档，migrateAssetAttempts 之后 —— 文档回填 attempt=1、旧唯一索引删除、
// 新唯一索引 (source_id, attempt, variant_no) 就位。同包驱动：迁移方法操作
// Handler 私有集合字段。

import (
	"context"
	"testing"
	"time"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/mongodb"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// newMigrationTestCollections 启动 Mongo 容器，返回直连的 asset/source_attempt
// 集合与装配了这两个集合的最小 Handler（不初始化索引，由用例自行布景）。
func newMigrationTestCollections(t *testing.T) (*Handler, *mongo.Collection, *mongo.Collection) {
	t.Helper()
	ctx := context.Background()

	mongoC, err := mongodb.RunContainer(ctx, testcontainers.WithImage("mongo:6"))
	if err != nil {
		t.Fatalf("start mongodb testcontainer: %v", err)
	}
	t.Cleanup(func() { _ = mongoC.Terminate(ctx) })

	uri, err := mongoC.ConnectionString(ctx)
	if err != nil {
		t.Fatalf("get mongodb connection string: %v", err)
	}
	mgo, err := mdb.NewMongoDBImpl(ctx, &config.MongoConfig{
		Addr:        uri,
		Database:    "toresa_test",
		DialTimeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatalf("connect mongodb: %v", err)
	}
	t.Cleanup(func() { _ = mgo.Close() })

	asset, err := mgo.GetCollection("toresa_test", mdb.AssetCollection)
	if err != nil {
		t.Fatalf("get asset collection: %v", err)
	}
	attempt, err := mgo.GetCollection("toresa_test", mdb.SourceAttemptCollection)
	if err != nil {
		t.Fatalf("get source_attempt collection: %v", err)
	}
	return &Handler{asset: asset, attempt: attempt}, asset, attempt
}

// seedLegacyAssetLayout 布景存量布局：历史文档（无 attempt 字段）+ 旧唯一索引
// (source_id, variant_no)，等价升级前的线上库。
func seedLegacyAssetLayout(t *testing.T, asset *mongo.Collection) {
	t.Helper()
	ctx := context.Background()

	docs := []interface{}{
		bson.D{{Key: "_id", Value: "a1"}, {Key: "source_id", Value: "src"}, {Key: "variant_no", Value: int32(1)}, {Key: "status", Value: mdb.AssetPublished}},
		bson.D{{Key: "_id", Value: "a2"}, {Key: "source_id", Value: "src"}, {Key: "variant_no", Value: int32(2)}, {Key: "status", Value: mdb.AssetPendingReview}},
	}
	_, err := asset.InsertMany(ctx, docs)
	if err != nil {
		t.Fatalf("seed legacy assets: %v", err)
	}
	_, err = asset.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "source_id", Value: 1}, {Key: "variant_no", Value: 1}},
		Options: indexOptionsUnique(),
	})
	if err != nil {
		t.Fatalf("seed legacy unique index: %v", err)
	}
}

func indexOptionsUnique() *options.IndexOptions {
	return options.Index().SetUnique(true)
}

// indexNames 列出集合当前全部索引名（含 _id_）。
func indexNames(t *testing.T, coll *mongo.Collection) map[string]bool {
	t.Helper()
	cur, err := coll.Indexes().List(context.Background())
	if err != nil {
		t.Fatalf("list indexes: %v", err)
	}
	var specs []bson.M
	if err := cur.All(context.Background(), &specs); err != nil {
		t.Fatalf("decode indexes: %v", err)
	}
	names := make(map[string]bool, len(specs))
	for _, s := range specs {
		name, _ := s["name"].(string)
		names[name] = true
	}
	return names
}

// TestMigrateAssetAttempts 迁移演练：回填 attempt=1 → 删旧唯一索引 → 建新唯一
// 索引；同 (source_id, variant_no) 不同 attempt 可共存，同 attempt 仍拒绝。
func TestMigrateAssetAttempts(t *testing.T) {
	h, asset, _ := newMigrationTestCollections(t)
	seedLegacyAssetLayout(t, asset)
	ctx := context.Background()

	if err := h.migrateAssetAttempts(ctx); err != nil {
		t.Fatalf("migrate asset attempts: %v", err)
	}

	// 回填：历史文档 attempt 全部落为 1
	type row struct {
		Id      string `bson:"_id"`
		Attempt int32  `bson:"attempt"`
	}
	var rows []row
	cur, err := asset.Find(ctx, bson.D{})
	if err != nil {
		t.Fatalf("find assets: %v", err)
	}
	if err := cur.All(ctx, &rows); err != nil {
		t.Fatalf("decode assets: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("asset docs = %d, want 2", len(rows))
	}
	for _, r := range rows {
		if r.Attempt != 1 {
			t.Errorf("asset %s attempt = %d, want backfilled 1", r.Id, r.Attempt)
		}
	}

	// 索引布局：新唯一索引存在，旧唯一索引删除
	names := indexNames(t, asset)
	if !names["source_id_1_attempt_1_variant_no_1"] {
		t.Errorf("new unique index (source_id, attempt, variant_no) missing, got %v", names)
	}
	if names["source_id_1_variant_no_1"] {
		t.Errorf("legacy unique index (source_id, variant_no) still present, got %v", names)
	}

	// 新键语义：同 (source_id, variant_no) 不同 attempt 共存（尝试留史的前提）
	_, err = asset.InsertOne(ctx, bson.D{
		{Key: "_id", Value: "a3"},
		{Key: "source_id", Value: "src"},
		{Key: "attempt", Value: int32(2)},
		{Key: "variant_no", Value: int32(1)},
	})
	if err != nil {
		t.Fatalf("insert same variant under a new attempt should be allowed: %v", err)
	}

	// 同 (source_id, attempt, variant_no) 仍被唯一索引拒绝（幂等兜底，规则 5）
	_, err = asset.InsertOne(ctx, bson.D{
		{Key: "_id", Value: "a4"},
		{Key: "source_id", Value: "src"},
		{Key: "attempt", Value: int32(1)},
		{Key: "variant_no", Value: int32(1)},
	})
	if err == nil {
		t.Fatal("insert duplicate (source_id, attempt, variant_no) should violate unique index")
	}
	if !mongo.IsDuplicateKeyError(err) {
		t.Fatalf("expect duplicate key error, got %v", err)
	}
}

// TestMigrateAssetAttemptsIdempotent 迁移可重复执行（每次启动都会跑）：
// 二次迁移不改数据、不报错、索引不再增生。
func TestMigrateAssetAttemptsIdempotent(t *testing.T) {
	h, asset, _ := newMigrationTestCollections(t)
	seedLegacyAssetLayout(t, asset)
	ctx := context.Background()

	if err := h.migrateAssetAttempts(ctx); err != nil {
		t.Fatalf("first migrate: %v", err)
	}
	if err := h.migrateAssetAttempts(ctx); err != nil {
		t.Fatalf("second migrate: %v", err)
	}

	if got := len(indexNames(t, asset)); got != 2 { // _id_ + 新唯一索引
		t.Fatalf("index count = %d, want 2 (_id_, new unique, none extra); indexes: %v", got, indexNames(t, asset))
	}
	var n int64
	n, err := asset.CountDocuments(ctx, bson.D{{Key: "attempt", Value: bson.D{{Key: "$exists", Value: false}}}})
	if err != nil {
		t.Fatalf("count unbackfilled: %v", err)
	}
	if n != 0 {
		t.Fatalf("%d docs still missing attempt", n)
	}
}
