/**
 * @Time: 2026/12/15 17:00
 * @Author: jzechen
 * @File: download_test.go
 * @Software: GoLand toresa
 */

package ccsources

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestFetcherDownloadDedicatedTimeoutClient 回归：Download 走专用长超时客户
// 端，与 API 取数客户端（60s）分离——慢链路大文件（NASA 视频 / PolyHaven
// 模型实测可达数十上百 MiB，源站 CDN 实测可低至 ~55 KB/s）不再被 API 级
// 整请求超时切断。用注入的短超时 + 慢速响应验证 Download 确实走该客户端。
func TestFetcherDownloadDedicatedTimeoutClient(t *testing.T) {
	// 慢源站：先写一部分并 flush，再停顿——短超时客户端会在读体阶段超时
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte("chunk-"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		time.Sleep(500 * time.Millisecond)
		_, _ = w.Write([]byte("chunk-"))
	}))
	defer srv.Close()

	f := newFetcher(srv.URL, "toresa-test", testInterval)
	// 注入短超时：证明 Download 用的是 downloadHTTP（若仍走 60s 的 API 客户
	// 端，500ms 内读不完的响应不会超时，本测试红不了）
	f.downloadHTTP = &http.Client{Timeout: 100 * time.Millisecond}

	_, _, err := f.Download(context.Background(), srv.URL+"/file", 1<<20)
	require.Error(t, err, "短超时应在读体阶段切断慢下载")
	require.Contains(t, err.Error(), "read download of")
}

// TestFetcherDownloadTimeoutBudget 锁定下载超时预算：慢链路（~55 KB/s）下
// 上限体积（数十上百 MiB）需要分钟级预算，10min 为下限。
func TestFetcherDownloadTimeoutBudget(t *testing.T) {
	require.GreaterOrEqual(t, downloadTimeout, 10*time.Minute)
	require.Equal(t, 10*time.Minute, newFetcher("http://example.invalid", "ua", testInterval).downloadHTTP.Timeout)
	// API 取数客户端维持 60s 不变（KB 级小体，不应被拉长掩盖故障）
	require.Equal(t, 60*time.Second, newFetcher("http://example.invalid", "ua", testInterval).http.Timeout)
}
