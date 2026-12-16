/**
 * @Time: 2026/12/14 12:00
 * @Author: jzechen
 * @File: collect_audio_test.go
 * @Software: GoLand toresa
 */

package material_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	managergin "github.com/jzechen/toresa/pkg/manager/server/engine/gin"
	"github.com/jzechen/toresa/pkg/manager/services"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// newAudioTestEngine 组装采集（音频）测试环境；storageCfg.Endpoint 为空时
// 不配置对象存储，用于校验音频任务在创建期被拒绝。
func newAudioTestEngine(t *testing.T, fakeOV *fakeOpenverse, storageCfg *config.StorageConfig) (http.Handler, mdb.Interface) {
	t.Helper()
	mgo := startMongo(t)
	cfg := newTestConfig(fakeOV.baseURL())
	if storageCfg != nil {
		cfg.Storage = *storageCfg
	}
	svc := services.NewHandler(cfg, mgo)
	return managergin.NewGinEngine(svc).CreateHandler(), mgo
}

// listAudioSources 读取某关键词落库的音频源素材（按 _id 排序，稳定断言）。
func listAudioSources(t *testing.T, mgo mdb.Interface, keyword string) []mdb.SourceMaterial {
	t.Helper()
	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	cur, err := coll.Find(context.Background(), bson.D{{Key: "keyword", Value: keyword}})
	require.NoError(t, err)
	var sources []mdb.SourceMaterial
	require.NoError(t, cur.All(context.Background(), &sources))
	return sources
}

// TestCollectAudioTaskFlow 端到端：创建 audio 采集任务 → Openverse audio 端点
// 逐页采集 → 音频文件下载入 MinIO（key sources/…）→ 源素材带许可证/署名/音频
// 元数据落库（mediaType=audio）→ file 端点直接从 MinIO 返回音频本体。
func TestCollectAudioTaskFlow(t *testing.T) {
	fake := newFakeOpenverse(t)
	store, storageCfg := startMinIOStorage(t)
	h, mgo := newAudioTestEngine(t, fake, &storageCfg)
	ctx := context.Background()

	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/collections", map[string]interface{}{
		"keyword":   "rain",
		"pages":     2,
		"licenses":  []string{"cc0"},
		"mediaType": "audio",
	})
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)

	done := waitTaskDone(t, h, taskID)
	require.Equal(t, "audio", done["mediaType"], "task should record its media type")
	require.Equal(t, float64(2), done["donePages"])
	require.Equal(t, float64(4), done["foundCount"], "page_size=2, 2 pages")
	require.Equal(t, float64(4), done["savedCount"])

	// Openverse audio 端点应带上关键词、许可范围与分页参数
	require.Equal(t, []string{"rain", "rain"}, fake.queryParamAll("q"))
	require.Equal(t, []string{"cc0", "cc0"}, fake.queryParamAll("license"))

	// 源素材落库：mediaType=audio，许可证/署名字段完整，音频元数据齐备
	sources := listAudioSources(t, mgo, "rain")
	require.Len(t, sources, 4)
	for _, s := range sources {
		require.Equal(t, mdb.MediaTypeAudio, s.MediaType)
		require.Equal(t, mdb.SourceMaterialCollected, s.Status)
		require.Equal(t, taskID, s.TaskID)
		// 署名义务字段（CC 要求）
		require.NotEmpty(t, s.SourceURL)
		require.NotEmpty(t, s.ForeignLandingURL)
		require.NotEmpty(t, s.License)
		require.NotEmpty(t, s.LicenseVersion)
		require.NotEmpty(t, s.LicenseURL)
		require.NotEmpty(t, s.Creator)
		require.NotEmpty(t, s.Attribution)
		// 音频元数据（#61 第 7 条：采集补 duration/format 等字段）
		require.Equal(t, int32(183500), s.Duration)
		require.Equal(t, "mp3", s.Filetype)
		// MinIO 对象落位：key 沿用 sources/… 规则，内容与源站文件一致
		require.Equal(t, "sources/"+s.Id_+".mp3", s.StorageKey)
		stored, err := store.Get(ctx, s.StorageKey)
		require.NoError(t, err, "audio object %s should exist", s.StorageKey)
		require.Equal(t, []byte("fake-mp3-bytes-of-"+s.Id_+".mp3"), stored)
	}

	// file 端点：音频直接从 MinIO 返回本体（图像维持实时代理不动）
	first := sources[0]
	file := doGetFile(t, h, "/v1/collector/manager/material/sources/"+first.Id_+"/file")
	require.Equal(t, []byte("fake-mp3-bytes-of-"+first.Id_+".mp3"), file.body)
	require.Equal(t, "audio/mpeg", file.contentType)

	// 详情端点携带音频元数据
	detail := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+first.Id_, nil)
	require.Equal(t, "audio", detail["mediaType"])
	require.Equal(t, float64(183500), detail["duration"])
	require.Equal(t, "mp3", detail["filetype"])
}

