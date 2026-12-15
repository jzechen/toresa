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
	"io"
	"net/http"
	"regexp"
	"time"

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

// 列表缺省页大小与文件代理上限（缩略图/原图，防御异常大文件）。
const (
	defaultSourceListLimit = 50
	maxSourceFileSize      = 20 << 20 // 20 MiB
)

// sourceFileClient 源站文件代理客户端：源素材文件不在本地存储（ADR-0004
// 只存改造变体），缩略图/原图由服务端按已落库的 URL 拉取后转发，
// 避免浏览器直连源站的跨域与混合内容问题。
var sourceFileClient = &http.Client{Timeout: 30 * time.Second}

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

// GetSourceMaterialFile 读取源素材文件：音频采集素材（#63）与自有素材（#79）
// 已落本地对象存储，按 storage_key 从 MinIO 取流；图像采集素材维持实时代理
// （缩略图优先，无缩略图回退原图）——文件在源站，服务端按已落库的 URL 拉取后
// 转发。URL 只取自库内记录，不接受外部传入地址。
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
		return h.getStoredSourceFile(ctx, &sm)
	}

	url := sm.Thumbnail
	if url == "" {
		url = sm.SourceURL
	}
	if url == "" {
		return nil, errcode.NotFound
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("build source file request failed with %w", err)
	}
	resp, err := sourceFileClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("fetch source file failed with %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		// 上游故障属于服务端错误；返回裸 errcode 才会被中间件映射为 5xx
		klog.ErrorS(fmt.Errorf("upstream status %d", resp.StatusCode),
			"fetch source file failed", "sourceID", req.SourceID, "url", url)
		return nil, errcode.ServerErr
	}

	// 多读 1 字节探测超限：LimitReader 截断后仍是 200 + 图片 Content-Type，
	// 会把残缺文件当正常图片转发给客户端
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSourceFileSize+1))
	if err != nil {
		return nil, fmt.Errorf("read source file failed with %w", err)
	}
	if len(data) > maxSourceFileSize {
		// 上游文件超过代理上限属于服务端无法转发的故障：返回 5xx（ServerErr
		// 经中间件映射 500），不返回截断数据
		klog.ErrorS(fmt.Errorf("source file exceeds %d bytes limit", maxSourceFileSize),
			"source file over proxy limit", "sourceID", req.SourceID, "url", url)
		return nil, errcode.ServerErr
	}

	contentType := resp.Header.Get("Content-Type")
	if contentType == "" || contentType == "application/octet-stream" {
		contentType = http.DetectContentType(data)
	}
	return &dto.SourceFileRsp{Data: data, ContentType: contentType}, nil
}

// getStoredSourceFile 读取已落本地对象存储的源素材文件：音频/视频采集素材
// （#63/#74，按 filetype 容器格式推导 Content-Type）与自有素材（#79，
// file_type 已落库）。对象缺失按 404 处理（存储被清理属于数据缺失，非服务端故障）。
func (h *Handler) getStoredSourceFile(ctx context.Context, sm *mdb.SourceMaterial) (*dto.SourceFileRsp, error) {
	if h.store == nil {
		return nil, errcode.ServerErr // 未配置对象存储属服务端故障（评审规则 2）
	}
	data, err := h.store.Get(ctx, sm.StorageKey)
	if err != nil {
		if storage.IsNoSuchKey(err) {
			return nil, errcode.NotFound // 对象缺失属数据缺失，非服务端故障
		}
		return nil, fmt.Errorf("read stored source file failed with %w", err)
	}
	// 自有素材（#79）直接落 file_type；采集音频（#63）/视频（#74）按 filetype
	// 容器推导
	contentType := sm.FileType
	if contentType == "" {
		contentType = mediaContentType(sm.Filetype)
	}
	return &dto.SourceFileRsp{Data: data, ContentType: contentType}, nil
}
