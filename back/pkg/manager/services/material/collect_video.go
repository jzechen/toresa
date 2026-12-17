/**
 * @Time: 2026/12/15 12:00
 * @Author: jzechen
 * @File: collect_video.go
 * @Software: GoLand toresa
 */

package material

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/jzechen/toresa/pkg/manager/ccsources"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"k8s.io/klog/v2"
)

// nasaEntry NASA 条目与其缩略图的配对：SearchVideos 返回平行数组，
// 配成单切片才能交给 saveEach 逐条落库。
type nasaEntry struct {
	result ccsources.NASAResult
	thumb  string
}

// collectNASAPage 采集一页 NASA 视频结果并逐条落库；返回累计 found/saved。
// NASA 搜索不含文件直链，每条目需再调 /asset 取文件列表（1+N 请求/页）。
func (h *Handler) collectNASAPage(ctx context.Context, task mdb.CollectTask, page int32, found, saved int32) (int32, int32, error) {
	items, thumbs, err := h.nasa.SearchVideos(ctx, task.Keyword, int(page), h.conf.Sources.PageSize)
	if err != nil {
		return found, saved, fmt.Errorf("search nasa videos (page %d): %w", page, err)
	}
	// 条目与缩略图按下标配对后交给 saveEach（单条失败跳过，见 saveEach 注释）
	entries := make([]nasaEntry, len(items))
	for i := range items {
		entries[i] = nasaEntry{result: items[i], thumb: thumbs[i]}
	}
	f, s, err := saveEach(entries, "nasa videos",
		func(e nasaEntry) string { return e.result.NASAID },
		func(e nasaEntry) (bool, error) { return h.saveNASAVideo(ctx, task, e.result, e.thumb) },
		func(e nasaEntry, saveErr error) {
			h.emitCollectItemSkipped(ctx, task.Id_, "nasa:"+e.result.NASAID, "save_failed", saveErr.Error())
		},
	)
	found += f
	saved += s
	if err != nil {
		err = fmt.Errorf("collect nasa video page %d: %w", page, err)
	}
	return found, saved, err
}

// saveNASAVideo 落库一条 NASA 视频源素材：_id 预查去重 → /asset 选码率适中
// 的 mp4 → 下载入 MinIO（key sources/nasa/{nasa_id}.mp4，确定性，重试复写
// 同一对象，CODING_STANDARDS 规则 5）→ 落库（全库 PD，署名 photographer/center）。
func (h *Handler) saveNASAVideo(ctx context.Context, task mdb.CollectTask, item ccsources.NASAResult, thumb string) (bool, error) {
	id := "nasa:" + item.NASAID
	exists, err := h.sourceExistsByID(ctx, id)
	if err != nil {
		return false, err
	}
	if exists {
		klog.V(4).InfoS("skip duplicated nasa source material", "sourceID", id)
		h.emitCollectItemSkipped(ctx, task.Id_, id, "duplicate", "")
		return false, nil
	}

	files, err := h.nasa.AssetFiles(ctx, item.NASAID)
	if err != nil {
		return false, fmt.Errorf("list nasa assets: %w", err)
	}
	target := ccsources.PickVideoFile(files)
	if target == "" {
		klog.V(4).InfoS("skip nasa entry without mp4 asset", "nasaID", item.NASAID)
		h.emitCollectItemSkipped(ctx, task.Id_, id, "no_file", "")
		return false, nil
	}

	data, contentType, err := h.nasa.Download(ctx, target, h.conf.Sources.MaxDownloadBytes)
	if err != nil {
		return false, err
	}
	key := fmt.Sprintf("sources/nasa/%s.%s", sanitizeKeyToken(item.NASAID), sanitizeKeyToken(strings.TrimPrefix(path.Ext(target), ".")))
	if err := h.store.Put(ctx, key, data, contentType); err != nil {
		return false, fmt.Errorf("store nasa video: %w", err)
	}

	creator := item.Photographer
	if creator == "" {
		creator = item.SecondaryCreator
	}
	if creator == "" {
		creator = item.Center
	}
	sm := mdb.SourceMaterial{
		Id_:               id,
		MediaType:         mdb.MediaTypeVideo,
		TaskID:            task.Id_,
		Keyword:           task.Keyword,
		Title:             item.Title,
		SourceURL:         target,
		Thumbnail:         thumb,
		StorageKey:        key,
		FileType:          contentType,
		ForeignLandingURL: fmt.Sprintf("https://images.nasa.gov/details/%s", item.NASAID),
		License:           "pdm",
		LicenseVersion:    "",
		LicenseURL:        "",
		Creator:           creator,
		Attribution:       fmt.Sprintf("%s — NASA/%s (public domain)", item.Title, creator),
		Provider:          mdb.CollectTaskTypeNASA,
		Source:            mdb.CollectTaskTypeNASA,
		Filetype:          "mp4",
		Status:            mdb.SourceMaterialCollected,
		CollectedAt:       time.Now(),
		UpdatedAt:         time.Now(),
	}
	return h.insertSourceMaterial(ctx, sm)
}

