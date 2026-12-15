/**
 * @Time: 2026/12/14 21:00
 * @Author: jzechen
 * @File: refine_audio_screening_payload_test.go
 * @Software: GoLand toresa
 */

package material_test

import (
	"testing"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/generation"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/stretchr/testify/require"
)

// TestAudioScreeningRejectsOversizedPayload 载荷上限守卫：超过云端 omni
// input_audio base64 载荷上限的变体（默认时长规则放不住这么大的 raw，直接
// 构造超限字节）在规则层按初筛淘汰（score_below_threshold），整任务不因
// 客户端载荷报错而失败，也不发起 omni 评分调用（否则源素材卡改造中且
// 重试永败）。
func TestAudioScreeningRejectsOversizedPayload(t *testing.T) {
	ace := newFakeACEStep(t)
	oversized := make([]byte, generation.MaxCaptionAudioRaw+1024) // 原始字节刚超载荷能力
	ace.payload = func(int) []byte { return oversized }
	score := newFakeAudioScore(t, 8)
	h, mgo, store := audioScreeningEngine(t, ace, score, config.ScreeningConfig{
		Audio: config.AudioScreeningConfig{
			Profile:       "audio-score",
			DedupDistance: 6,
		},
	})

	audioID := insertAudioSource(t, mgo, store, "oversize")
	terminal := triggerAudioRefinement(t, h, audioID, 4)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task: %v", terminal)

	variants := variantsOf(t, h, audioID)
	require.Len(t, variants, 4)
	for _, v := range variants {
		require.Equal(t, mdb.AssetRejected, v["status"], "variant: %v", v)
		require.Equal(t, mdb.AssetRejectLowScore, v["rejectReason"], "variant: %v", v)
		require.Equal(t, float64(0), v["score"], "载荷守卫在评分之前，分数为 0")
	}
	require.Zero(t, score.callCount(), "超限变体不发起云端评分调用")
}
