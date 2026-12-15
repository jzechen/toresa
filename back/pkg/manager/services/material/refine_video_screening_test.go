/**
 * @Time: 2026/12/15
 * @Author: jzechen
 * @File: refine_video_screening_test.go
 * @Software: GoLand toresa
 */

package material_test

import (
	"net/http"
	"testing"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/generation"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// 视频初筛（#74：容器规则 + 云端 vl 打分；指纹层 v1 缺席）。与音频三件套
//（#84）同构分层，数据来自真实流水线形状（缝隙 A）。

// TestVideoScreeningRulesRejectVariants 规则层（#74）：容器不可解析、时长
// 范围、分辨率超限的变体被淘汰（原因 score_below_threshold、分数 0），且
// 不再消耗云端评分调用。
func TestVideoScreeningRulesRejectVariants(t *testing.T) {
	score := newFakeAudioScore(t, 8.0)
	comfy := newFakeLocalComfyUI(t)
	comfy.enableVideo()
	comfy.open()
	// 按调用序注入（每源 4 变体，单源单批）：超时长 / 超分辨率 / 正常×2
	comfy.payload = func(call int) []byte {
		switch call {
		case 1:
			return testMP4Clip(t, 20000, 832, 480) // 20s，超过 8s 上限
		case 2:
			return testMP4Clip(t, 5000, 2560, 1440) // 2K，超过 1920 宽上限
		default:
			return testVideoClip(t)
		}
	}
	h, mgo, store, _ := videoRefineEngine(t, comfy, score, config.ScreeningConfig{
		Video: config.VideoScreeningConfig{
			Profile:        "video-score",
			ScoreThreshold: 6.0,
			MinDurationMs:  1000,
			MaxDurationMs:  8000,
			MaxWidth:       1920,
		},
	})

	sourceID := insertVideoSource(t, mgo, store, "rules", testVideoClip(t))
	terminal := triggerVideoRefinement(t, h, sourceID, mdb.ModeRegeneration, "comfyui-video")
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)

	variants := variantsOf(t, h, sourceID)
	require.Len(t, variants, 4)
	require.Equal(t, mdb.AssetRejected, variants[0]["status"], "超时长变体应被规则淘汰")
	require.Equal(t, mdb.AssetRejectLowScore, variants[0]["rejectReason"])
	require.Equal(t, mdb.AssetRejected, variants[1]["status"], "超分辨率变体应被规则淘汰")
	require.Equal(t, mdb.AssetPendingReview, variants[2]["status"])
	require.Equal(t, mdb.AssetPendingReview, variants[3]["status"])

	// 规则淘汰的变体分数落 0，正常变体带分数入库
	doc := assetDoc(t, mgo, variants[0]["assetID"].(string))
	require.Equal(t, float64(0), doc["score"])
	require.Equal(t, mdb.AssetRejectLowScore, doc["reject_reason"])

	// 规则淘汰短路：只有非淘汰变体消耗云端评分调用（4 变体中 3 个正常段）
	require.Less(t, score.callCount(), 4, "被规则淘汰的变体不应发起云端评分")
}

// TestVideoScreeningUndecodableRejected 容器不可解析的变体按「可解码」规则
// 淘汰（视频 v1 只有 mp4/webm 两种可解析容器，坏产物不过初筛）。
func TestVideoScreeningUndecodableRejected(t *testing.T) {
	score := newFakeAudioScore(t, 8.0)
	comfy := newFakeLocalComfyUI(t)
	comfy.enableVideo()
	comfy.open()
	// 第 1-4 次调用返回坏字节（非容器），之后的源素材用正常产物
	badSeen := 0
	comfy.payload = func(call int) []byte {
		if badSeen < 4 {
			badSeen++
			return []byte("definitely not an mp4/webm container")
		}
		return testVideoClip(t)
	}
	h, mgo, store, _ := videoRefineEngine(t, comfy, score, config.ScreeningConfig{
		Video: config.VideoScreeningConfig{Profile: "video-score", ScoreThreshold: 6.0},
	})

	sourceID := insertVideoSource(t, mgo, store, "bad", testVideoClip(t))
	terminal := triggerVideoRefinement(t, h, sourceID, mdb.ModeRegeneration, "comfyui-video")
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)

	variants := variantsOf(t, h, sourceID)
	require.Len(t, variants, 4)
	for _, a := range variants {
		require.Equal(t, mdb.AssetRejected, a["status"], "不可解析的变体应被淘汰")
		require.Equal(t, mdb.AssetRejectLowScore, a["rejectReason"])
	}
	require.Equal(t, 0, score.callCount(), "不可解码的变体不应发起云端评分")
}

