/**
 * @Time: 2026/12/15
 * @Author: jzechen
 * @File: settings_video_test.go
 * @Software: GoLand toresa
 */

package admin_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// TestGenerationSettingsVideoChainRoundTrip 视频链路配置（#74）随 settings
// 往返不丢：video-caption 型 profile 可保存（管理端白名单）、screening.video
// 整段替换语义下 PUT 回写不丢/未配置时归零。
func TestGenerationSettingsVideoChainRoundTrip(t *testing.T) {
	mgo := startMongo(t)
	cfg := newSettingsTestConfig()
	cfg.Generation.Screening.Video = config.VideoScreeningConfig{
		Profile:        "aesthetic",
		ScoreThreshold: 5.5,
		MinDurationMs:  500,
		MaxDurationMs:  8000,
		MaxWidth:       1920,
		MaxHeight:      1080,
	}
	h := newAdminTestEngine(t, cfg, mgo)
	token, _ := login(t, h, "admin", "settings-pass-1")

	screeningVideo := func(rec *httptest.ResponseRecorder) map[string]interface{} {
		s, _ := decodeData(t, rec)["screening"].(map[string]interface{})
		v, _ := s["video"].(map[string]interface{})
		return v
	}

	// GET（无 settings 文档）：yaml 引导的 video 配置可见
	rec := authedRaw(t, h, http.MethodGet, settingsGenerationPath, token, nil)
	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
	video := screeningVideo(rec)
	require.NotNil(t, video, "GET 应携带 screening.video")
	require.Equal(t, "aesthetic", video["profile"])
	require.Equal(t, float64(8000), video["maxDurationMs"])
	require.Equal(t, float64(1920), video["maxWidth"])

	// PUT 带 video-caption 型 profile 与 video 初筛回写：白名单放行，
	// 库内与热生效都不丢
	put := map[string]interface{}{
		"profiles": []map[string]interface{}{
			{"name": "aesthetic", "type": config.ProviderTypeScore, "baseURL": "https://score.example.com", "apiKey": "sk-score-secret-9999", "model": "aesthetic-v1"},
			{"name": "vlm-video", "type": config.ProviderTypeVideoCaption, "baseURL": "https://vlm.example.com", "apiKey": "sk-vlm-secret-7777", "model": "qwen-vl-max"},
		},
		"screening": map[string]interface{}{
			"profile": "aesthetic", "aestheticThreshold": 5.0, "dedupDistance": 8,
			"video": map[string]interface{}{
				"profile": "aesthetic", "scoreThreshold": 5.5, "minDurationMs": 500,
				"maxDurationMs": 8000, "maxWidth": 1920, "maxHeight": 1080,
			},
		},
	}
	data := authedJSON(t, h, http.MethodPut, settingsGenerationPath, token, put)
	require.Equal(t, true, data["applied"])

	rec = authedRaw(t, h, http.MethodGet, settingsGenerationPath, token, nil)
	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
	video = screeningVideo(rec)
	require.Equal(t, "aesthetic", video["profile"], "PUT 回写后 GET 不丢 video")
	require.Equal(t, float64(500), video["minDurationMs"])
	require.Equal(t, float64(1080), video["maxHeight"])

	// video-caption profile：库内落盘 + 热生效 + 类型查找可达
	coll, err := mgo.GetCollection("toresa_test", mdb.SettingsCollection)
	require.NoError(t, err)
	var doc mdb.GenerationSettingsDoc
	require.NoError(t, coll.FindOne(ctxBackground(), bson.D{{Key: "_id", Value: "generation"}}).Decode(&doc))
	require.Equal(t, "aesthetic", doc.Screening.Video.Profile, "video 配置落库（重启叠加不丢）")
	require.Equal(t, 1920, doc.Screening.Video.MaxWidth)

	snap := cfg.GenerationSnapshot()
	require.Equal(t, "aesthetic", snap.Screening.Video.Profile, "热生效保留 video 初筛")
	require.Equal(t, 5.5, snap.Screening.Video.ScoreThreshold)
	p, err := snap.Profile("vlm-video", config.ProviderTypeVideoCaption)
	require.NoError(t, err, "video-caption 型 profile 可按类型查找")
	require.Equal(t, "https://vlm.example.com", p.BaseURL)

	// 整体替换语义：PUT 不带 video → 归零（视频初筛关闭，与"未配置"零值一致）
	putNoVideo := map[string]interface{}{
		"profiles": []map[string]interface{}{
			{"name": "aesthetic", "type": config.ProviderTypeScore, "baseURL": "https://score.example.com", "apiKey": "", "model": "aesthetic-v1"},
		},
		"screening": map[string]interface{}{"profile": "aesthetic", "aestheticThreshold": 5.0, "dedupDistance": 8},
	}
	authedJSON(t, h, http.MethodPut, settingsGenerationPath, token, putNoVideo)
	snap = cfg.GenerationSnapshot()
	require.Empty(t, snap.Screening.Video.Profile, "未配置的 video 归零，视频初筛关闭")
	require.Zero(t, snap.Screening.Video.MaxDurationMs)
}
