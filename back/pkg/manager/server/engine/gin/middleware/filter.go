/**
 * @Time: 2023/10/20 16:18
 * @Author: jzechen
 * @File: filter.go
 * @Software: GoLand collector
 */

package middleware

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// corsOrigins 跨域白名单，由 server.corsOrigins 配置注入（InitCORS）。
// 为空表示不启用 CORS（生产同源托管，不产生任何 CORS 头）。
var corsOrigins []string

// InitCORS 注入跨域白名单，在服务构造期与 rate.InitRateLimiter 一同调用。
func InitCORS(origins []string) {
	corsOrigins = origins
}

// allowOrigin 返回该请求来源是否在白名单内。
// 白名单项支持端口通配后缀 ":*"（如 http://localhost:*）：多 worktree 并行
// 开发时 vite 端口被占会自动递增（5174/5175…），通配避免每次换端口都改配置。
// 通配只接受纯数字端口，http://localhost:evil.example 之类不会命中。
func allowOrigin(origin string) bool {
	for _, o := range corsOrigins {
		if o == origin {
			return true
		}
		prefix, ok := strings.CutSuffix(o, "*")
		if !ok || !strings.HasPrefix(origin, prefix) {
			continue
		}
		port := origin[len(prefix):]
		if port == "" {
			continue
		}
		digits := true
		for _, c := range port {
			if c < '0' || c > '9' {
				digits = false
				break
			}
		}
		if digits {
			return true
		}
	}
	return false
}

// CORS 跨域过滤器：开发期放行 vite dev（如 http://localhost:5173），
// 允许携带 Authorization / Content-Type 头，预检 OPTIONS 直接 204。
// 白名单为空时不产生任何 CORS 头（生产同源托管）。
func CORS() gin.HandlerFunc {
	return func(ctx *gin.Context) {
		if len(corsOrigins) == 0 {
			ctx.Next()
			return
		}

		origin := ctx.GetHeader("Origin")
		if origin != "" && allowOrigin(origin) {
			ctx.Header("Access-Control-Allow-Origin", origin)
			ctx.Header("Vary", "Origin")
			if ctx.Request.Method == http.MethodOptions {
				ctx.Header("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
				ctx.Header("Access-Control-Allow-Headers", "Authorization, Content-Type")
				ctx.AbortWithStatus(http.StatusNoContent)
				return
			}
		}
		ctx.Next()
	}
}
