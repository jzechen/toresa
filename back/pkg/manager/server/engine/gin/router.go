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
	material.GET("/collections", g.listCollectTasks)
	material.POST("/collections", g.createCollectTask)
	material.GET("/collections/:taskID", g.getCollectTask)

	// 素材域：改造（Caption → 再生成）
	material.POST("/refinements", g.triggerRefinement)
	material.GET("/refinements", g.listRefinements)
	material.GET("/refinements/:taskID", g.getRefinement)
	material.GET("/sources/:sourceID", g.getSourceMaterial)
	material.GET("/sources", g.listSourceMaterials)
	material.GET("/sources/:sourceID/file", g.getSourceFile)
	material.GET("/sources/:sourceID/files/*path", g.getSourceZipEntry)
	material.GET("/sources/:sourceID/variants", g.listVariants)

	// 素材域：源素材全过程详情聚合（素材库详情页数据源，spec §7.4）
	material.GET("/trace/:sourceID", g.getMaterialTrace)

	// 素材域：流程日志（业务端匿名可见脱敏事件，spec material-lineage §5，票 #116）
	material.GET("/events", g.listMaterialEvents)

	// 素材域：终审（管理端能力，ADR-0006 挂 JWT；HTML 审核页已下线，票 #39）
	materialAuthed := material.Group("")
	materialAuthed.Use(middleware.JWTAuth())
	materialAuthed.GET("/review-queue", g.listReviewQueue)
	materialAuthed.POST("/assets/:assetID/decision", g.decideAsset)

	// 素材域：自有素材上传（#79，写操作消耗存储，挂管理端 JWT 门禁）
	materialAuthed.POST("/sources/upload", g.uploadAudioSource)

	// 素材域：上架浏览与下载
	material.GET("/assets", g.browseAssets)
	material.GET("/assets/:assetID/file", g.getAssetFile)
	material.GET("/assets/:assetID/snapshot", g.getAssetSnapshot)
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

	// 运维：容器探活（#85）——公开无 JWT，供 compose healthcheck / 部署探活引用；
	// 不触碰 mongo/MinIO 依赖（进程活着即 ok，依赖故障由具体端点的错误语义暴露）
	g.GET("/healthz", g.healthz)

	// TODO: add router handle here

	// OpenAPI spec（raw JSON，由 swag 注解生成，`make openapi` 重新生成；
	// CI 校验未过期）。不提供 Swagger UI。
	g.GET("/v1/collector/manager/openapi.json", g.openapiSpec)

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

// healthz 容器探活（#85）：公开无 JWT，进程存活即 200。
//
//	@Summary		健康检查
//	@Description	容器/部署探活端点（compose healthcheck 引用）；无鉴权，不探测依赖，
//	@Description	进程存活即返回 200 ok（依赖故障由具体业务端点的错误语义暴露）。
//	@Tags			ops
//	@Produce		json
//	@Success		200	{object}	response.Envelope{data=dto.NullRsp}	"进程存活"
//	@Router			/healthz [get]
func (g *Engine) healthz(ctx *gin.Context) {
	ctx.JSON(http.StatusOK, gin.H{"code": 0, "msg": "ok", "module": "ops/healthz"})
}

// login
//
//	@Summary		新浪登录（旧入口）
//	@Description	业务端账号密码登录，签发会话凭证。
//	@Tags			auth
//	@Accept			json
//	@Produce		json
//	@Param			body	body		dto.LoginReq	true	"账号密码"
//	@Success		200		{object}	response.Envelope{data=dto.NullRsp}	"登录成功（data 为空载荷）"
//	@Failure		500		{object}	response.Envelope				"参数校验失败（该端点校验错误以 500 返回）"
//	@Router			/v1/collector/manager/sina/login [post]
func (g *Engine) login(ctx *gin.Context) {
	req := dto.LoginReq{}
	err := ctx.ShouldBind(&req)
	response.CheckError(ctx, http.StatusInternalServerError, "sina/login", "validate", err)

	klog.V(4).InfoS("sina/login", "req", req)
	rsp, err := g.services.Login(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "sina/login", rsp, err)
}

