/**
 * @Time: 2026/12/15 12:00
 * @Author: jzechen
 * @File: commons.go
 * @Software: GoLand toresa
 */

package ccsources

import (
	"context"
	"fmt"
	"net/url"
	"time"
)

// CommonsClient Wikimedia Commons（https://commons.wikimedia.org/w/api.php）
// MediaWiki Action API 客户端，无鉴权。合规 UA 上限 200 req/min（fetcher
// 统一 1 req/s 自限速从紧），UA 政策与端点事实见
// docs/integrations/cc-video-3d-sources.md §1（#70 一手实测）。
// Commons 3D 仅 STL 且首期 3D 只接 Poly Haven，本客户端只做视频检索。
type CommonsClient struct {
	f *fetcher
}

// NewCommonsClient 构造 Commons 客户端。
func NewCommonsClient(baseURL, userAgent string, interval time.Duration) *CommonsClient {
	return &CommonsClient{f: newFetcher(baseURL, userAgent, interval)}
}

// CommonsResult 一次 generator=search 查询的页面条目（formatversion=2）。
type CommonsResult struct {
	PageID    int64              `json:"pageid"`
	Title     string             `json:"title"` // "File:Foo.webm"
	ImageInfo []CommonsImageInfo `json:"imageinfo"`
}

// CommonsImageInfo imageinfo 段：直链、mime、上传者与许可元数据。
type CommonsImageInfo struct {
	URL            string `json:"url"`
	DescriptionURL string `json:"descriptionurl"` // 源站落地页（署名指向）
	User           string `json:"user"`           // 上传者账号（常为 bot，仅辅助）
	Mime           string `json:"mime"`
	ExtMetadata    map[string]struct {
		Value string `json:"value"`
	} `json:"extmetadata"`
}

// commonsQueryResponse action=query 响应（formatversion=2：pages 为数组）。
type commonsQueryResponse struct {
	Query struct {
		Pages []CommonsResult `json:"pages"`
	} `json:"query"`
}

// SearchVideos 按关键词分页搜索视频（filetype:video，WebM 为主）。
// page 从 1 起，内部换算 gsroffset。许可元数据在 imageinfo.extmetadata
// （LicenseShortName/Artist/LicenseUrl），过滤在落库侧做。
func (c *CommonsClient) SearchVideos(ctx context.Context, keyword string, page, pageSize int) ([]CommonsResult, error) {
	v := url.Values{}
	v.Set("action", "query")
	v.Set("format", "json")
	v.Set("formatversion", "2")
	v.Set("generator", "search")
	v.Set("gsrsearch", fmt.Sprintf("filetype:video %s", keyword))
	v.Set("gsrnamespace", "6")
	v.Set("gsrlimit", fmt.Sprintf("%d", pageSize))
	v.Set("gsroffset", fmt.Sprintf("%d", (page-1)*pageSize))
	v.Set("prop", "imageinfo")
	v.Set("iiprop", "url|mime|user|extmetadata")
	v.Set("iiextmetadatafilter", "LicenseShortName|Artist|LicenseUrl")

	var rsp commonsQueryResponse
	if err := c.f.getJSON(ctx, c.f.baseURL+"/w/api.php?"+v.Encode(), &rsp); err != nil {
		return nil, err
	}
	return rsp.Query.Pages, nil
}

// Meta 取 extmetadata 字段值（缺失返回空串）。
func (ii *CommonsImageInfo) Meta(key string) string {
	if ii.ExtMetadata == nil {
		return ""
	}
	return ii.ExtMetadata[key].Value
}

// ArtistText 作者（extmetadata.Artist 为 HTML 片段，剥标签取纯文本；
// 这是作品作者，imageinfo.user 上传者账号常是 bot，只作辅助）。
func (ii *CommonsImageInfo) ArtistText() string {
	return stripHTML(ii.Meta("Artist"))
}

// Download 下载源文件本体（限界读取，CODING_STANDARDS 规则 7）。
func (c *CommonsClient) Download(ctx context.Context, fileURL string, limit int64) ([]byte, string, error) {
	return c.f.Download(ctx, fileURL, limit)
}
