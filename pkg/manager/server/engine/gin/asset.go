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

// decideAsset 终审裁决：审核页表单与 API 共用（JSON 或表单编码均可）。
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

// browseAssets 浏览已上架素材。
func (g *Engine) browseAssets(ctx *gin.Context) {
	req := dto.BrowseAssetsReq{}
	err := ctx.ShouldBindQuery(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/browseAssets", "validate", err)

	klog.V(4).InfoS("material/browseAssets", "req", req)
	rsp, err := g.services.BrowseAssets(ctx.Request.Context(), &req)
	if err == nil {
		// 下载路径由路由层补全，保持服务层与 URL 布局解耦
		for i := range rsp.Assets {
			rsp.Assets[i].DownloadURL = "/v1/collector/manager/material/assets/" + rsp.Assets[i].AssetID + "/download"
		}
	}
	response.JsonResponse(ctx, "material/browseAssets", rsp, err)
}
