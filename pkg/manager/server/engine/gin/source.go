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

// getSourceFile 返回源素材文件本体（缩略图/原图代理，供列表 <img> 直引）。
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
