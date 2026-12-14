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
	"github.com/jzechen/toresa/pkg/manager/server/engine/gin/middleware"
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

	// 素材域：源素材全过程详情聚合（素材库详情页数据源，spec §7.4）
	material.GET("/trace/:sourceID", g.getMaterialTrace)

	// 素材域：终审（管理端能力，ADR-0006 挂 JWT；HTML 审核页已下线，票 #39）
	materialAuthed := material.Group("")
	materialAuthed.Use(middleware.JWTAuth())
	materialAuthed.GET("/review-queue", g.listReviewQueue)
	materialAuthed.POST("/assets/:assetID/decision", g.decideAsset)

	// 素材域：上架浏览与下载
	material.GET("/assets", g.browseAssets)
	material.GET("/assets/:assetID/file", g.getAssetFile)
	material.GET("/assets/:assetID/download", g.downloadAsset)

	// 素材域：批量导出（业务端匿名，spec §7.4，票 #36）：
	// 发起导出（异步打包）→ 轮询状态 → 拉取 zip
	material.POST("/exports", g.createExport)
	material.GET("/exports/:exportID", g.getExport)
	material.GET("/exports/:exportID/file", g.getExportFile)

	// 管理端（ADR-0006）：登录公开，其余端点挂 JWT 鉴权中间件；
	// T3（settings）/ T4 的管理端端点挂在 authed 组上
	adminGroup := g.Group("/v1/collector/manager/admin")
	adminGroup.POST("/auth/login", g.adminLogin)

	authed := adminGroup.Group("")
	authed.Use(middleware.JWTAuth())
	authed.GET("/ping", g.adminPing)

	// 密钥/Profile 配置（ADR-0006）：settings 集合读写 + 热生效
	authed.GET("/settings/generation", g.adminGetGenerationSettings)
	authed.PUT("/settings/generation", g.adminPutGenerationSettings)
	authed.GET("/settings/agent", g.adminGetAgentSettings)
	authed.PUT("/settings/agent", g.adminPutAgentSettings)

	// agent 域（spec §7.5，票 #37/#38）：业务端匿名（ADR-0006），无 JWT；
	// 发送消息与确认卡为 POST SSE 流。写工具一律经确认卡（pending_confirm → confirms）。
	agentGroup := g.Group("/v1/collector/manager/agent")
	agentGroup.POST("/chats", g.createAgentChat)
	agentGroup.GET("/chats", g.listAgentChats)
	agentGroup.POST("/chats/:chatID/messages", g.sendAgentMessage)
	agentGroup.GET("/chats/:chatID/messages", g.getAgentMessages)
	agentGroup.POST("/chats/:chatID/confirms", g.confirmAgentMessage)

	// TODO: add router handle here

	// SPA 静态托管（spec #45 / 票 #54）：webRoot 非空时把未匹配路由兜底到
	// 前端构建产物（静态文件直出 + 入口页回退）；空 = API-only，不注册，
	// 未匹配路径保持 gin 默认 404，API 行为不受托管开关影响
	if webRoot != "" {
		g.NoRoute(g.serveWeb)
	}

	g.logRegisteredRoutes()
	return g
}

// logRegisteredRoutes 启动时逐行打印已注册的路由端点与静态托管状态，
// 便于部署后核对实际暴露面（方法 + 路径，结构化字段便于 grep）。
func (g *Engine) logRegisteredRoutes() {
	for _, route := range g.Routes() {
		klog.InfoS("route registered", "method", route.Method, "path", route.Path, "handler", route.Handler)
	}
	if webRoot != "" {
		klog.InfoS("SPA static hosting enabled", "webRoot", webRoot, "fallback", "NoRoute -> serveWeb")
	} else {
		klog.InfoS("SPA static hosting disabled", "webRoot", "empty (API-only)")
	}
	klog.InfoS("routes registered", "count", len(g.Routes()))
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

// adminLogin 管理端登录：账号密码校验后签发 JWT（ADR-0006）。
func (g *Engine) adminLogin(ctx *gin.Context) {
	req := dto.AdminLoginReq{}
	err := ctx.ShouldBind(&req)
	response.CheckError(ctx, http.StatusBadRequest, "admin/auth/login", "validate", err)

	klog.V(4).InfoS("admin/auth/login", "username", req.Username)
	rsp, err := g.services.AdminLogin(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "admin/auth/login", rsp, err)
}

// adminPing 受保护路由占位：验证 JWT 门禁链路，T3/T4 挂同一组。
func (g *Engine) adminPing(ctx *gin.Context) {
	rsp, err := g.services.Ping(ctx.Request.Context(), &dto.NullRsp{})
	response.JsonResponse(ctx, "admin/ping", rsp, err)
}

// adminGetGenerationSettings 查看生成配置（密钥掩码）。
func (g *Engine) adminGetGenerationSettings(ctx *gin.Context) {
	rsp, err := g.services.GetGenerationSettings(ctx.Request.Context(), &dto.NullRsp{})
	response.JsonResponse(ctx, "admin/settings/generation", rsp, err)
}

// adminPutGenerationSettings 保存生成配置并热生效；apiKey 传 "" 表示保留旧值。
func (g *Engine) adminPutGenerationSettings(ctx *gin.Context) {
	req := dto.GenerationSettings{}
	err := ctx.ShouldBind(&req)
	response.CheckError(ctx, http.StatusBadRequest, "admin/settings/generation", "validate", err)

	rsp, err := g.services.PutGenerationSettings(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "admin/settings/generation", rsp, err)
}

// adminGetAgentSettings 查看 agent 配置（密钥掩码）。
func (g *Engine) adminGetAgentSettings(ctx *gin.Context) {
	rsp, err := g.services.GetAgentSettings(ctx.Request.Context(), &dto.NullRsp{})
	response.JsonResponse(ctx, "admin/settings/agent", rsp, err)
}

// adminPutAgentSettings 保存 agent 配置并热生效；apiKey 传 "" 表示保留旧值。
func (g *Engine) adminPutAgentSettings(ctx *gin.Context) {
	req := dto.AgentSettings{}
	err := ctx.ShouldBind(&req)
	response.CheckError(ctx, http.StatusBadRequest, "admin/settings/agent", "validate", err)

	rsp, err := g.services.PutAgentSettings(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "admin/settings/agent", rsp, err)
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

func (g *Engine) getMaterialTrace(ctx *gin.Context) {
	req := dto.GetMaterialTraceReq{}
	err := ctx.ShouldBindUri(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/getMaterialTrace", "validate", err)

	klog.V(4).InfoS("material/getMaterialTrace", "req", req)
	rsp, err := g.services.GetMaterialTrace(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "material/getMaterialTrace", rsp, err)
}
