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
func (g *Engine) listReviewQueue(ctx *gin.Context) {
	req := dto.GetReviewQueueReq{}
	err := ctx.ShouldBindQuery(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/review-queue", "validate", err)

	klog.V(4).InfoS("material/review-queue", "req", req)
	rsp, err := g.services.ListReviewQueue(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "material/review-queue", rsp, err)
}
