/**
 * @Time: 2026/12/16
 * @Author: jzechen
 * @File: comfyui_poll.go
 * @Software: GoLand toresa
 */

package generation

import (
	"context"
	"fmt"
	"time"
)

// pollComfyOutput ComfyUI history 轮询的公共骨架（waitOutput / waitModelOutput
// 共用，#104 收敛）：每轮调用 poll，done=true 时返回其结果，err 非 nil 直接
// 返回（get/decode/执行失败的错误语义由调用方拼装）；条目未就绪时按适配器的
// pollInterval 间隔等待，超过适配器的 waitTimeout 报执行侧超时（连接拒绝等
// 提交期错误仍即时失败，这里只管已受理任务的等待），ctx 取消即时退出。
// promptID 仅用于超时/取消错误信息。协议不变：仍为 HTTP 轮询（#99 决策）。
func pollComfyOutput[T any](ctx context.Context, a *ComfyUIAdapter, promptID string, poll func() (T, bool, error)) (T, error) {
	deadline := time.Now().Add(a.waitTimeout)
	for {
		out, done, err := poll()
		if done || err != nil {
			return out, err
		}
		if time.Now().After(deadline) {
			var zero T
			return zero, fmt.Errorf("comfyui workflow %s did not finish within %s", promptID, a.waitTimeout)
		}
		select {
		case <-ctx.Done():
			var zero T
			return zero, fmt.Errorf("poll comfyui history canceled with %w", ctx.Err())
		case <-time.After(a.pollInterval):
		}
	}
}
