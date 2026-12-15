/**
 * @Time: 2026/12/12 00:30
 * @Author: jzechen
 * @File: cors_engine_test.go
 * @Software: GoLand toresa
 */

package gin

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jzechen/toresa/pkg/manager/server/engine/gin/middleware"
	"github.com/stretchr/testify/require"
)

// 缝隙 A：完整引擎下的 CORS 外部行为。
// 预检在路由匹配前被 CORS 过滤器拦截，不依赖任何服务实现与外部容器。
func drivePreflight(t *testing.T, h http.Handler, origin string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodOptions, "/v1/collector/manager/material/collections", nil)
	req.Header.Set("Origin", origin)
	req.Header.Set("Access-Control-Request-Method", http.MethodPost)
	req.Header.Set("Access-Control-Request-Headers", "Authorization, Content-Type")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

// corsOrigins 非空：白名单来源预检 204 并带正确 CORS 头。
func TestEngineCORSPreflightAllowed(t *testing.T) {
	middleware.InitCORS([]string{"http://localhost:5173"})
	t.Cleanup(func() { middleware.InitCORS(nil) })

	h := NewGinEngine(nil).CreateHandler()
	w := drivePreflight(t, h, "http://localhost:5173")

	require.Equal(t, http.StatusNoContent, w.Code)
	require.Equal(t, "http://localhost:5173", w.Header().Get("Access-Control-Allow-Origin"))
	allowHeaders := w.Header().Get("Access-Control-Allow-Headers")
	require.Contains(t, allowHeaders, "Authorization")
	require.Contains(t, allowHeaders, "Content-Type")
}

// corsOrigins 为空（生产同源托管）：不产生任何 CORS 头。
func TestEngineCORSEmptyOrigins(t *testing.T) {
	middleware.InitCORS(nil)
	t.Cleanup(func() { middleware.InitCORS(nil) })

	h := NewGinEngine(nil).CreateHandler()
	w := drivePreflight(t, h, "http://localhost:5173")

	require.Empty(t, w.Header().Get("Access-Control-Allow-Origin"))
	require.Empty(t, w.Header().Get("Access-Control-Allow-Headers"))
}
