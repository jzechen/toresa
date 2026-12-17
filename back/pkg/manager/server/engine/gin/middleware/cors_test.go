/**
 * @Time: 2026/12/12 00:00
 * @Author: jzechen
 * @File: cors_test.go
 * @Software: GoLand toresa
 */

package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// newCORSTestEngine 装配与真实引擎一致的中间件链（gin.New + Middlewares），
// 经 HTTP 序列驱动，只断言外部可见的响应头与状态码。
func newCORSTestEngine() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(Middlewares...)
	r.GET("/ping", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	return r
}

func do(r http.Handler, method, origin string, preflight bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/ping", nil)
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if preflight {
		req.Header.Set("Access-Control-Request-Method", http.MethodGet)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// 开发期预检：白名单来源的 OPTIONS 返回 204，
// 并携带 Access-Control-Allow-Headers: Authorization, Content-Type。
func TestCORSPreflightAllowedOrigin(t *testing.T) {
	InitCORS([]string{"http://localhost:5173"})
	t.Cleanup(func() { InitCORS(nil) })

	r := newCORSTestEngine()
	w := do(r, http.MethodOptions, "http://localhost:5173", true)

	require.Equal(t, http.StatusNoContent, w.Code)
	require.Equal(t, "http://localhost:5173", w.Header().Get("Access-Control-Allow-Origin"))
	allowHeaders := w.Header().Get("Access-Control-Allow-Headers")
	require.Contains(t, allowHeaders, "Authorization")
	require.Contains(t, allowHeaders, "Content-Type")
}

// corsOrigins 为空（生产同源托管）时，即使带 Origin 也不产生任何 CORS 头。
func TestCORSEmptyOriginsNoHeaders(t *testing.T) {
	InitCORS(nil)
	t.Cleanup(func() { InitCORS(nil) })

	r := newCORSTestEngine()
	w := do(r, http.MethodOptions, "http://localhost:5173", true)

	require.Empty(t, w.Header().Get("Access-Control-Allow-Origin"))
	require.Empty(t, w.Header().Get("Access-Control-Allow-Headers"))

	w = do(r, http.MethodGet, "http://localhost:5173", false)
	require.Equal(t, http.StatusOK, w.Code)
	require.Empty(t, w.Header().Get("Access-Control-Allow-Origin"))
}

// 白名单外来源：不放行 CORS 头（浏览器侧按缺头拒绝），请求穿透到路由。
func TestCORSDisallowedOrigin(t *testing.T) {
	InitCORS([]string{"http://localhost:5173"})
	t.Cleanup(func() { InitCORS(nil) })

	r := newCORSTestEngine()
	w := do(r, http.MethodOptions, "http://evil.example", true)

	require.Empty(t, w.Header().Get("Access-Control-Allow-Origin"))
	require.NotEqual(t, http.StatusNoContent, w.Code)
}

// 端口通配项（http://localhost:*）放行任意数字端口的本地 vite dev，
// 但不放行非数字端口或其他主机。
func TestCORSWildcardPortOrigin(t *testing.T) {
	InitCORS([]string{"http://localhost:*"})
	t.Cleanup(func() { InitCORS(nil) })

	r := newCORSTestEngine()
	for _, origin := range []string{"http://localhost:5173", "http://localhost:5174", "http://localhost:5175"} {
		w := do(r, http.MethodGet, origin, false)
		require.Equal(t, http.StatusOK, w.Code)
		require.Equal(t, origin, w.Header().Get("Access-Control-Allow-Origin"), origin)
	}
	for _, origin := range []string{"http://localhost.evil.example:5173", "http://localhost:abc", "http://localhost:", "http://evil.example:5173"} {
		w := do(r, http.MethodGet, origin, false)
		require.Empty(t, w.Header().Get("Access-Control-Allow-Origin"), origin)
	}
}

// 白名单内来源的简单请求：放行并带 Allow-Origin，业务 handler 正常执行。
func TestCORSSimpleRequestAllowedOrigin(t *testing.T) {
	InitCORS([]string{"http://localhost:5173"})
	t.Cleanup(func() { InitCORS(nil) })

	r := newCORSTestEngine()
	w := do(r, http.MethodGet, "http://localhost:5173", false)

	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "http://localhost:5173", w.Header().Get("Access-Control-Allow-Origin"))
}
