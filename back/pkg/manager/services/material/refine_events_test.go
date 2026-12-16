/**
 * @Time: 2026/12/16 18:00
 * @Author: jzechen
 * @File: refine_events_test.go
 * @Software: GoLand toresa
 */

package material_test

// 改造/初筛/终审流程事件（#117，spec material-lineage §5）：真实流水线
//（采集 → 改造 → 初筛 → 终审）驱动，经 GET /material/events 断言事件序列、
// 谱系锚点（source/task/asset/attempt）与 detail 白名单摘要。
// 复用 events_test.go 的 listEvents/eventStr 断言工具。

import (
	"net/http"
	"testing"

	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/stretchr/testify/require"
)

// triggerImageRefinement 对一批图像源素材触发再生成并等待任务终态。
func triggerImageRefinement(t *testing.T, h http.Handler, sourceIDs []string, variantCount int) string {
	t.Helper()
	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       sourceIDs,
		"captionProfile":  "vlm-caption",
		"generateProfile": "image-gen",
		"variantCount":    variantCount,
	})
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)
	terminal := waitRefinementTerminal(t, h, taskID)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)
	return taskID
}

// TestRefineTaskEvents 一次成功改造的事件序列（#117 验收 1）：
// task.started → 逐源 caption.started/succeeded 与 attempt.started →
// 逐变体 variant.generated → task.finished；事件带 source/task/attempt 锚点，
// 变体事件带 assetID 与 seed/variantNo 摘要，stage 全部为 refine。
func TestRefineTaskEvents(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	sourceIDs := collectSomeSources(t, h, mgo, "dog", 1)
	require.Len(t, sourceIDs, 2)
	taskID := triggerImageRefinement(t, h, sourceIDs, 4)

	events := listEvents(t, h, "taskID="+taskID+"&limit=200")
	require.NotEmpty(t, events)

	// 首尾：任务开始（info）/ 结束（成功为 info）
	require.Equal(t, "refine.task.started", eventStr(events[0], "event"))
	require.Equal(t, "refine", eventStr(events[0], "stage"))
	last := events[len(events)-1]
	require.Equal(t, "refine.task.finished", eventStr(last, "event"))
	require.Equal(t, "info", eventStr(last, "level"))

	captionStarted, captionOK, attemptStarted, generated := 0, 0, 0, 0
	for _, evt := range events {
		require.Equal(t, taskID, eventStr(evt, "taskID"))
		switch eventStr(evt, "event") {
		case "caption.started":
			captionStarted++
			require.Equal(t, "caption", eventStr(evt, "stage"), "caption 事件 stage=caption")
			require.NotEmpty(t, eventStr(evt, "sourceID"), "caption 事件应带 sourceID")
		case "caption.succeeded":
			captionOK++
		case "refine.attempt.started":
			attemptStarted++
			require.NotEmpty(t, eventStr(evt, "sourceID"))
		case "refine.variant.generated":
			generated++
			require.NotEmpty(t, eventStr(evt, "sourceID"))
			require.NotEmpty(t, eventStr(evt, "assetID"), "变体事件应带 assetID 锚点")
			require.Equal(t, float64(1), evt["attempt"], "变体事件应带尝试号")
			detail := evt["detail"].(map[string]interface{})
			require.Greater(t, detail["variantNo"], float64(0), "变体事件应带变体序号")
			require.NotEmpty(t, detail["seed"], "变体事件应带 seed（参数摘要）")
			require.NotEmpty(t, detail["model"], "变体事件应带模型名")
		}
	}
	require.Equal(t, 2, captionStarted, "两源各一次 caption.started")
	require.Equal(t, 2, captionOK)
	require.Equal(t, 2, attemptStarted, "两源各一次 attempt.started")
	require.Equal(t, 8, generated, "2 源 × 4 变体")
}
