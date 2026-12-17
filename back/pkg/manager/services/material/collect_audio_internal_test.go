/**
 * @Time: 2026/12/14 20:00
 * @Author: jzechen
 * @File: collect_audio_internal_test.go
 * @Software: GoLand toresa
 */

package material

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jzechen/toresa/pkg/manager/contants"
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

// TestDownloadAudioUsesDedicatedTimeoutClient 回归：downloadAudio 走专用长
// 超时客户端（sourceAudioClient），不再复用缩略图代理的 30s 客户端——慢链
// 路（实测源站 CDN ~55 KB/s）下 3.4 MB 音频需 ~63s，30s 整请求超时必然把
// 任务打成 failed 零数据。注入短超时 + 慢响应验证确实走该客户端。
func TestDownloadAudioUsesDedicatedTimeoutClient(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("chunk-"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		time.Sleep(500 * time.Millisecond)
		_, _ = w.Write([]byte("chunk-"))
	}))
	defer srv.Close()

	orig := sourceAudioClient
	t.Cleanup(func() { sourceAudioClient = orig })
	sourceAudioClient = &http.Client{Timeout: 100 * time.Millisecond}

	h := &Handler{}
	_, _, err := h.downloadAudio(context.Background(), srv.URL+"/a.mp3")
	require.Error(t, err, "短超时应在下载阶段切断慢响应")
	// 读体阶段超时，报错与线上故障同文案（"read audio file failed with
	// context deadline exceeded (Client.Timeout ... reading body)"）
	require.Contains(t, err.Error(), "read audio file failed with")
	require.Contains(t, err.Error(), "Client.Timeout")
}

// TestSourceAudioDownloadTimeoutBudget 锁定音频下载超时预算：50 MiB 上限体
// 积在慢链路（~55 KB/s）下需分钟级预算，10min 为下限。
func TestSourceAudioDownloadTimeoutBudget(t *testing.T) {
	require.GreaterOrEqual(t, sourceAudioDownloadTimeout, 10*time.Minute)
}

// TestDownloadAudioSendsUserAgent 回归：音频下载必须带可识别 UA。默认
// Go-http-client/1.1 会被 Wikimedia upload.wikimedia.org 直接 403（实测
// 2026-12-17），导致 Openverse 音频采集任务整页失败；带 toresa UA 返回 200。
func TestDownloadAudioSendsUserAgent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != contants.DefaultSourcesUserAgent {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "audio/ogg")
		_, _ = w.Write([]byte("ogg-bytes"))
	}))
	defer srv.Close()

	h := &Handler{}
	data, contentType, err := h.downloadAudio(context.Background(), srv.URL+"/De-Winter.ogg")
	require.NoError(t, err, "带可识别 UA 应通过源站校验")
	require.Equal(t, []byte("ogg-bytes"), data)
	require.Equal(t, "audio/ogg", contentType)
}
