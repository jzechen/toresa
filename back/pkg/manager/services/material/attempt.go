/**
 * @Time: 2026/12/16 16:50
 * @Author: jzechen
 * @File: attempt.go
 * @Software: GoLand toresa
 */

package material

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// 改造尝试留史（票 #115，spec material-lineage §2.1/§2.2 / ADR-0013 §2）：
// 同一源素材的每次改造是一次改造尝试，只增不覆盖。本文件承载尝试维度的
// 存储落地——索引迁移与回填、尝试文档读写、变体对象键——写路径编排
// （refineOneSource）与读取（trace）仍各居其位。

// assetAttemptVariantIndex 变体新唯一索引名：(source_id, attempt, variant_no)。
// 唯一约束保证重试/并发触发不产生重复变体（CODING_STANDARDS 规则 5）。
const assetAttemptVariantIndex = "source_id_1_attempt_1_variant_no_1"

// sourceAttemptUniqueIndex 尝试唯一索引名：(source_id, attempt)。
// 并发触发同源改造时后到者插入失败，不产生重复尝试文档。
const sourceAttemptUniqueIndex = "source_id_1_attempt_1"

// migrateAssetAttempts 变体集合的尝试维度迁移（spec §2.2，每次启动幂等执行）：
//  1. 存量回填：无 attempt 字段的历史文档视为 attempt 1（ADR-0013「既有数据
//     全部视为 attempt = 1」），历史对象键 assets/{src}/v{n}.… 因此保持有效；
//  2. 删除旧唯一索引 (source_id, variant_no)——它会把新尝试的同序号变体
//     拒之门外，与「重试不覆盖」的语义相反；
//  3. 建新唯一索引 (source_id, attempt, variant_no)；
//  4. source_attempt 集合索引：(source_id, attempt) 唯一 + (task_id) 反查
//     （#117 事件按任务关联尝试）。
//
// 回填先于建索引：历史文档先有 attempt 值，新唯一索引一次性生效。
// 迁移失败由 ensureIndexes 以 Fatal 收口（索引不齐宁可不服务，避免写路径
// 在无唯一约束下产生重复变体）。
func (h *Handler) migrateAssetAttempts(ctx context.Context) error {
	// 1. 存量回填 attempt=1（$exists 精确圈定历史文档，新写入恒带 attempt）
	if _, err := h.asset.UpdateMany(ctx,
		bson.D{{Key: "attempt", Value: bson.D{{Key: "$exists", Value: false}}}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "attempt", Value: int32(1)}}}},
	); err != nil {
		return fmt.Errorf("backfill asset attempt failed with %w", err)
	}

	// 2. 删除旧唯一索引 (source_id, variant_no)：按 key 模式匹配后按名删除
	//（不硬编码历史索引名，防其以非默认名存在时漏删）
	legacy := bson.D{{Key: "source_id", Value: 1}, {Key: "variant_no", Value: 1}}
	cur, err := h.asset.Indexes().List(ctx)
	if err != nil {
		return fmt.Errorf("list asset indexes failed with %w", err)
	}
	var specs []bson.M
	if err := cur.All(ctx, &specs); err != nil {
		return fmt.Errorf("decode asset indexes failed with %w", err)
	}
	for _, spec := range specs {
		keys, ok := spec["key"].(bson.M)
		if !ok || len(keys) != len(legacy) {
			continue
		}
		if !sameIndexKeys(keys, legacy) {
			continue
		}
		name, _ := spec["name"].(string)
		if _, err := h.asset.Indexes().DropOne(ctx, name); err != nil {
			return fmt.Errorf("drop legacy asset unique index %s failed with %w", name, err)
		}
	}

	// 3. 新唯一索引 (source_id, attempt, variant_no)
	if _, err := h.asset.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{
			{Key: "source_id", Value: 1},
			{Key: "attempt", Value: 1},
			{Key: "variant_no", Value: 1},
		},
		Options: newUniqueIndexOptions(),
	}); err != nil {
		return fmt.Errorf("create asset attempt unique index failed with %w", err)
	}

	// 4. source_attempt：(source_id, attempt) 唯一 + (task_id) 反查
	if _, err := h.attempt.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{
			{Key: "source_id", Value: 1},
			{Key: "attempt", Value: 1},
		},
		Options: newUniqueIndexOptions(),
	}); err != nil {
		return fmt.Errorf("create source_attempt unique index failed with %w", err)
	}
	if _, err := h.attempt.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{{Key: "task_id", Value: 1}},
	}); err != nil {
		return fmt.Errorf("create source_attempt task_id index failed with %w", err)
	}
	return nil
}

// newUniqueIndexOptions 唯一索引选项（提升可读性，语义同 options.Index().SetUnique(true)）。
func newUniqueIndexOptions() *options.IndexOptions {
	return options.Index().SetUnique(true)
}

// sameIndexKeys 判断索引 key 与目标 key 模式是否一致（方向同值同名）。
func sameIndexKeys(keys bson.M, want bson.D) bool {
	if len(keys) != len(want) {
		return false
	}
	for _, e := range want {
		v, ok := keys[e.Key]
		if !ok || !sameIndexValue(v, e.Value) {
			return false
		}
	}
	return true
}

// sameIndexValue 索引方向值等价：BSON 解码 ListIndexes 的 key 值为 int32，
// 代码字面量为 int，跨动态类型按数值比较（interface{} 直接 == 会因动态
// 类型不同恒 false，导致旧索引匹配不上而漏删）。
func sameIndexValue(a, b interface{}) bool {
	ai, aok := asIndexInt(a)
	bi, bok := asIndexInt(b)
	if aok && bok {
		return ai == bi
	}
	return a == b
}

func asIndexInt(v interface{}) (int64, bool) {
	switch n := v.(type) {
	case int:
		return int64(n), true
	case int32:
		return int64(n), true
	case int64:
		return n, true
	case float64:
		return int64(n), true
	}
	return 0, false
}

// variantObjectKey 变体对象键（确定性，ADR-0004/0013）：由
// (source_id, attempt, variant_no) 唯一决定。attempt 1 沿用历史布局
// assets/{src}/v{n}.{ext}——存量对象与既有记录的 storage_key 不动；attempt ≥2
// 加 a{attempt} 层，新尝试不再覆盖旧对象而是另起新键（对 ADR-0004「重试复写
// 同一对象」的局部修订，ADR-0013 §2）。ext 不含点。
func variantObjectKey(sourceID string, attempt, variantNo int32, ext string) string {
	if attempt <= 1 {
		return fmt.Sprintf("assets/%s/v%d.%s", sourceID, variantNo, ext)
	}
	return fmt.Sprintf("assets/%s/a%d/v%d.%s", sourceID, attempt, variantNo, ext)
}

// snapshotObjectKey 3D 变体快照对象键（#75 顺带产出），布局规则与
// variantObjectKey 同（attempt 1 沿用 assets/{src}/v{n}.snapshot.png）。
func snapshotObjectKey(sourceID string, attempt, variantNo int32) string {
	if attempt <= 1 {
		return fmt.Sprintf("assets/%s/v%d.snapshot.png", sourceID, variantNo)
	}
	return fmt.Sprintf("assets/%s/a%d/v%d.snapshot.png", sourceID, attempt, variantNo)
}
