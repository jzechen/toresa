/**
 * @Time: 2026/12/11 20:00
 * @Author: jzechen
 * @File: review.go
 * @Software: GoLand toresa
 */

package gin

import (
	"embed"
	"html/template"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/jzechen/toresa/pkg/manager/server/engine/gin/response"
	"k8s.io/klog/v2"
)

// 审核页模板：内网使用，不设登录（极简网格 + 一键通过/淘汰）。
//
//go:embed templates/review.html
var reviewTemplateFS embed.FS

var reviewTemplate = template.Must(
	template.ParseFS(reviewTemplateFS, "templates/review.html"),
)

// reviewItemView 审核页单张卡片：待审素材对照信息 + 路由层补全的链接。
type reviewItemView struct {
	dto.ReviewItemRsp
	ImageURL    string  // 变体图片（文件端点）
	DecisionURL string  // 一键通过/淘汰的表单提交地址
	ScoreValue  float64 // 初筛评分（Score 解引用；模板以 Score 的 nil 判断是否渲染）
}

// reviewPageData 审核页模板数据。
type reviewPageData struct {
	Title string
	Items []reviewItemView
}

// reviewPage 渲染审核页：待审素材网格（源素材/Caption/生成参数对照）。
func (g *Engine) reviewPage(ctx *gin.Context) {
	req := dto.GetReviewQueueReq{}
	err := ctx.ShouldBindQuery(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/reviewPage", "validate", err)

	klog.V(4).InfoS("material/reviewPage", "req", req)
	rsp, err := g.services.ListReviewQueue(ctx.Request.Context(), &req)
	if err != nil {
		ctx.Error(err)
		return
	}

	data := reviewPageData{Title: "素材终审", Items: make([]reviewItemView, 0, len(rsp.Items))}
	for _, it := range rsp.Items {
		view := reviewItemView{
			ReviewItemRsp: it,
			ImageURL:      "/v1/collector/manager/material/assets/" + it.AssetID + "/file",
			DecisionURL:   "/v1/collector/manager/material/assets/" + it.AssetID + "/decision",
		}
		if it.Score != nil {
			view.ScoreValue = *it.Score // 解引用渲染，真实的 0.0 评分也能显示
		}
		data.Items = append(data.Items, view)
	}
	ctx.HTML(http.StatusOK, "review.html", data)
}

// listReviewQueue 终审队列 JSON 端点（shop 终审页数据源，spec §7.3）：
// 与 HTML 审核页共用 service 层 ListReviewQueue，仅差渲染形态。
func (g *Engine) listReviewQueue(ctx *gin.Context) {
	req := dto.GetReviewQueueReq{}
	err := ctx.ShouldBindQuery(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/review-queue", "validate", err)

	klog.V(4).InfoS("material/review-queue", "req", req)
	rsp, err := g.services.ListReviewQueue(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "material/review-queue", rsp, err)
}