// adminLogin 管理端登录：账号密码校验后签发 JWT（ADR-0006）。
//
//	@Summary		管理端登录
//	@Description	单管理员账号密码校验，成功后签发 HS256 JWT（Bearer）与过期时间。
//	@Tags			auth
//	@Accept			json
//	@Produce		json
//	@Param			body	body		dto.AdminLoginReq				true	"管理员账号密码"
//	@Success		200		{object}	response.Envelope{data=dto.AdminLoginRsp}	"签发 JWT，data 含 token 与 expiresAt"
//	@Failure		400		{object}	response.Envelope				"参数校验失败"
//	@Failure		401		{object}	response.Envelope				"账号或密码错误"
//	@Router			/v1/collector/manager/admin/auth/login [post]
func (g *Engine) adminLogin(ctx *gin.Context) {
	req := dto.AdminLoginReq{}
	err := ctx.ShouldBind(&req)
	response.CheckError(ctx, http.StatusBadRequest, "admin/auth/login", "validate", err)

	klog.V(4).InfoS("admin/auth/login", "username", req.Username)
	rsp, err := g.services.AdminLogin(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "admin/auth/login", rsp, err)
}

// adminPing 受保护路由占位：验证 JWT 门禁链路，T3/T4 挂同一组。
//
//	@Summary		管理端连通性探测
//	@Description	JWT 门禁链路自检端点，成功即代表 Bearer 凭证有效。
//	@Tags			admin
//	@Produce		json
//	@Security		BearerAuth
//	@Success		200	{object}	response.Envelope{data=dto.NullRsp}	"pong"
//	@Failure		401	{object}	response.Envelope					"缺失/无效/过期 JWT"
//	@Failure		429	{object}	response.Envelope					"触发限流"
//	@Router			/v1/collector/manager/admin/ping [get]
func (g *Engine) adminPing(ctx *gin.Context) {
	rsp, err := g.services.Ping(ctx.Request.Context(), &dto.NullRsp{})
	response.JsonResponse(ctx, "admin/ping", rsp, err)
}

// adminGetGenerationSettings 查看生成配置（密钥掩码）。
//
//	@Summary		查看生成配置
//	@Description	读取 generation 配置节：Profile 列表与初筛参数；apiKey 只回掩码（*** + 末 4 位）。
//	@Tags			admin
//	@Produce		json
//	@Security		BearerAuth
//	@Success		200	{object}	response.Envelope{data=dto.GenerationSettings}	"生成配置，apiKey 为掩码"
//	@Failure		401	{object}	response.Envelope								"缺失/无效/过期 JWT"
//	@Failure		429	{object}	response.Envelope								"触发限流"
//	@Router			/v1/collector/manager/admin/settings/generation [get]
func (g *Engine) adminGetGenerationSettings(ctx *gin.Context) {
	rsp, err := g.services.GetGenerationSettings(ctx.Request.Context(), &dto.NullRsp{})
	response.JsonResponse(ctx, "admin/settings/generation", rsp, err)
}

// adminPutGenerationSettings 保存生成配置并热生效；apiKey 传 "" 表示保留旧值。
//
//	@Summary		保存生成配置
//	@Description	写入 generation 配置节并热生效；apiKey 传 "" 表示保留旧值，apiKeyMasked 写入时忽略。
//	@Tags			admin
//	@Accept			json
//	@Produce		json
//	@Security		BearerAuth
//	@Param			body	body		dto.GenerationSettings			true	"生成配置（apiKey 可省略表示保留旧值）"
//	@Success		200		{object}	response.Envelope{data=dto.ApplySettingsRsp}	"保存并热生效"
//	@Failure		400		{object}	response.Envelope				"参数校验失败"
//	@Failure		401		{object}	response.Envelope				"缺失/无效/过期 JWT"
//	@Failure		429		{object}	response.Envelope				"触发限流"
//	@Router			/v1/collector/manager/admin/settings/generation [put]
func (g *Engine) adminPutGenerationSettings(ctx *gin.Context) {
	req := dto.GenerationSettings{}
	err := ctx.ShouldBind(&req)
	response.CheckError(ctx, http.StatusBadRequest, "admin/settings/generation", "validate", err)

	rsp, err := g.services.PutGenerationSettings(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "admin/settings/generation", rsp, err)
}

