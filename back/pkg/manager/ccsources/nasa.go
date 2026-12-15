/**
 * @Time: 2026/12/15 12:00
 * @Author: jzechen
 * @File: nasa.go
 * @Software: GoLand toresa
 */

package ccsources

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// NASAClient NASA Image and Video Library（https://images-api.nasa.gov）客户端。
// 全库为 NASA 作品、公有领域（pdm）；完全无鉴权无 key，端点事实见
// docs/integrations/cc-video-3d-sources.md §3（#70 一手实测）。
type NASAClient struct {
	f *fetcher
}

// NewNASAClient 构造 NASA 客户端。
func NewNASAClient(baseURL, userAgent string, interval time.Duration) *NASAClient {
	return &NASAClient{f: newFetcher(baseURL, userAgent, interval)}
}

// NASAResult /search 结果条目（collection.items[].data[0]）。
type NASAResult struct {
	NASAID           string   `json:"nasa_id"`
	Title            string   `json:"title"`
	Description      string   `json:"description"`
	Photographer     string   `json:"photographer"`
	SecondaryCreator string   `json:"secondary_creator"`
	Center           string   `json:"center"`
	DateCreated      string   `json:"date_created"`
	Keywords         []string `json:"keywords"`
}

// nasaSearchResponse COSMOS 风格搜索响应。
type nasaSearchResponse struct {
	Collection struct {
		Items []struct {
			Href  string       `json:"href"`
			Data  []NASAResult `json:"data"`
			Links []struct {
				Href string `json:"href"`
				Rel  string `json:"rel"`
			} `json:"links"`
		} `json:"items"`
	} `json:"collection"`
}

// nasaAssetResponse /asset/{nasa_id} 响应：全部文件 URL 列表。
type nasaAssetResponse struct {
	Items []string `json:"items"`
}

// SearchVideos 按关键词分页搜索视频（media_type=video）。
// page 从 1 起；返回条目与预览缩略图配对。
func (c *NASAClient) SearchVideos(ctx context.Context, keyword string, page, pageSize int) ([]NASAResult, []string, error) {
	q := url.Values{}
	q.Set("q", keyword)
	q.Set("media_type", "video")
	q.Set("page", fmt.Sprintf("%d", page))
	q.Set("page_size", fmt.Sprintf("%d", pageSize))

	var rsp nasaSearchResponse
	if err := c.f.getJSON(ctx, c.f.baseURL+"/search?"+q.Encode(), &rsp); err != nil {
		return nil, nil, err
	}
	results := make([]NASAResult, 0, len(rsp.Collection.Items))
	thumbs := make([]string, 0, len(rsp.Collection.Items))
	for _, item := range rsp.Collection.Items {
		if len(item.Data) == 0 {
			continue
		}
		results = append(results, item.Data[0])
		thumb := ""
		for _, l := range item.Links {
			if l.Rel == "preview" {
				thumb = l.Href
				break
			}
		}
		thumbs = append(thumbs, thumb)
	}
	return results, thumbs, nil
}

// AssetFiles 列出某条目的全部文件 URL（~orig.mov / ~medium.mp4 / ~mobile.mp4 /
// ~preview.mp4 / .srt）。
func (c *NASAClient) AssetFiles(ctx context.Context, nasaID string) ([]string, error) {
	var rsp nasaAssetResponse
	if err := c.f.getJSON(ctx, c.f.baseURL+"/asset/"+url.PathEscape(nasaID), &rsp); err != nil {
		return nil, err
	}
	return rsp.Items, nil
}

// PickVideoFile 按优先级从文件列表选一个下载目标：medium 码率适中质量够用
// （首期 480P 级），mobile/small 逐级兜底；mov 原始与 srt 不做下载目标。
// 无 mp4 返回空串（该条目跳过）。
func PickVideoFile(files []string) string {
	prefs := []string{"~medium.mp4", "~mobile.mp4", "~small.mp4", "~preview.mp4"}
	for _, p := range prefs {
		for _, f := range files {
			if strings.HasSuffix(strings.ToLower(f), p) {
				return f
			}
		}
	}
	return ""
}

// Download 下载源文件本体（限界读取，CODING_STANDARDS 规则 7）。
func (c *NASAClient) Download(ctx context.Context, fileURL string, limit int64) ([]byte, string, error) {
	return c.f.Download(ctx, fileURL, limit)
}
