/**
 * @Time: 2026/12/16 11:00
 * @Author: jzechen
 * @File: srcfetch_test.go
 * @Software: GoLand toresa
 */

package srcfetch

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// fakeSource httptest 假源站：按 script 逐次响应，记录请求次数。
// script 入参为本次请求的序号（1 起），返回状态码与 Retry-After 头。
type fakeSource struct {
	srv    *httptest.Server
	calls  int32
	script func(call int) (status int, retryAfter string)
}

func newFakeSource(t *testing.T, script func(call int) (status int, retryAfter string)) *fakeSource {
	t.Helper()
	fs := &fakeSource{script: script}
	fs.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := atomic.AddInt32(&fs.calls, 1)
		status, retryAfter := fs.script(int(call))
		if retryAfter != "" {
			w.Header().Set("Retry-After", retryAfter)
		}
		w.WriteHeader(status)
	}))
	t.Cleanup(fs.srv.Close)
	return fs
}

// get 构造 AttemptFunc：把假源站响应折叠为 Retry 语义（429 → RateLimitError），
// 与 ccsources/openverse 收敛后的调用点同构。
func (fs *fakeSource) get(ctx context.Context) func(attempt int) ([]byte, error) {
	return func(int) ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, fs.srv.URL, nil)
		if err != nil {
			return nil, err
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		switch {
		case resp.StatusCode == http.StatusTooManyRequests:
			return nil, &RateLimitError{RetryAfter: ParseRetryAfter(resp.Header.Get("Retry-After"))}
		case resp.StatusCode != http.StatusOK:
			return nil, fmt.Errorf("source status %d", resp.StatusCode)
		}
		return []byte("ok"), nil
	}
}

// shortenBaseBackoff 注入短基础退避（避免真睡），测试结束恢复。
func shortenBaseBackoff(t *testing.T, d time.Duration) {
	t.Helper()
	old := baseBackoff
	baseBackoff = d
	t.Cleanup(func() { baseBackoff = old })
}

// attemptAt 记录每次尝试的时刻，供退避时序断言（单 in-flight，无并发）。
type attemptAt struct{ at []time.Time }

func (a *attemptAt) mark() { a.at = append(a.at, time.Now()) }

func (a *attemptAt) gap(i int) time.Duration { return a.at[i+1].Sub(a.at[i]) }

func TestParseRetryAfter(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want time.Duration
	}{
		{"missing", "", 0},
		{"zero seconds", "0", 0},
		{"seconds", "3", 3 * time.Second},
		{"negative", "-2", 0},
		{"not a number", "abc", 0},
		{"fractional", "1.5", 0},
		// 内核与收敛前两份实现逐行等价（#102）：仅解析整数秒，
		// HTTP-date 形态落 0，由 Retry 回落指数退避兜底。
		{"http-date", "Wed, 21 Oct 2026 07:28:00 GMT", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, ParseRetryAfter(tc.in))
		})
	}
}

func TestRetrySuccessFirstAttempt(t *testing.T) {
	fs := newFakeSource(t, func(int) (int, string) { return http.StatusOK, "" })
	body, err := Retry(context.Background(), "test", fs.get(context.Background()))
	require.NoError(t, err)
	require.Equal(t, "ok", string(body))
	require.Equal(t, int32(1), atomic.LoadInt32(&fs.calls), "成功即停，不空转")
}

func TestRetryAfterSecondsPriority(t *testing.T) {
	// Retry-After 优先于指数退避：RateLimitError 携带短 RetryAfter 直填
	// （真端点回 "1" 即 1s，慢；优先级语义用注入短值验证），
	// 若误走指数退避则退避 ≥ 1s+2s。
	var marks attemptAt
	_, err := Retry(context.Background(), "test", func(attempt int) ([]byte, error) {
		marks.mark()
		switch attempt {
		case 0, 1:
			return nil, &RateLimitError{RetryAfter: 5 * time.Millisecond}
		default:
			return []byte("ok"), nil
		}
	})
	require.NoError(t, err)
	require.Len(t, marks.at, 3)
	require.GreaterOrEqual(t, marks.gap(0), 5*time.Millisecond, "须遵循 Retry-After")
	require.GreaterOrEqual(t, marks.gap(1), 5*time.Millisecond, "须遵循 Retry-After")
	require.Less(t, marks.gap(0)+marks.gap(1), BaseBackoff, "Retry-After 须优先于指数退避")
}

func TestRetryAfterHTTPDateFallsBack(t *testing.T) {
	shortenBaseBackoff(t, 10*time.Millisecond)
	httpDate := "Wed, 21 Oct 2026 07:28:00 GMT"
	fs := newFakeSource(t, func(call int) (int, string) {
		if call == 1 {
			return http.StatusTooManyRequests, httpDate
		}
		return http.StatusOK, ""
	})
	var marks attemptAt
	_, err := Retry(context.Background(), "test", func(int) ([]byte, error) {
		marks.mark()
		return fs.get(context.Background())(0)
	})
	require.NoError(t, err)
	require.Equal(t, int32(2), atomic.LoadInt32(&fs.calls))
	// HTTP-date 解析落 0 → 回落指数退避（注入短值），不得把日期误当秒数
	require.GreaterOrEqual(t, marks.gap(0), 10*time.Millisecond)
	require.Less(t, marks.gap(0), BaseBackoff)
}

