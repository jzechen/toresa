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
//
//	@Summary		终审裁决
//	@Description	对素材做出终审裁决：publish（通过 → 上架）或 reject（淘汰）。同时接受 JSON 与表单编码。
//	@Tags			material
//	@Accept			json
//	@Produce		json
//	@Security		BearerAuth
//	@Param			assetID	path		string					true	"素材 ID"
//	@Param			body	body		dto.DecideAssetReq		true	"裁决结果（decision: publish | reject；note 可选裁决理由）"
//	@Success		200		{object}	response.Envelope{data=dto.NullRsp}	"裁决已生效"
//	@Failure		400		{object}	response.Envelope				"参数校验失败"
//	@Failure		401		{object}	response.Envelope				"缺失/无效/过期 JWT"
//	@Failure		404		{object}	response.Envelope				"素材不存在"
//	@Failure		409		{object}	response.Envelope				"与当前状态冲突（如已裁决）"
//	@Failure		429		{object}	response.Envelope				"触发限流"
//	@Router			/v1/collector/manager/material/assets/{assetID}/decision [post]
func (g *Engine) decideAsset(ctx *gin.Context) {
	uri := dto.AssetURIReq{}
	err := ctx.ShouldBindUri(&uri)
	response.CheckError(ctx, http.StatusBadRequest, "material/decideAsset", "validate uri", err)

	req := dto.DecideAssetReq{AssetID: uri.AssetID}
	err = ctx.ShouldBind(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/decideAsset", "validate", err)
	// 审核人取管理端 JWT username（票 #120，spec §6；与上传人同源，#79）
	req.Reviewer = ctx.GetString("adminUsername")

	klog.V(4).InfoS("material/decideAsset", "req", req)
	rsp, err := g.services.DecideAsset(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "material/decideAsset", rsp, err)
}

// getAssetFile 返回素材文件本体（审核页图片预览）；支持 HTTP Range，
// 音频/视频可拖动播放。
//
//	@Summary		获取素材文件
//	@Description	返回素材文件本体（审核页图片预览），Content-Type 与素材媒体类型一致。支持单段 HTTP Range（bytes=start-end / start- / -suffix）：命中返回 206 与 Content-Range，非法或不可满足的范围回退整文件 200。
//	@Tags			material
//	@Produce		octet-stream
//	@Param			assetID	path		string	true	"素材 ID"
//	@Param			Range	header		string	false	"单段字节范围，如 bytes=0-1023"
//	@Success		200		{string}	binary	"整文件（Content-Type 按素材类型）"
//	@Success		206		{string}	binary	"Range 片段（Content-Range 指明范围）"
//	@Failure		400		{object}	response.Envelope	"参数校验失败"
//	@Failure		404		{object}	response.Envelope	"素材不存在"
//	@Failure		429		{object}	response.Envelope	"触发限流"
//	@Router			/v1/collector/manager/material/assets/{assetID}/file [get]
func (g *Engine) getAssetFile(ctx *gin.Context) {
	req := dto.GetAssetFileReq{}
	err := ctx.ShouldBindUri(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/getAssetFile", "validate", err)
	req.Range = ctx.GetHeader("Range")

	klog.V(4).InfoS("material/getAssetFile", "req", req)
	rsp, err := g.services.GetAssetFile(ctx.Request.Context(), &req)
	if err != nil {
		ctx.Error(err)
		return
	}
	writeFileResponse(ctx, rsp.ContentType, rsp.Data, rsp.TotalSize, rsp.Start, rsp.Partial)
}

// getAssetSnapshot 返回 3D 变体快照（model-viewer 加载失败时的回退预览帧）。
//
//	@Summary		获取 3D 变体快照
//	@Description	返回 3D 变体生成时顺带产出的快照预览帧（PNG）。未产快照（非 3D 变体或工作流未输出）、素材不存在或快照对象缺失均返回 404。
//	@Tags			material
//	@Produce		png
//	@Param			assetID	path		string	true	"素材 ID"
//	@Success		200		{string}	binary	"快照 PNG（image/png）"
//	@Failure		400		{object}	response.Envelope	"参数校验失败"
//	@Failure		404		{object}	response.Envelope	"素材不存在 / 未产快照 / 快照对象缺失"
//	@Failure		429		{object}	response.Envelope	"触发限流"
//	@Router			/v1/collector/manager/material/assets/{assetID}/snapshot [get]
func (g *Engine) getAssetSnapshot(ctx *gin.Context) {
	req := dto.AssetURIReq{}
	err := ctx.ShouldBindUri(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/getAssetSnapshot", "validate", err)

	klog.V(4).InfoS("material/getAssetSnapshot", "req", req)
	rsp, err := g.services.GetAssetSnapshot(ctx.Request.Context(), &req)
	if err != nil {
		ctx.Error(err)
		return
	}
	writeFileResponse(ctx, rsp.ContentType, rsp.Data, rsp.TotalSize, rsp.Start, rsp.Partial)
}

// downloadAsset 下载已上架素材：文件本体 + 许可证/署名元数据写入响应头。
//
//	@Summary		下载已上架素材
//	@Description	文件本体以附件下载（Content-Disposition），许可证与署名元数据写入 X-License / X-Creator / X-Attribution 等响应头（履行署名义务，ADR-0001）。
//	@Tags			material
//	@Produce		octet-stream
//	@Param			assetID	path		string	true	"素材 ID"
//	@Success		200		{string}	binary	"文件本体（attachment，含许可证/署名响应头）"
//	@Failure		400		{object}	response.Envelope	"参数校验失败"
//	@Failure		404		{object}	response.Envelope	"素材不存在"
//	@Failure		429		{object}	response.Envelope	"触发限流"
//	@Router			/v1/collector/manager/material/assets/{assetID}/download [get]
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
//
//	@Summary		浏览已上架素材
//	@Description	已上架素材分页列表：keyword 对 prompt（变体）与 title（源素材）模糊匹配；license 为多值逗号分隔；sortBy/order 控制排序（默认 createdAt 降序）。
//	@Tags			material
//	@Produce		json
//	@Param			limit		query		integer							false	"单页条数（1~200）"
//	@Param			offset		query		integer							false	"跳过条数"	default(0)
//	@Param			keyword		query		string							false	"关键词模糊匹配（prompt 与 title）"
//	@Param			mediaType	query		string							false	"媒体类型筛选"
//	@Param			license		query		string							false	"许可证筛选（多值逗号分隔）"
//	@Param			sortBy		query		string							false	"排序字段：createdAt / score"	default(createdAt)
//	@Param			order		query		string							false	"排序方向：asc / desc"	default(desc)
//	@Success		200			{object}	response.Envelope{data=dto.BrowseAssetsRsp}	"已上架素材列表（含 fileURL/downloadURL 与许可证、署名信息）"
//	@Failure		400			{object}	response.Envelope				"参数校验失败"
//	@Failure		429			{object}	response.Envelope				"触发限流"
//	@Router			/v1/collector/manager/material/assets [get]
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
			rsp.Assets[i].SnapshotURL = "/v1/collector/manager/material/assets/" + rsp.Assets[i].AssetID + "/snapshot"
		}
	}
	response.JsonResponse(ctx, "material/browseAssets", rsp, err)
}

// fillAssetURLs 变体的文件与 3D 快照地址由路由层补全（票 #113），保持服务层
// 与 URL 布局解耦（先例：browseAssets 的 fileURL/downloadURL、sources 列表的
// thumbnailURL）。trace 与 variants 端点共用。
func fillAssetURLs(assets []dto.AssetRsp) {
	for i := range assets {
		assets[i].FileURL = "/v1/collector/manager/material/assets/" + assets[i].AssetID + "/file"
		assets[i].SnapshotURL = "/v1/collector/manager/material/assets/" + assets[i].AssetID + "/snapshot"
	}
}
