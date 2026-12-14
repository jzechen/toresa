/**
 * @Time: 2026/12/14 11:00
 * @Author: jzechen
 * @File: export.go
 * @Software: GoLand toresa
 */

package gin

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/jzechen/toresa/pkg/manager/server/engine/gin/response"
	"k8s.io/klog/v2"
)

// createExport 发起批量导出（业务端匿名端点，spec §7.4，票 #36）。
func (g *Engine) createExport(ctx *gin.Context) {
	req := dto.CreateExportReq{}
	err := ctx.ShouldBind(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/createExport", "validate", err)

	klog.V(4).InfoS("material/createExport", "assets", len(req.AssetIDs))
	rsp, err := g.services.CreateExport(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "material/createExport", rsp, err)
}

// getExport 查询导出包打包状态；downloadURL 由路由层补全，保持服务层与 URL 布局解耦。
func (g *Engine) getExport(ctx *gin.Context) {
	req := dto.GetExportReq{}
	err := ctx.ShouldBindUri(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/getExport", "validate", err)

	klog.V(4).InfoS("material/getExport", "req", req)
	rsp, err := g.services.GetExport(ctx.Request.Context(), &req)
	if err == nil {
		rsp.DownloadURL = "/v1/collector/manager/material/exports/" + rsp.ExportID + "/file"
	}
	response.JsonResponse(ctx, "material/getExport", rsp, err)
}

// getExportFile 下载导出包 zip（素材文件 + metadata.json 清单）。
func (g *Engine) getExportFile(ctx *gin.Context) {
	req := dto.GetExportReq{}
	err := ctx.ShouldBindUri(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/getExportFile", "validate", err)

	klog.V(4).InfoS("material/getExportFile", "req", req)
	rsp, err := g.services.GetExportFile(ctx.Request.Context(), &req)
	if err != nil {
		ctx.Error(err)
		return
	}
	hdr := ctx.Writer.Header()
	hdr.Set("Content-Disposition", `attachment; filename="`+rsp.FileName+`"`)
	ctx.Data(http.StatusOK, rsp.ContentType, rsp.Data)
}