func TestRetryAfterZeroFallsBackToExponential(t *testing.T) {
	shortenBaseBackoff(t, 10*time.Millisecond)
	fs := newFakeSource(t, func(call int) (int, string) {
		if call == 1 {
			return http.StatusTooManyRequests, "0"
		}
		return http.StatusOK, ""
	})
	var marks attemptAt
	_, err := Retry(context.Background(), "test", func(int) ([]byte, error) {
		marks.mark()
		return fs.get(context.Background())(0)
	})
	require.NoError(t, err)
	require.Equal(t, int32(2), atomic.LoadInt32(&fs.calls))
	require.GreaterOrEqual(t, marks.gap(0), 10*time.Millisecond, "Retry-After 0 须回落指数退避，不得零等待打爆源站")
	require.Less(t, marks.gap(0), BaseBackoff)
}

func TestExponentialBackoffSequence(t *testing.T) {
	shortenBaseBackoff(t, 50*time.Millisecond)
	fs := newFakeSource(t, func(call int) (int, string) {
		if call <= 3 {
			return http.StatusTooManyRequests, ""
		}
		return http.StatusOK, ""
	})
	var marks attemptAt
	_, err := Retry(context.Background(), "test", func(int) ([]byte, error) {
		marks.mark()
		return fs.get(context.Background())(0)
	})
	require.NoError(t, err)
	require.Equal(t, int32(4), atomic.LoadInt32(&fs.calls))
	// 退避序列 1<<n：50ms → 100ms → 200ms（下界钉住指数，上界钉住未按秒真睡）
	require.GreaterOrEqual(t, marks.gap(0), 50*time.Millisecond)
	require.GreaterOrEqual(t, marks.gap(1), 100*time.Millisecond)
	require.GreaterOrEqual(t, marks.gap(2), 200*time.Millisecond)
	require.Greater(t, marks.gap(1), marks.gap(0), "退避须逐次放大")
	require.Greater(t, marks.gap(2), marks.gap(1), "退避须继续放大")
	require.Less(t, marks.gap(0)+marks.gap(1)+marks.gap(2), BaseBackoff, "须用注入短值，非真实秒级退避")
}

func TestRetryGivesUpAfterMaxRetries(t *testing.T) {
	shortenBaseBackoff(t, time.Millisecond)
	fs := newFakeSource(t, func(int) (int, string) { return http.StatusTooManyRequests, "" })
	_, err := Retry(context.Background(), "https://example.test/redacted", fs.get(context.Background()))
	require.Error(t, err)
	require.Contains(t, err.Error(), "still rate limited")
	require.Contains(t, err.Error(), fmt.Sprintf("after %d retries", MaxRetries429))
	require.Contains(t, err.Error(), "https://example.test/redacted", "label（脱敏 URL）须保留在错误文案")
	var rlErr *RateLimitError
	require.ErrorAs(t, err, &rlErr, "最后错误须以 %w 链入")
	require.Equal(t, int32(MaxRetries429+1), atomic.LoadInt32(&fs.calls))
}

func TestRetryNon429Immediate(t *testing.T) {
	fs := newFakeSource(t, func(int) (int, string) { return http.StatusForbidden, "" })
	_, err := Retry(context.Background(), "test", fs.get(context.Background()))
	require.Error(t, err)
	require.NotErrorIs(t, err, &RateLimitError{})
	require.Equal(t, int32(1), atomic.LoadInt32(&fs.calls), "非 429 错误立即返回，不重试")
}

func TestRetryCtxCancelDuringBackoff(t *testing.T) {
	shortenBaseBackoff(t, 100*time.Millisecond)
	fs := newFakeSource(t, func(int) (int, string) { return http.StatusTooManyRequests, "" })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, err := Retry(ctx, "test", func(attempt int) ([]byte, error) {
		body, aerr := fs.get(ctx)(attempt)
		cancel() // 首次 429 已返回，退避期间取消
		return body, aerr
	})
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, int32(1), atomic.LoadInt32(&fs.calls))
}

func TestRetryStopsOnSuccessAfterRetries(t *testing.T) {
	shortenBaseBackoff(t, time.Millisecond)
	fs := newFakeSource(t, func(call int) (int, string) {
		if call == 1 {
			return http.StatusTooManyRequests, ""
		}
		return http.StatusOK, ""
	})
	body, err := Retry(context.Background(), "test", fs.get(context.Background()))
	require.NoError(t, err)
	require.Equal(t, "ok", string(body))
	require.Equal(t, int32(2), atomic.LoadInt32(&fs.calls), "重试后成功即停，不空转")
}
