/**
 * @Time: 2026/12/11 23:00
 * @Author: jzechen
 * @File: middleware_test.go
 * @Software: GoLand toresa
 */

package middleware

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/server/rate"
	"github.com/jzechen/toresa/pkg/manager/utils/errcode"
	"github.com/stretchr/testify/require"
)

// TestErrorHandler 错误码到 HTTP 状态码的映射：
// NotFound → 404、Conflict → 409、ServerErr/DBErr → 500（服务端内部故障
// 不落入 400 语义）、其余业务错误码 → 400、非本包错误 → 500。
func TestErrorHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name string
		err  error
		want int
	}{
		{"not found", errcode.NotFound, http.StatusNotFound},
		{"conflict", errcode.Conflict, http.StatusConflict},
		{"unauthorized", errcode.Unauthorized, http.StatusUnauthorized},
		{"forbidden", errcode.Forbidden, http.StatusForbidden},
		{"too many requests", errcode.TooManyRequests, http.StatusTooManyRequests},
		{"server error", errcode.ServerErr, http.StatusInternalServerError},
		{"db error", errcode.DBErr, http.StatusInternalServerError},
		{"invalid argument", errcode.InvalidArgument, http.StatusBadRequest},
		{"unknown error", errors.New("boom"), http.StatusInternalServerError},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := gin.New()
			r.Use(ErrorHandler())
			r.GET("/boom", func(c *gin.Context) {
				_ = c.Error(tt.err)
			})

			req := httptest.NewRequest(http.MethodGet, "/boom", nil)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			require.Equal(t, tt.want, w.Code)
		})
	}
}

// 错误响应统一为 {code,msg} JSON 响应体（未登录/无权限/限流均不空响应）。
func TestErrorHandlerJSONBody(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name    string
		err     error
		want    int
		wantMsg string
	}{
		{"unauthorized", errcode.Unauthorized, http.StatusUnauthorized, "unauthorized"},
		{"forbidden", errcode.Forbidden, http.StatusForbidden, "forbidden"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := gin.New()
			r.Use(ErrorHandler())
			r.GET("/boom", func(c *gin.Context) {
				_ = c.Error(tt.err)
			})

			req := httptest.NewRequest(http.MethodGet, "/boom", nil)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			require.Equal(t, tt.want, w.Code)
			require.Equal(t, "application/json; charset=utf-8", w.Header().Get("Content-Type"))

			var body struct {
				Code int    `json:"code"`
				Msg  string `json:"msg"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			require.Equal(t, int(tt.err.(errcode.ErrCode)), body.Code)
			require.Equal(t, tt.wantMsg, body.Msg)
		})
	}
}

// 触发限流：429 + {code,msg} JSON 响应体（不再是空响应的裸 Abort）。
func TestRateLimiterReturns429JSON(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rate.InitRateLimiter(&config.ServerConfig{Limit: 0, Burst: 0})
	t.Cleanup(func() { rate.InitRateLimiter(&config.ServerConfig{Limit: 10, Burst: 100}) })

	r := gin.New()
	r.Use(RateLimiter(), ErrorHandler())
	r.GET("/ping", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusTooManyRequests, w.Code)
	require.Equal(t, "application/json; charset=utf-8", w.Header().Get("Content-Type"))

	var body struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Equal(t, int(errcode.TooManyRequests), body.Code)
	require.Equal(t, "too many requests", body.Msg)
}