// TestCollectAudioDedup 重复触发同一音频采集任务不产生重复源素材，
// 也不重复下载（已入库的来源 URL 在下载前跳过）。
func TestCollectAudioDedup(t *testing.T) {
	fake := newFakeOpenverse(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAudioTestEngine(t, fake, &storageCfg)

	create := func() string {
		data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/collections", map[string]interface{}{
			"keyword":   "ocean",
			"pages":     1,
			"licenses":  []string{"cc0"},
			"mediaType": "audio",
		})
		taskID, _ := data["taskID"].(string)
		require.NotEmpty(t, taskID)
		return taskID
	}

	waitTaskDone(t, h, create())
	require.Equal(t, int64(2), countSourceMaterials(t, mgo))

	// 第二次触发：全部命中唯一约束，不新增也不重复下载
	second := waitTaskDone(t, h, create())
	require.Equal(t, float64(2), second["foundCount"])
	require.Equal(t, float64(0), second["savedCount"], "all audio results should be duplicates")
	require.Equal(t, int64(2), countSourceMaterials(t, mgo))
}

// TestCollectAudioRequiresStorage 未配置对象存储时 audio 采集任务在创建期
// 被拒绝（音频一律落 MinIO，#61 第 6 条），不留下注定失败的任务。
func TestCollectAudioRequiresStorage(t *testing.T) {
	fake := newFakeOpenverse(t)
	h, mgo := newAudioTestEngine(t, fake, nil)

	raw := []byte(`{"keyword":"rain","pages":1,"licenses":["cc0"],"mediaType":"audio"}`)
	req := httptest.NewRequest(http.MethodPost, "/v1/collector/manager/material/collections", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusBadRequest, rec.Code, "body: %s", rec.Body.String())
	require.Equal(t, int64(0), countSourceMaterials(t, mgo))
}

// TestCollectAudioFailure 音频搜索故障时任务记录错误并停留在 failed（可重试）。
func TestCollectAudioFailure(t *testing.T) {
	fake := newFakeOpenverse(t)
	fake.failAudioWith(http.StatusInternalServerError)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAudioTestEngine(t, fake, &storageCfg)

	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/collections", map[string]interface{}{
		"keyword":   "storm",
		"pages":     1,
		"licenses":  []string{"cc0"},
		"mediaType": "audio",
	})
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)

	terminal := waitTaskTerminal(t, h, taskID)
	require.Equal(t, mdb.CollectTaskFailed, terminal["status"])
	require.NotEmpty(t, terminal["error"], "failure reason should be recorded")
	require.Equal(t, int64(0), countSourceMaterials(t, mgo))
}

// ---------------------------------------------------------------------------
// 共享小工具

type sourceFile struct {
	body        []byte
	contentType string
}

func doGetFile(t *testing.T, h http.Handler, path string) sourceFile {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
	return sourceFile{body: rec.Body.Bytes(), contentType: rec.Header().Get("Content-Type")}
}

// TestCollectAudioPartialDownloadFailure 单条音频文件下载失败（源站 500）不
// 中止整页任务：任务成功、其余素材正常入库，失败条目缺失（回归：曾因首条
// 下载超时令整个任务 failed、颗粒无收）。
func TestCollectAudioPartialDownloadFailure(t *testing.T) {
	fake := newFakeOpenverse(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAudioTestEngine(t, fake, &storageCfg)

	// page_size=2：本页两条，仅第一条的文件下载失败
	fake.failAudioFile("audio-thunder-p1-r1.mp3", http.StatusInternalServerError)

	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/collections", map[string]interface{}{
		"keyword":   "thunder",
		"pages":     1,
		"licenses":  []string{"cc0"},
		"mediaType": "audio",
	})
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)

	done := waitTaskDone(t, h, taskID)
	require.Equal(t, float64(1), done["foundCount"], "仅成功处理的一条计入命中")
	require.Equal(t, float64(1), done["savedCount"])

	sources := listAudioSources(t, mgo, "thunder")
	require.Len(t, sources, 1, "失败的条目不入库，成功的条目保留")
	require.Equal(t, "audio-thunder-p1-r2", sources[0].Id_)
}

// TestCollectAudioAllDownloadFailure 页内全部条目下载失败 → 任务 failed 且
// 错误可查（不允许假成功零数据：失败无提示比失败更糟）。
func TestCollectAudioAllDownloadFailure(t *testing.T) {
	fake := newFakeOpenverse(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAudioTestEngine(t, fake, &storageCfg)

	fake.failAudioFile("audio-storm-p1-r1.mp3", http.StatusInternalServerError)
	fake.failAudioFile("audio-storm-p1-r2.mp3", http.StatusInternalServerError)

	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/collections", map[string]interface{}{
		"keyword":   "storm",
		"pages":     1,
		"licenses":  []string{"cc0"},
		"mediaType": "audio",
	})
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)

	terminal := waitTaskTerminal(t, h, taskID)
	require.Equal(t, mdb.CollectTaskFailed, terminal["status"], "全败不应假成功: %v", terminal)
	require.Contains(t, terminal["error"], "save all 2 audio source materials failed")
	require.Equal(t, int64(0), countSourceMaterials(t, mgo))
}
