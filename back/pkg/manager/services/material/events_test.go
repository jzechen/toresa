/**
 * @Time: 2026/12/16 17:00
 * @Author: jzechen
 * @File: events_test.go
 * @Software: GoLand toresa
 */

package material_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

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