// adminGetAgentSettings 查看 agent 配置（密钥掩码）。
//
//	@Summary		查看 agent 配置
//	@Description	读取 agent 配置节：主备模型端点与护栏上限；apiKey 只回掩码（*** + 末 4 位）。
//	@Tags			admin
//	@Produce		json
//	@Security		BearerAuth
//	@Success		200	{object}	response.Envelope{data=dto.AgentSettings}	"agent 配置，apiKey 为掩码"
//	@Failure		401	{object}	response.Envelope							"缺失/无效/过期 JWT"
//	@Failure		429	{object}	response.Envelope							"触发限流"
//	@Router			/v1/collector/manager/admin/settings/agent [get]
func (g *Engine) adminGetAgentSettings(ctx *gin.Context) {
	rsp, err := g.services.GetAgentSettings(ctx.Request.Context(), &dto.NullRsp{})
	response.JsonResponse(ctx, "admin/settings/agent", rsp, err)
}

// adminPutAgentSettings 保存 agent 配置并热生效；apiKey 传 "" 表示保留旧值。
//
//	@Summary		保存 agent 配置
//	@Description	写入 agent 配置节并热生效；apiKey 传 "" 表示保留旧值；maxToolRounds/maxRefineSources 传 ≤0 保留现值。
//	@Tags			admin
//	@Accept			json
//	@Produce		json
//	@Security		BearerAuth
//	@Param			body	body		dto.AgentSettings				true	"agent 配置（apiKey/maxToolRounds/maxRefineSources 可省略表示保留现值）"
//	@Success		200		{object}	response.Envelope{data=dto.ApplySettingsRsp}	"保存并热生效"
//	@Failure		400		{object}	response.Envelope				"参数校验失败"
//	@Failure		401		{object}	response.Envelope				"缺失/无效/过期 JWT"
//	@Failure		429		{object}	response.Envelope				"触发限流"
//	@Router			/v1/collector/manager/admin/settings/agent [put]
func (g *Engine) adminPutAgentSettings(ctx *gin.Context) {
	req := dto.AgentSettings{}
	err := ctx.ShouldBind(&req)
	response.CheckError(ctx, http.StatusBadRequest, "admin/settings/agent", "validate", err)

	rsp, err := g.services.PutAgentSettings(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "admin/settings/agent", rsp, err)
}

