/**
 * @Time: 2026/12/15 16:30
 * @Author: jzechen
 * @File: collect_save.go
 * @Software: GoLand toresa
 */

package material

import (
	"fmt"

	"k8s.io/klog/v2"
)

// saveEach 逐条落库（音频/视频/3D 采集页共用）：单条失败降级为跳过并记
// 错误日志——慢链路或源站死链只应损失该条素材，不应中止整页任务导致
// 颗粒无收（实测：首条音频下载超时即令整个任务 failed、零数据）。页内
// 全部条目失败仍按失败返回，避免任务假成功、零数据且无错误可查。
// onSkip 单条失败回调（#116 交接 / #117）：视频/3D 的下载/清单取数失败
// 在此发 collect.item.skipped（save_failed），与入库漏斗的 saved/skipped
// 埋点互补；音频 save 函数自带 download_failed 埋点，传 nil 防双发。
func saveEach[T any](items []T, what string, describe func(T) string, save func(T) (bool, error), onSkip func(T, error)) (found, saved int32, err error) {
	var firstErr error
	failed := 0
	for _, item := range items {
		isNew, saveErr := save(item)
		if saveErr != nil {
			if firstErr == nil {
				firstErr = saveErr
			}
			failed++
			if onSkip != nil {
				onSkip(item, saveErr)
			}
			klog.ErrorS(saveErr, "skip failed source material", "what", what, "item", describe(item))
			continue
		}
		found++
		if isNew {
			saved++
		}
	}
	if firstErr != nil && failed == len(items) {
		return found, saved, fmt.Errorf("save all %d %s failed: %w", failed, what, firstErr)
	}
	return found, saved, nil
}
