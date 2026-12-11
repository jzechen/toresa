/**
 * @Time: 2026/12/11 10:00
 * @Author: jzechen
 * @File: client.go
 * @Software: GoLand toresa
 */

// Package openverse 是 Openverse 聚合 API（https://api.openverse.org/v1）的客户端。
// 遵循 Openverse 使用条款：串行低并发请求、客户端自限速、429 退避，
// 并完整保留署名义务所需的 attribution/license/creator/foreign_landing_url 字段。
package openverse

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// 图片搜索端点（MVP 只需 /v1/images/）
const searchImagesPath = "/images/"

// Client Openverse API 客户端。
type Client struct {
	baseURL string
	http    *http.Client
}

// NewClient 按 OpenverseConfig 构造客户端。
func NewClient(cfg *ClientConfig) *Client {
	return &Client{
		baseURL: cfg.BaseURL,
		http:    &http.Client{Timeout: 30 * time.Second},
	}
}

// ClientConfig 构造客户端所需的配置（与 config.OpenverseConfig 解耦，便于测试）。
type ClientConfig struct {
	BaseURL string
}

// SearchResponse Openverse /v1/images/ 响应。
type SearchResponse struct {
	ResultCount int           `json:"result_count"`
	PageCount   int           `json:"page_count"`
	PageSize    int           `json:"page_size"`
	Page        int           `json:"page"`
	Results     []ImageResult `json:"results"`
}

// ImageResult Openverse 图片搜索结果，字段与官方 API 对齐。
type ImageResult struct {
	ID                string `json:"id"`
	Title             string `json:"title"`
	ForeignLandingURL string `json:"foreign_landing_url"`
	URL               string `json:"url"`
	Thumbnail         string `json:"thumbnail"`
	Creator           string `json:"creator"`
	CreatorURL        string `json:"creator_url"`
	License           string `json:"license"`
	LicenseVersion    string `json:"license_version"`
	LicenseURL        string `json:"license_url"`
	Provider          string `json:"provider"`
	Source            string `json:"source"`
	Attribution       string `json:"attribution"`
	Width             int    `json:"width"`
	Height            int    `json:"height"`
}

// SearchImages 按关键词、许可范围与分页搜索图片。
// page 从 1 开始；licenses 为逗号分隔的许可列表（如 "by,cc0"）。
func (c *Client) SearchImages(ctx context.Context, keyword, licenses string, page, pageSize int) (*SearchResponse, error) {
	q := url.Values{}
	q.Set("q", keyword)
	q.Set("license", licenses)
	q.Set("page", fmt.Sprintf("%d", page))
	q.Set("page_size", fmt.Sprintf("%d", pageSize))

	body, err := c.get(ctx, searchImagesPath, q)
	if err != nil {
		return nil, err
	}
	rsp := &SearchResponse{}
	if err := json.Unmarshal(body, rsp); err != nil {
		return nil, fmt.Errorf("decode openverse image search response failed with %w", err)
	}
	return rsp, nil
}

func (c *Client) get(ctx context.Context, path string, query url.Values) ([]byte, error) {
	u := c.baseURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request openverse %s failed with %w", path, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read openverse %s response failed with %w", path, err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("request openverse %s failed with status %d: %s", path, resp.StatusCode, body)
	}
	return body, nil
}
