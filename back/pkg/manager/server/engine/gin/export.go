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

// createExport 发起批量导出（业务端匿名端点，票 #36；票 #118 扩展为按谱系选择；
// 票 #119 增加 log 类别与 includeDownstream 完整谱系）。
//
//	@Summary		发起批量导出
//	@Description	按 items 勾选谱系阶段产物（source/caption/variant/snapshot/log）异步打包导出，旧 assetIDs 契约兼容；includeUpstream 缺省补全上游；includeDownstream 对选中 source 带入该源全部尝试（变体/快照/caption/日志，展开后条目计入上限）；includeLogs 缺省随包每源一份 JSONL 谱系日志。任意状态可导出。单包上限 500 项且 1 GiB。返回导出包 ID，状态经轮询端点查询。
//	@Tags			material
//	@Accept			json
//	@Produce		json
//	@Param			body	body		dto.CreateExportReq				true	"导出选择项（items 或旧 assetIDs）"
//	@Success		200		{object}	response.Envelope{data=dto.CreateExportRsp}	"导出包 ID"
//	@Failure		400		{object}	response.Envelope				"参数校验失败（条数超限、kind 非法、体积超限等）"
//	@Failure		404		{object}	response.Envelope				"选择项引用的对象不存在"
//	@Failure		429		{object}	response.Envelope				"触发限流"
//	@Router			/v1/collector/manager/material/exports [post]
func (g *Engine) createExport(ctx *gin.Context) {
	req := dto.CreateExportReq{}
	err := ctx.ShouldBind(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/createExport", "validate", err)

	klog.V(4).InfoS("material/createExport", "items", len(req.Items), "assetIDs", len(req.AssetIDs))
	rsp, err := g.services.CreateExport(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "material/createExport", rsp, err)
}

// getExport 查询导出包打包状态；downloadURL 由路由层补全，保持服务层与 URL 布局解耦。
//
//	@Summary		查询导出包状态
//	@Description	轮询导出包打包状态（异步打包，直到 ready/failed）；ready 后 downloadURL 指向 zip 流端点。warnings 为打包警告（图片源归档失败等，票 #119：与 manifest.warnings 同步，其余项照常打包）；summary 为展开后的清单摘要（spec §2.2，ready 后按 manifest 实际打包条目按 kind 计数回读）。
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

// getExportFile 下载导出包 zip（阶段产物 + manifest.json 清单）。
//
//	@Summary		下载导出包
//	@Description	下载导出包 zip（按谱系组织的阶段产物 + manifest.json 清单），以附件形式返回。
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
