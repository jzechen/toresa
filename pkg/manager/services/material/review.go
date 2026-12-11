/**
 * @Time: 2026/12/11 20:00
 * @Author: jzechen
 * @File: review.go
 * @Software: GoLand toresa
 */

package material

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/jzechen/toresa/pkg/manager/utils/errcode"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// assetWithScore 在 Asset 之上容忍可选的初筛评分字段
//（初筛票提供 score 时存在；缺省为空，审核页不渲染评分行）。
type assetWithScore struct {
	mdb.Asset `bson:",inline"`
	Score     *float64 `bson:"score,omitempty"`
}

// ListReviewQueue 审核队列：待审素材与其源素材、Caption、生成参数对照。
func (h *Handler) ListReviewQueue(ctx context.Context, req *dto.GetReviewQueueReq) (*dto.ReviewQueueRsp, error) {
	limit := req.Limit
	if limit <= 0 {
		limit = 100
	}

	filter := bson.D{{Key: "status", Value: mdb.AssetPendingReview}}
	total, err := h.asset.CountDocuments(ctx, filter)
	if err != nil {
		return nil, fmt.Errorf("count pending assets failed with %w", err)
	}

	opts := options.Find().
		SetSort(bson.D{{Key: "created_at", Value: 1}}).
		SetLimit(int64(limit))
	cur, err := h.asset.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("find pending assets failed with %w", err)
	}
	var assets []assetWithScore
	if err := cur.All(ctx, &assets); err != nil {
		return nil, fmt.Errorf("decode assets failed with %w", err)
	}

	sources, err := h.loadSources(ctx, stripScores(assets))
	if err != nil {
		return nil, err
	}

	rsp := &dto.ReviewQueueRsp{Total: int32(total), Items: make([]dto.ReviewItemRsp, 0, len(assets))}
	for _, a := range assets {
		sm := sources[a.SourceID]
		rsp.Items = append(rsp.Items, dto.ReviewItemRsp{
			AssetID:   a.Id_,
			SourceID:  a.SourceID,
			VariantNo: a.VariantNo,
			MediaType: a.MediaType,
			Status:    a.Status,
			Profile:   a.Profile,
			Model:     a.Model,
			Prompt:    a.Prompt,
			Seed:      a.Seed,
			Score:     a.Score,
			CreatedAt: a.CreatedAt,

			Caption:           sm.Caption,
			SourceTitle:       sm.Title,
			SourceURL:         sm.SourceURL,
			SourceCreator:     sm.Creator,
			SourceLicense:     sm.License,
			Attribution:       sm.Attribution,
			ForeignLandingURL: sm.ForeignLandingURL,
		})
	}
	return rsp, nil
}

// stripScores 把带评分的素材列表降为普通素材列表（供 loadSources 取源素材）。
func stripScores(assets []assetWithScore) []mdb.Asset {
	out := make([]mdb.Asset, 0, len(assets))
	for _, a := range assets {
		out = append(out, a.Asset)
	}
	return out
}

// DecideAsset 终审裁决：仅"待审"素材可裁决，通过 → 上架，淘汰 → 淘汰
//（保留记录，不对外可见）。重复裁决或对已裁决素材再裁决报冲突。
func (h *Handler) DecideAsset(ctx context.Context, req *dto.DecideAssetReq) (*dto.NullRsp, error) {
	status := ""
	switch req.Decision {
	case mdb.ReviewDecisionPublish:
		status = mdb.AssetPublished
	case mdb.ReviewDecisionReject:
		status = mdb.AssetRejected
	default:
		return nil, errcode.InvalidArgument
	}

	// 条件更新保证状态机：只有待审素材会流转
	res, err := h.asset.UpdateOne(ctx,
		bson.D{{Key: "_id", Value: req.AssetID}, {Key: "status", Value: mdb.AssetPendingReview}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "status", Value: status}}}})
	if err != nil {
		return nil, fmt.Errorf("decide asset failed with %w", err)
	}
	if res.MatchedCount == 0 {
		// 区分"不存在"与"不在待审"：已裁决的再裁决视为冲突
		var asset mdb.Asset
		err := h.asset.FindOne(ctx, bson.D{{Key: "_id", Value: req.AssetID}}).Decode(&asset)
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, errcode.NotFound
		}
		if err != nil {
			return nil, fmt.Errorf("find asset failed with %w", err)
		}
		return nil, errcode.Conflict
	}
	return &dto.NullRsp{}, nil
}

