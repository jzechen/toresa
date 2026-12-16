/**
 * @Time: 2026/12/11 21:00
 * @Author: jzechen
 * @File: source.go
 * @Software: GoLand toresa
 */

package material

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/jzechen/toresa/pkg/manager/storage"
	"github.com/jzechen/toresa/pkg/manager/utils/errcode"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"k8s.io/klog/v2"
)

// 列表缺省页大小。
const defaultSourceListLimit = 50

// ListSourceMaterials 源素材分页列表：按采集任务/状态/关键词/媒体类型筛选，
// 按采集时间排序（order=asc|desc，缺省 desc），offset/limit 分页。
// 关键词对标题与采集关键词做大小写不敏感模糊匹配。
func (h *Handler) ListSourceMaterials(ctx context.Context, req *dto.ListSourceMaterialsReq) (*dto.ListSourceMaterialsRsp, error) {
	limit := req.Limit
	if limit <= 0 {
		limit = defaultSourceListLimit
	}

	filter := bson.D{}
	if req.TaskID != "" {
		filter = append(filter, bson.E{Key: "task_id", Value: req.TaskID})
	}
	if req.Status != "" {
		filter = append(filter, bson.E{Key: "status", Value: req.Status})
	}
	if req.MediaType != "" {
		filter = append(filter, bson.E{Key: "media_type", Value: req.MediaType})
	}
	if req.Keyword != "" {
		re := primitive.Regex{Pattern: regexp.QuoteMeta(req.Keyword), Options: "i"}
		filter = append(filter, bson.E{Key: "$or", Value: bson.A{
			bson.D{{Key: "title", Value: re}},
			bson.D{{Key: "keyword", Value: re}},
		}})
	}

	total, err := h.source.CountDocuments(ctx, filter)
	if err != nil {
		return nil, fmt.Errorf("count source materials failed with %w", err)
	}

	order := -1 // 缺省倒序：最新采集在前
	if req.Order == "asc" {
		order = 1
	}
	opts := options.Find().
		SetSort(bson.D{{Key: "collected_at", Value: order}}).
		SetSkip(req.Offset).
		SetLimit(int64(limit))
	cur, err := h.source.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("find source materials failed with %w", err)
	}
	var sources []mdb.SourceMaterial
	if err := cur.All(ctx, &sources); err != nil {
		return nil, fmt.Errorf("decode source materials failed with %w", err)
	}

	rsp := &dto.ListSourceMaterialsRsp{Total: total, Sources: make([]dto.SourceMaterialListRsp, 0, len(sources))}
	for _, sm := range sources {
		rsp.Sources = append(rsp.Sources, dto.SourceMaterialListRsp{
			SourceID:    sm.Id_,
			MediaType:   sm.MediaType,
			TaskID:      sm.TaskID,
			Keyword:     sm.Keyword,
			Title:       sm.Title,
			License:     sm.License,
			Creator:     sm.Creator,
			Status:      sm.Status,
			RefineError: sm.RefineError,
			CollectedAt: sm.CollectedAt,
		})
	}
	return rsp, nil
}

// sourceMaterialToRsp 源素材 → 详情 DTO 投影（单查与 trace 聚合共用，
// 归档状态（#114）与署名义务字段一并透出）。
func sourceMaterialToRsp(sm *mdb.SourceMaterial) *dto.SourceMaterialRsp {
	rsp := &dto.SourceMaterialRsp{
		SourceID:          sm.Id_,
		MediaType:         sm.MediaType,
		Duration:          sm.Duration, // 音频时长（#63），图像恒为 0 不序列化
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
		ThumbnailURL:      sm.Thumbnail,
		ArchiveError:      sm.ArchiveError,
		CollectedAt:       sm.CollectedAt,
	}
	if !sm.ArchivedAt.IsZero() {
		rsp.ArchivedAt = &sm.ArchivedAt
	}
	return rsp
}

