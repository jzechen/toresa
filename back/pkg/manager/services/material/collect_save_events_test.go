/**
 * @Time: 2026/12/16 19:30
 * @Author: jzechen
 * @File: collect_save_events_test.go
 * @Software: GoLand toresa
 */

package material_test

// 采集 saveEach 降级路径的流程事件（#116 交接 / #117）：视频/3D 采集的单条
// 下载失败降级为跳过（不中止整页），同时落 collect.item.skipped（reason=
// save_failed、级别 warn、错误消息入库）——慢链路只损失该条素材，日志里
// 看得到为什么少了一条。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jzechen/toresa/pkg/manager/config"
	managergin "github.com/jzechen/toresa/pkg/manager/server/engine/gin"
	"github.com/jzechen/toresa/pkg/manager/services"
	"github.com/stretchr/testify/require"
)

// TestCollectVideoSaveEachSkippedEvent NASA 采集页单条资产清单取数失败：
// 该条落 item.skipped（save_failed + 错误消息、warn），另一条照常入库，
// 任务不因单条失败而 failed（saveEach 降级语义）。
func TestCollectVideoSaveEachSkippedEvent(t *testing.T) {
	mgo := startMongo(t)
	cfg := newTestConfig("http://unused-openverse.invalid")
	_, storageCfg := startMinIOStorage(t)
	cfg.Storage = storageCfg

	// NASA 假源站：两条搜索结果，第二条 /asset 取清单 500（单条降级）
	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/search", func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "video", r.URL.Query().Get("media_type"))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"collection": map[string]any{"items": []any{
				map[string]any{
					"data":  []any{map[string]any{"nasa_id": "nasa-good-1", "title": "Good Clip"}},
					"links": []any{},
				},
				map[string]any{
					"data":  []any{map[string]any{"nasa_id": "nasa-broken", "title": "Broken Clip"}},
					"links": []any{},
				},
			}},
		})
	})
	mux.HandleFunc("/asset/nasa-good-1", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []string{srv.URL + "/file/nasa-good-1~medium.mp4"}})
	})
	mux.HandleFunc("/asset/nasa-broken", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "asset listing gone", http.StatusInternalServerError)
	})
	mux.HandleFunc("/file/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte("bytes-of" + r.URL.Path))
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	cfg.Sources = config.SourcesConfig{
		UserAgent:        "toresa-test/0.1 (+https://github.com/jzechen/toresa)",
		RequestInterval:  time.Millisecond,
		PageSize:         2,
		MaxDownloadBytes: 1 << 20,
		NASABaseURL:      srv.URL,
	}
	h := managergin.NewGinEngine(services.NewHandler(cfg, mgo)).CreateHandler()

	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/collections", map[string]interface{}{
		"keyword":   "moon",
		"pages":     1,
		"mediaType": "video",
	})
	taskID := data["taskID"].(string)
	done := waitTaskDone(t, h, taskID)
	require.Equal(t, float64(1), done["savedCount"], "好的一条入库，坏的一条降级跳过")

	events := listEvents(t, h, "taskID="+taskID+"&stage=collect&limit=200")
	skipped := false
	for _, evt := range events {
		if eventStr(evt, "sourceID") != "nasa:nasa-broken" {
			continue
		}
		switch eventStr(evt, "event") {
		case "collect.item.skipped":
			skipped = true
			require.Equal(t, "warn", eventStr(evt, "level"), "单条下载失败为 warn 级降级")
			detail := evt["detail"].(map[string]interface{})
			require.Equal(t, "save_failed", detail["reason"])
			require.NotEmpty(t, detail["error"], "降级事件应带错误消息")
		case "collect.item.saved":
			t.Fatalf("损坏条目不应入库: %v", evt)
		}
	}
	require.True(t, skipped, "应发 collect.item.skipped（save_failed）")
}
