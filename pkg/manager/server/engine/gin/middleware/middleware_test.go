/**
 * @Time: 2026/12/11 23:00
 * @Author: jzechen
 * @File: middleware_test.go
 * @Software: GoLand toresa
 */

package middleware

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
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
