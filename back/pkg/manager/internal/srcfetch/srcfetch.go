/**
 * @Time: 2026/12/16 10:00
 * @Author: jzechen
 * @File: srcfetch.go
 * @Software: GoLand toresa
 */

// Package srcfetch 是来源站点客户端（ccsources、openverse）共享的取数退避
// 内核：429 退避（Retry-After 优先、指数退避兜底、最多 MaxRetries429 次）、
// Retry-After 解析与 RateLimitError 语义（#102）。各客户端保留自有的限速器、
// http.Client 与请求构造，仅将重试循环委托给本包，行为与原两份逐行等价。
package srcfetch

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"
)

// 429 退避：未带 Retry-After 时的基础退避时长与最大重试次数
const (
	// BaseBackoff 未带 Retry-After 时的基础退避时长（按尝试次数指数放大）
	BaseBackoff = time.Second
	// MaxRetries429 遇 429 的最大重试次数
	MaxRetries429 = 3
)

// baseBackoff 当前生效的基础退避时长：生产恒等于 BaseBackoff；测试注入
// 短值避免真睡（导出方 ccsources/openverse 以 const 引用 BaseBackoff，不感知此变量）。
var baseBackoff = BaseBackoff

// RateLimitError 源站返回 429。
type RateLimitError struct {
	RetryAfter time.Duration
}

func (e *RateLimitError) Error() string {
	return "source rate limit exceeded"
}

// ParseRetryAfter 解析 Retry-After 头（秒）；非法/缺失返回 0。
func ParseRetryAfter(v string) time.Duration {
	if v == "" {
		return 0
	}
	sec, err := strconv.Atoi(v)
	if err != nil || sec < 0 {
		return 0
	}
	return time.Duration(sec) * time.Second
}

// AttemptFunc 执行一次取数尝试：attempt 为本次尝试序号（0 起）。
// 返回 *RateLimitError 表示本次尝试遇 429（携带解析后的 Retry-After），
// 由 Retry 退避后重试；其余错误不重试原样返回；成功返回响应体。
type AttemptFunc func(attempt int) ([]byte, error)

// Retry 以 429 退避语义执行 attempt（#102 前为 ccsources/openverse 各持一份）：
// attempt 返回 *RateLimitError 时先退避再重试——优先遵循其 Retry-After，否则
// 按 BaseBackoff 指数退避，最多 MaxRetries429 次；退避期间 ctx 取消立即返回。
// 超过次数仍被限流时返回 "request <label> still rate limited ..."，label 由
// 调用方传入（如脱敏后的 URL），保持各包原有错误文案不变。
func Retry(ctx context.Context, label string, attempt AttemptFunc) ([]byte, error) {
	var lastErr error
	for i := 0; i <= MaxRetries429; i++ {
		if i > 0 {
			// 429 退避：优先遵循 Retry-After，否则指数退避
			backoff := baseBackoff << (i - 1)
			var rlErr *RateLimitError
			if errors.As(lastErr, &rlErr) && rlErr.RetryAfter > 0 {
				backoff = rlErr.RetryAfter
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(backoff):
			}
		}
		body, err := attempt(i)
		if err == nil {
			return body, nil
		}
		if _, ok := err.(*RateLimitError); !ok {
			return nil, err
		}
		lastErr = err
	}
	return nil, fmt.Errorf("request %s still rate limited after %d retries: %w", label, MaxRetries429, lastErr)
}
