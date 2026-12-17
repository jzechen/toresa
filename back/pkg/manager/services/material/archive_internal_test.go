/**
 * @Time: 2026/12/17 10:30
 * @Author: jzechen
 * @File: archive_internal_test.go
 * @Software: GoLand toresa
 */

package material

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestDownloadSourceFileSetsUserAgent 源站下载必须带可识别 User-Agent：
// live.staticflickr.com（Fastly）对 Go 默认 UA（Go-http-client/1.1）返回 502，
// 导致按需归档与导出打包每个 Flickr 源都「external only (fetch failed)」。
func TestDownloadSourceFileSetsUserAgent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") == "Go-http-client/1.1" {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("fake-jpeg"))
	}))
	defer srv.Close()

	data, contentType, err := downloadSourceFile(context.Background(), srv.URL+"/pic.jpg")
	require.NoError(t, err)
	require.Equal(t, "image/jpeg", contentType)
	require.Equal(t, "fake-jpeg", string(data))
}
