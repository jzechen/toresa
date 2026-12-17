/**
 * @Time: 2026/12/16 12:00
 * @Author: jzechen
 * @File: archive.go
 * @Software: GoLand toresa
 */

package material

import (
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/jzechen/toresa/pkg/manager/contants"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"go.mongodb.org/mongo-driver/bson"
	"k8s.io/klog/v2"
)

// imageExtWhitelist 可信的图片扩展名（拼归档对象 key 用）：URL 扩展名不可信，
// 白名单外的一律回退 Content-Type 推导。
var imageExtWhitelist = map[string]bool{
	"jpg": true, "jpeg": true, "png": true, "webp": true, "gif": true, "bmp": true, "avif": true,
}

// maxSourceFileSize 源站文件下载/代理上限（缩略图/原图，防御异常大文件）：
// 按需归档沿用同一限界语义，超限按失败处理。
const maxSourceFileSize = 20 << 20 // 20 MiB

// sourceFileClient 源站文件下载客户端：源素材文件不在本地存储（ADR-0004
// 只存改造变体）时，按需归档与代理转发都由服务端按已落库的 URL 拉取，
// 避免浏览器直连源站的跨域与混合内容问题。
var sourceFileClient = &http.Client{Timeout: 30 * time.Second}

// imageExtByContentType 响应 Content-Type → 归档对象扩展名。
var imageExtByContentType = map[string]string{
	"image/png":  "png",
	"image/jpeg": "jpg",
	"image/webp": "webp",
	"image/gif":  "gif",
	"image/bmp":  "bmp",
	"image/avif": "avif",
}

// archiveSourceImage 按需抓取并归档图片源素材（spec §3.1，#114）：图片源没有
// 本地文件时从源站下载原文件（20 MiB 限界语义与代理一致，超限按失败处理），
// 入 MinIO sources/{sourceID}.{ext} 并回写 storage_key/file_type/archived_at；
// 抓取失败记录 archive_error 后由调用方回退现有代理行为。key 由 source_id 与
// 稳定推导的扩展名决定（重试复写同一对象，不产生孤儿对象，CODING_STANDARDS
// 规则 5）——扩展名首次派生后持久化进 source_material.archive_ext，重试不换
// key；#118 导出触发归档复用本函数。
func (h *Handler) archiveSourceImage(ctx context.Context, sm *mdb.SourceMaterial) error {
	if sm.StorageKey != "" {
		return nil // 已归档（幂等：调用方直接取对象流）
	}
	if h.store == nil {
		return fmt.Errorf("object storage not configured")
	}

	// 归档目标取原文件（源站 URL）；无原文件的来源退而求其次用缩略图
	target := sm.SourceURL
	if target == "" {
		target = sm.Thumbnail
	}
	if target == "" {
		return fmt.Errorf("no remote url to archive")
	}

	// 流程事件（spec material-lineage §5，#116）：归档 started → succeeded/failed，
	// 成功带体积与耗时；未配置存储/无远程 URL 属静态部署/数据问题，不发事件
	//（每次预览都会重试，事件会被同一原因刷屏），仍由 klog 承载
	startedAt := time.Now()
	h.emitLineage(ctx, mdb.EventStageArchive, "", sm.Id_, "", 0, mdb.EventArchiveSourceStarted, mdb.EventLevelInfo, nil)

	data, contentType, err := downloadSourceFile(ctx, target)
	if err != nil {
		h.emitArchiveFailed(ctx, sm.Id_, err)
		h.recordArchiveError(ctx, sm.Id_, err)
		return err
	}

	// 归档扩展名只派生一次并先于 Put 持久化（CODING_STANDARDS 规则 5：key 必须
	// 确定性生成，重试复写同一对象）：URL 扩展名不可信时回退响应 Content-Type
	// 派生，重试时响应类型变化会换 key 留孤儿——首次派生结果落 archive_ext，
	// 此后（含「对象已写入、归档状态未落库」的中间态重试）直接复用持久化值
	ext := sm.ArchiveExt
	if ext == "" {
		ext = archiveImageExt(target, contentType)
		if _, err := h.source.UpdateOne(ctx, bson.D{{Key: "_id", Value: sm.Id_}}, bson.D{
			{Key: "$set", Value: bson.D{
				{Key: "archive_ext", Value: ext},
				{Key: "updated_at", Value: time.Now()},
			}},
		}); err != nil {
			err = fmt.Errorf("persist archive ext %s for source %s: %w", ext, sm.Id_, err)
			h.emitArchiveFailed(ctx, sm.Id_, err)
			h.recordArchiveError(ctx, sm.Id_, err)
			return err // 扩展名未落库不写对象，不留孤儿
		}
		sm.ArchiveExt = ext
	}

	key := "sources/" + sm.Id_ + "." + ext
	if err := h.store.Put(ctx, key, data, contentType); err != nil {
		err = fmt.Errorf("put archived source file %s: %w", key, err)
		h.emitArchiveFailed(ctx, sm.Id_, err)
		h.recordArchiveError(ctx, sm.Id_, err)
		return err
	}

	now := time.Now()
	_, err = h.source.UpdateOne(ctx, bson.D{{Key: "_id", Value: sm.Id_}}, bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "storage_key", Value: key},
			{Key: "file_type", Value: contentType},
			{Key: "archived_at", Value: now},
			{Key: "archive_error", Value: ""},
			{Key: "updated_at", Value: now},
		}},
	})
	if err != nil {
		err = fmt.Errorf("mark source material %s archived failed with %w", sm.Id_, err)
		h.emitArchiveFailed(ctx, sm.Id_, err)
		return err
	}

	h.emitArchiveSucceeded(ctx, sm.Id_, int64(len(data)), time.Since(startedAt))

	// 就地回填：调用方随即按已归档路径取流，无需重读文档
	sm.StorageKey = key
	sm.FileType = contentType
	sm.ArchivedAt = now
	klog.V(3).InfoS("source material archived", "sourceID", sm.Id_, "key", key, "bytes", len(data))
	return nil
}

