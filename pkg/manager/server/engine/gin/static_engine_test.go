/**
 * @Time: 2026/12/14 10:00
 * @Author: jzechen
 * @File: static_engine_test.go
 * @Software: GoLand toresa
 */

package gin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/jzechen/toresa/pkg/manager/services"
	"github.com/stretchr/testify/require"
)

// stubServices 只实现被测试触碰的 service 方法（API 前缀行为验证用），
// 其余方法内嵌零值接口，不应被调用。
type stubServices struct {
	services.Interface
}

func (s *stubServices) GetCollectTask(ctx context.Context, req *dto.GetCollectTaskReq) (*dto.CollectTaskRsp, error) {
	return &dto.CollectTaskRsp{TaskID: req.TaskID, Status: "running"}, nil
}

// newStaticHandler 构造带临时 webRoot 的完整引擎 handler（缝隙 3：router 层外部行为）。
func newStaticHandler(t *testing.T, svc services.Interface) http.Handler {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "assets"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "index.html"), []byte("<html>spa-entry</html>"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "assets", "app.js"), []byte("console.log('app')"), 0o644))

	SetWebRoot(root)
	t.Cleanup(func() { SetWebRoot("") })

	return NewGinEngine(svc).CreateHandler()
}

// drive 以指定方法请求 handler 并返回响应记录。
func drive(t *testing.T, h http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

// 深链与刷新（spec 用户故事 3/4）：非 API 前缀的 GET 一律回退入口页。
// 含末段带点的业务深链（如 sourceID 含点）也必须回退入口页——不能以
// 「末段含点」判定为静态资产而 404。
func TestStaticSPAFallback(t *testing.T) {
	h := newStaticHandler(t, &stubServices{})

	for _, target := range []string{"/", "/materials", "/trace/abc123", "/materials/page-2", "/trace/src.id.001", "/v1.2/detail"} {
		w := drive(t, h, http.MethodGet, target)
		require.Equal(t, http.StatusOK, w.Code, target)
		require.Equal(t, "<html>spa-entry</html>", w.Body.String(), target)
		require.Contains(t, w.Header().Get("Content-Type"), "text/html", target)
	}
}

// 静态文件直出：构建资产按原文件内容与正确 Content-Type 返回。
func TestStaticServeAssetFile(t *testing.T) {
	h := newStaticHandler(t, &stubServices{})

	w := drive(t, h, http.MethodGet, "/assets/app.js")
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "console.log('app')", w.Body.String())
	require.Contains(t, w.Header().Get("Content-Type"), "javascript")
}

// 真实缺失的静态资产：明确 404，不回退入口页（回退会让浏览器拿到 HTML 报 MIME 错）。
func TestStaticMissingAssetNotFound(t *testing.T) {
	h := newStaticHandler(t, &stubServices{})

	w := drive(t, h, http.MethodGet, "/assets/missing.js")
	require.Equal(t, http.StatusNotFound, w.Code)
}

// 目录穿越：解析结果必须落在 webRoot 之内，外部文件不可达。
func TestStaticTraversalBlocked(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "web")
	require.NoError(t, os.MkdirAll(root, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "index.html"), []byte("<html>spa-entry</html>"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(base, "secret.txt"), []byte("top-secret"), 0o644))

	SetWebRoot(root)
	t.Cleanup(func() { SetWebRoot("") })
	h := NewGinEngine(&stubServices{}).CreateHandler()

	for _, target := range []string{"/../secret.txt", "/assets/../../secret.txt", "/assets/%2e%2e%2f%2e%2e%2fsecret.txt"} {
		w := drive(t, h, http.MethodGet, target)
		require.NotContains(t, w.Body.String(), "top-secret", target)
	}
}

// API 前缀不被兜底触碰：已注册路由照常进 handler（stub 返回业务响应壳）。
func TestStaticAPIRouteUnchanged(t *testing.T) {
	h := newStaticHandler(t, &stubServices{})

	w := drive(t, h, http.MethodGet, "/v1/collector/manager/material/collections/t-1")
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), `"taskID":"t-1"`)
	require.Contains(t, w.Header().Get("Content-Type"), "application/json")
}

// 未注册的 API 路径与非 GET 请求：保持 gin 默认 404，不回退入口页。
func TestStaticAPIMissKeepsDefault404(t *testing.T) {
	h := newStaticHandler(t, &stubServices{})

	for _, req := range []struct{ method, target string }{
		{http.MethodGet, "/v1/collector/manager/material/no-such"},
		{http.MethodPost, "/not-an-api"},
		{http.MethodDelete, "/materials"},
	} {
		w := drive(t, h, req.method, req.target)
		require.Equal(t, http.StatusNotFound, w.Code, req.method, req.target)
		require.Equal(t, default404Body, w.Body.String(), req.method, req.target)
	}
}

// webRoot 为空（开发期默认）：不注册静态托管，前端路径保持默认 404（API-only）。
func TestStaticDisabledWhenWebRootEmpty(t *testing.T) {
	SetWebRoot("")
	t.Cleanup(func() { SetWebRoot("") })

	h := NewGinEngine(&stubServices{}).CreateHandler()

	w := drive(t, h, http.MethodGet, "/materials")
	require.Equal(t, http.StatusNotFound, w.Code)
	require.Equal(t, default404Body, w.Body.String())
}
