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
	"strings"
	"sync"
	"time"

	"github.com/jzechen/toresa/pkg/manager/internal/srcfetch"
	"golang.org/x/time/rate"
)

// 搜索端点：/v1/images/ 与 /v1/audio/ 同构（音频 #63 复用同一请求/限速/退避链路）
const (
	searchImagesPath = "/images/"
	searchAudioPath  = "/audio/"
)

// OAuth2 client credentials 换 token 端点（仅接受 form-urlencoded）
const authTokenPath = "/auth_tokens/token/"

// token 提前刷新余量，避免临界过期
const tokenRefreshMargin = 60 * time.Second

// 429 退避常量收敛于共享包 srcfetch（#102）；baseBackoff 保留为包内别名，
// 供既有测试引用同一份基础退避时长。
const baseBackoff = srcfetch.BaseBackoff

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

// SearchResponse Openverse 搜索响应；images/audio 端点同构，结果条目类型不同。
type SearchResponse[T any] struct {
	ResultCount int `json:"result_count"`
	PageCount   int `json:"page_count"`
	PageSize    int `json:"page_size"`
	Page        int `json:"page"`
	Results     []T `json:"results"`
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

// FlexibleString 兼容 JSON 标量类型漂移的字符串字段：解码字符串原样保存，
// 数字转文本保存，null 归空串。Openverse 音频结果的 sample_rate 实测同
// 一端点会按来源下发 "44100"（字符串）、44100（数字）或 null，固定 string
// 会让整页搜索直接解码失败。
type FlexibleString string

// UnmarshalJSON 接受 JSON 字符串、数字与 null。
func (s *FlexibleString) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		*s = ""
		return nil
	}
	if len(data) > 0 && data[0] == '"' {
		var v string
		if err := json.Unmarshal(data, &v); err != nil {
			return err
		}
		*s = FlexibleString(v)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(data, &n); err != nil {
		return fmt.Errorf("flexible string: %w", err)
	}
	*s = FlexibleString(n.String())
	return nil
}

// AudioResult Openverse 音频搜索结果（GET /v1/audio/，#63）。
// duration 为毫秒；filetype 为容器/编码格式（mp3/ogg/wav…）；
// sample_rate 按来源可能是字符串、数字或 null（见 FlexibleString）。
type AudioResult struct {
	ID                string         `json:"id"`
	Title             string         `json:"title"`
	ForeignLandingURL string         `json:"foreign_landing_url"`
	URL               string         `json:"url"`
	Thumbnail         string         `json:"thumbnail"`
	Creator           string         `json:"creator"`
	CreatorURL        string         `json:"creator_url"`
	License           string         `json:"license"`
	LicenseVersion    string         `json:"license_version"`
	LicenseURL        string         `json:"license_url"`
	Provider          string         `json:"provider"`
	Source            string         `json:"source"`
	Attribution       string         `json:"attribution"`
	Duration          int            `json:"duration"` // 毫秒
	BitRate           int            `json:"bit_rate"`
	SampleRate        FlexibleString `json:"sample_rate"`
	Filetype          string         `json:"filetype"`
}

// SearchImages 按关键词、许可范围与分页搜索图片。
// page 从 1 开始；licenses 为逗号分隔的许可列表（如 "by,cc0"）。
func (c *Client) SearchImages(ctx context.Context, keyword, licenses string, page, pageSize int) (*SearchResponse[ImageResult], error) {
	return search[ImageResult](ctx, c, searchImagesPath, keyword, licenses, page, pageSize)
}

// SearchAudio 按关键词、许可范围与分页搜索音频（GET /v1/audio/，端点同构 #63）。
func (c *Client) SearchAudio(ctx context.Context, keyword, licenses string, page, pageSize int) (*SearchResponse[AudioResult], error) {
	return search[AudioResult](ctx, c, searchAudioPath, keyword, licenses, page, pageSize)
}

// search 泛型搜索：images/audio 共用 query 构造、限速与 429 退避。
func search[T any](ctx context.Context, c *Client, path, keyword, licenses string, page, pageSize int) (*SearchResponse[T], error) {
	q := url.Values{}
	q.Set("q", keyword)
	q.Set("license", licenses)
	q.Set("page", fmt.Sprintf("%d", page))
	q.Set("page_size", fmt.Sprintf("%d", pageSize))

	body, err := c.get(ctx, path, q)
	if err != nil {
		return nil, err
	}
	rsp := &SearchResponse[T]{}
	if err := json.Unmarshal(body, rsp); err != nil {
		return nil, fmt.Errorf("decode openverse %s search response failed with %w", path, err)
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

	// 429 退避（Retry-After 优先、指数退避兜底、最多 3 次）委托共享
	// srcfetch.Retry：退避后重试前仍遵守自限速；429 错误文案为共享
	// srcfetch.RateLimitError 的 "source rate limit exceeded"（#102 收敛前
	// 本包逐行实现的 "openverse rate limit exceeded" 已退役，全仓无断言依赖旧文案）。
	return srcfetch.Retry(ctx, "openverse "+path, func(attempt int) ([]byte, error) {
		if attempt > 0 {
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
			return nil, &srcfetch.RateLimitError{RetryAfter: srcfetch.ParseRetryAfter(resp.Header.Get("Retry-After"))}
		default:
			return nil, fmt.Errorf("request openverse %s failed with status %d: %s", path, resp.StatusCode, body)
		}
	})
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

// RateLimitError Openverse 返回 429（语义与实现见共享包 srcfetch）。
type RateLimitError = srcfetch.RateLimitError
