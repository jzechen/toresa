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
//
//	@Summary		发起批量导出
//	@Description	对勾选的已上架素材发起异步打包导出；单包上限 500 条且 1 GiB。返回导出包 ID，状态经轮询端点查询。
//	@Tags			material
//	@Accept			json
//	@Produce		json
//	@Param			body	body		dto.CreateExportReq				true	"勾选的已上架素材 ID 列表（≤500）"
//	@Success		200		{object}	response.Envelope{data=dto.CreateExportRsp}	"导出包 ID"
//	@Failure		400		{object}	response.Envelope				"参数校验失败（条数超限等）"
//	@Failure		409		{object}	response.Envelope				"与当前状态冲突"
//	@Failure		429		{object}	response.Envelope				"触发限流"
//	@Router			/v1/collector/manager/material/exports [post]
func (g *Engine) createExport(ctx *gin.Context) {
	req := dto.CreateExportReq{}
	err := ctx.ShouldBind(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/createExport", "validate", err)

	klog.V(4).InfoS("material/createExport", "assets", len(req.AssetIDs))
	rsp, err := g.services.CreateExport(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "material/createExport", rsp, err)
}

// getExport 查询导出包打包状态；downloadURL 由路由层补全，保持服务层与 URL 布局解耦。
//
//	@Summary		查询导出包状态
//	@Description	轮询导出包打包状态（异步打包，直到 ready/failed）；ready 后 downloadURL 指向 zip 流端点。
//	@Tags			material
//	@Produce		json
//	@Param			exportID	path		string							true	"导出包 ID"
//	@Success		200			{object}	response.Envelope{data=dto.ExportRsp}	"导出包状态与下载地址"
//	@Failure		400			{object}	response.Envelope				"参数校验失败"
//	@Failure		404			{object}	response.Envelope				"导出包不存在"
//	@Failure		429			{object}	response.Envelope				"触发限流"
//	@Router			/v1/collector/manager/material/exports/{exportID} [get]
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
//
//	@Summary		下载导出包
//	@Description	下载导出包 zip（素材文件 + metadata.json 清单），以附件形式返回。
//	@Tags			material
//	@Produce		application/zip
//	@Param			exportID	path		string	true	"导出包 ID"
//	@Success		200			{string}	binary	"zip 文件（attachment）"
//	@Failure		400			{object}	response.Envelope	"参数校验失败"
//	@Failure		404			{object}	response.Envelope	"导出包不存在"
//	@Failure		409			{object}	response.Envelope	"导出包尚未打包完成"
//	@Failure		429			{object}	response.Envelope	"触发限流"
//	@Router			/v1/collector/manager/material/exports/{exportID}/file [get]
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
