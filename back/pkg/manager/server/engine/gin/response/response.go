/**
 * @Time: 2023/10/20 16:18
 * @Author: jzechen
 * @File: response.go
 * @Software: GoLand collector
 */

package response

import (
	"github.com/gin-gonic/gin"
	"github.com/jzechen/toresa/pkg/manager/utils/lang"
	"k8s.io/klog/v2"
	"net/http"
)

// Envelope 统一 JSON 响应信封（仅作 swag 文档形状声明，不参与运行时序列化）：
// JsonResponse 成功输出 code=0/msg=Success/data=业务载荷；CheckError 与
// ErrorHandler 的错误响应共用同壳（code 为 HTTP 状态码或 errcode 枚举值，data 缺省）。
type Envelope struct {
	// Code 0 表示成功；错误响应为 HTTP 状态码（校验失败）或 errcode 枚举值
	Code int `json:"code" example:"0"`
	// Msg 成功为语言包 "success" 键文案；错误为语言包按 errcode 翻译的说明（ADR-0009）
	Msg string `json:"msg" example:"Success"`
	// Data 业务载荷（各端点 @Success 注解的 wrap 目标）
	Data interface{} `json:"data"`
	// Module 端点标识（如 "material/createCollectTask"），便于定位
	Module string `json:"module" example:"material/createCollectTask"`
}

func JsonResponse(ctx *gin.Context, module string, data interface{}, err error) {
	if err != nil {
		ctx.Error(err)
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"code": 0, "msg": lang.T(ctx, "success"), "data": data, "module": module})
}

func CheckError(ctx *gin.Context, code int, module, msg string, err error) {
	if err != nil {
		klog.ErrorS(err, msg, "code", code, "module", module)
		ctx.JSON(code, gin.H{"code": code, "msg": msg, "module": module})
		panic(err)
	}
}

func FailWithMsg(ctx *gin.Context, code int, module, msg string) {
	klog.Error(msg)
	ctx.Abort()
	ctx.JSON(code, gin.H{"code": code, "msg": msg, "module": module})
}
