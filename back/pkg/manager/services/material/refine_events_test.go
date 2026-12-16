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
	"encoding/json"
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

// TestRefineFailureEvents 失败路径事件（#117 验收 3：失败事件含错误消息、
// 不泄露堆栈）：caption 故障 → caption.failed + attempt.failed + task.finished
//（error 级收尾）；生成故障 → variant.failed（带变体序号与错误消息），
// 两个失败链路都不出现 variant.generated。
func TestRefineFailureEvents(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	sourceIDs := collectSomeSources(t, h, mgo, "dog", 1)
	require.Len(t, sourceIDs, 2)

	// caption 故障：源素材改造失败（任务 1/1 失败）
	fakeGen.setFailures(http.StatusInternalServerError, 0)
	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       sourceIDs[:1],
		"captionProfile":  "vlm-caption",
		"generateProfile": "image-gen",
		"variantCount":    4,
	})
	taskID := data["taskID"].(string)
	terminal := waitRefinementTerminal(t, h, taskID)
	require.Equal(t, mdb.RefineTaskFailed, terminal["status"])

	events := listEvents(t, h, "taskID="+taskID+"&limit=200")
	require.NotEmpty(t, events)
	last := events[len(events)-1]
	require.Equal(t, "refine.task.finished", eventStr(last, "event"), "失败任务以 task.finished 收尾")
	require.Equal(t, "error", eventStr(last, "level"))
	require.NotEmpty(t, last["detail"].(map[string]interface{})["error"], "失败收尾应带错误消息")

	captionFailed, attemptFailed := false, false
	for _, evt := range events {
		switch eventStr(evt, "event") {
		case "caption.failed":
			captionFailed = true
			require.Equal(t, "error", eventStr(evt, "level"))
			require.NotEmpty(t, evt["detail"].(map[string]interface{})["error"])
		case "refine.attempt.failed":
			attemptFailed = true
			require.Equal(t, "error", eventStr(evt, "level"))
		case "refine.variant.generated", "refine.variant.failed":
			t.Fatalf("caption 未跑通不应有变体事件: %v", evt)
		}
	}
	require.True(t, captionFailed, "应发 caption.failed")
	require.True(t, attemptFailed, "应发 attempt.failed")

	// 生成故障：新任务，caption 成功、变体 1 生成失败
	fakeGen.setFailures(0, http.StatusInternalServerError)
	data = doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       sourceIDs[1:],
		"captionProfile":  "vlm-caption",
		"generateProfile": "image-gen",
		"variantCount":    4,
	})
	taskID2 := data["taskID"].(string)
	terminal2 := waitRefinementTerminal(t, h, taskID2)
	require.Equal(t, mdb.RefineTaskFailed, terminal2["status"])

	var variantFailed bool
	for _, evt := range listEvents(t, h, "taskID="+taskID2+"&limit=200") {
		switch eventStr(evt, "event") {
		case "refine.variant.failed":
			variantFailed = true
			require.Equal(t, "error", eventStr(evt, "level"))
			detail := evt["detail"].(map[string]interface{})
			require.Equal(t, float64(1), detail["variantNo"], "首个变体即失败")
			require.NotEmpty(t, detail["error"])
		case "refine.variant.generated":
			t.Fatalf("生成故障不应有 variant.generated: %v", evt)
		}
	}
	require.True(t, variantFailed, "应发 refine.variant.failed")

	// 脱敏（spec §5 / 验收 4）：错误消息入库，原始堆栈不入库
	for _, evt := range append(listEvents(t, h, "taskID="+taskID+"&limit=200"), listEvents(t, h, "taskID="+taskID2+"&limit=200")...) {
		raw, err := json.Marshal(evt)
		require.NoError(t, err)
		require.NotContains(t, string(raw), "goroutine", "事件不得泄露堆栈")
		require.NotContains(t, string(raw), "sk-", "事件不得泄露密钥")
	}
}
