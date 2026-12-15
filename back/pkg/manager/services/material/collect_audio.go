/**
 * @Time: 2026/12/14 12:00
 * @Author: jzechen
 * @File: collect_audio.go
 * @Software: GoLand toresa
 */

package material

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/jzechen/toresa/pkg/manager/openverse"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"k8s.io/klog/v2"
)

// 音频源文件下载上限（防御异常大文件；音频普遍在个位数 MiB 量级，
// 上限取图像代理上限的量级但不小于典型无损音频）。
const maxAudioSourceFileSize = 50 << 20 // 50 MiB

// collectAudioPage 采集一页音频结果并逐条落库；与图像页同构，差异点是
// 采集时即下载音频文件入 MinIO（key sources/{sourceID}.{filetype}，#61/#63）。
func (h *Handler) collectAudioPage(ctx context.Context, task mdb.CollectTask, page int32, licenses string, found, saved int32) (int32, int32, error) {
	rsp, err := h.client.SearchAudio(ctx, task.Keyword, licenses, int(page), h.conf.Openverse.PageSize)
	if err != nil {
		return found, saved, fmt.Errorf("search openverse audio (page %d): %w", page, err)
	}
	for _, item := range rsp.Results {
		isNew, err := h.saveAudioSourceMaterial(ctx, task, item)
		if err != nil {
			return found, saved, fmt.Errorf("save audio source material %s: %w", item.ID, err)
		}
		found++
		if isNew {
			saved++
		}
	}
	return found, saved, nil
}

// saveAudioSourceMaterial 落库一条音频源素材并把音频文件下载入 MinIO。
// 来源 URL 唯一约束保证重复采集不产生重复记录；重复项在下载前即跳过
// （对象 key 只由 source_id + filetype 决定，即使并发竞争穿透预查也只
// 复写同一对象，不产生孤儿对象）。
func (h *Handler) saveAudioSourceMaterial(ctx context.Context, task mdb.CollectTask, item openverse.AudioResult) (bool, error) {
	// 重复预查：已入库的来源 URL 不再重复下载（唯一索引仍兜底并发竞争）
	err := h.source.FindOne(ctx, bson.D{{Key: "source_url", Value: item.URL}}).Decode(&mdb.SourceMaterial{})
	switch {
	case err == nil:
		klog.V(4).InfoS("skip duplicated audio source material", "sourceURL", item.URL)
		return false, nil
	case !errors.Is(err, mongo.ErrNoDocuments):
		return false, fmt.Errorf("check duplicated audio source failed with %w", err)
	}

	filetype := audioFiletype(item)
	key := fmt.Sprintf("sources/%s.%s", item.ID, filetype)

	// 采集即下载：音频文件入 MinIO，源站失效后素材仍可用（#61 第 6 条）
	data, contentType, err := h.downloadAudio(ctx, item.URL)
	if err != nil {
		return false, err
	}
	if err := h.store.Put(ctx, key, data, contentType); err != nil {
		return false, fmt.Errorf("store audio file: %w", err)
	}

	sm := mdb.SourceMaterial{
		Id_:               item.ID,
		MediaType:         mdb.MediaTypeAudio,
		TaskID:            task.Id_,
		Keyword:           task.Keyword,
		Title:             item.Title,
		SourceURL:         item.URL,
		Thumbnail:         item.Thumbnail,
		ForeignLandingURL: item.ForeignLandingURL,
		License:           item.License,
		LicenseVersion:    item.LicenseVersion,
		LicenseURL:        item.LicenseURL,
		Creator:           item.Creator,
		CreatorURL:        item.CreatorURL,
		Attribution:       item.Attribution,
		Provider:          item.Provider,
		Source:            item.Source,
		Duration:          int32(item.Duration),
		Filetype:          filetype,
		StorageKey:        key,
		Status:            mdb.SourceMaterialCollected,
		CollectedAt:       time.Now(),
		UpdatedAt:         time.Now(),
	}
	if _, err := h.source.InsertOne(ctx, sm); err != nil {
		if isDuplicateKeyError(err) {
			// 并发竞争穿透预查：同 URL 已入库，本次下载的对象复用确定性 key，无需清理
			klog.V(4).InfoS("skip duplicated audio source material", "sourceURL", sm.SourceURL)
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// audioFiletype 决定音频文件扩展名：优先 Openverse 元数据 filetype，
// 缺失时取源站 URL 的路径扩展，再缺失归入 bin。filetype 是 API 可控字符串
// （拼 MinIO key 用），归一化白名单后再采用。
func audioFiletype(item openverse.AudioResult) string {
	if ft := sanitizeAudioFiletype(item.Filetype); ft != "" {
		return ft
	}
	// 源站 URL 的路径扩展（如 .mp3）次优先
	if ext := sanitizeAudioFiletype(strings.TrimPrefix(path.Ext(item.URL), ".")); ext != "" {
		return ext
	}
	return "bin"
}

// sanitizeAudioFiletype 音频扩展名归一化：小写、只保留 [a-z0-9]——Openverse
// 返回的 filetype/URL 路径不可信（可含路径分隔符等控制字符），原样拼进
// 对象存储 key 会把 key 拼到非预期前缀下；剔除后为空表示无可信扩展名。
func sanitizeAudioFiletype(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	for _, r := range s {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// downloadAudio 下载音频文件：响应体读取限界并探测超限（不静默截断），
// 返回内容与 Content-Type（供对象存储 ContentType 与后续取用）。
func (h *Handler) downloadAudio(ctx context.Context, url string) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, "", fmt.Errorf("build audio download request failed with %w", err)
	}
	resp, err := sourceFileClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("download audio file failed with %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("download audio file failed with status %d", resp.StatusCode)
	}

	// 多读 1 字节探测超限：超限按失败处理，不把残缺音频当正常素材入库
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAudioSourceFileSize+1))
	if err != nil {
		return nil, "", fmt.Errorf("read audio file failed with %w", err)
	}
	if len(data) > maxAudioSourceFileSize {
		return nil, "", fmt.Errorf("audio file exceeds %d bytes limit", maxAudioSourceFileSize)
	}

	contentType := resp.Header.Get("Content-Type")
	if contentType == "" || contentType == "application/octet-stream" {
		contentType = http.DetectContentType(data)
	}
	return data, contentType, nil
}

// audioContentType 按音频扩展名给出 HTTP Content-Type，未识别回退通用二进制。
func audioContentType(filetype string) string {
	return mediaContentType(filetype)
}

// videoContentType 按视频扩展名给出 HTTP Content-Type（#74 变体入库存档与
// file 端点回放：mp4 → video/mp4 等），未识别回退通用二进制。
func videoContentType(filetype string) string {
	return mediaContentType(filetype)
}

// mediaContentType 按容器扩展名查 mime 表给出 HTTP Content-Type（音频/视频
// 通用），未识别回退通用二进制。
func mediaContentType(filetype string) string {
	if ct := mime.TypeByExtension("." + filetype); ct != "" {
		return ct
	}
	return "application/octet-stream"
}
