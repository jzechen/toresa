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
	"regexp"
	"strings"
	"time"

	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/jzechen/toresa/pkg/manager/storage"
	"github.com/jzechen/toresa/pkg/manager/utils/errcode"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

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
	var assets []mdb.Asset
	if err := cur.All(ctx, &assets); err != nil {
		return nil, fmt.Errorf("decode assets failed with %w", err)
	}

	sources, err := h.loadSources(ctx, assets)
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
			Score:     &a.Score,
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

// DecideAsset 终审裁决：仅"待审"素材可裁决，通过 → 上架，淘汰 → 淘汰
// （保留记录，不对外可见）。重复裁决或对已裁决素材再裁决报冲突。
// 审计三件套随决策写入（票 #120，spec material-lineage §6）：审核人（管理端
// JWT username，路由层注入）、裁决时间、可空理由——note 不传 = 无理由，
// 审核人与时间照常记录（空理由兼容旧调用）。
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

	// 条件更新保证状态机：只有待审素材会流转（审计字段与状态同笔原子写入）
	note := strings.TrimSpace(req.Note)
	res, err := h.asset.UpdateOne(ctx,
		bson.D{{Key: "_id", Value: req.AssetID}, {Key: "status", Value: mdb.AssetPendingReview}},
		bson.D{{Key: "$set", Value: bson.D{
			{Key: "status", Value: status},
			{Key: "reviewed_by", Value: req.Reviewer},
			{Key: "reviewed_at", Value: time.Now().UTC()},
			{Key: "review_note", Value: note},
		}}})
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
	// 流程事件（#117，spec §5/§6：决策值；审核人/理由随 #120）：读回变体补全
	// 谱系锚点（source/task/attempt），读失败降级为仅 asset_id 锚点——裁决已
	// 生效，日志是旁路，不回滚
	var asset mdb.Asset
	if err := h.asset.FindOne(ctx, bson.D{{Key: "_id", Value: req.AssetID}}).Decode(&asset); err == nil {
		h.emitReviewDecision(ctx, &asset, req.Decision, req.Reviewer, note)
	} else {
		h.emitLineage(ctx, mdb.EventStageReview, "", "", req.AssetID, 0, mdb.EventReviewDecision, mdb.EventLevelInfo, &mdb.EventDetail{Decision: req.Decision, Reviewer: req.Reviewer, Note: note})
	}
	return &dto.NullRsp{}, nil
}

// BrowseAssets 浏览已上架素材：只返回 published 状态（淘汰/待审不可见），
// 支持 keyword（prompt/title 模糊）、mediaType、license（多值）过滤与
// createdAt/score 排序，并联出源素材的许可证与署名信息（署名义务，ADR-0001）。
func (h *Handler) BrowseAssets(ctx context.Context, req *dto.BrowseAssetsReq) (*dto.BrowseAssetsRsp, error) {
	limit := req.Limit
	if limit <= 0 {
		limit = 100
	}

	filter := bson.D{{Key: "status", Value: mdb.AssetPublished}}
	if req.MediaType != "" {
		filter = append(filter, bson.E{Key: "media_type", Value: req.MediaType})
	}

	// license 落在源素材上：先取命中的源素材 ID，再收窄素材候选
	var licensedIDs []string
	if licenses := splitCSV(req.Licenses); len(licenses) > 0 {
		ids, err := h.sourceIDsByFilter(ctx, bson.D{{Key: "license", Value: bson.D{{Key: "$in", Value: licenses}}}})
		if err != nil {
			return nil, err
		}
		licensedIDs = ids
		filter = append(filter, bson.E{
			Key:   "source_id",
			Value: bson.D{{Key: "$in", Value: licensedIDs}},
		})
	}

	// keyword 模糊匹配 prompt（变体）或 title（源素材），大小写不敏感；
	// title 命中与 license 收窄求交集，避免放宽已有的 license 约束
	if req.Keyword != "" {
		rex := primitive.Regex{Pattern: regexp.QuoteMeta(req.Keyword), Options: "i"}
		titleIDs, err := h.sourceIDsByFilter(ctx, bson.D{{Key: "title", Value: rex}})
		if err != nil {
			return nil, err
		}
		if licensedIDs != nil {
			titleIDs = intersectStrings(titleIDs, licensedIDs)
		}
		filter = append(filter, bson.E{Key: "$or", Value: bson.A{
			bson.D{{Key: "prompt", Value: rex}},
			bson.D{{Key: "source_id", Value: bson.D{{Key: "$in", Value: titleIDs}}}},
		}})
	}

	total, err := h.asset.CountDocuments(ctx, filter)
	if err != nil {
		return nil, fmt.Errorf("count published assets failed with %w", err)
	}

	// 动态排序：sortBy 已由绑定层约束为 createdAt|score（默认 createdAt），order 默认降序
	sortKey := "created_at"
	if req.SortBy == "score" {
		sortKey = "score"
	}
	direction := -1
	if req.Order == "asc" {
		direction = 1
	}
	opts := options.Find().
		SetSort(bson.D{{Key: sortKey, Value: direction}}).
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
			AssetID:           a.Id_,
			SourceID:          a.SourceID,
			MediaType:         a.MediaType,
			VariantNo:         a.VariantNo,
			Status:            a.Status,
			Profile:           a.Profile,
			Model:             a.Model,
			Prompt:            a.Prompt,
			Seed:              a.Seed,
			Score:             &a.Score,
			CreatedAt:         a.CreatedAt,
			Caption:           sm.Caption,
			License:           sm.License,
			LicenseVersion:    sm.LicenseVersion,
			LicenseURL:        sm.LicenseURL,
			Creator:           sm.Creator,
			CreatorURL:        sm.CreatorURL,
			Attribution:       sm.Attribution,
			SourceURL:         sm.SourceURL,
			ForeignLandingURL: sm.ForeignLandingURL,
		})
	}
	return rsp, nil
}

