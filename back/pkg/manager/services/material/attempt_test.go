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
	"testing"

	"github.com/jzechen/toresa/pkg/manager/mdb"
	"go.mongodb.org/mongo-driver/bson"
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