// collectArchivePage 采集一页 Internet Archive 视频条目并逐条落库。
// advancedsearch 一页（N 条）+ 每条一次 /metadata 取文件清单（1+N 请求/页）。
func (h *Handler) collectArchivePage(ctx context.Context, task mdb.CollectTask, page int32, found, saved int32) (int32, int32, error) {
	items, _, err := h.archive.SearchVideos(ctx, task.Keyword, int(page), h.conf.Sources.PageSize)
	if err != nil {
		return found, saved, fmt.Errorf("search archive videos (page %d): %w", page, err)
	}
	f, s, err := saveEach(items, "archive videos",
		func(i ccsources.ArchiveSearchItem) string { return i.Identifier },
		func(i ccsources.ArchiveSearchItem) (bool, error) { return h.saveArchiveVideo(ctx, task, i) },
		func(i ccsources.ArchiveSearchItem, saveErr error) {
			h.emitCollectItemSkipped(ctx, task.Id_, "archive:"+i.Identifier, "save_failed", saveErr.Error())
		},
	)
	found += f
	saved += s
	if err != nil {
		err = fmt.Errorf("collect archive video page %d: %w", page, err)
	}
	return found, saved, err
}

// saveArchiveVideo 落库一条 IA 视频源素材：licenseurl deed 解析（NC/ND 与
// 无 licenseurl 一律排除，#70 结论）→ _id 预查去重 → /metadata 选 h.264 mp4
// → 下载入 MinIO（key sources/archive/{identifier}.mp4，确定性）→ 落库。
func (h *Handler) saveArchiveVideo(ctx context.Context, task mdb.CollectTask, item ccsources.ArchiveSearchItem) (bool, error) {
	license, version, ok := ccsources.LicenseFromDeedURL(item.LicenseURL)
	if !ok {
		klog.V(4).InfoS("skip archive entry with disallowed/missing license", "identifier", item.Identifier, "licenseurl", item.LicenseURL)
		h.emitCollectItemSkipped(ctx, task.Id_, "archive:"+item.Identifier, "license_excluded", "")
		return false, nil
	}
	id := "archive:" + item.Identifier
	exists, err := h.sourceExistsByID(ctx, id)
	if err != nil {
		return false, err
	}
	if exists {
		klog.V(4).InfoS("skip duplicated archive source material", "sourceID", id)
		h.emitCollectItemSkipped(ctx, task.Id_, id, "duplicate", "")
		return false, nil
	}

	md, err := h.archive.Metadata(ctx, item.Identifier)
	if err != nil {
		return false, fmt.Errorf("fetch archive metadata: %w", err)
	}
	file := md.PickVideoFile()
	if file == "" {
		klog.V(4).InfoS("skip archive entry without mp4 file", "identifier", item.Identifier)
		h.emitCollectItemSkipped(ctx, task.Id_, id, "no_file", "")
		return false, nil
	}
	downloadURL := h.archive.DownloadURL(item.Identifier, file)
	data, contentType, err := h.archive.Download(ctx, downloadURL, h.conf.Sources.MaxDownloadBytes)
	if err != nil {
		return false, err
	}
	key := fmt.Sprintf("sources/archive/%s.%s", sanitizeKeyToken(item.Identifier), sanitizeKeyToken(strings.TrimPrefix(path.Ext(file), ".")))
	if err := h.store.Put(ctx, key, data, contentType); err != nil {
		return false, fmt.Errorf("store archive video: %w", err)
	}

	title := item.TitleText()
	if title == "" {
		title = md.TitleText()
	}
	creator := md.CreatorText()
	if creator == "" {
		creator = item.CreatorText()
	}
	sm := mdb.SourceMaterial{
		Id_:               id,
		MediaType:         mdb.MediaTypeVideo,
		TaskID:            task.Id_,
		Keyword:           task.Keyword,
		Title:             title,
		SourceURL:         downloadURL,
		StorageKey:        key,
		FileType:          contentType,
		ForeignLandingURL: fmt.Sprintf("https://archive.org/details/%s", item.Identifier),
		License:           license,
		LicenseVersion:    version,
		LicenseURL:        item.LicenseURL,
		Creator:           creator,
		Attribution:       fmt.Sprintf("%s by %s (%s %s, Internet Archive)", title, creator, license, version),
		Provider:          mdb.CollectTaskTypeArchive,
		Source:            mdb.CollectTaskTypeArchive,
		Filetype:          "mp4",
		Status:            mdb.SourceMaterialCollected,
		CollectedAt:       time.Now(),
		UpdatedAt:         time.Now(),
	}
	return h.insertSourceMaterial(ctx, sm)
}

