/**
 * @Time: 2026/12/16 17:00
 * @Author: jzechen
 * @File: events.go
 * @Software: GoLand toresa
 */

package material

import (
	"context"
	"fmt"
	"time"

	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/jzechen/toresa/pkg/manager/utils/errcode"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
	"k8s.io/klog/v2"
)

// maxEventsLimit 流程事件单次查询上限（spec §5：limit ≤200）。
const maxEventsLimit = 200

// defaultEventsLimit limit 未传时的缺省值。
const defaultEventsLimit = 100

// eventWriteTimeout 单条事件写入超时：日志是旁路，Mongo 抖动（网络分区等
// 未断开连接的场景会走 30s 默认 server selection）不得把采集/归档主流程
// 拖住——写入口自带短超时，超时同写失败只记 klog。
const eventWriteTimeout = 2 * time.Second

// emit 流程事件唯一写入口（spec §5，票 #116）：所有事件经此落库——
// detail 白名单在 mdb.EventDetail 类型上保证（写入侧脱敏），错误消息在此截断；
// 日志是旁路，写失败只记 klog，绝不中断采集/归档主流程。
func (h *Handler) emit(ctx context.Context, evt *mdb.MaterialEvent) {
	if evt.At.IsZero() {
		evt.At = time.Now()
	}
	if evt.Id_ == "" {
		evt.Id_ = primitive.NewObjectID().Hex()
	}
	evt.Detail.Sanitize()
	ctx, cancel := context.WithTimeout(ctx, eventWriteTimeout)
	defer cancel()
	if _, err := h.events.InsertOne(ctx, *evt); err != nil {
		klog.ErrorS(err, "emit material event failed", "event", evt.Event, "sourceID", evt.SourceID, "taskID", evt.TaskID)
	}
}

// emitCollect 采集阶段事件（task_id 恒在，item 级事件带 source_id）。
func (h *Handler) emitCollect(ctx context.Context, taskID, sourceID, event, level string, detail *mdb.EventDetail) {
	evt := mdb.MaterialEvent{
		TaskID: taskID,
		Stage:  mdb.EventStageCollect,
		Event:  event,
		Level:  level,
		Detail: mdb.EventDetail{},
	}
	if sourceID != "" {
		evt.SourceID = sourceID
	}
	if detail != nil {
		evt.Detail = *detail
	}
	h.emit(ctx, &evt)
}

// emitArchive 源文件归档事件（source_id 恒在）。
func (h *Handler) emitArchive(ctx context.Context, sourceID, event, level string, detail *mdb.EventDetail) {
	evt := mdb.MaterialEvent{
		SourceID: sourceID,
		Stage:    mdb.EventStageArchive,
		Event:    event,
		Level:    level,
	}
	if detail != nil {
		evt.Detail = *detail
	}
	h.emit(ctx, &evt)
}

// emitCollectTaskStarted 采集任务开始（参数摘要：关键词/页数/类型/媒体类型）。
func (h *Handler) emitCollectTaskStarted(ctx context.Context, task mdb.CollectTask) {
	h.emitCollect(ctx, task.Id_, "", mdb.EventCollectTaskStarted, mdb.EventLevelInfo, &mdb.EventDetail{
		Keyword:   task.Keyword,
		Pages:     task.Pages,
		MediaType: task.MediaType,
		Source:    task.Type,
	})
}

// emitCollectPageDone 一页采集完成（页内命中/入库数，非累计值）。
func (h *Handler) emitCollectPageDone(ctx context.Context, taskID string, page, found, saved int32) {
	h.emitCollect(ctx, taskID, "", mdb.EventCollectPageDone, mdb.EventLevelInfo, &mdb.EventDetail{
		Page:  page,
		Found: found,
		Saved: saved,
	})
}

// emitCollectItemSaved 单条源素材入库（source_id 落事件，详情页按源聚合可见）。
func (h *Handler) emitCollectItemSaved(ctx context.Context, taskID, sourceID string) {
	h.emitCollect(ctx, taskID, sourceID, mdb.EventCollectItemSaved, mdb.EventLevelInfo, nil)
}

// emitCollectItemSkipped 单条源素材未入库：reason 为短标识（duplicate/
// license_excluded/no_file），失败降级时 errMsg 带错误消息、级别 warn。
func (h *Handler) emitCollectItemSkipped(ctx context.Context, taskID, sourceID, reason, errMsg string) {
	level := mdb.EventLevelInfo
	detail := mdb.EventDetail{Reason: reason}
	if errMsg != "" {
		detail.Error = errMsg
		level = mdb.EventLevelWarn
	}
	h.emitCollect(ctx, taskID, sourceID, mdb.EventCollectItemSkipped, level, &detail)
}

