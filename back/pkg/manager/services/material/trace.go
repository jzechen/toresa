/**
 * @Time: 2026/12/11 21:30
 * @Author: jzechen
 * @File: trace.go
 * @Software: GoLand toresa
 */

package material

import (
	"context"
	"errors"
	"fmt"

	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/jzechen/toresa/pkg/manager/utils/errcode"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// GetMaterialTrace 源素材全过程详情聚合（spec §7.4）：一次请求返回
// 源素材本体、其采集任务、涉及该源素材的全部改造任务（含失败与重试，
// 按创建时间升序）与全部变体（含被拒，不含感知指纹字段）。
// 采集任务缺失（历史数据等）不视为错误，collect 返回 null。
func (h *Handler) GetMaterialTrace(ctx context.Context, req *dto.GetMaterialTraceReq) (*dto.MaterialTraceRsp, error) {
	var sm mdb.SourceMaterial
	err := h.source.FindOne(ctx, bson.D{{Key: "_id", Value: req.SourceID}}).Decode(&sm)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, errcode.NotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find source material failed with %w", err)
	}

	collect, err := h.traceCollectTask(ctx, sm.TaskID)
	if err != nil {
		return nil, err
	}
	refinements, err := h.traceRefinements(ctx, sm.Id_)
	if err != nil {
		return nil, err
	}
	attempts, err := h.traceAttempts(ctx, sm.Id_)
	if err != nil {
		return nil, err
	}
	assets, err := h.traceAssets(ctx, sm.Id_)
	if err != nil {
		return nil, err
	}

	return &dto.MaterialTraceRsp{
		Source: &dto.SourceMaterialRsp{ // 与 GetSourceMaterial 相同的投影
			SourceID:          sm.Id_,
			MediaType:         sm.MediaType,
			Duration:          sm.Duration,
			Filetype:          sm.Filetype,
			Title:             sm.Title,
			SourceURL:         sm.SourceURL,
			ForeignLandingURL: sm.ForeignLandingURL,
			License:           sm.License,
			LicenseVersion:    sm.LicenseVersion,
			LicenseURL:        sm.LicenseURL,
			Creator:           sm.Creator,
			CreatorURL:        sm.CreatorURL,
			Attribution:       sm.Attribution,
			Caption:           sm.Caption,
			Status:            sm.Status,
			RefineError:       sm.RefineError,
			CollectedAt:       sm.CollectedAt,
		},
		Collect:     collect,
		Refinements: refinements,
		Attempts:    attempts,
		Assets:      assets,
	}, nil
}

// traceCollectTask 反查源素材的采集任务；任务不存在时返回 nil（spec：null）。
func (h *Handler) traceCollectTask(ctx context.Context, taskID string) (*dto.CollectTaskRsp, error) {
	if taskID == "" {
		return nil, nil
	}
	var task mdb.CollectTask
	err := h.task.FindOne(ctx, bson.D{{Key: "_id", Value: taskID}}).Decode(&task)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find collect task failed with %w", err)
	}
	return &dto.CollectTaskRsp{
		TaskID:     task.Id_,
		Status:     task.Status,
		Keyword:    task.Keyword,
		Pages:      task.Pages,
		DonePages:  task.DonePages,
		FoundCount: task.FoundCount,
		SavedCount: task.SavedCount,
		Licenses:   task.Licenses,
		Error:      task.Error,
	}, nil
}

// traceRefinements 涉及该源素材的改造任务列表（source_ids 数组查询，
// 多键索引覆盖），按创建时间升序：失败的任务在前，重试在后。
func (h *Handler) traceRefinements(ctx context.Context, sourceID string) ([]dto.RefinementRsp, error) {
	opts := options.Find().SetSort(bson.D{{Key: "created_at", Value: 1}})
	cur, err := h.refine.Find(ctx, bson.D{{Key: "source_ids", Value: sourceID}}, opts)
	if err != nil {
		return nil, fmt.Errorf("find refine tasks failed with %w", err)
	}
	var tasks []mdb.RefineTask
	if err := cur.All(ctx, &tasks); err != nil {
		return nil, fmt.Errorf("decode refine tasks failed with %w", err)
	}
	rsp := make([]dto.RefinementRsp, 0, len(tasks))
	for i := range tasks {
		rsp = append(rsp, *refinementToRsp(&tasks[i]))
	}
	return rsp, nil
}