// collectCommonsPage 采集一页 Wikimedia Commons 视频结果并逐条落库。
// generator=search 一页请求内联 imageinfo（含许可元数据），无需逐条回查。
func (h *Handler) collectCommonsPage(ctx context.Context, task mdb.CollectTask, page int32, found, saved int32) (int32, int32, error) {
	results, err := h.commons.SearchVideos(ctx, task.Keyword, int(page), h.conf.Sources.PageSize)
	if err != nil {
		return found, saved, fmt.Errorf("search commons videos (page %d): %w", page, err)
	}
	f, s, err := saveEach(results, "commons videos",
		func(i ccsources.CommonsResult) string { return i.Title },
		func(i ccsources.CommonsResult) (bool, error) { return h.saveCommonsVideo(ctx, task, i) },
		func(i ccsources.CommonsResult, saveErr error) {
			h.emitCollectItemSkipped(ctx, task.Id_, fmt.Sprintf("commons:%d", i.PageID), "save_failed", saveErr.Error())
		},
	)
	found += f
	saved += s
	if err != nil {
		err = fmt.Errorf("collect commons video page %d: %w", page, err)
	}
	return found, saved, err
}

// saveCommonsVideo 落库一条 Commons 视频源素材：extmetadata 许可解析
// （LicenseUrl deed 优先、LicenseShortName 兜底，NC/ND/不明排除）→ _id 预查
// 去重 → 下载 WebM 入 MinIO（key sources/commons/{pageid}.webm，确定性）
// → 落库（作者取 extmetadata.Artist 清洗后的纯文本，上传者账号仅辅助）。
func (h *Handler) saveCommonsVideo(ctx context.Context, task mdb.CollectTask, res ccsources.CommonsResult) (bool, error) {
	if len(res.ImageInfo) == 0 {
		klog.V(4).InfoS("skip commons entry without imageinfo", "title", res.Title)
		h.emitCollectItemSkipped(ctx, task.Id_, fmt.Sprintf("commons:%d", res.PageID), "no_file", "")
		return false, nil
	}
	ii := res.ImageInfo[0]

	license, version, ok := ccsources.LicenseFromDeedURL(ii.Meta("LicenseUrl"))
	if !ok {
		license, version, ok = ccsources.LicenseFromCommonsName(ii.Meta("LicenseShortName"))
	}
	if !ok {
		klog.V(4).InfoS("skip commons entry with unidentifiable license", "title", res.Title)
		h.emitCollectItemSkipped(ctx, task.Id_, fmt.Sprintf("commons:%d", res.PageID), "license_excluded", "")
		return false, nil
	}

	id := fmt.Sprintf("commons:%d", res.PageID)
	exists, err := h.sourceExistsByID(ctx, id)
	if err != nil {
		return false, err
	}
	if exists {
		klog.V(4).InfoS("skip duplicated commons source material", "sourceID", id)
		h.emitCollectItemSkipped(ctx, task.Id_, id, "duplicate", "")
		return false, nil
	}

	data, contentType, err := h.commons.Download(ctx, ii.URL, h.conf.Sources.MaxDownloadBytes)
	if err != nil {
		return false, err
	}
	ext := sanitizeKeyToken(strings.TrimPrefix(path.Ext(ii.URL), "."))
	if ext == "" {
		ext = "webm" // Commons 视频政策推荐 WebM；直链无扩展名时的兜底
	}
	key := fmt.Sprintf("sources/commons/%d.%s", res.PageID, ext)
	if err := h.store.Put(ctx, key, data, contentType); err != nil {
		return false, fmt.Errorf("store commons video: %w", err)
	}

	title := strings.TrimPrefix(res.Title, "File:")
	creator := ii.ArtistText()
	sm := mdb.SourceMaterial{
		Id_:               id,
		MediaType:         mdb.MediaTypeVideo,
		TaskID:            task.Id_,
		Keyword:           task.Keyword,
		Title:             title,
		SourceURL:         ii.URL,
		StorageKey:        key,
		FileType:          contentType,
		ForeignLandingURL: ii.DescriptionURL,
		License:           license,
		LicenseVersion:    version,
		LicenseURL:        ii.Meta("LicenseUrl"),
		Creator:           creator,
		Attribution:       fmt.Sprintf("%s by %s (%s %s, Wikimedia Commons)", title, creator, license, version),
		Provider:          mdb.CollectTaskTypeCommons,
		Source:            mdb.CollectTaskTypeCommons,
		Filetype:          ext,
		Status:            mdb.SourceMaterialCollected,
		CollectedAt:       time.Now(),
		UpdatedAt:         time.Now(),
	}
	return h.insertSourceMaterial(ctx, sm)
}