// createCollectTask
//
//	@Summary		创建采集任务
//	@Description	按关键词发起采集任务（异步执行）。mediaType 缺省 image；audio 走 Openverse 音频端点并在采集时下载入 MinIO（缺存储配置 400）；video 走开放许可源 source=nasa|archive|commons（缺省 nasa），model 仅 source=polyhaven，两类均采集即下载入 MinIO（缺存储配置 400，#73）。licenses 仅 openverse 任务生效。页数上限 12。
//	@Tags			material
//	@Accept			json
//	@Produce		json
//	@Param			body	body		dto.CreateCollectTaskReq		true	"关键词、页数与许可范围"
//	@Success		200		{object}	response.Envelope{data=dto.CreateCollectTaskRsp}	"任务 ID，进度经 GET /collections/{taskID} 轮询"
//	@Failure		400		{object}	response.Envelope				"参数校验失败"
//	@Failure		429		{object}	response.Envelope				"触发限流"
//	@Router			/v1/collector/manager/material/collections [post]
func (g *Engine) createCollectTask(ctx *gin.Context) {
	req := dto.CreateCollectTaskReq{}
	err := ctx.ShouldBind(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/createCollectTask", "validate", err)

	klog.V(4).InfoS("material/createCollectTask", "req", req)
	rsp, err := g.services.CreateCollectTask(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "material/createCollectTask", rsp, err)
}

// getCollectTask
//
//	@Summary		查询采集任务进度
//	@Description	按任务 ID 查询采集任务进度（页数、命中数、入库数等）。
//	@Tags			material
//	@Produce		json
//	@Param			taskID	path		string							true	"采集任务 ID"
//	@Success		200		{object}	response.Envelope{data=dto.CollectTaskRsp}	"任务进度"
//	@Failure		400		{object}	response.Envelope				"参数校验失败"
//	@Failure		404		{object}	response.Envelope				"任务不存在"
//	@Failure		429		{object}	response.Envelope				"触发限流"
//	@Router			/v1/collector/manager/material/collections/{taskID} [get]
func (g *Engine) getCollectTask(ctx *gin.Context) {
	req := dto.GetCollectTaskReq{}
	err := ctx.ShouldBindUri(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/getCollectTask", "validate", err)

	klog.V(4).InfoS("material/getCollectTask", "req", req)
	rsp, err := g.services.GetCollectTask(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "material/getCollectTask", rsp, err)
}

// listCollectTasks
//
//	@Summary		近期采集任务列表
//	@Description	按创建时间倒序返回最近 N 条采集任务（缺省 20，无分页/筛选）：进行中与历史任务同列可见，含 agent 经工具创建的任务。
//	@Tags			material
//	@Produce		json
//	@Param			limit	query		int							false	"返回条数上限（1~100，缺省 20）"
//	@Success		200		{object}	response.Envelope{data=dto.ListCollectTasksRsp}	"近期采集任务（创建时间倒序）"
//	@Failure		400		{object}	response.Envelope				"参数校验失败"
//	@Failure		429		{object}	response.Envelope				"触发限流"
//	@Router			/v1/collector/manager/material/collections [get]
func (g *Engine) listCollectTasks(ctx *gin.Context) {
	req := dto.ListCollectTasksReq{}
	err := ctx.ShouldBindQuery(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/listCollectTasks", "validate", err)

	klog.V(4).InfoS("material/listCollectTasks", "req", req)
	rsp, err := g.services.ListCollectTasks(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "material/listCollectTasks", rsp, err)
}

// triggerRefinement
//
//	@Summary		触发改造（Caption → 再生成）
//	@Description	对一批源素材触发 Caption 与图像再生成（ADR-0003，异步执行）；变体数 4~8，全部变体直接进入待审。
//	@Tags			material
//	@Accept			json
//	@Produce		json
//	@Param			body	body		dto.TriggerRefinementReq		true	"源素材 ID 批次与 Caption/生成 Profile"
//	@Success		200		{object}	response.Envelope{data=dto.TriggerRefinementRsp}	"改造任务 ID，进度经 GET /refinements/{taskID} 轮询"
//	@Failure		400		{object}	response.Envelope				"参数校验失败"
//	@Failure		429		{object}	response.Envelope				"触发限流"
//	@Router			/v1/collector/manager/material/refinements [post]
func (g *Engine) triggerRefinement(ctx *gin.Context) {
	req := dto.TriggerRefinementReq{}
	err := ctx.ShouldBind(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/triggerRefinement", "validate", err)

	klog.V(4).InfoS("material/triggerRefinement", "req", req)
	rsp, err := g.services.TriggerRefinement(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "material/triggerRefinement", rsp, err)
}

// getRefinement
//
//	@Summary		查询改造任务进度
//	@Description	按任务 ID 查询改造任务进度（各阶段计数、成功/失败数）。
//	@Tags			material
//	@Produce		json
//	@Param			taskID	path		string							true	"改造任务 ID"
//	@Success		200		{object}	response.Envelope{data=dto.RefinementRsp}	"任务进度"
//	@Failure		400		{object}	response.Envelope				"参数校验失败"
//	@Failure		404		{object}	response.Envelope				"任务不存在"
//	@Failure		429		{object}	response.Envelope				"触发限流"
//	@Router			/v1/collector/manager/material/refinements/{taskID} [get]
func (g *Engine) getRefinement(ctx *gin.Context) {
	req := dto.GetRefinementReq{}
	err := ctx.ShouldBindUri(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/getRefinement", "validate", err)

	klog.V(4).InfoS("material/getRefinement", "req", req)
	rsp, err := g.services.GetRefinement(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "material/getRefinement", rsp, err)
}

// listRefinements
//
//	@Summary		近期改造任务列表
//	@Description	按创建时间倒序返回最近 N 条改造任务（缺省 20，无分页/筛选）：进行中与历史任务同列可见，含 agent 触发的任务。
//	@Tags			material
//	@Produce		json
//	@Param			limit	query		int								false	"返回条数上限（1~100，缺省 20）"
//	@Success		200		{object}	response.Envelope{data=dto.ListRefinementsRsp}	"近期改造任务（创建时间倒序）"
//	@Failure		400		{object}	response.Envelope					"参数校验失败"
//	@Failure		429		{object}	response.Envelope					"触发限流"
//	@Router			/v1/collector/manager/material/refinements [get]
func (g *Engine) listRefinements(ctx *gin.Context) {
	req := dto.ListRefinementsReq{}
	err := ctx.ShouldBindQuery(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/listRefinements", "validate", err)

	klog.V(4).InfoS("material/listRefinements", "req", req)
	rsp, err := g.services.ListRefinements(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "material/listRefinements", rsp, err)
}

// getSourceMaterial
//
//	@Summary		查询单条源素材
//	@Description	按 ID 查询源素材详情（含 Caption 与改造状态、许可证与署名信息）。
//	@Tags			material
//	@Produce		json
//	@Param			sourceID	path		string							true	"源素材 ID"
//	@Success		200			{object}	response.Envelope{data=dto.SourceMaterialRsp}	"源素材详情"
//	@Failure		400			{object}	response.Envelope				"参数校验失败"
//	@Failure		404			{object}	response.Envelope				"源素材不存在"
//	@Failure		429			{object}	response.Envelope				"触发限流"
//	@Router			/v1/collector/manager/material/sources/{sourceID} [get]
func (g *Engine) getSourceMaterial(ctx *gin.Context) {
	req := dto.GetSourceMaterialReq{}
	err := ctx.ShouldBindUri(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/getSourceMaterial", "validate", err)

	klog.V(4).InfoS("material/getSourceMaterial", "req", req)
	rsp, err := g.services.GetSourceMaterial(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "material/getSourceMaterial", rsp, err)
}

// listVariants
//
//	@Summary		查询源素材的全部变体
//	@Description	列出某源素材产出的全部变体（含完整生成参数与初筛结果，含被拒变体）。fileURL/snapshotURL 指向文件与 3D 快照端点，供全模态预览直引。
//	@Tags			material
//	@Produce		json
//	@Param			sourceID	path		string							true	"源素材 ID"
//	@Success		200			{object}	response.Envelope{data=dto.ListVariantsRsp}	"变体列表"
//	@Failure		400			{object}	response.Envelope				"参数校验失败"
//	@Failure		404			{object}	response.Envelope				"源素材不存在"
//	@Failure		429			{object}	response.Envelope				"触发限流"
//	@Router			/v1/collector/manager/material/sources/{sourceID}/variants [get]
func (g *Engine) listVariants(ctx *gin.Context) {
	req := dto.ListVariantsReq{}
	err := ctx.ShouldBindUri(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/listVariants", "validate", err)

	klog.V(4).InfoS("material/listVariants", "req", req)
	rsp, err := g.services.ListVariants(ctx.Request.Context(), &req)
	if err == nil {
		fillAssetURLs(rsp.Assets)
	}
	response.JsonResponse(ctx, "material/listVariants", rsp, err)
}

// getMaterialTrace
//
//	@Summary		源素材全过程详情聚合
//	@Description	单请求聚合 源素材 → 采集任务 → 改造任务 → 全部变体（含被拒）的完整链路（spec §7.4，素材库详情页数据源）。变体带 fileURL/snapshotURL，供详情页全模态预览直引。
//	@Tags			material
//	@Produce		json
//	@Param			sourceID	path		string							true	"源素材 ID"
//	@Success		200			{object}	response.Envelope{data=dto.MaterialTraceRsp}	"全过程详情（任务缺失时对应字段为 null）"
//	@Failure		400			{object}	response.Envelope				"参数校验失败"
//	@Failure		404			{object}	response.Envelope				"源素材不存在"
//	@Failure		429			{object}	response.Envelope				"触发限流"
//	@Router			/v1/collector/manager/material/trace/{sourceID} [get]
func (g *Engine) getMaterialTrace(ctx *gin.Context) {
	req := dto.GetMaterialTraceReq{}
	err := ctx.ShouldBindUri(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/getMaterialTrace", "validate", err)

	klog.V(4).InfoS("material/getMaterialTrace", "req", req)
	rsp, err := g.services.GetMaterialTrace(ctx.Request.Context(), &req)
	if err == nil {
		fillAssetURLs(rsp.Assets)
	}
	response.JsonResponse(ctx, "material/getMaterialTrace", rsp, err)
}
