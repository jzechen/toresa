/**
 * @Time: 2026/12/11 23:30
 * @Author: jzechen
 * @File: jwt.go
 * @Software: GoLand toresa
 */

package middleware

import (
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/jzechen/toresa/pkg/manager/utils/errcode"
	"github.com/jzechen/toresa/pkg/manager/utils/jwtoken"
	"k8s.io/klog/v2"
)

// jwtSecret JWT HS256 签名密钥，由 admin.jwtSecret 配置注入（InitJWT）。
var jwtSecret []byte

// InitJWT 注入管理端 JWT 签名密钥，在服务启动期与 rate.InitRateLimiter、
// InitCORS 一同调用。
func InitJWT(secret []byte) {
	jwtSecret = secret
}

// JWTAuth 管理端 JWT 鉴权中间件（ADR-0006）：校验 `Authorization: Bearer <JWT>`，
// 无效/缺失/过期一律 401 JSON（errcode.Unauthorized 经 ErrorHandler 输出）。
// 仅用于保护管理端路由组；业务端路由保持匿名。
func JWTAuth() gin.HandlerFunc {
	return func(ctx *gin.Context) {
		auth := ctx.GetHeader("Authorization")
		token, ok := strings.CutPrefix(auth, "Bearer ")
		if !ok || token == "" {
			klog.V(4).InfoS("admin request without bearer token", "path", ctx.Request.URL.Path)
			ctx.Abort()
			_ = ctx.Error(errcode.Unauthorized)
			return
		}

		username, err := jwtoken.Parse([]byte(jwtSecret), token)
		if err != nil {
			klog.V(4).InfoS("admin token invalid", "path", ctx.Request.URL.Path, "err", err)
			ctx.Abort()
			_ = ctx.Error(errcode.Unauthorized)
			return
		}
		ctx.Set("adminUsername", username)
		ctx.Next()
	}
}