// emitCollectTaskFailed 采集任务失败（错误消息，emit 内截断）。
func (h *Handler) emitCollectTaskFailed(ctx context.Context, taskID, errMsg string) {
	h.emitCollect(ctx, taskID, "", mdb.EventCollectTaskFailed, mdb.EventLevelError, &mdb.EventDetail{Error: errMsg})
}

// emitArchiveSucceeded 源文件归档成功（体积与耗时，spec §5 白名单内的摘要）。
func (h *Handler) emitArchiveSucceeded(ctx context.Context, sourceID string, bytes int64, took time.Duration) {
	h.emitArchive(ctx, sourceID, mdb.EventArchiveSourceSucceeded, mdb.EventLevelInfo, &mdb.EventDetail{
		Bytes:      bytes,
		DurationMs: took.Milliseconds(),
	})
}

// emitArchiveFailed 源文件归档失败（error 级，错误消息经 emit 截断）。
func (h *Handler) emitArchiveFailed(ctx context.Context, sourceID string, cause error) {
	h.emitArchive(ctx, sourceID, mdb.EventArchiveSourceFailed, mdb.EventLevelError, &mdb.EventDetail{
		Error: cause.Error(),
	})
}

// emitLineage 谱系事件通用入口（#117 改造/初筛/终审阶段共用）：四级锚点
// （task/source/asset/attempt）按需携带——任务级事件只带 task_id，条目级事件
// 带 source_id(+attempt)，变体级事件再带 asset_id。
func (h *Handler) emitLineage(ctx context.Context, stage, taskID, sourceID, assetID string, attempt int32, event, level string, detail *mdb.EventDetail) {
	evt := mdb.MaterialEvent{
		TaskID:  taskID,
		Attempt: attempt,
		Stage:   stage,
		Event:   event,
		Level:   level,
	}
	if sourceID != "" {
		evt.SourceID = sourceID
	}
	if assetID != "" {
		evt.AssetID = assetID
	}
	if detail != nil {
		evt.Detail = *detail
	}
	h.emit(ctx, &evt)
}

// emitRefineTaskStarted 改造任务开始（参数摘要：媒体类型/方式/生成 profile）。
func (h *Handler) emitRefineTaskStarted(ctx context.Context, task mdb.RefineTask) {
	h.emitLineage(ctx, mdb.EventStageRefine, task.Id_, "", "", 0, mdb.EventRefineTaskStarted, mdb.EventLevelInfo, &mdb.EventDetail{
		MediaType: task.MediaType,
		Mode:      task.Mode,
		Profile:   task.GenerateProfile,
	})
}

// emitRefineTaskFinished 改造任务结束：成功 info，失败 error 带错误消息
// （成功/失败同一事件码，级别与错误消息区分，spec §5）。
func (h *Handler) emitRefineTaskFinished(ctx context.Context, taskID, errMsg string) {
	level := mdb.EventLevelInfo
	detail := mdb.EventDetail{}
	if errMsg != "" {
		detail.Error = errMsg
		level = mdb.EventLevelError
	}
	h.emitLineage(ctx, mdb.EventStageRefine, taskID, "", "", 0, mdb.EventRefineTaskFinished, level, &detail)
}

// emitCaptionStarted 特征描述开始（caption profile 名随 detail，供对照）。
func (h *Handler) emitCaptionStarted(ctx context.Context, task mdb.RefineTask, sourceID string, attempt int32) {
	h.emitLineage(ctx, mdb.EventStageCaption, task.Id_, sourceID, "", attempt, mdb.EventCaptionStarted, mdb.EventLevelInfo, &mdb.EventDetail{
		MediaType: task.MediaType,
		Profile:   task.CaptionProfile,
	})
}

// emitCaptionSucceeded 特征描述完成。
func (h *Handler) emitCaptionSucceeded(ctx context.Context, task mdb.RefineTask, sourceID string, attempt int32) {
	h.emitLineage(ctx, mdb.EventStageCaption, task.Id_, sourceID, "", attempt, mdb.EventCaptionSucceeded, mdb.EventLevelInfo, nil)
}

// emitCaptionFailed 特征描述失败（error 级，错误消息经 emit 截断）。
func (h *Handler) emitCaptionFailed(ctx context.Context, task mdb.RefineTask, sourceID string, attempt int32, cause error) {
	h.emitLineage(ctx, mdb.EventStageCaption, task.Id_, sourceID, "", attempt, mdb.EventCaptionFailed, mdb.EventLevelError, &mdb.EventDetail{
		Error: cause.Error(),
	})
}

