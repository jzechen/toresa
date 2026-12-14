/**
 * @Time: 2026/12/11 21:00
 * @Author: jzechen
 * @File: source.go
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

// listSourceMaterials 源素材分页列表（素材库页数据源）。
//
//	@Summary		源素材分页列表
//	@Description	按采集任务/状态/关键词/媒体类型筛选源素材；offset/limit 分页（limit 缺省 50），order 控制按采集时间升/降序（缺省 desc）。
//	@Tags			material
//	@Produce		json
//	@Param			taskID		query		string							false	"按采集任务 ID 筛选"
//	@Param			status		query		string							false	"按状态筛选：collected / refining / pending_review"	default(collected)
//	@Param			keyword		query		string							false	"关键词模糊匹配"
//	@Param			mediaType	query		string							false	"媒体类型筛选"
//	@Param			offset		query		integer							false	"跳过条数"	default(0)
//	@Param			limit		query		integer							false	"单页条数（1~200，缺省 50）"	default(50)
//	@Param			order		query		string							false	"按采集时间排序：asc / desc"	default(desc)
//	@Success		200			{object}	response.Envelope{data=dto.ListSourceMaterialsRsp}	"源素材列表（thumbnailURL 指向 file 端点）"
//	@Failure		400			{object}	response.Envelope				"参数校验失败"
//	@Failure		429			{object}	response.Envelope				"触发限流"
//	@Router			/v1/collector/manager/material/sources [get]
func (g *Engine) listSourceMaterials(ctx *gin.Context) {
	req := dto.ListSourceMaterialsReq{}
	err := ctx.ShouldBindQuery(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/listSourceMaterials", "validate", err)

	klog.V(4).InfoS("material/listSourceMaterials", "req", req)
	rsp, err := g.services.ListSourceMaterials(ctx.Request.Context(), &req)
	if err == nil {
		// 缩略图地址由路由层补全，指向源素材 file 端点，保持服务层与 URL 布局解耦
		for i := range rsp.Sources {
			rsp.Sources[i].ThumbnailURL = "/v1/collector/manager/material/sources/" + rsp.Sources[i].SourceID + "/file"
		}
	}
	response.JsonResponse(ctx, "material/listSourceMaterials", rsp, err)
}

// getSourceFile 返回源素材文件本体（供列表直引）。
//
//	@Summary		获取源素材文件
//	@Description	返回源素材文件本体：图像走缩略图/原图实时代理；音频在采集时已下载入 MinIO，直接返回存储的对象（#63）。Content-Type 与素材类型一致。
//	@Tags			material
//	@Produce		octet-stream
//	@Param			sourceID	path		string	true	"源素材 ID"
//	@Success		200			{string}	binary	"文件本体（Content-Type 按素材类型）"
//	@Failure		400			{object}	response.Envelope	"参数校验失败"
//	@Failure		404			{object}	response.Envelope	"源素材不存在"
//	@Failure		429			{object}	response.Envelope	"触发限流"
//	@Router			/v1/collector/manager/material/sources/{sourceID}/file [get]
func (g *Engine) getSourceFile(ctx *gin.Context) {
	req := dto.GetSourceMaterialReq{}
	err := ctx.ShouldBindUri(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/getSourceFile", "validate", err)

	klog.V(4).InfoS("material/getSourceFile", "req", req)
	rsp, err := g.services.GetSourceMaterialFile(ctx.Request.Context(), &req)
	if err != nil {
		ctx.Error(err)
		return
	}
	ctx.Data(http.StatusOK, rsp.ContentType, rsp.Data)
}
