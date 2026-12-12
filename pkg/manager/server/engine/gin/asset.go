/**
 * @Time: 2026/12/11 20:00
 * @Author: jzechen
 * @File: asset.go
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

// decideAsset 终审裁决（管理端 JWT 端点，shop 终审页调用）：JSON 或表单编码均可。
func (g *Engine) decideAsset(ctx *gin.Context) {
	uri := dto.AssetURIReq{}
	err := ctx.ShouldBindUri(&uri)
	response.CheckError(ctx, http.StatusBadRequest, "material/decideAsset", "validate uri", err)

	req := dto.DecideAssetReq{AssetID: uri.AssetID}
	err = ctx.ShouldBind(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/decideAsset", "validate", err)

	klog.V(4).InfoS("material/decideAsset", "req", req)
	rsp, err := g.services.DecideAsset(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "material/decideAsset", rsp, err)
}

// getAssetFile 返回素材文件本体（审核页图片预览）。
func (g *Engine) getAssetFile(ctx *gin.Context) {
	req := dto.AssetURIReq{}
	err := ctx.ShouldBindUri(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/getAssetFile", "validate", err)

	klog.V(4).InfoS("material/getAssetFile", "req", req)
	rsp, err := g.services.GetAssetFile(ctx.Request.Context(), &req)
	if err != nil {
		ctx.Error(err)
		return
	}
	ctx.Data(http.StatusOK, rsp.ContentType, rsp.Data)
}

// downloadAsset 下载已上架素材：文件本体 + 许可证/署名元数据写入响应头。
func (g *Engine) downloadAsset(ctx *gin.Context) {
	req := dto.AssetURIReq{}
	err := ctx.ShouldBindUri(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/downloadAsset", "validate", err)

	klog.V(4).InfoS("material/downloadAsset", "req", req)
	rsp, err := g.services.DownloadAsset(ctx.Request.Context(), &req)
	if err != nil {
		ctx.Error(err)
		return
	}

	hdr := ctx.Writer.Header()
	hdr.Set("Content-Type", rsp.ContentType)
	hdr.Set("Content-Disposition", `attachment; filename="`+rsp.FileName+`"`)
	hdr.Set("X-Source-URL", rsp.SourceURL)
	hdr.Set("X-Creator", rsp.Creator)
	hdr.Set("X-Creator-URL", rsp.CreatorURL)
	hdr.Set("X-License", rsp.License)
	hdr.Set("X-License-Version", rsp.LicenseVersion)
	hdr.Set("X-License-URL", rsp.LicenseURL)
	hdr.Set("X-Attribution", rsp.Attribution)
	ctx.Data(http.StatusOK, rsp.ContentType, rsp.Data)
}

// browseAssets 浏览已上架素材。
func (g *Engine) browseAssets(ctx *gin.Context) {
	req := dto.BrowseAssetsReq{}
	err := ctx.ShouldBindQuery(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/browseAssets", "validate", err)

	klog.V(4).InfoS("material/browseAssets", "req", req)
	rsp, err := g.services.BrowseAssets(ctx.Request.Context(), &req)
	if err == nil {
		// 下载与文件路径由路由层补全，保持服务层与 URL 布局解耦
		for i := range rsp.Assets {
			rsp.Assets[i].DownloadURL = "/v1/collector/manager/material/assets/" + rsp.Assets[i].AssetID + "/download"
			rsp.Assets[i].FileURL = "/v1/collector/manager/material/assets/" + rsp.Assets[i].AssetID + "/file"
		}
	}
	response.JsonResponse(ctx, "material/browseAssets", rsp, err)
}