// BrowseAssets 浏览已上架素材：只返回 published 状态（淘汰/待审不可见），
// 并联出源素材的许可证与署名信息（署名义务，ADR-0001）。
func (h *Handler) BrowseAssets(ctx context.Context, req *dto.BrowseAssetsReq) (*dto.BrowseAssetsRsp, error) {
	limit := req.Limit
	if limit <= 0 {
		limit = 100
	}

	filter := bson.D{{Key: "status", Value: mdb.AssetPublished}}
	total, err := h.asset.CountDocuments(ctx, filter)
	if err != nil {
		return nil, fmt.Errorf("count published assets failed with %w", err)
	}

	opts := options.Find().
		SetSort(bson.D{{Key: "created_at", Value: -1}}).
		SetSkip(req.Offset).
		SetLimit(int64(limit))
	cur, err := h.asset.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("find published assets failed with %w", err)
	}
	var assets []mdb.Asset
	if err := cur.All(ctx, &assets); err != nil {
		return nil, fmt.Errorf("decode assets failed with %w", err)
	}

	// 一次性取出涉及的源素材，做许可证/署名对照
	sources, err := h.loadSources(ctx, assets)
	if err != nil {
		return nil, err
	}

	rsp := &dto.BrowseAssetsRsp{Total: total, Assets: make([]dto.PublishedAssetRsp, 0, len(assets))}
	for _, a := range assets {
		sm := sources[a.SourceID]
		rsp.Assets = append(rsp.Assets, dto.PublishedAssetRsp{
			AssetID:    a.Id_,
			SourceID:   a.SourceID,
			MediaType:  a.MediaType,
			VariantNo:  a.VariantNo,
			Status:     a.Status,
			Profile:    a.Profile,
			Model:      a.Model,
			Prompt:     a.Prompt,
			Seed:       a.Seed,
			CreatedAt:  a.CreatedAt,
			License:    sm.License,
			LicenseVersion: sm.LicenseVersion,
			LicenseURL: sm.LicenseURL,
			Creator:    sm.Creator,
			CreatorURL: sm.CreatorURL,
			Attribution: sm.Attribution,
			SourceURL:  sm.SourceURL,
			ForeignLandingURL: sm.ForeignLandingURL,
		})
	}
	return rsp, nil
}

// GetAssetFile 读取素材文件本体（审核页预览）。
func (h *Handler) GetAssetFile(ctx context.Context, req *dto.GetAssetFileReq) (*dto.AssetFileRsp, error) {
	asset, err := h.getAsset(ctx, req.AssetID)
	if err != nil {
		return nil, err
	}
	return h.readAssetFile(ctx, asset)
}

// DownloadAsset 下载已上架素材：返回文件本体与源素材的许可证/署名元数据
//（由 HTTP 层写入响应头，履行署名义务，ADR-0001）。
// 待审素材尚未上架，淘汰素材保留记录但不对外可见，均不可下载。
func (h *Handler) DownloadAsset(ctx context.Context, req *dto.GetAssetFileReq) (*dto.DownloadAssetRsp, error) {
	asset, err := h.getAsset(ctx, req.AssetID)
	if err != nil {
		return nil, err
	}
	if asset.Status != mdb.AssetPublished {
		return nil, errcode.NotFound
	}

	file, err := h.readAssetFile(ctx, asset)
	if err != nil {
		return nil, err
	}

	var sm mdb.SourceMaterial
	err = h.source.FindOne(ctx, bson.D{{Key: "_id", Value: asset.SourceID}}).Decode(&sm)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, errcode.NotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find source material failed with %w", err)
	}

	return &dto.DownloadAssetRsp{
		AssetFileRsp:   *file,
		FileName:       asset.Id_ + fileExtension(asset.StorageKey),
		SourceURL:      sm.SourceURL,
		Creator:        sm.Creator,
		CreatorURL:     sm.CreatorURL,
		License:        sm.License,
		LicenseVersion: sm.LicenseVersion,
		LicenseURL:     sm.LicenseURL,
		Attribution:    sm.Attribution,
	}, nil
}

// getAsset 按 ID 取素材，不存在返回 NotFound。
func (h *Handler) getAsset(ctx context.Context, assetID string) (*mdb.Asset, error) {
	var asset mdb.Asset
	err := h.asset.FindOne(ctx, bson.D{{Key: "_id", Value: assetID}}).Decode(&asset)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, errcode.NotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find asset failed with %w", err)
	}
	return &asset, nil
}

// readAssetFile 从对象存储读素材文件。
func (h *Handler) readAssetFile(ctx context.Context, asset *mdb.Asset) (*dto.AssetFileRsp, error) {
	if h.store == nil {
		return nil, errcode.ServerErr
	}
	data, err := h.store.Get(ctx, asset.StorageKey)
	if err != nil {
		return nil, fmt.Errorf("get object %s failed with %w", asset.StorageKey, err)
	}
	return &dto.AssetFileRsp{Data: data, ContentType: fileContentType(asset.StorageKey)}, nil
}

// fileContentType 按对象 key 扩展名给出 Content-Type。
func fileContentType(key string) string {
	switch {
	case strings.HasSuffix(key, ".png"):
		return "image/png"
	case strings.HasSuffix(key, ".jpg"), strings.HasSuffix(key, ".jpeg"):
		return "image/jpeg"
	case strings.HasSuffix(key, ".webp"):
		return "image/webp"
	default:
		return "application/octet-stream"
	}
}

// fileExtension 取对象 key 的扩展名（含点）。
func fileExtension(key string) string {
	if i := strings.LastIndexByte(key, '.'); i >= 0 {
		return key[i:]
	}
	return ""
}

// loadSources 按素材的所属源素材批量取源素材，返回 id → 源素材。
func (h *Handler) loadSources(ctx context.Context, assets []mdb.Asset) (map[string]mdb.SourceMaterial, error) {
	ids := make([]string, 0, len(assets))
	for _, a := range assets {
		ids = append(ids, a.SourceID)
	}
	sources := make(map[string]mdb.SourceMaterial, len(ids))
	if len(ids) == 0 {
		return sources, nil
	}
	cur, err := h.source.Find(ctx, bson.D{{Key: "_id", Value: bson.D{{Key: "$in", Value: ids}}}})
	if err != nil {
		return nil, fmt.Errorf("find source materials failed with %w", err)
	}
	var sms []mdb.SourceMaterial
	if err := cur.All(ctx, &sms); err != nil {
		return nil, fmt.Errorf("decode source materials failed with %w", err)
	}
	for _, sm := range sms {
		sources[sm.Id_] = sm
	}
	return sources, nil
}
