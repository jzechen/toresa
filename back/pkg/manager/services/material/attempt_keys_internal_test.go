/**
 * @Time: 2026/12/16 17:00
 * @Author: jzechen
 * @File: attempt_keys_internal_test.go
 * @Software: GoLand toresa
 */

package material

// 变体对象键的尝试维度（票 #115，spec material-lineage §2.1 / ADR-0013 §2 对
// ADR-0004 的局部修订）：attempt 1 沿用历史布局（存量对象与外链不变），
// attempt ≥2 加 a{attempt} 层。键由 (source_id, attempt, variant_no) 确定性
// 生成，重试复写同一对象、不产生孤儿（CODING_STANDARDS 规则 5）。

import "testing"

func TestVariantObjectKey(t *testing.T) {
	cases := []struct {
		name      string
		sourceID  string
		attempt   int32
		variantNo int32
		ext       string
		want      string
	}{
		{"attempt 1 keeps legacy layout", "src1", 1, 1, "png", "assets/src1/v1.png"},
		{"attempt 1 audio ext", "src1", 1, 4, "mp3", "assets/src1/v4.mp3"},
		{"attempt 2 gets attempt layer", "src1", 2, 1, "png", "assets/src1/a2/v1.png"},
		{"attempt 3 same variant_no", "src1", 3, 1, "glb", "assets/src1/a3/v1.glb"},
		{"attempt 2 video ext", "src2", 2, 3, "mp4", "assets/src2/a2/v3.mp4"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := variantObjectKey(c.sourceID, c.attempt, c.variantNo, c.ext); got != c.want {
				t.Fatalf("variantObjectKey(%q,%d,%d,%q) = %q, want %q",
					c.sourceID, c.attempt, c.variantNo, c.ext, got, c.want)
			}
		})
	}
}

func TestSnapshotObjectKey(t *testing.T) {
	cases := []struct {
		name      string
		sourceID  string
		attempt   int32
		variantNo int32
		want      string
	}{
		{"attempt 1 keeps legacy layout", "src1", 1, 2, "assets/src1/v2.snapshot.png"},
		{"attempt 2 gets attempt layer", "src1", 2, 2, "assets/src1/a2/v2.snapshot.png"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := snapshotObjectKey(c.sourceID, c.attempt, c.variantNo); got != c.want {
				t.Fatalf("snapshotObjectKey(%q,%d,%d) = %q, want %q",
					c.sourceID, c.attempt, c.variantNo, got, c.want)
			}
		})
	}
}