// GetSourceMaterialFile 读取源素材文件：已落本地对象存储的素材（音频/视频/
// 3D 采集与自有素材）按 storage_key 从 MinIO 取流（支持 Range）；图片采集
// 素材首次预览按需抓取并归档（#114），归档后同走对象流，抓取失败回退实时代理
// （缩略图优先，无缩略图回退原图）。URL 只取自库内记录，不接受外部传入地址。
func (h *Handler) GetSourceMaterialFile(ctx context.Context, req *dto.GetSourceMaterialReq) (*dto.SourceFileRsp, error) {
	var sm mdb.SourceMaterial
	err := h.source.FindOne(ctx, bson.D{{Key: "_id", Value: req.SourceID}}).Decode(&sm)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, errcode.NotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find source material failed with %w", err)
	}

	// 已落本地对象存储（ADR-0004）：音频采集（#63）与自有素材（#79）直接取
	// 对象流，不走源站代理；未配置对象存储属服务端故障，5xx（评审规则 2）
	if sm.StorageKey != "" {
		return h.getStoredSourceFile(ctx, &sm, req.Range)
	}

	// 图片源无本地文件：按需抓取并归档（spec §3.1，#114），成功后走对象流；
	// 抓取失败记录 archive_error 并回退现有代理行为
	if sm.MediaType == mdb.MediaTypeImage {
		if err := h.archiveSourceImage(ctx, &sm); err != nil {
			klog.ErrorS(err, "archive source image failed, fallback to proxy", "sourceID", sm.Id_)
		} else {
			return h.getStoredSourceFile(ctx, &sm, req.Range)
		}
	}

	url := sm.Thumbnail
	if url == "" {
		url = sm.SourceURL
	}
	if url == "" {
		return nil, errcode.NotFound
	}

	// 代理转发：限界读取与超限探测语义与归档下载一致（archive.go）
	data, contentType, err := downloadSourceFile(ctx, url)
	if err != nil {
		// 上游故障属于服务端错误；返回裸 errcode 才会被中间件映射为 5xx
		klog.ErrorS(err, "source file proxy failed", "sourceID", req.SourceID, "url", url)
		return nil, errcode.ServerErr
	}
	return &dto.SourceFileRsp{Data: data, ContentType: contentType}, nil
}

// getStoredSourceFile 读取已落本地对象存储的源素材文件：音频/视频采集素材
// （#63/#74，按 filetype 容器格式推导 Content-Type）与自有素材（#79，
// file_type 已落库）。对象缺失按 404 处理（存储被清理属于数据缺失，非服务端故障）。
// rangeHeader 非空时解析单段 Range，命中合法范围先 Stat 取总长再按偏移/长度
// GetRange（不读整个大对象），非法或不可满足的范围回退整文件 200（#114，音频/视频可拖动）。
func (h *Handler) getStoredSourceFile(ctx context.Context, sm *mdb.SourceMaterial, rangeHeader string) (*dto.SourceFileRsp, error) {
	if h.store == nil {
		return nil, errcode.ServerErr // 未配置对象存储属服务端故障（评审规则 2）
	}
	// 自有素材（#79）直接落 file_type；采集音频（#63）/视频（#74）按 filetype
	// 容器推导
	contentType := sm.FileType
	if contentType == "" {
		contentType = mediaContentType(sm.Filetype)
	}
	if rangeHeader != "" {
		size, err := h.store.Stat(ctx, sm.StorageKey)
		if err != nil {
			if storage.IsNoSuchKey(err) {
				return nil, errcode.NotFound
			}
			return nil, fmt.Errorf("stat stored source file %s failed with %w", sm.StorageKey, err)
		}
		if br, ok := storage.ParseRange(rangeHeader, size); ok {
			data, err := h.store.GetRange(ctx, sm.StorageKey, br.Start, br.Length)
			if err != nil {
				if storage.IsNoSuchKey(err) {
					return nil, errcode.NotFound
				}
				return nil, fmt.Errorf("get stored source file %s range %d-%d failed with %w", sm.StorageKey, br.Start, br.End(), err)
			}
			return &dto.SourceFileRsp{
				Data:        data,
				ContentType: contentType,
				TotalSize:   size,
				Start:       br.Start,
				Partial:     true,
			}, nil
		}
	}
	data, err := h.store.Get(ctx, sm.StorageKey)
	if err != nil {
		if storage.IsNoSuchKey(err) {
			return nil, errcode.NotFound // 对象缺失属数据缺失，非服务端故障
		}
		return nil, fmt.Errorf("read stored source file failed with %w", err)
	}
	return &dto.SourceFileRsp{Data: data, ContentType: contentType, TotalSize: int64(len(data))}, nil
}
