/**
 * @Time: 2026/12/15 12:00
 * @Author: jzechen
 * @File: fetch.go
 * @Software: GoLand toresa
 */

// Package ccsources 是视频/3D 开放许可采集源（#73）的 API 客户端：
// NASA Image and Video Library、Internet Archive、Wikimedia Commons（视频）
// 与 Poly Haven（3D）。四源均无鉴权 REST，端点事实与限速依据见
// docs/integrations/cc-video-3d-sources.md（#70 调研票一手核验）。
// 共享链路：客户端自限速 + 可识别 User-Agent + 429/Retry-After 退避 +
// 响应体限界读取（CODING_STANDARDS 规则 7）。
package ccsources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/jzechen/toresa/pkg/common/limitread"
	"golang.org/x/time/rate"
)

// 429 退避：未带 Retry-After 时的基础退避时长与最大重试次数
const (
	baseBackoff   = time.Second
	maxRetries429 = 3
)

// fetcher 共享的源站取数器：同构复用 openverse 客户端骨架
// （限速/退避/UA），各源以 baseURL + 自有端点方法组合。
type fetcher struct {
	baseURL   string
	userAgent string
	// http API 元数据取数客户端（响应 KB 级，60s 足够）
	http *http.Client
	// downloadHTTP 下载类大文件客户端（NASA 视频 / PolyHaven 模型可达数十
	// 上百 MiB，源站 CDN 在部分网络下限速，实测 ~55 KB/s）：整请求超时按
	// 慢链路下载上限体积给足预算，任务取消仍由请求 ctx 兜底。
	downloadHTTP *http.Client
	limiter      *rate.Limiter
}

// downloadTimeout 下载类大文件的整请求超时（见 fetcher.downloadHTTP）。
const downloadTimeout = 10 * time.Minute

// newFetcher 按源配置构造取数器；interval <= 0 时取 1s 保守缺省。
func newFetcher(baseURL, userAgent string, interval time.Duration) *fetcher {
	if interval <= 0 {
		interval = time.Second
	}
	return &fetcher{
		baseURL:      baseURL,
		userAgent:    userAgent,
		http:         &http.Client{Timeout: 60 * time.Second},
		downloadHTTP: &http.Client{Timeout: downloadTimeout},
		limiter:      rate.NewLimiter(rate.Every(interval), 1),
	}
}

// getJSON 发起限速 GET 并把 200 响应体解码为 out（JSON）。
// 429 优先遵循 Retry-After 退避重试；其余非 200 按失败返回。
func (f *fetcher) getJSON(ctx context.Context, rawURL string, out any) error {
	body, err := f.get(ctx, rawURL)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("decode response of %s failed with %w", redact(rawURL), err)
	}
	return nil
}

// get 限速 GET：返回 200 响应体（已完整读取；API 元数据响应为 KB 级小体，
// 无截断风险，下载类大文件一律走 Download 的限界读取）。
func (f *fetcher) get(ctx context.Context, rawURL string) ([]byte, error) {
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
		}
		if err := f.limiter.Wait(ctx); err != nil {
			return nil, fmt.Errorf("wait rate limiter failed with %w", err)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, err
		}
		// Wikimedia UA 政策 / IA bots 指南：自动化请求必须携带可识别 UA
		req.Header.Set("User-Agent", f.userAgent)
		req.Header.Set("Accept-Encoding", "gzip")

		resp, err := f.http.Do(req)
		if err != nil {
			return nil, fmt.Errorf("request %s failed with %w", redact(rawURL), err)
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxAPIResponseBytes+1))
		_ = resp.Body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("read response of %s failed with %w", redact(rawURL), readErr)
		}
		switch {
		case resp.StatusCode == http.StatusOK:
			return body, nil
		case resp.StatusCode == http.StatusTooManyRequests:
			lastErr = &RateLimitError{RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After"))}
		default:
			return nil, fmt.Errorf("request %s failed with status %d: %s", redact(rawURL), resp.StatusCode, body)
		}
	}
	return nil, fmt.Errorf("request %s still rate limited after %d retries: %w", redact(rawURL), maxRetries429, lastErr)
}

// Download 下载源文件本体：限界读取并探测超限（不静默截断，
// CODING_STANDARDS 规则 7），超限按失败处理。返回内容与 Content-Type。
// 与 API 取数共用限速器——下载也是对源站的请求，退避语义一致。
func (f *fetcher) Download(ctx context.Context, rawURL string, limit int64) ([]byte, string, error) {
	if err := f.limiter.Wait(ctx); err != nil {
		return nil, "", fmt.Errorf("wait rate limiter failed with %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", f.userAgent)
	resp, err := f.downloadHTTP.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("download %s failed with %w", redact(rawURL), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, "", fmt.Errorf("download %s failed with status %d: %s", redact(rawURL), resp.StatusCode, body)
	}
	// 多读 1 字节探测超限：超限按失败处理，不把残缺文件当正常素材入库
	// （limitread.Read 同款语义，#104 收敛；超限按文件语境重述错误信息）
	data, err := limitread.Read(resp.Body, limit)
	if err != nil {
		var over *limitread.OverLimitError
		if errors.As(err, &over) {
			return nil, "", fmt.Errorf("file at %s exceeds %d bytes limit", redact(rawURL), limit)
		}
		return nil, "", fmt.Errorf("read download of %s failed with %w", redact(rawURL), err)
	}
	contentType := resp.Header.Get("Content-Type")
	if contentType == "" || contentType == "application/octet-stream" {
		contentType = http.DetectContentType(data)
	}
	return data, contentType, nil
}

// RateLimitError 源站返回 429。
type RateLimitError struct {
	RetryAfter time.Duration
}

func (e *RateLimitError) Error() string {
	return "source rate limit exceeded"
}

// maxAPIResponseBytes API 元数据响应体的防御性上限（真实响应为 KB 级）
const maxAPIResponseBytes = 32 << 20 // 32 MiB（Poly Haven 全量索引为最大合法响应）

// parseRetryAfter 解析 Retry-After 头（秒）；非法/缺失返回 0。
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

// redact 去除 URL 上的 utm_* 追踪参数（Commons 大文件直链实测携带），
// 避免把追踪参数写进错误日志。
func redact(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	q := u.Query()
	changed := false
	for key := range q {
		if len(key) > 4 && key[:4] == "utm_" {
			q.Del(key)
			changed = true
		}
	}
	if !changed {
		return rawURL
	}
	u.RawQuery = q.Encode()
	return u.String()
}
