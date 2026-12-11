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

	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/jzechen/toresa/pkg/manager/utils/errcode"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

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
