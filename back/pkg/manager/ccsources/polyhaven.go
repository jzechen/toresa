/**
 * @Time: 2026/12/15 12:00
 * @Author: jzechen
 * @File: polyhaven.go
 * @Software: GoLand toresa
 */

package ccsources

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"time"
)

// PolyHavenClient Poly Haven（https://api.polyhaven.com）客户端，无鉴权。
// 全库 CC0 无许可歧义；assets 端点一次返回全量索引，端点事实见
// docs/integrations/cc-video-3d-sources.md §5（#70 一手实测）。
type PolyHavenClient struct {
	f *fetcher
}

// NewPolyHavenClient 构造 Poly Haven 客户端。
func NewPolyHavenClient(baseURL, userAgent string, interval time.Duration) *PolyHavenClient {
	return &PolyHavenClient{f: newFetcher(baseURL, userAgent, interval)}
}

// PolyHavenAsset 全量索引（GET /assets?type=models）的单条目。
// authors 键为作者名（值为贡献类型如 "All"），按惯例署名用键名集合。
type PolyHavenAsset struct {
	AssetID       string            `json:"asset_id"`
	Authors       map[string]string `json:"authors"`
	Categories    []string          `json:"categories"`
	Tags          []string          `json:"tags"`
	ThumbnailURL  string            `json:"thumbnail_url"`
	PolyCount     int               `json:"polycount"`
	DownloadCount int               `json:"download_count"`
}

// PolyHavenFileEntry 单文件直链（CDN dl.polyhaven.org）与校验信息。
type PolyHavenFileEntry struct {
	URL  string `json:"url"`
	Size int64  `json:"size"`
	MD5  string `json:"md5"`
}

// PolyHavenResolution 某分辨率下的 glTF 主文件与依赖（.bin、贴图）。
type PolyHavenResolution struct {
	GLTF    PolyHavenFileEntry            `json:"gltf"`
	Include map[string]PolyHavenFileEntry `json:"include"`
}

// PolyHavenFiles GET /files/{id} 响应：按格式分节，gltf 节按分辨率分组。
type PolyHavenFiles struct {
	GLTF map[string]PolyHavenResolution `json:"gltf"`
}

// ListModels 拉取 3D 模型全量索引（一次请求即全量，返回按 asset_id 排序
// 保证分页切片稳定）。
func (c *PolyHavenClient) ListModels(ctx context.Context) ([]PolyHavenAsset, error) {
	var index map[string]PolyHavenAsset
	if err := c.f.getJSON(ctx, c.f.baseURL+"/assets?type=models", &index); err != nil {
		return nil, err
	}
	assets := make([]PolyHavenAsset, 0, len(index))
	for id, a := range index {
		a.AssetID = id
		assets = append(assets, a)
	}
	sort.Slice(assets, func(i, j int) bool { return assets[i].AssetID < assets[j].AssetID })
	return assets, nil
}

// Files 拉取某资产的文件清单（asset id 大小写敏感）。
func (c *PolyHavenClient) Files(ctx context.Context, assetID string) (*PolyHavenFiles, error) {
	var files PolyHavenFiles
	if err := c.f.getJSON(ctx, c.f.baseURL+"/files/"+url.PathEscape(assetID), &files); err != nil {
		return nil, err
	}
	return &files, nil
}

// PickResolution 选下载分辨率：优先 2k（首期体量与质量的折中），缺失时取
// 字典序第一（索引稳定）。无 glTF 节返回 nil。
func (pf *PolyHavenFiles) PickResolution() (string, *PolyHavenResolution) {
	if pf == nil || len(pf.GLTF) == 0 {
		return "", nil
	}
	if r, ok := pf.GLTF["2k"]; ok {
		return "2k", &r
	}
	keys := make([]string, 0, len(pf.GLTF))
	for k := range pf.GLTF {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	k := keys[0]
	return k, func() *PolyHavenResolution { r := pf.GLTF[k]; return &r }()
}

// Download 下载资产文件本体（限界读取，CODING_STANDARDS 规则 7）。
func (c *PolyHavenClient) Download(ctx context.Context, fileURL string, limit int64) ([]byte, string, error) {
	return c.f.Download(ctx, fileURL, limit)
}

// AssetPageURL 资产落地页（来源 URL 署名指向）。
func AssetPageURL(assetID string) string {
	return fmt.Sprintf("https://polyhaven.com/a/%s", url.PathEscape(assetID))
}
