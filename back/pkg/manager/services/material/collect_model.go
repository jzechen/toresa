/**
 * @Time: 2026/12/15 12:00
 * @Author: jzechen
 * @File: collect_model.go
 * @Software: GoLand toresa
 */

package material

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/jzechen/toresa/pkg/manager/ccsources"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"k8s.io/klog/v2"
)

// collectPolyHavenPage 采集一页 Poly Haven 3D 模型并逐条落库。
// assets 端点一次返回全量索引：按 asset_id 排序后本地切片出第 page 页
// （分页稳定、不依赖远端 offset），每条目再调 /files 取 glTF 直链（1+N/页）。
func (h *Handler) collectPolyHavenPage(ctx context.Context, task mdb.CollectTask, page int32, found, saved int32) (int32, int32, error) {
	assets, err := h.polyhaven.ListModels(ctx)
	if err != nil {
		return found, saved, fmt.Errorf("list polyhaven models (page %d): %w", page, err)
	}
	matched := filterPolyHavenModels(assets, task.Keyword)
	pageSize := h.conf.Sources.PageSize
	start := int(page-1) * pageSize
	if start >= len(matched) {
		return found, saved, nil // 页越界：索引内已无更多条目
	}
	end := start + pageSize
	if end > len(matched) {
		end = len(matched)
	}
	f, s, err := saveEach(matched[start:end], "polyhaven models",
		func(i ccsources.PolyHavenAsset) string { return i.AssetID },
		func(i ccsources.PolyHavenAsset) (bool, error) { return h.savePolyHavenModel(ctx, task, i) },
		func(i ccsources.PolyHavenAsset, saveErr error) {
			h.emitCollectItemSkipped(ctx, task.Id_, "polyhaven:"+i.AssetID, "save_failed", saveErr.Error())
		},
	)
	found += f
	saved += s
	if err != nil {
		err = fmt.Errorf("collect polyhaven model page %d: %w", page, err)
	}
	return found, saved, err
}

// filterPolyHavenModels 关键词过滤：大小写不敏感地对 asset_id、tags、
// categories 做子串匹配；空关键词取全量。
func filterPolyHavenModels(assets []ccsources.PolyHavenAsset, keyword string) []ccsources.PolyHavenAsset {
	kw := strings.ToLower(strings.TrimSpace(keyword))
	if kw == "" {
		return assets
	}
	matched := make([]ccsources.PolyHavenAsset, 0, len(assets))
	for _, a := range assets {
		if strings.Contains(strings.ToLower(a.AssetID), kw) {
			matched = append(matched, a)
			continue
		}
		hit := false
		for _, pool := range [][]string{a.Tags, a.Categories} {
			for _, t := range pool {
				if strings.Contains(strings.ToLower(t), kw) {
					hit = true
					break
				}
			}
			if hit {
				break
			}
		}
		if hit {
			matched = append(matched, a)
		}
	}
	return matched
}

