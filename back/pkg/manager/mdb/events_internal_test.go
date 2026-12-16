/**
 * @Time: 2026/12/16 21:30
 * @Author: jzechen
 * @File: events_internal_test.go
 * @Software: GoLand toresa
 */

package mdb

import (
	"strings"
	"testing"
)

// TestEventDetailSanitizeTruncation detail 入库约束（票 #120，spec §5/§6）：
// 超长错误消息与终审理由按 rune 截断（不切出半字符），短值原样保留。
func TestEventDetailSanitizeTruncation(t *testing.T) {
	longNote := strings.Repeat("理", maxDetailNoteRunes+10) // 全角多字节，验证按 rune 截
	longErr := strings.Repeat("x", maxDetailErrorRunes+1)

	d := EventDetail{Note: longNote, Error: longErr}
	d.Sanitize()

	if got := len([]rune(d.Note)); got != maxDetailNoteRunes {
		t.Fatalf("note 截断到 %d rune，got %d", maxDetailNoteRunes, got)
	}
	if got := len([]rune(d.Error)); got != maxDetailErrorRunes {
		t.Fatalf("error 截断到 %d rune，got %d", maxDetailErrorRunes, got)
	}

	short := EventDetail{Note: "构图完整", Error: "boom"}
	short.Sanitize()
	if short.Note != "构图完整" || short.Error != "boom" {
		t.Fatalf("短值应原样保留，got note=%q error=%q", short.Note, short.Error)
	}
}
