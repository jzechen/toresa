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
	"github.com/jzechen/toresa/pkg/manager/dto"
)

// filePayload 文件端点响应载荷聚合（code-review S4：替代 writeFileResponse 的
// 5 个平铺参数）：dto.SourceFileRsp 与 dto.AssetFileRsp 字段同构，各文件端点
// 经 newSourceFilePayload / newAssetFilePayload 从服务层 DTO 投影。
type filePayload struct {
	contentType string
	data        []byte
	totalSize   int64
	start       int64
	partial     bool
}

// newSourceFilePayload 源素材文件响应（dto.SourceFileRsp）→ 载荷聚合。
func newSourceFilePayload(rsp *dto.SourceFileRsp) filePayload {
	return filePayload{
		contentType: rsp.ContentType,
		data:        rsp.Data,
		totalSize:   rsp.TotalSize,
		start:       rsp.Start,
		partial:     rsp.Partial,
	}
}

// newAssetFilePayload 素材文件响应（dto.AssetFileRsp）→ 载荷聚合。
func newAssetFilePayload(rsp *dto.AssetFileRsp) filePayload {
	return filePayload{
		contentType: rsp.ContentType,
		data:        rsp.Data,
		totalSize:   rsp.TotalSize,
		start:       rsp.Start,
		partial:     rsp.Partial,
	}
}

// writeFileResponse 写出文件内容并声明 Range 能力：服务层命中合法 Range
// 时返回 206 + Content-Range，否则按整文件 200。Range 解析与按段读取在
// 服务/存储层完成，这里只负责 HTTP 语义，供各文件端点复用。
func writeFileResponse(ctx *gin.Context, f filePayload) {
	ctx.Header("Accept-Ranges", "bytes")
	if f.partial && len(f.data) > 0 {
		ctx.Header("Content-Range", fmt.Sprintf("bytes %d-%d/%d", f.start, f.start+int64(len(f.data))-1, f.totalSize))
		ctx.Data(http.StatusPartialContent, f.contentType, f.data)
		return
	}
	ctx.Data(http.StatusOK, f.contentType, f.data)
}