// traceAttempts 该源素材的改造尝试（票 #115，spec §3.1）：按开始时间倒序
//（最新尝试在前，界面默认展示最新）。无尝试文档的存量源素材返回空列表。
func (h *Handler) traceAttempts(ctx context.Context, sourceID string) ([]dto.SourceAttemptRsp, error) {
	opts := options.Find().SetSort(bson.D{{Key: "started_at", Value: -1}, {Key: "attempt", Value: -1}})
	cur, err := h.attempt.Find(ctx, bson.D{{Key: "source_id", Value: sourceID}}, opts)
	if err != nil {
		return nil, fmt.Errorf("find source attempts failed with %w", err)
	}
	var attempts []mdb.SourceAttempt
	if err := cur.All(ctx, &attempts); err != nil {
		return nil, fmt.Errorf("decode source attempts failed with %w", err)
	}
	rsp := make([]dto.SourceAttemptRsp, 0, len(attempts))
	for i := range attempts {
		rsp = append(rsp, attemptToRsp(&attempts[i]))
	}
	return rsp, nil
}

// attemptToRsp 改造尝试 → 详情 DTO（caption/mode/profile 随条目给出，可切换对比）。
func attemptToRsp(a *mdb.SourceAttempt) dto.SourceAttemptRsp {
	return dto.SourceAttemptRsp{
		SourceID:        a.SourceID,
		Attempt:         a.Attempt,
		TaskID:          a.TaskID,
		MediaType:       a.MediaType,
		Mode:            a.Mode,
		CaptionProfile:  a.CaptionProfile,
		GenerateProfile: a.GenerateProfile,
		Model:           a.Model,
		Caption:         a.Caption,
		Status:          a.Status,
		Error:           a.Error,
		StartedAt:       a.StartedAt,
		FinishedAt:      a.FinishedAt,
	}
}

// traceAssets 该源素材的全部变体（含被拒与被取代），按 (attempt, variant_no)
// 升序。感知指纹字段（phash）不进入响应（DTO AssetRsp 不含该字段）。
func (h *Handler) traceAssets(ctx context.Context, sourceID string) ([]dto.AssetRsp, error) {
	opts := options.Find().SetSort(bson.D{{Key: "attempt", Value: 1}, {Key: "variant_no", Value: 1}})
	cur, err := h.asset.Find(ctx, bson.D{{Key: "source_id", Value: sourceID}}, opts)
	if err != nil {
		return nil, fmt.Errorf("find assets failed with %w", err)
	}
	var assets []mdb.Asset
	if err := cur.All(ctx, &assets); err != nil {
		return nil, fmt.Errorf("decode assets failed with %w", err)
	}
	rsp := make([]dto.AssetRsp, 0, len(assets))
	for i := range assets {
		rsp = append(rsp, assetToRsp(&assets[i]))
	}
	return rsp, nil
}

// assetToRsp 素材 → 变体详情 DTO（生成参数可追溯 ADR-0003；不含 phash）。
// MediaType 供前端选播放器（票 #113 全模态预览）；attempt 所属尝试（票 #115）；
// fileURL/snapshotURL 由路由层补全。
func assetToRsp(a *mdb.Asset) dto.AssetRsp {
	return dto.AssetRsp{
		AssetID:      a.Id_,
		SourceID:     a.SourceID,
		TaskID:       a.TaskID,
		VariantNo:    a.VariantNo,
		Attempt:      a.Attempt,
		MediaType:    a.MediaType,
		Status:       a.Status,
		StorageKey:   a.StorageKey,
		Profile:      a.Profile,
		Model:        a.Model,
		Prompt:       a.Prompt,
		Seed:         a.Seed,
		Score:        a.Score,
		RejectReason: a.RejectReason,
		CreatedAt:    a.CreatedAt,
	}
}