// recordArchiveError 记录最近一次归档失败原因（best-effort：写失败只记日志，
// 不改变归档失败本身的结果；字段保持空值以便下次预览重试归档）。
func (h *Handler) recordArchiveError(ctx context.Context, sourceID string, cause error) {
	klog.ErrorS(cause, "archive source image failed", "sourceID", sourceID)
	_, err := h.source.UpdateOne(ctx, bson.D{{Key: "_id", Value: sourceID}}, bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "archive_error", Value: cause.Error()},
			{Key: "updated_at", Value: time.Now()},
		}},
	})
	if err != nil {
		klog.ErrorS(err, "record archive error failed", "sourceID", sourceID)
	}
}

// archiveImageExt 推导归档对象扩展名：URL 路径扩展名（白名单内，跨重试稳定）
// 优先，其次响应 Content-Type，最后归入 bin。
func archiveImageExt(rawURL, contentType string) string {
	if u, err := url.Parse(rawURL); err == nil {
		ext := strings.TrimPrefix(strings.ToLower(path.Ext(u.Path)), ".")
		if imageExtWhitelist[ext] {
			return ext
		}
	}
	if ext, ok := imageExtByContentType[contentType]; ok {
		return ext
	}
	// Content-Type 形如 image/xyz 时取子类型兜底（mime 参数已剥离）
	if mt, _, err := mime.ParseMediaType(contentType); err == nil {
		if sub, ok := strings.CutPrefix(mt, "image/"); ok {
			if imageExtWhitelist[sub] {
				return sub
			}
		}
	}
	return "bin"
}

// downloadSourceFile 下载源站文件（按需归档与代理共用）：响应体读取限界并
// 探测超限（20 MiB，与代理同限；超限按失败处理，不静默截断——CODING_STANDARDS
// 规则 7），返回内容与 Content-Type（缺失时按内容探测）。
func downloadSourceFile(ctx context.Context, url string) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, "", fmt.Errorf("build source file request failed with %w", err)
	}
	// 必须带可识别 UA：Go 默认 Go-http-client/1.1 会被 live.staticflickr.com
	// （Fastly）直接 502，Flickr 源按需归档/导出全部失败（实测 2026-12-17）
	req.Header.Set("User-Agent", contants.DefaultSourcesUserAgent)
	resp, err := sourceFileClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("fetch source file failed with %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("fetch source file failed with status %d", resp.StatusCode)
	}

	// 多读 1 字节探测超限：LimitReader 截断后仍是 200 + 图片 Content-Type，
	// 会把残缺文件当正常图片处理
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSourceFileSize+1))
	if err != nil {
		return nil, "", fmt.Errorf("read source file failed with %w", err)
	}
	if len(data) > maxSourceFileSize {
		return nil, "", fmt.Errorf("source file exceeds %d bytes limit", maxSourceFileSize)
	}

	contentType := resp.Header.Get("Content-Type")
	if contentType == "" || contentType == "application/octet-stream" {
		contentType = http.DetectContentType(data)
	}
	return data, contentType, nil
}