// savePolyHavenModel 落库一条 Poly Haven 3D 源素材：_id 预查去重 → /files
// 取 2k（缺省首档）glTF 段 → 下载 glTF 主文件与依赖（.bin、贴图），按清单
// 内相对路径打 zip → 入 MinIO（key sources/polyhaven/{id}.zip，确定性）
// → 落库（全库 CC0，来源 URL 用资产落地页——无单一源文件的资产以页为唯一标识）。
func (h *Handler) savePolyHavenModel(ctx context.Context, task mdb.CollectTask, asset ccsources.PolyHavenAsset) (bool, error) {
	id := "polyhaven:" + asset.AssetID
	exists, err := h.sourceExistsByID(ctx, id)
	if err != nil {
		return false, err
	}
	if exists {
		klog.V(4).InfoS("skip duplicated polyhaven source material", "sourceID", id)
		h.emitCollectItemSkipped(ctx, task.Id_, id, "duplicate", "")
		return false, nil
	}

	files, err := h.polyhaven.Files(ctx, asset.AssetID)
	if err != nil {
		return false, fmt.Errorf("fetch polyhaven files: %w", err)
	}
	_, res := files.PickResolution()
	if res == nil || res.GLTF.URL == "" {
		klog.V(4).InfoS("skip polyhaven asset without gltf files", "assetID", asset.AssetID)
		h.emitCollectItemSkipped(ctx, task.Id_, id, "no_file", "")
		return false, nil
	}
	limit := h.conf.Sources.MaxDownloadBytes
	total := res.GLTF.Size
	names := make([]string, 0, len(res.Include))
	for name, f := range res.Include {
		names = append(names, name)
		total += f.Size
	}
	if total > limit {
		klog.V(4).InfoS("skip polyhaven asset over bundle limit", "assetID", asset.AssetID, "total", total)
		h.emitCollectItemSkipped(ctx, task.Id_, id, "oversize", "")
		return false, nil
	}

	sort.Strings(names) // zip 条目顺序稳定，重试打包字节一致（CODING_STANDARDS 规则 5）
	bundle := &bytes.Buffer{}
	zw := zip.NewWriter(bundle)
	gltfName := path.Base(res.GLTF.URL)
	if err := addZipEntry(ctx, zw, h.polyhaven, res.GLTF, gltfName, limit); err != nil {
		return false, err
	}
	for _, name := range names {
		if err := addZipEntry(ctx, zw, h.polyhaven, res.Include[name], name, limit); err != nil {
			return false, err
		}
	}
	if err := zw.Close(); err != nil {
		return false, fmt.Errorf("close polyhaven bundle zip: %w", err)
	}

	key := fmt.Sprintf("sources/polyhaven/%s.zip", sanitizeKeyToken(asset.AssetID))
	if err := h.store.Put(ctx, key, bundle.Bytes(), "application/zip"); err != nil {
		return false, fmt.Errorf("store polyhaven bundle: %w", err)
	}

	// 作者署名：authors 键为作者名，按名字排序拼接保证稳定
	authors := make([]string, 0, len(asset.Authors))
	for name := range asset.Authors {
		authors = append(authors, name)
	}
	sort.Strings(authors)
	creator := strings.Join(authors, ", ")
	pageURL := ccsources.AssetPageURL(asset.AssetID)
	sm := mdb.SourceMaterial{
		Id_:               id,
		MediaType:         mdb.MediaTypeModel,
		TaskID:            task.Id_,
		Keyword:           task.Keyword,
		Title:             asset.AssetID,
		SourceURL:         pageURL,
		Thumbnail:         asset.ThumbnailURL,
		StorageKey:        key,
		FileType:          "application/zip",
		ForeignLandingURL: pageURL,
		License:           "cc0",
		LicenseVersion:    "1.0",
		LicenseURL:        "https://creativecommons.org/publicdomain/zero/1.0/",
		Creator:           creator,
		Attribution:       fmt.Sprintf("%s by %s (CC0 1.0, Poly Haven)", asset.AssetID, creator),
		Provider:          mdb.CollectTaskTypePolyHaven,
		Source:            mdb.CollectTaskTypePolyHaven,
		Filetype:          "zip",
		Status:            mdb.SourceMaterialCollected,
		CollectedAt:       time.Now(),
		UpdatedAt:         time.Now(),
	}
	return h.insertSourceMaterial(ctx, sm)
}

// addZipEntry 下载一个打包成员并写入 zip（写入名取清单内相对路径，
// 保留 glTF 对 .bin/贴图的相对引用结构）。
func addZipEntry(ctx context.Context, zw *zip.Writer, client *ccsources.PolyHavenClient, entry ccsources.PolyHavenFileEntry, name string, limit int64) error {
	data, _, err := client.Download(ctx, entry.URL, limit)
	if err != nil {
		return err
	}
	w, err := zw.Create(name)
	if err != nil {
		return fmt.Errorf("create zip entry %s: %w", name, err)
	}
	if _, err := w.Write(data); err != nil {
		return fmt.Errorf("write zip entry %s: %w", name, err)
	}
	return nil
}
