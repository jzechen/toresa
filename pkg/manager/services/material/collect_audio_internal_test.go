/**
 * @Time: 2026/12/14 20:00
 * @Author: jzechen
 * @File: collect_audio_internal_test.go
 * @Software: GoLand toresa
 */

package material

import (
	"testing"

	"github.com/jzechen/toresa/pkg/manager/openverse"
	"github.com/stretchr/testify/require"
)

// TestAudioFiletypeSanitized Openverse 返回的 filetype 是 API 可控字符串
// （拼 MinIO key 用）：归一化为 [a-z0-9] 白名单（小写、剔除非法字符），
// 全非法时回退源站 URL 路径扩展，再回退 bin——非法字符不得进入对象 key。
func TestAudioFiletypeSanitized(t *testing.T) {
	cases := []struct {
		name string
		item openverse.AudioResult
		want string
	}{
		{"常规 filetype 大小写归一", openverse.AudioResult{Filetype: "MP3"}, "mp3"},
		{"前后空白剔除", openverse.AudioResult{Filetype: " ogg "}, "ogg"},
		{"路径穿越字符剔除", openverse.AudioResult{Filetype: "../../etc/passwd"}, "etcpasswd"},
		{"filetype 缺失回退 URL 扩展", openverse.AudioResult{URL: "https://example.org/a.FLAC"}, "flac"},
		{"filetype 全非法回退 URL 扩展", openverse.AudioResult{Filetype: "a/b/c", URL: "https://example.org/a.m4a"}, "abc"},
		{"URL 无扩展归入 bin", openverse.AudioResult{Filetype: "***", URL: "https://example.org/noext"}, "bin"},
		{"全空归入 bin", openverse.AudioResult{}, "bin"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, audioFiletype(tc.item))
		})
	}
}