// sourceExistsByID 源素材 _id 预查：已入库（无论历史来源）即跳过，
// 避免重复下载大文件。唯一索引仍兜底并发竞争。
func (h *Handler) sourceExistsByID(ctx context.Context, id string) (bool, error) {
	err := h.source.FindOne(ctx, bson.D{{Key: "_id", Value: id}}).Decode(&mdb.SourceMaterial{})
	switch {
	case err == nil:
		return true, nil
	case !errors.Is(err, mongo.ErrNoDocuments):
		return false, fmt.Errorf("check duplicated source failed with %w", err)
	}
	return false, nil
}

// insertSourceMaterial 落库源素材；_id/source_url 唯一约束冲突视为重复
// （并发竞争穿透预查：本次下载的对象 key 确定性，复写同对象无孤儿副作用）。
// 流程事件（#116）：视频/3D 各源保存函数共用的入库漏斗，saved/skipped 在此统一埋点。
func (h *Handler) insertSourceMaterial(ctx context.Context, sm mdb.SourceMaterial) (bool, error) {
	_, err := h.source.InsertOne(ctx, sm)
	if isDuplicateKeyError(err) {
		klog.V(4).InfoS("skip duplicated source material", "sourceID", sm.Id_, "sourceURL", sm.SourceURL)
		h.emitCollectItemSkipped(ctx, sm.TaskID, sm.Id_, "duplicate", "")
		return false, nil
	}
	if err != nil {
		return false, err
	}
	h.emitCollectItemSaved(ctx, sm.TaskID, sm.Id_)
	return true, nil
}

// sanitizeKeyToken 对象 key 片段归一化：源站标识不可信（可含路径分隔符等），
// 只保留 [A-Za-z0-9._-] 且不允许点开头，剔除后为空归 "bin"——原样拼进
// 对象存储 key 会把 key 拼到非预期前缀下（同 collect_audio 的教训外推）。
func sanitizeKeyToken(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		}
	}
	out := strings.TrimLeft(b.String(), ".")
	if out == "" {
		return "bin"
	}
	return out
}
