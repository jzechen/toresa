/**
 * @Time: 2023/10/20 16:19
 * @Author: jzechen
 * @File: middleware.go
 * @Software: GoLand collector
 */

package middleware

import (
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/jzechen/toresa/pkg/manager/server/rate"
	"github.com/jzechen/toresa/pkg/manager/utils/errcode"
	"github.com/jzechen/toresa/pkg/manager/utils/lang"
	"k8s.io/klog/v2"
	"net/http"
	"time"
)

// Lang 必须先于 RateLimiter/ErrorHandler 注册：响应文案按 Accept-Language 协商（ADR-0009）
var Middlewares = []gin.HandlerFunc{gin.Recovery(), CORS(), lang.Middleware(), RateLimiter(), ErrorHandler()}

func LoggerHandler() gin.HandlerFunc {
	return gin.LoggerWithFormatter(func(param gin.LogFormatterParams) string {
		str := fmt.Sprintf("%s - [%s] \"%s %s %s %d %s \"%s\" %s\"\n",
			param.ClientIP,
			param.TimeStamp.Format(time.RFC1123),
			param.Method,
			param.Path,
			param.Request.Proto,
			param.StatusCode,
			param.Latency,
			param.Request.UserAgent(),
			param.ErrorMessage,
		)
		klog.V(4).Infof(str)
		return str
	})
}

func RateLimiter() gin.HandlerFunc {
	return func(ctx *gin.Context) {
		limiter := rate.GetRateLimiter()
		if limiter.Allow() {
			ctx.Next()
		} else {
			// 限流统一返回 429 JSON 响应体，不再裸 Abort（空响应）
			ctx.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
				"code": errcode.TooManyRequests,
				"msg":  lang.TCode(ctx, errcode.TooManyRequests),
			})
		}
	}
}

func ErrorHandler() gin.HandlerFunc {
	return func(ctx *gin.Context) {
		ctx.Next()

		// check gin return error
		for _, e := range ctx.Errors {
			err := e.Err
			// our define error
			// return it to client（msg 按语言包翻译，ADR-0009）
			if ec, ok := err.(errcode.ErrCode); ok {
				if ec == errcode.NotFound {
					ctx.JSON(http.StatusNotFound, gin.H{"code": ec, "msg": lang.TCode(ctx, ec)})
					return
				}
				if ec == errcode.Conflict {
					ctx.JSON(http.StatusConflict, gin.H{"code": ec, "msg": lang.TCode(ctx, ec)})
					return
				}
				// 未登录/登录过期
				if ec == errcode.Unauthorized {
					ctx.JSON(http.StatusUnauthorized, gin.H{"code": ec, "msg": lang.TCode(ctx, ec)})
					return
				}
				// 已登录但无权限
				if ec == errcode.Forbidden {
					ctx.JSON(http.StatusForbidden, gin.H{"code": ec, "msg": lang.TCode(ctx, ec)})
					return
				}
				// 触发限流
				if ec == errcode.TooManyRequests {
					ctx.JSON(http.StatusTooManyRequests, gin.H{"code": ec, "msg": lang.TCode(ctx, ec)})
					return
				}
				// 服务端内部错误（服务器/数据库故障）不属于 400 语义
				if ec == errcode.ServerErr || ec == errcode.DBErr {
					ctx.JSON(http.StatusInternalServerError, gin.H{"code": ec, "msg": lang.TCode(ctx, ec)})
					return
				}
				ctx.JSON(http.StatusBadRequest, gin.H{
					"code": ec,
					"msg":  lang.TCode(ctx, ec),
				})
			} else {
				// not our define error
				// print in server log and not tell client error detail
				klog.Error(err)
				ctx.JSON(http.StatusInternalServerError, gin.H{
					"code": 500,
					"msg":  lang.T(ctx, "serverError"),
				})
			}

			return
		}
	}
}
