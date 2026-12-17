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
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	managergin "github.com/jzechen/toresa/pkg/manager/server/engine/gin"
	"github.com/jzechen/toresa/pkg/manager/services"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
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
// （error 级收尾）；生成故障 → variant.failed（带变体序号与错误消息），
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

	// 级别筛选（验收：日志页签可按阶段与级别筛选）：level=error 只返回
	// error 级事件，与 stage 过滤同为 AND
	errorOnly := listEvents(t, h, "taskID="+taskID+"&stage=refine&level=error&limit=200")
	require.NotEmpty(t, errorOnly)
	for _, evt := range errorOnly {
		require.Equal(t, "error", eventStr(evt, "level"), "level=error 只应返回错误级: %v", evt)
	}

	// 脱敏（spec §5 / 验收 4）：错误消息入库，原始堆栈不入库
	for _, evt := range append(listEvents(t, h, "taskID="+taskID+"&limit=200"), listEvents(t, h, "taskID="+taskID2+"&limit=200")...) {
		raw, err := json.Marshal(evt)
		require.NoError(t, err)
		require.NotContains(t, string(raw), "goroutine", "事件不得泄露堆栈")
		require.NotContains(t, string(raw), "sk-", "事件不得泄露密钥")
	}
}

// TestScreenVariantResultEvents 初筛结果事件（#117，spec §5 screen 阶段）：
// 图像初筛逐变体落 screen.variant.result（分数/淘汰原因/级别），事件带
// source/task/asset/attempt 四级锚点；评分调用序与变体处理序一致（确定性）。
func TestScreenVariantResultEvents(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	// 评分按调用序循环取用：4 变体 → 2.5/7.5/2.5/7.5。wire 形状与音频评分
	// 同款 OpenAI 兼容 chat/completions（parseScore 从回复提数字），复用假服务端
	score := newFakeAudioScore(t, 2.5, 7.5)
	mgo := startMongo(t)
	cfg := newTestConfig(fakeOV.baseURL())
	cfg.Generation = config.GenerationConfig{
		Profiles: []config.ProviderProfile{
			{Name: "vlm-caption", Type: "caption", BaseURL: fakeGen.server.URL, APIKey: "sk-cap", Model: "qwen-vl"},
			{Name: "image-gen", Type: "generate", BaseURL: fakeGen.server.URL, APIKey: "sk-gen", Model: "wanx-v1"},
			{Name: "image-score", Type: config.ProviderTypeScore, BaseURL: score.server.URL, APIKey: "sk-score", Model: "aesthetic-v1"},
		},
		Screening: config.ScreeningConfig{
			Profile:            "image-score",
			AestheticThreshold: 5,
			DedupDistance:      10,
		},
	}
	_, storageCfg := startMinIOStorage(t)
	cfg.Storage = storageCfg
	h := managergin.NewGinEngine(services.NewHandler(cfg, mgo)).CreateHandler()

	sourceIDs := collectSomeSources(t, h, mgo, "dog", 1)
	require.Len(t, sourceIDs, 2)
	taskID := triggerImageRefinement(t, h, sourceIDs[:1], 4)

	screened := listEvents(t, h, "taskID="+taskID+"&stage=screen&limit=200")
	require.Len(t, screened, 4, "每变体一条初筛结果")
	// 期望序列：低分淘汰 / 高分过筛 / 低分淘汰 / 与 v2 同图判重淘汰
	wantScore := []float64{2.5, 7.5, 2.5, 7.5}
	wantReason := []string{"score_below_threshold", "", "score_below_threshold", mdb.AssetRejectDuplicate}
	wantLevel := []string{"warn", "info", "warn", "warn"}
	for i, evt := range screened {
		require.Equal(t, "screen", eventStr(evt, "stage"))
		require.Equal(t, "screen.variant.result", eventStr(evt, "event"), "seq %d: %v", i, evt)
		require.NotEmpty(t, eventStr(evt, "sourceID"))
		require.NotEmpty(t, eventStr(evt, "assetID"), "初筛事件应带变体锚点")
		require.Equal(t, float64(1), evt["attempt"])
		detail := evt["detail"].(map[string]interface{})
		require.Equal(t, wantScore[i], detail["score"], "seq %d", i)
		require.Equal(t, wantLevel[i], eventStr(evt, "level"), "seq %d", i)
		require.Equal(t, wantReason[i], detailStr(detail, "rejectReason"), "seq %d", i)
	}
}

// detailStr 取事件 detail 字段字符串值（omitempty 缺省字段归空串）。
func detailStr(detail map[string]interface{}, key string) string {
	v, _ := detail[key].(string)
	return v
}

// TestScreenVariantRuleEvent 初筛本地规则命中事件（#117：规则命中进事件，
// 不止 klog）：超时长上限的音频变体被规则层淘汰，事件带 rule 短标识、
// score_below_threshold 淘汰原因与 warn 级别。
func TestScreenVariantRuleEvent(t *testing.T) {
	ace := newFakeACEStep(t)
	ace.payload = func(call int) []byte {
		return screenWavTone(t, 8.0, screenToneAmp) // 8s，超过 4s 上限
	}
	score := newFakeAudioScore(t, 8)
	h, mgo, store := audioScreeningEngine(t, ace, score, config.ScreeningConfig{
		Audio: config.AudioScreeningConfig{
			Profile:       "audio-score",
			MaxDurationMs: 4000,
		},
	})

	sourceID := insertWavAudioSource(t, mgo, store, "rule-evt", screenWavTone(t, 3.0, screenToneAmp))
	terminal := triggerAudioRefinement(t, h, sourceID, 4)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"])
	taskID := terminal["taskID"].(string)

	screened := listEvents(t, h, "taskID="+taskID+"&stage=screen&limit=200")
	require.Len(t, screened, 4, "每变体一条初筛结果")
	evt := screened[0]
	require.Equal(t, "screen.variant.result", eventStr(evt, "event"))
	require.Equal(t, "warn", eventStr(evt, "level"))
	detail := evt["detail"].(map[string]interface{})
	require.Equal(t, "max_duration", detail["rule"], "规则命中应进事件: %v", evt)
	require.Equal(t, mdb.AssetRejectLowScore, detail["rejectReason"])
	require.NotContains(t, detail, "score", "规则层淘汰不打分（0=无值哨兵，序列化省略）")
	require.NotEmpty(t, eventStr(evt, "assetID"))
}