// emitRefineAttemptStarted 改造尝试开始（model 为生成端模型名，参数摘要）。
func (h *Handler) emitRefineAttemptStarted(ctx context.Context, task mdb.RefineTask, sourceID string, attempt int32, model string) {
	h.emitLineage(ctx, mdb.EventStageRefine, task.Id_, sourceID, "", attempt, mdb.EventRefineAttemptStarted, mdb.EventLevelInfo, &mdb.EventDetail{
		Profile: task.GenerateProfile,
		Model:   model,
	})
}

// emitRefineAttemptFailed 改造尝试失败（error 级；错误消息经 emit 截断）。
func (h *Handler) emitRefineAttemptFailed(ctx context.Context, taskID, sourceID string, attempt int32, cause error) {
	h.emitLineage(ctx, mdb.EventStageRefine, taskID, sourceID, "", attempt, mdb.EventRefineAttemptFailed, mdb.EventLevelError, &mdb.EventDetail{
		Error: cause.Error(),
	})
}

// emitRefineVariantGenerated 变体生成并入库（asset_id 锚点 + seed/variantNo/
// model 摘要，ADR-0003 参数可追溯）。
func (h *Handler) emitRefineVariantGenerated(ctx context.Context, task mdb.RefineTask, sourceID, assetID string, attempt, variantNo int32, seed int64, model string) {
	h.emitLineage(ctx, mdb.EventStageRefine, task.Id_, sourceID, assetID, attempt, mdb.EventRefineVariantGenerated, mdb.EventLevelInfo, &mdb.EventDetail{
		VariantNo: variantNo,
		Seed:      seed,
		Model:     model,
		Profile:   task.GenerateProfile,
	})
}

// emitRefineVariantFailed 变体生成失败（error 级，变体未入库故无 asset_id）。
func (h *Handler) emitRefineVariantFailed(ctx context.Context, taskID, sourceID string, attempt, variantNo int32, cause error) {
	h.emitLineage(ctx, mdb.EventStageRefine, taskID, sourceID, "", attempt, mdb.EventRefineVariantFailed, mdb.EventLevelError, &mdb.EventDetail{
		VariantNo: variantNo,
		Error:     cause.Error(),
	})
}

// emitScreenVariantResult 变体初筛结果（spec §5：分数/规则命中/淘汰原因）：
// 过筛 info，被淘汰 warn；rule 为本地规则命中短标识（无本地规则层为空）。
func (h *Handler) emitScreenVariantResult(ctx context.Context, taskID, sourceID, assetID string, attempt, variantNo int32, score float64, rule, rejectReason string) {
	level := mdb.EventLevelInfo
	if rejectReason != "" {
		level = mdb.EventLevelWarn
	}
	h.emitLineage(ctx, mdb.EventStageScreen, taskID, sourceID, assetID, attempt, mdb.EventScreenVariantResult, level, &mdb.EventDetail{
		VariantNo:    variantNo,
		Score:        score,
		Rule:         rule,
		RejectReason: rejectReason,
	})
}

// emitReviewDecision 终审裁决（spec §5/§6，票 #120）：决策值 + 审核人（管理端
// JWT username）+ note 摘要（入库前 Sanitize 截断）。asset 为裁决后的变体记录，
// 锚点取自其 source/task/attempt。
func (h *Handler) emitReviewDecision(ctx context.Context, asset *mdb.Asset, decision, reviewer, note string) {
	h.emitLineage(ctx, mdb.EventStageReview, asset.TaskID, asset.SourceID, asset.Id_, asset.Attempt, mdb.EventReviewDecision, mdb.EventLevelInfo, &mdb.EventDetail{
		Decision: decision,
		Reviewer: reviewer,
		Note:     note,
	})
}

