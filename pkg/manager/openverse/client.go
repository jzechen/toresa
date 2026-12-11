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
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// 图片搜索端点（MVP 只需 /v1/images/）
const searchImagesPath = "/images/"

// OAuth2 client credentials 换 token 端点（仅接受 form-urlencoded）
const authTokenPath = "/auth_tokens/token/"

// token 提前刷新余量，避免临界过期
const tokenRefreshMargin = 60 * time.Second

// 429 退避：未带 Retry-After 时的基础退避时长与最大重试次数
const (
	baseBackoff   = time.Second
	maxRetries429 = 3
)

// Client Openverse API 客户端。
// 配置了 API key 时按 OAuth2 client credentials 获取并缓存 Bearer token
// （约 10 小时过期，提前刷新）；否则匿名访问。
// 客户端自限速（requestInterval）+ 429 退避，遵循 Openverse 使用条款。
type Client struct {
	baseURL      string
	clientID     string
	clientSecret string
	http         *http.Client
	limiter      *rate.Limiter

	tokenMu     sync.Mutex
	accessToken string
	tokenExpiry time.Time
}

// NewClient 按 OpenverseConfig 构造客户端。
func NewClient(cfg *ClientConfig) *Client {
	interval := cfg.RequestInterval
	if interval <= 0 {
		interval = 500 * time.Millisecond
	}
	return &Client{
		baseURL:      cfg.BaseURL,
		clientID:     cfg.ClientID,
		clientSecret: cfg.ClientSecret,
		http:         &http.Client{Timeout: 30 * time.Second},
		limiter:      rate.NewLimiter(rate.Every(interval), 1),
	}
}

// ClientConfig 构造客户端所需的配置（与 config.OpenverseConfig 解耦，便于测试）。
type ClientConfig struct {
	BaseURL         string
	ClientID        string
	ClientSecret    string
	RequestInterval time.Duration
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

	// 客户端自限速：相邻请求间隔不低于配置值，遵循 Openverse 使用条款
	if err := c.limiter.Wait(ctx); err != nil {
		return nil, fmt.Errorf("wait rate limiter failed with %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	if err := c.authorize(ctx, req); err != nil {
		return nil, err
	}

	var lastErr error
	for attempt := 0; attempt <= maxRetries429; attempt++ {
		if attempt > 0 {
			// 429 退避：优先遵循 Retry-After，否则指数退避
			backoff := baseBackoff << (attempt - 1)
			if ra := lastErr.(*RateLimitError).RetryAfter; ra > 0 {
				backoff = ra
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(backoff):
			}
			if err := c.limiter.Wait(ctx); err != nil {
				return nil, err
			}
		}
		resp, err := c.http.Do(req)
		if err != nil {
			return nil, fmt.Errorf("request openverse %s failed with %w", path, err)
		}
		body, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("read openverse %s response failed with %w", path, readErr)
		}
		switch {
		case resp.StatusCode == http.StatusOK:
			return body, nil
		case resp.StatusCode == http.StatusTooManyRequests:
			lastErr = &RateLimitError{RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After"))}
		default:
			return nil, fmt.Errorf("request openverse %s failed with status %d: %s", path, resp.StatusCode, body)
		}
	}
	return nil, fmt.Errorf("request openverse %s still rate limited after %d retries: %w", path, maxRetries429, lastErr)
}

// authorize 为请求附加 Authorization 头；匿名模式不附加。
func (c *Client) authorize(ctx context.Context, req *http.Request) error {
	if c.clientID == "" || c.clientSecret == "" {
		return nil
	}
	token, err := c.getAccessToken(ctx)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	return nil
}

// getAccessToken 获取缓存的 access_token，过期前 60s 自动重新获取。
func (c *Client) getAccessToken(ctx context.Context) (string, error) {
	c.tokenMu.Lock()
	defer c.tokenMu.Unlock()

	if c.accessToken != "" && time.Now().Before(c.tokenExpiry) {
		return c.accessToken, nil
	}

	form := url.Values{}
	form.Set("client_id", c.clientID)
	form.Set("client_secret", c.clientSecret)
	form.Set("grant_type", "client_credentials")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+authTokenPath, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	// 换 token 同样遵守限速
	if err := c.limiter.Wait(ctx); err != nil {
		return "", fmt.Errorf("wait rate limiter failed with %w", err)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("request openverse token failed with %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("read openverse token response failed with %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("request openverse token failed with status %d: %s", resp.StatusCode, body)
	}

	var tokenRsp struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &tokenRsp); err != nil {
		return "", fmt.Errorf("decode openverse token response failed with %w", err)
	}
	if tokenRsp.AccessToken == "" {
		return "", fmt.Errorf("openverse token response has empty access_token")
	}

	c.accessToken = tokenRsp.AccessToken
	c.tokenExpiry = time.Now().Add(time.Duration(tokenRsp.ExpiresIn)*time.Second - tokenRefreshMargin)
	return c.accessToken, nil
}

// RateLimitError Openverse 返回 429。
type RateLimitError struct {
	RetryAfter time.Duration
}

func (e *RateLimitError) Error() string {
	return "openverse rate limit exceeded"
}

func parseRetryAfter(v string) time.Duration {
	if v == "" {
		return 0
	}
	sec, err := strconv.Atoi(v)
	if err != nil || sec < 0 {
		return 0
	}
	return time.Duration(sec) * time.Second
}