// TestReviewDecisionEvent 终审裁决事件（#117，spec §5 review 阶段）：
// 上架/淘汰各落一条 review.decision（决策值进 detail），事件带
// asset/source/task/attempt 全锚点；被拒素材不产生事件（状态机未流转）。
func TestReviewDecisionEvent(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)
	token := reviewQueueLogin(t, h)

	sourceID, assetIDs := refineOneSource(t, h, mgo, "dog")

	// 上架：事件带决策值与全锚点
	require.Equal(t, http.StatusOK, postDecision(t, h, token, assetIDs[0], "publish", "json"))
	// 重复裁决（已上架再裁决）：409 冲突，状态机未流转，不发事件
	require.Equal(t, http.StatusConflict, postDecision(t, h, token, assetIDs[0], "reject", "json"))

	events := listEvents(t, h, "sourceID="+sourceID+"&stage=review&limit=200")
	require.Len(t, events, 1, "仅成功流转的裁决发事件")
	evt := events[0]
	require.Equal(t, "review.decision", eventStr(evt, "event"))
	require.Equal(t, "info", eventStr(evt, "level"))
	require.Equal(t, "review", eventStr(evt, "stage"))
	require.Equal(t, assetIDs[0], eventStr(evt, "assetID"), "事件应带变体锚点")
	require.Equal(t, sourceID, eventStr(evt, "sourceID"), "事件应带来源锚点")
	require.Equal(t, "publish", evt["detail"].(map[string]interface{})["decision"])

	// 淘汰另一变体：决策值 reject
	require.Equal(t, http.StatusOK, postDecision(t, h, token, assetIDs[1], "reject", "json"))
	events = listEvents(t, h, "sourceID="+sourceID+"&stage=review&limit=200")
	require.Len(t, events, 2)
	last := events[len(events)-1]
	require.Equal(t, "reject", last["detail"].(map[string]interface{})["decision"])
}

// TestEventsMultiTaskAnchor 多任务锚点 OR（#116 交接：日志页签把历次改造
// 任务也纳入）：refine.task.started/finished 只带 task_id，仅按 sourceID 锚点
// 查不到；sourceID + 采集任务 ID + 改造任务 ID 三个锚点一次取全该源的
// 完整故事（任务级 + 条目级同列，at 升序）。
func TestEventsMultiTaskAnchor(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	// 采集任务：记下 taskID
	cdata := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/collections", map[string]interface{}{
		"keyword": "dog",
		"pages":   1,
	})
	collectTaskID := cdata["taskID"].(string)
	waitTaskDone(t, h, collectTaskID)
	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	cur, err := coll.Find(context.Background(), bson.D{{Key: "keyword", Value: "dog"}}, nil)
	require.NoError(t, err)
	var sources []mdb.SourceMaterial
	require.NoError(t, cur.All(context.Background(), &sources))
	require.NotEmpty(t, sources)
	sourceID := sources[0].Id_

	// 改造任务：记下 taskID
	refineTaskID := triggerImageRefinement(t, h, []string{sourceID}, 4)

	// 仅 sourceID 锚点：任务级事件（refine.task.started/finished）不可见
	onlySource := listEvents(t, h, "sourceID="+sourceID+"&limit=200")
	sawTaskStarted := false
	for _, evt := range onlySource {
		if eventStr(evt, "event") == "refine.task.started" {
			sawTaskStarted = true
		}
	}
	require.False(t, sawTaskStarted, "任务级事件不落 source_id，仅按源锚点查不到")

	// 三锚点 OR：任务级 + 条目级同列
	merged := listEvents(t, h, "sourceID="+sourceID+"&taskID="+collectTaskID+"&taskID="+refineTaskID+"&limit=200")
	require.NotEmpty(t, merged)
	sawRefineStarted, sawCollectStarted, sawOwnCaption, sawOwnSaved := false, false, false, false
	for _, evt := range merged {
		switch eventStr(evt, "event") {
		case "refine.task.started", "refine.task.finished":
			sawRefineStarted = true
			require.Equal(t, refineTaskID, eventStr(evt, "taskID"))
		case "collect.task.started":
			sawCollectStarted = true
		case "caption.succeeded":
			if eventStr(evt, "sourceID") == sourceID {
				sawOwnCaption = true
			}
		case "collect.item.saved":
			if eventStr(evt, "sourceID") == sourceID {
				sawOwnSaved = true
			}
		}
	}
	require.True(t, sawRefineStarted, "改造任务级事件应并入")
	require.True(t, sawCollectStarted, "采集任务级事件应并入")
	require.True(t, sawOwnCaption, "该源 caption 事件应并入")
	require.True(t, sawOwnSaved, "该源条目级采集事件应并入")
}
