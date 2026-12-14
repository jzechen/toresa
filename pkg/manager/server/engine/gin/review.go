/**
 * @Time: 2026/12/11 20:00
 * @Author: jzechen
 * @File: review.go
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

// listReviewQueue 终审队列 JSON 端点（shop 终审页数据源，spec §7.3）。
// HTML 审核页已下线（票 #39），本端点是终审唯一数据入口。
//
//	@Summary		终审队列
//	@Description	待审素材列表（管理端 JWT 端点，shop 终审页数据源）：素材与源素材、Caption、生成参数对照。
//	@Tags			material
//	@Produce		json
//	@Security		BearerAuth
//	@Param			limit	query		integer							false	"单页条数（1~200）"
//	@Success		200		{object}	response.Envelope{data=dto.ReviewQueueRsp}	"待审队列"
//	@Failure		400		{object}	response.Envelope				"参数校验失败"
//	@Failure		401		{object}	response.Envelope				"缺失/无效/过期 JWT"
//	@Failure		429		{object}	response.Envelope				"触发限流"
//	@Router			/v1/collector/manager/material/review-queue [get]
func (g *Engine) listReviewQueue(ctx *gin.Context) {
	req := dto.GetReviewQueueReq{}
	err := ctx.ShouldBindQuery(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/review-queue", "validate", err)

	klog.V(4).InfoS("material/review-queue", "req", req)
	rsp, err := g.services.ListReviewQueue(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "material/review-queue", rsp, err)
}
