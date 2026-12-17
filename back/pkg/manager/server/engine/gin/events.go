/**
 * @Time: 2026/12/16 17:00
 * @Author: jzechen
 * @File: events.go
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

// listMaterialEvents 流程日志查询（spec material-lineage §5，票 #116）。
//
//	@Summary		流程日志查询
//	@Description	按谱系锚点（sourceID/taskID/assetID，至少一个）查询素材流程事件，多锚点之间为 OR（同一素材的谱系事件分散在三个维度，详情页按谱系聚合一次取全）；taskID 可重复传（采集任务与历次改造任务一并纳入，任务级事件只落 task_id）；stage 可选过滤，after 为 RFC3339 增量游标（返回 at > after 的事件，供任务进行中 3s 轮询增量），按 at 升序，limit ≤200。detail 为写入侧脱敏后的小对象（不含密钥/请求头/原始堆栈），业务端与管理端同形。
//	@Tags			material
//	@Produce		json
//	@Param			sourceID	query		string							false	"按源素材 ID 过滤"
//	@Param			taskID		query		[]string						false	"按任务 ID 过滤（可重复传，多值之间 OR）"	collectionFormat(multi)
//	@Param			assetID		query		string							false	"按变体素材 ID 过滤"
//	@Param			stage		query		string							false	"按阶段过滤：collect/archive/caption/refine/screen/review/export"
//	@Param			level		query		string							false	"按级别过滤：info/warn/error" enums(info,warn,error)
//	@Param			after		query		string							false	"增量游标（RFC3339，返回 at > after 的事件）"
//	@Param			order		query		string							false	"排序：asc（缺省，轮询游标语义）/ desc（全局页最新在前）"	enums(asc,desc)
//	@Param			offset		query		integer							false	"跳过条数"	default(0)
//	@Param			limit		query		integer							false	"单次上限（1~200，缺省 100）"	default(100)
//	@Success		200			{object}	response.Envelope{data=dto.ListMaterialEventsRsp}	"流程事件列表（at 升序或 desc 降序）"
//	@Failure		400			{object}	response.Envelope				"参数校验失败（limit 超限 / after 非 RFC3339 / order 非法）"
//	@Failure		429			{object}	response.Envelope				"触发限流"
//	@Router			/v1/collector/manager/material/events [get]
func (g *Engine) listMaterialEvents(ctx *gin.Context) {
	req := dto.ListMaterialEventsReq{}
	err := ctx.ShouldBindQuery(&req)
	response.CheckError(ctx, http.StatusBadRequest, "material/listMaterialEvents", "validate", err)

	klog.V(4).InfoS("material/listMaterialEvents", "req", req)
	rsp, err := g.services.ListMaterialEvents(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "material/listMaterialEvents", rsp, err)
}
