/**
 * @Time: 2023/10/20 16:15
 * @Author: jzechen
 * @File: router.go
 * @Software: GoLand collector
 */

package gin

import (
	"github.com/gin-gonic/gin"
	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/jzechen/toresa/pkg/manager/server/engine/gin/response"
	"k8s.io/klog/v2"
	"net/http"
)

func (g *Engine) CreateHandler() http.Handler {
	sina := g.Group("/v1/collector/manager/sina")
	sina.POST("/login", g.login)

	// 素材域：采集任务
	material := g.Group("/v1/collector/manager/material")
	material.POST("/collections", g.createCollectTask)
	material.GET("/collections/:taskID", g.getCollectTask)

	// 素材域：改造（Caption → 再生成）
	material.POST("/refinements", g.triggerRefinement)
	material.GET("/refinements/:taskID", g.getRefinement)
	material.GET("/sources/:sourceID", g.getSourceMaterial)
	material.GET("/sources", g.listSourceMaterials)
	material.GET("/sources/:sourceID/file", g.getSourceFile)
	material.GET("/sources/:sourceID/variants", g.listVariants)

	// 素材域：审核页（内网，不设登录）与终审裁决
	material.GET("/review", g.reviewPage)
	material.POST("/assets/:assetID/decision", g.decideAsset)

	// 素材域：上架浏览与下载
	material.GET("/assets", g.browseAssets)
	material.GET("/assets/:assetID/file", g.getAssetFile)
	material.GET("/assets/:assetID/download", g.downloadAsset)

	// TODO: add router handle here

	return g
}

func (g *Engine) hello(ctx *gin.Context) {
	klog.V(4).InfoS("hello")
	rsp, err := g.services.Hello(ctx.Request.Context(), &dto.NullRsp{})
	response.JsonResponse(ctx, "hello", rsp, err)
}

func (g *Engine) login(ctx *gin.Context) {
	req := dto.LoginReq{}
	err := ctx.ShouldBind(&req)
	response.CheckError(ctx, http.StatusInternalServerError, "sina/login", "validate", err)

	klog.V(4).InfoS("sina/login", "req", req)
	rsp, err := g.services.Login(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "sina/login", rsp, err)
}

func (g *Engine) createCollectTask(ctx *gin.Context) {
	req := dto.CreateCollectTaskReq{}
	err := ctx.ShouldBind(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/createCollectTask", "validate", err)

	klog.V(4).InfoS("material/createCollectTask", "req", req)
	rsp, err := g.services.CreateCollectTask(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "material/createCollectTask", rsp, err)
}

func (g *Engine) getCollectTask(ctx *gin.Context) {
	req := dto.GetCollectTaskReq{}
	err := ctx.ShouldBindUri(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/getCollectTask", "validate", err)

	klog.V(4).InfoS("material/getCollectTask", "req", req)
	rsp, err := g.services.GetCollectTask(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "material/getCollectTask", rsp, err)
}

func (g *Engine) triggerRefinement(ctx *gin.Context) {
	req := dto.TriggerRefinementReq{}
	err := ctx.ShouldBind(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/triggerRefinement", "validate", err)

	klog.V(4).InfoS("material/triggerRefinement", "req", req)
	rsp, err := g.services.TriggerRefinement(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "material/triggerRefinement", rsp, err)
}

func (g *Engine) getRefinement(ctx *gin.Context) {
	req := dto.GetRefinementReq{}
	err := ctx.ShouldBindUri(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/getRefinement", "validate", err)

	klog.V(4).InfoS("material/getRefinement", "req", req)
	rsp, err := g.services.GetRefinement(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "material/getRefinement", rsp, err)
}

func (g *Engine) getSourceMaterial(ctx *gin.Context) {
	req := dto.GetSourceMaterialReq{}
	err := ctx.ShouldBindUri(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/getSourceMaterial", "validate", err)

	klog.V(4).InfoS("material/getSourceMaterial", "req", req)
	rsp, err := g.services.GetSourceMaterial(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "material/getSourceMaterial", rsp, err)
}

func (g *Engine) listVariants(ctx *gin.Context) {
	req := dto.ListVariantsReq{}
	err := ctx.ShouldBindUri(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/listVariants", "validate", err)

	klog.V(4).InfoS("material/listVariants", "req", req)
	rsp, err := g.services.ListVariants(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "material/listVariants", rsp, err)
}