// TestVideoScreeningScoreRejectLowScore 打分层（#74）：变体以 video_url
// data URI 喂云端 vl，低于阈值淘汰（原因 score_below_threshold、分数持久化）。
func TestVideoScreeningScoreRejectLowScore(t *testing.T) {
	score := newFakeAudioScore(t, 3.5)
	comfy := newFakeLocalComfyUI(t)
	comfy.enableVideo()
	comfy.open()
	h, mgo, store, _ := videoRefineEngine(t, comfy, score, config.ScreeningConfig{
		Video: config.VideoScreeningConfig{Profile: "video-score", ScoreThreshold: 6.0},
	})

	sourceID := insertVideoSource(t, mgo, store, "lowscore", testVideoClip(t))
	terminal := triggerVideoRefinement(t, h, sourceID, mdb.ModeRegeneration, "comfyui-video")
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)

	variants := variantsOf(t, h, sourceID)
	require.Len(t, variants, 4)
	for _, a := range variants {
		require.Equal(t, mdb.AssetRejected, a["status"], "低分变体应被淘汰")
		require.Equal(t, mdb.AssetRejectLowScore, a["rejectReason"])
	}

	// 打分请求形状（#74）：视频以 video_url data URI 内容块下发
	reqs := score.requests()
	require.Len(t, reqs, 4)
	content := reqs[0]["messages"].([]interface{})[0].(map[string]interface{})["content"].([]interface{})
	videoPart := content[1].(map[string]interface{})
	require.Equal(t, "video_url", videoPart["type"])
	require.Contains(t, videoPart["video_url"].(map[string]interface{})["url"].(string), "data:video/mp4;base64,")
}

// TestVideoScreeningDisabledKeepsChainUnbroken 未配置 video 初筛（整段零值）：
// 变体全部直接进入待审，链路不中断（与图像/音频行为一致）。
func TestVideoScreeningDisabledKeepsChainUnbroken(t *testing.T) {
	comfy := newFakeLocalComfyUI(t)
	comfy.enableVideo()
	comfy.open()
	h, mgo, store, _ := videoRefineEngine(t, comfy, nil, config.ScreeningConfig{})

	sourceID := insertVideoSource(t, mgo, store, "noscreen", testVideoClip(t))
	terminal := triggerVideoRefinement(t, h, sourceID, mdb.ModeRegeneration, "comfyui-video")
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)

	variants := variantsOf(t, h, sourceID)
	require.Len(t, variants, 4)
	for _, a := range variants {
		require.Equal(t, mdb.AssetPendingReview, a["status"])
	}
}

// TestVideoScreeningScoreFailureFailsSource 评分调用失败：源素材停留"改造中"
// 并记录错误（可重试，与音频/图像初筛失败语义一致）。
func TestVideoScreeningScoreFailureFailsSource(t *testing.T) {
	score := newFakeAudioScore(t, 8.0)
	score.failAt = 1 // 第 1 次评分 500
	comfy := newFakeLocalComfyUI(t)
	comfy.enableVideo()
	comfy.open()
	h, mgo, store, _ := videoRefineEngine(t, comfy, score, config.ScreeningConfig{
		Video: config.VideoScreeningConfig{Profile: "video-score", ScoreThreshold: 6.0},
	})

	sourceID := insertVideoSource(t, mgo, store, "scorefail", testVideoClip(t))
	terminal := triggerVideoRefinement(t, h, sourceID, mdb.ModeRegeneration, "comfyui-video")
	require.Equal(t, mdb.RefineTaskFailed, terminal["status"])

	detail := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+sourceID, nil)
	require.Equal(t, mdb.SourceMaterialRefining, detail["status"])
	require.NotEmpty(t, detail["refineError"])
}

// TestVideoScreeningPayloadTooLarge 超过云端 vl 载荷上限的变体按初筛淘汰
// （语义=评分不可承载，非生成失败），不发起云端调用。
func TestVideoScreeningPayloadTooLarge(t *testing.T) {
	score := newFakeAudioScore(t, 8.0)
	comfy := newFakeLocalComfyUI(t)
	comfy.enableVideo()
	comfy.open()
	comfy.payload = func(call int) []byte {
		return make([]byte, generation.MaxCaptionVideoRaw+1024) // base64 后必超上限
	}
	h, mgo, store, _ := videoRefineEngine(t, comfy, score, config.ScreeningConfig{
		Video: config.VideoScreeningConfig{Profile: "video-score", ScoreThreshold: 6.0},
	})

	sourceID := insertVideoSource(t, mgo, store, "big", testVideoClip(t))
	terminal := triggerVideoRefinement(t, h, sourceID, mdb.ModeRegeneration, "comfyui-video")
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)

	variants := variantsOf(t, h, sourceID)
	require.Len(t, variants, 4)
	for _, a := range variants {
		require.Equal(t, mdb.AssetRejected, a["status"], "超载荷变体应被淘汰（评分不可承载）")
		require.Equal(t, mdb.AssetRejectLowScore, a["rejectReason"])
	}
	require.Equal(t, 0, score.callCount(), "超载荷变体不应发起云端评分")
}
