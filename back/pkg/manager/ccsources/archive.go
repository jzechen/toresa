/**
 * @Time: 2026/12/15 12:00
 * @Author: jzechen
 * @File: archive.go
 * @Software: GoLand toresa
 */

package ccsources

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"time"
)

// ArchiveClient Internet Archive（https://archive.org）客户端，无鉴权。
// 搜索走 advancedsearch（page 分页，比 scrape 的 cursor 分页更贴合任务
// 「逐页」语义；深翻全量应改走 scrape，端点事实见
// docs/integrations/cc-video-3d-sources.md §2（#70 一手实测）。
// 许可混有 NC/ND，调用方必须按 licenseurl 过滤（LicenseFromDeedURL）。
type ArchiveClient struct {
	f *fetcher
}

// NewArchiveClient 构造 IA 客户端。
func NewArchiveClient(baseURL, userAgent string, interval time.Duration) *ArchiveClient {
	return &ArchiveClient{f: newFetcher(baseURL, userAgent, interval)}
}

// ArchiveSearchItem advancedsearch 结果条目（fl[] 白名单字段）。
// creator 可能是多值字段（IA schema 允许数组），用 RawMessage 接住后取首值。
type ArchiveSearchItem struct {
	Identifier string          `json:"identifier"`
	Title      json.RawMessage `json:"title"`
	Creator    json.RawMessage `json:"creator"`
	LicenseURL string          `json:"licenseurl"`
}

// archiveSearchResponse advancedsearch output=json 响应。
type archiveSearchResponse struct {
	Response struct {
		NumFound int                 `json:"numFound"`
		Docs     []ArchiveSearchItem `json:"docs"`
	} `json:"response"`
}

// ArchiveFile 条目内文件（metadata.files[]，format 如 "h.264"、"Ogg Video"）。
type ArchiveFile struct {
	Name   string `json:"name"`
	Format string `json:"format"`
	Size   int64  `json:"size"`
}

// ArchiveMetadata /metadata/{identifier} 响应。
type ArchiveMetadata struct {
	Metadata struct {
		Identifier string          `json:"identifier"`
		Title      json.RawMessage `json:"title"`
		Creator    json.RawMessage `json:"creator"`
		LicenseURL string          `json:"licenseurl"`
	} `json:"metadata"`
	Files []ArchiveFile `json:"files"`
}

// SearchVideos 按关键词（IA Lucene 语法原样透传，如 `collection:nasa`）分页
// 搜索视频条目；恒带 mediatype:movies + licenseurl:[* TO *]——许可不明的
// 条目默认排除（#70 结论），进一步的三要素过滤在落库侧做。
func (c *ArchiveClient) SearchVideos(ctx context.Context, keyword string, page, pageSize int) ([]ArchiveSearchItem, int, error) {
	q := fmt.Sprintf("(%s) AND mediatype:movies AND licenseurl:[* TO *]", keyword)
	v := url.Values{}
	v.Set("q", q)
	for _, f := range []string{"identifier", "title", "creator", "licenseurl"} {
		v.Add("fl[]", f)
	}
	v.Set("rows", fmt.Sprintf("%d", pageSize))
	v.Set("page", fmt.Sprintf("%d", page))
	v.Set("output", "json")

	var rsp archiveSearchResponse
	if err := c.f.getJSON(ctx, c.f.baseURL+"/advancedsearch.php?"+v.Encode(), &rsp); err != nil {
		return nil, 0, err
	}
	return rsp.Response.Docs, rsp.Response.NumFound, nil
}

// Metadata 拉取条目元数据与文件清单。
func (c *ArchiveClient) Metadata(ctx context.Context, identifier string) (*ArchiveMetadata, error) {
	var md ArchiveMetadata
	if err := c.f.getJSON(ctx, c.f.baseURL+"/metadata/"+url.PathEscape(identifier), &md); err != nil {
		return nil, err
	}
	return &md, nil
}

// DownloadURL 条目文件的下载地址（经 download 端点，302 到分布节点由
// HTTP 客户端自动跟随）。
func (c *ArchiveClient) DownloadURL(identifier, file string) string {
	return fmt.Sprintf("%s/download/%s/%s", c.f.baseURL, url.PathEscape(identifier), url.PathEscape(file))
}

// Download 下载条目文件本体（限界读取，CODING_STANDARDS 规则 7）。
func (c *ArchiveClient) Download(ctx context.Context, fileURL string, limit int64) ([]byte, string, error) {
	return c.f.Download(ctx, fileURL, limit)
}

// PickVideoFile 从文件清单选下载目标：优先 h.264 mp4（通用解码），无则
// 按 .mp4 扩展兜底；Ogg Video 等不做目标。无可用视频返回空串。
func (md *ArchiveMetadata) PickVideoFile() string {
	for _, f := range md.Files {
		if f.Format == "h.264" || f.Format == "H.264" {
			return f.Name
		}
	}
	for _, f := range md.Files {
		if len(f.Name) > 4 && f.Name[len(f.Name)-4:] == ".mp4" {
			return f.Name
		}
	}
	return ""
}

// firstString IA 多值字段（title/creator 可为 string 或 []string）取首值。
func firstString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var arr []string
	if err := json.Unmarshal(raw, &arr); err == nil && len(arr) > 0 {
		return arr[0]
	}
	return ""
}

// TitleText / CreatorText 取多值字段首值的便捷方法。
func (i *ArchiveSearchItem) TitleText() string   { return firstString(i.Title) }
func (i *ArchiveSearchItem) CreatorText() string { return firstString(i.Creator) }
func (md *ArchiveMetadata) TitleText() string    { return firstString(md.Metadata.Title) }
func (md *ArchiveMetadata) CreatorText() string  { return firstString(md.Metadata.Creator) }