// sourceIDsByFilter 按条件取源素材 ID 列表（keyword/license 过滤先落在源素材上）。
func (h *Handler) sourceIDsByFilter(ctx context.Context, filter bson.D) ([]string, error) {
	cur, err := h.source.Find(ctx, filter, options.Find().SetProjection(bson.D{{Key: "_id", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find source materials failed with %w", err)
	}
	defer cur.Close(ctx)

	ids := []string{}
	for cur.Next(ctx) {
		var row struct {
			Id_ string `bson:"_id"`
		}
		if err := cur.Decode(&row); err != nil {
			return nil, fmt.Errorf("decode source material id failed with %w", err)
		}
		ids = append(ids, row.Id_)
	}
	if err := cur.Err(); err != nil {
		return nil, fmt.Errorf("iterate source materials failed with %w", err)
	}
	return ids, nil
}

// splitCSV 拆分逗号分隔的多值查询参数，去除空白与空项。
func splitCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	values := make([]string, 0, len(parts))
	for _, p := range parts {
		if v := strings.TrimSpace(p); v != "" {
			values = append(values, v)
		}
	}
	return values
}

// intersectStrings 求两个已收集列表的交集（保持 a 的顺序）。
func intersectStrings(a, b []string) []string {
	set := make(map[string]bool, len(b))
	for _, v := range b {
		set[v] = true
	}
	out := make([]string, 0, len(a))
	for _, v := range a {
		if set[v] {
			out = append(out, v)
		}
	}
	return out
}

// GetAssetFile 读取素材文件本体（详情页/审核页预览，支持 Range）。
// 待审、已上架、已淘汰与已被取代素材均可预览（票 #113：谱系页要展示已淘汰
// 变体；票 #115：被取代的旧尝试变体留史可切换预览——ADR-0013「预览不再以
// 已上架为前置条件」）；下载端点维持仅已上架门槛。
func (h *Handler) GetAssetFile(ctx context.Context, req *dto.GetAssetFileReq) (*dto.AssetFileRsp, error) {
	asset, err := h.getAsset(ctx, req.AssetID)
	if err != nil {
		return nil, err
	}
	switch asset.Status {
	case mdb.AssetPendingReview, mdb.AssetPublished, mdb.AssetRejected, mdb.AssetSuperseded:
		return h.readAssetFile(ctx, asset, req.Range)
	}
	return nil, errcode.NotFound
}

// GetAssetSnapshot 读取 3D 变体快照（#75 生成工作流顺带产出的预览帧）。
// 票 #113 起快照对外开放：3D 变体经 model-viewer 交互加载，加载失败时以此
// 回退。未产快照（snapshot_key 为空）、素材不存在或快照对象缺失均按 404。
func (h *Handler) GetAssetSnapshot(ctx context.Context, req *dto.AssetURIReq) (*dto.AssetFileRsp, error) {
	asset, err := h.getAsset(ctx, req.AssetID)
	if err != nil {
		return nil, err
	}
	if asset.SnapshotKey == "" {
		return nil, errcode.NotFound // 非 3D 变体或工作流未产出快照
	}
	if h.store == nil {
		return nil, errcode.ServerErr
	}
	data, err := h.store.Get(ctx, asset.SnapshotKey)
	if err != nil {
		if storage.IsNoSuchKey(err) {
			return nil, errcode.NotFound // 快照对象缺失按 404 处理，而非服务器错误
		}
		return nil, fmt.Errorf("get object %s failed with %w", asset.SnapshotKey, err)
	}
	return &dto.AssetFileRsp{Data: data, ContentType: fileContentType(asset.SnapshotKey), TotalSize: int64(len(data))}, nil
}

// DownloadAsset 下载已上架素材：返回文件本体与源素材的许可证/署名元数据
// （由 HTTP 层写入响应头，履行署名义务，ADR-0001）。
// 待审素材尚未上架，淘汰素材保留记录但不对外可见，均不可下载。
func (h *Handler) DownloadAsset(ctx context.Context, req *dto.AssetURIReq) (*dto.DownloadAssetRsp, error) {
	asset, err := h.getAsset(ctx, req.AssetID)
	if err != nil {
		return nil, err
	}
	if asset.Status != mdb.AssetPublished {
		return nil, errcode.NotFound
	}

	file, err := h.readAssetFile(ctx, asset, "")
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

// readAssetFile 从对象存储读素材文件；rangeHeader 非空时解析单段 Range，
// 命中合法范围则先 Stat 取总长、再按偏移/长度 GetRange（不读整个大对象），
// 非法或不可满足的范围回退整文件 200。
func (h *Handler) readAssetFile(ctx context.Context, asset *mdb.Asset, rangeHeader string) (*dto.AssetFileRsp, error) {
	if h.store == nil {
		return nil, errcode.ServerErr
	}
	contentType := fileContentType(asset.StorageKey)
	if rangeHeader != "" {
		size, err := h.store.Stat(ctx, asset.StorageKey)
		if err != nil {
			if storage.IsNoSuchKey(err) {
				return nil, errcode.NotFound // 对象缺失按 404 处理，而非服务器错误
			}
			return nil, fmt.Errorf("stat object %s failed with %w", asset.StorageKey, err)
		}
		if br, ok := storage.ParseRange(rangeHeader, size); ok {
			data, err := h.store.GetRange(ctx, asset.StorageKey, br.Start, br.Length)
			if err != nil {
				if storage.IsNoSuchKey(err) {
					return nil, errcode.NotFound
				}
				return nil, fmt.Errorf("get object %s range %d-%d failed with %w", asset.StorageKey, br.Start, br.End(), err)
			}
			return &dto.AssetFileRsp{
				Data:        data,
				ContentType: contentType,
				TotalSize:   size,
				Start:       br.Start,
				Partial:     true,
			}, nil
		}
	}
	data, err := h.store.Get(ctx, asset.StorageKey)
	if err != nil {
		if storage.IsNoSuchKey(err) {
			return nil, errcode.NotFound // 对象缺失按 404 处理，而非服务器错误
		}
		return nil, fmt.Errorf("get object %s failed with %w", asset.StorageKey, err)
	}
	return &dto.AssetFileRsp{Data: data, ContentType: contentType, TotalSize: int64(len(data))}, nil
}

// fileContentType 按对象 key 扩展名给出 Content-Type。音频扩展名（#81）：
// 音频变体（wav/mp3/ogg/flac）须带 audio/* 才能在终审界面内联试听；视频
// 扩展名（#74）：视频变体（mp4/webm）须带 video/* 才能在终审界面内联回放。
// 模型只认 .glb（model/gltf-binary）——初筛 ParseGLB 仅解析 glTF 二进制
// 容器，.gltf 不入库。
func fileContentType(key string) string {
	switch {
	case strings.HasSuffix(key, ".png"):
		return "image/png"
	case strings.HasSuffix(key, ".jpg"), strings.HasSuffix(key, ".jpeg"):
		return "image/jpeg"
	case strings.HasSuffix(key, ".webp"):
		return "image/webp"
	case strings.HasSuffix(key, ".wav"):
		return "audio/wav"
	case strings.HasSuffix(key, ".mp3"):
		return "audio/mpeg"
	case strings.HasSuffix(key, ".ogg"):
		return "audio/ogg"
	case strings.HasSuffix(key, ".flac"):
		return "audio/flac"
	case strings.HasSuffix(key, ".glb"):
		return "model/gltf-binary"
	case strings.HasSuffix(key, ".mp4"):
		return "video/mp4"
	case strings.HasSuffix(key, ".webm"):
		return "video/webm"
	case strings.HasSuffix(key, ".mov"):
		return "video/quicktime"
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
