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

// ListMaterialEvents 流程事件查询（spec §5）：按谱系锚点（sourceID/taskID/
// assetID，至少一个）过滤，stage 可选，after 为 RFC3339 增量游标（at > after），
// 按 at 升序（同毫秒按 _id 即插入序）。limit 缺省 100、上限 200（绑定层与服务层双保险）。
func (h *Handler) ListMaterialEvents(ctx context.Context, req *dto.ListMaterialEventsReq) (*dto.ListMaterialEventsRsp, error) {
	if req.SourceID == "" && req.TaskID == "" && req.AssetID == "" {
		return nil, errcode.InvalidArgument
	}

	filter := bson.D{}
	if req.SourceID != "" {
		filter = append(filter, bson.E{Key: "source_id", Value: req.SourceID})
	}
	if req.TaskID != "" {
		filter = append(filter, bson.E{Key: "task_id", Value: req.TaskID})
	}
	if req.AssetID != "" {
		filter = append(filter, bson.E{Key: "asset_id", Value: req.AssetID})
	}
	if req.Stage != "" {
		filter = append(filter, bson.E{Key: "stage", Value: req.Stage})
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
			Keyword:    e.Detail.Keyword,
			Pages:      e.Detail.Pages,
			Page:       e.Detail.Page,
			Found:      e.Detail.Found,
			Saved:      e.Detail.Saved,
			MediaType:  e.Detail.MediaType,
			Source:     e.Detail.Source,
			Bytes:      e.Detail.Bytes,
			DurationMs: e.Detail.DurationMs,
			Reason:     e.Detail.Reason,
			Error:      e.Detail.Error,
		},
	}
}
