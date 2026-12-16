/**
 * @Time: 2026/12/16 17:00
 * @Author: jzechen
 * @File: events_test.go
 * @Software: GoLand toresa
 */

package material_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/stretchr/testify/require"
)

// eventEnvelope 统一响应壳（events 端点专用：错误用例也直接看原始状态码）。
type eventEnvelope struct {
	Code int             `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

// doEventsReq 发起请求并返回原始状态码 + 响应壳；不假定 200。
func doEventsReq(t *testing.T, h http.Handler, path string) (int, eventEnvelope) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var env eventEnvelope
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &env), "body: %s", rec.Body.String())
	return rec.Code, env
}

// eventsData 流程事件响应 DTO 的弱类型视图（断言用）。
type eventsData struct {
	Events []map[string]interface{} `json:"events"`
}

// TestMaterialEventsQueryValidation 查询参数校验（#116，spec §5）：
// 谱系锚点（sourceID/taskID/assetID）至少一个；limit 上限 200；after 须为 RFC3339。
func TestMaterialEventsQueryValidation(t *testing.T) {
	fake := newFakeOpenverse(t)
	mgo := startMongo(t)
	h := newTestEngine(t, newTestConfig(fake.baseURL()), mgo)

	// 无任何锚点：400
	code, _ := doEventsReq(t, h, "/v1/collector/manager/material/events")
	require.Equal(t, http.StatusBadRequest, code)

	// limit 超上限（200）：400
	code, _ = doEventsReq(t, h, "/v1/collector/manager/material/events?taskID=t1&limit=201")
	require.Equal(t, http.StatusBadRequest, code)

	// after 非 RFC3339：400
	code, _ = doEventsReq(t, h, "/v1/collector/manager/material/events?taskID=t1&after=not-a-time")
	require.Equal(t, http.StatusBadRequest, code)

	// 合法锚点（任务尚无事件）：200 + 空列表
	code, env := doEventsReq(t, h, "/v1/collector/manager/material/events?taskID=no-such-task")
	require.Equal(t, http.StatusOK, code)
	var data eventsData
	require.NoError(t, json.Unmarshal(env.Data, &data))
	require.Empty(t, data.Events)
}

// listEvents 按查询串拉事件列表（断言前已确认 200）。
func listEvents(t *testing.T, h http.Handler, query string) []map[string]interface{} {
	t.Helper()
	code, env := doEventsReq(t, h, "/v1/collector/manager/material/events?"+query)
	require.Equal(t, http.StatusOK, code, "query: %s", query)
	var data eventsData
	require.NoError(t, json.Unmarshal(env.Data, &data))
	return data.Events
}

// eventStr 取事件字段字符串值。
func eventStr(evt map[string]interface{}, key string) string {
	v, _ := evt[key].(string)
	return v
}

// mustParseRFC3339 解析事件时间（断言失败即 Fatal）。
func mustParseRFC3339(t *testing.T, s string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339, s)
	require.NoError(t, err, "at 应为 RFC3339: %s", s)
	return at
}

// TestCollectTaskEvents 一次采集产生按时间有序的事件（#116 验收 1）：
// 任务开始 → 逐页完成（含页内命中/入库数）→ 逐条入库；at 升序，
// after 增量游标与 offset 分页正确，stage 过滤生效。
func TestCollectTaskEvents(t *testing.T) {
	fake := newFakeOpenverse(t)
	mgo := startMongo(t)
	h := newTestEngine(t, newTestConfig(fake.baseURL()), mgo)

	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/collections", map[string]interface{}{
		"keyword": "dog",
		"pages":   2,
	})
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)
	waitTaskDone(t, h, taskID)

	events := listEvents(t, h, "taskID="+taskID+"&limit=200")
	require.NotEmpty(t, events)

	// 首事件：任务开始；末段含 page.done；全序列 stage=collect 且 taskID 归属正确
	require.Equal(t, "collect.task.started", eventStr(events[0], "event"))
	require.Equal(t, "collect", eventStr(events[0], "stage"))
	started := 0
	pageDone := map[string]bool{}
	savedBySource := map[string]bool{}
	for _, evt := range events {
		require.Equal(t, "collect", eventStr(evt, "stage"))
		require.Equal(t, taskID, eventStr(evt, "taskID"))
		switch eventStr(evt, "event") {
		case "collect.task.started":
			started++
		case "collect.page.done":
			pageDone[fmt.Sprint(evt["detail"].(map[string]interface{})["page"])] = true
		case "collect.item.saved":
			require.NotEmpty(t, eventStr(evt, "sourceID"), "item.saved 应带 sourceID")
			savedBySource[eventStr(evt, "sourceID")] = true
		}
	}
	require.Equal(t, 1, started, "task.started 恰一次")
	require.Len(t, pageDone, 2, "两页各一条 page.done")
	require.Len(t, savedBySource, 4, "pageSize=2 × 2 页共 4 条入库")

	// at 非降序（升序，同毫秒允许并列；RFC3339 毫秒位数可变，按时间值比较）
	var last time.Time
	for i, evt := range events {
		at := mustParseRFC3339(t, eventStr(evt, "at"))
		if i > 0 {
			require.False(t, at.Before(last), "at 应升序")
		}
		last = at
	}

	// after 增量游标：after=首事件 at 后，首事件不再出现
	firstAt := eventStr(events[0], "at")
	after := listEvents(t, h, "taskID="+taskID+"&after="+firstAt+"&limit=200")
	require.NotEmpty(t, after)
	first := mustParseRFC3339(t, firstAt)
	for _, evt := range after {
		require.True(t, mustParseRFC3339(t, eventStr(evt, "at")).After(first), "after 游标应严格排除 at<=after")
	}

	// offset 分页：跳过首条后不再包含首事件
	offset := listEvents(t, h, "taskID="+taskID+"&offset=1&limit=200")
	require.Len(t, offset, len(events)-1)
	require.NotEqual(t, events[0]["id"], offset[0]["id"])

	// stage 过滤：archive 阶段在纯采集任务里无事件
	require.Empty(t, listEvents(t, h, "taskID="+taskID+"&stage=archive"))
}

// TestCollectTaskEventsFailureAndSkip 失败与跳过事件（#116 验收 1）：
// 首次采集成功入库；重复采集全部条目落 collect.item.skipped（reason=duplicate）；
// 搜索故障的任务落 collect.task.failed（error 级、带错误消息）；事件 detail
// 不含密钥/请求头（写入侧脱敏，spec §5 / 验收 4）。
func TestCollectTaskEventsFailureAndSkip(t *testing.T) {
	fake := newFakeOpenverse(t)
	mgo := startMongo(t)
	h := newTestEngine(t, newTestConfig(fake.baseURL()), mgo)

	// 首次采集：成功入库 2 条（重复采集的对照数据）
	first := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/collections", map[string]interface{}{
		"keyword": "cat",
		"pages":   1,
	})
	waitTaskDone(t, h, first["taskID"].(string))

	// 重复采集（同关键词同页）：条目全部跳过
	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/collections", map[string]interface{}{
		"keyword": "cat",
		"pages":   1,
	})
	taskID2, _ := data["taskID"].(string)
	waitTaskDone(t, h, taskID2)

	events2 := listEvents(t, h, "taskID="+taskID2+"&limit=200")
	skipped := 0
	for _, evt := range events2 {
		switch eventStr(evt, "event") {
		case "collect.item.skipped":
			skipped++
			d := evt["detail"].(map[string]interface{})
			require.Equal(t, "duplicate", d["reason"])
		case "collect.item.saved":
			t.Fatalf("重复采集不应产生 item.saved: %v", evt)
		}
	}
	require.Equal(t, 2, skipped, "pageSize=2 的重复页应 2 条 skipped")

	// 搜索故障 → 任务失败，事件带错误消息（error 级）
	fake.failImages(http.StatusInternalServerError)
	data = doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/collections", map[string]interface{}{
		"keyword": "bird",
		"pages":   1,
	})
	taskID3, _ := data["taskID"].(string)
	terminal := waitTaskTerminal(t, h, taskID3)
	require.Equal(t, mdb.CollectTaskFailed, terminal["status"])

	events := listEvents(t, h, "taskID="+taskID3+"&limit=200")
	require.NotEmpty(t, events)
	last := events[len(events)-1]
	require.Equal(t, "collect.task.failed", eventStr(last, "event"))
	require.Equal(t, "error", eventStr(last, "level"))
	detail := last["detail"].(map[string]interface{})
	require.NotEmpty(t, detail["error"], "失败事件应带错误消息")

	// 脱敏（写入侧）：各任务事件的 detail 序列化后不含 OAuth 令牌与
	// Authorization 头字样（fake openverse 的令牌流转经服务端，不入事件）
	for _, query := range []string{"taskID=" + taskID2, "taskID=" + taskID3} {
		for _, evt := range listEvents(t, h, query+"&limit=200") {
			raw, err := json.Marshal(evt["detail"])
			require.NoError(t, err)
			require.NotContains(t, string(raw), "test-access-token")
			require.NotContains(t, string(raw), "Authorization")
			require.NotContains(t, string(raw), "sk-")
		}
	}
}
