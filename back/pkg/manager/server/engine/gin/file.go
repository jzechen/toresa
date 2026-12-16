/**
 * @Time: 2026/12/16 10:00
 * @Author: jzechen
 * @File: file.go
 * @Software: GoLand toresa
 */

package gin

import (
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
)

// writeFileResponse 写出文件内容并声明 Range 能力：服务层命中合法 Range
// 时返回 206 + Content-Range，否则按整文件 200。Range 解析与按段读取在
// 服务/存储层完成，这里只负责 HTTP 语义，供各文件端点复用。
func writeFileResponse(ctx *gin.Context, contentType string, data []byte, totalSize, start int64, partial bool) {
	ctx.Header("Accept-Ranges", "bytes")
	if partial && len(data) > 0 {
		ctx.Header("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, start+int64(len(data))-1, totalSize))
		ctx.Data(http.StatusPartialContent, contentType, data)
		return
	}
	ctx.Data(http.StatusOK, contentType, data)
}