// ListMaterialEvents 流程事件查询（spec §5）：按谱系锚点（sourceID/taskID/
// assetID，至少一个）过滤，多锚点之间为 OR（同一素材的谱系事件分散在
// source/task/asset 三个维度——任务级事件只带 task_id，条目级事件带
// source_id——详情页按谱系聚合需一次取全）；taskID 可重复传（#117：采集
// 任务与历次改造任务一并纳入）；stage/level/after 与锚点取值为 AND
// （level 过滤对应验收「按阶段与级别筛选」，#117）。
// after 为 RFC3339 增量游标（at > after），按 at 升序（同毫秒按 _id 即插入序）。
// limit 缺省 100、上限 200（绑定层与服务层双保险）。
// 已知边界：游标为毫秒精度，同毫秒内后写入的事件会被 $gt 排除——事件突发
// （毫秒级）远小于轮询间隔（3s），实际轮询总是整批取到，不构成增量丢失。
func (h *Handler) ListMaterialEvents(ctx context.Context, req *dto.ListMaterialEventsReq) (*dto.ListMaterialEventsRsp, error) {
	if req.SourceID == "" && len(req.TaskIDs) == 0 && req.AssetID == "" {
		return nil, errcode.InvalidArgument
	}

	// 锚点维度取 OR，其余条件（stage/after）在 OR 结果上取 AND
	anchors := bson.A{}
	if req.SourceID != "" {
		anchors = append(anchors, bson.D{{Key: "source_id", Value: req.SourceID}})
	}
	for _, taskID := range req.TaskIDs {
		if taskID != "" {
			anchors = append(anchors, bson.D{{Key: "task_id", Value: taskID}})
		}
	}
	if req.AssetID != "" {
		anchors = append(anchors, bson.D{{Key: "asset_id", Value: req.AssetID}})
	}
	filter := bson.D{{Key: "$or", Value: anchors}}
	if req.Stage != "" {
		filter = append(filter, bson.E{Key: "stage", Value: req.Stage})
	}
	if req.Level != "" {
		filter = append(filter, bson.E{Key: "level", Value: req.Level})
	}
	if req.After != "" {
		after, err := time.Parse(time.RFC3339, req.After)
		if err != nil {
			return nil, errcode.InvalidArgument
		}
		filter = append(filter, bson.E{Key: "at", Value: bson.D{{Key: "$gt", Value: after}}})
	}

	limit := int64(req.Limit)
	if limit <= 0 {
		limit = defaultEventsLimit
	}
	if limit > maxEventsLimit {
		limit = maxEventsLimit
	}
	opts := options.Find().
		SetSort(bson.D{{Key: "at", Value: 1}, {Key: "_id", Value: 1}}).
		SetSkip(req.Offset).
		SetLimit(limit)

	cur, err := h.events.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("find material events failed with %w", err)
	}
	defer cur.Close(ctx)
	var events []mdb.MaterialEvent
	if err := cur.All(ctx, &events); err != nil {
		return nil, fmt.Errorf("decode material events failed with %w", err)
	}
	rsp := &dto.ListMaterialEventsRsp{Events: make([]dto.MaterialEventRsp, 0, len(events))}
	for i := range events {
		rsp.Events = append(rsp.Events, materialEventToRsp(&events[i]))
	}
	return rsp, nil
}

// materialEventToRsp 事件文档 → 响应 DTO（detail 白名单字段逐项拷贝）。
func materialEventToRsp(e *mdb.MaterialEvent) dto.MaterialEventRsp {
	return dto.MaterialEventRsp{
		ID:       e.Id_,
		SourceID: e.SourceID,
		TaskID:   e.TaskID,
		AssetID:  e.AssetID,
		Attempt:  e.Attempt,
		Stage:    e.Stage,
		Event:    e.Event,
		Level:    e.Level,
		At:       e.At,
		Detail: dto.MaterialEventDetail{
			Keyword:      e.Detail.Keyword,
			Pages:        e.Detail.Pages,
			Page:         e.Detail.Page,
			Found:        e.Detail.Found,
			Saved:        e.Detail.Saved,
			MediaType:    e.Detail.MediaType,
			Source:       e.Detail.Source,
			Bytes:        e.Detail.Bytes,
			DurationMs:   e.Detail.DurationMs,
			Mode:         e.Detail.Mode,
			Profile:      e.Detail.Profile,
			Model:        e.Detail.Model,
			VariantNo:    e.Detail.VariantNo,
			Seed:         e.Detail.Seed,
			Score:        e.Detail.Score,
			Rule:         e.Detail.Rule,
			RejectReason: e.Detail.RejectReason,
			Decision:     e.Detail.Decision,
			Reviewer:     e.Detail.Reviewer,
			Note:         e.Detail.Note,
			Reason:       e.Detail.Reason,
			Error:        e.Detail.Error,
		},
	}
}

// emitExport 导出事件（spec §5 export 阶段，票 #118）：导出是跨源操作，按涉及
// 的源素材各落一条（source_id 锚定，详情页时间线可见；一次导出涉及 N 个源即
// N 条，事件量以导出条数上限为界）。失败以 error 级携带错误消息。
func (h *Handler) emitExport(ctx context.Context, sourceID, event, level string, detail *mdb.EventDetail) {
	evt := mdb.MaterialEvent{
		SourceID: sourceID,
		Stage:    mdb.EventStageExport,
		Event:    event,
		Level:    level,
	}
	if detail != nil {
		evt.Detail = *detail
	}
	h.emit(ctx, &evt)
}

// emitExportPerSource 对导出涉及的每个源素材落一条导出事件。
func (h *Handler) emitExportPerSource(ctx context.Context, sourceIDs []string, event, level string, detail *mdb.EventDetail) {
	for _, sourceID := range sourceIDs {
		h.emitExport(ctx, sourceID, event, level, detail)
	}
}
