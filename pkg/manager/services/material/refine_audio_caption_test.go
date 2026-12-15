/**
 * @Time: 2026/12/14
 * @Author: jzechen
 * @File: refine_audio_caption_test.go
 * @Software: GoLand toresa
 */

package material_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// 音频 caption 接入（#80，云端 omni）：audio 任务前置校验 audio-caption 型
// profile（触发即拒语义 #62/#64），caption 按 storage_key 从 MinIO 取流喂模型。

// TestTriggerRefinementAudioCaptionProfileRequired 前置校验（验收三）：
// audio 任务引用 caption 型（图像）profile、或引用未配置的 audio-caption
// profile，触发一律 400——无任务残留、源素材不被置"改造中"、模型未被调用。
func TestTriggerRefinementAudioCaptionProfileRequired(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	store, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	audioID := insertAudioSource(t, mgo, store, "tone")
	trigger := func(captionProfile string) map[string]interface{} {
		return map[string]interface{}{
			"sourceIDs":       []string{audioID},
			"mediaType":       mdb.MediaTypeAudio,
			"mode":            mdb.ModeRegeneration,
			"captionProfile":  captionProfile,
			"generateProfile": "ace-step-local",
			"variantCount":    4,
		}
	}

	// audio 任务配了图像 caption profile（类型不匹配）：400
	require.Equal(t, http.StatusBadRequest,
		doJSONStatus(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", trigger("vlm-caption")))

	// audio-caption 型 profile 未配置：同样 400
	require.Equal(t, http.StatusBadRequest,
		doJSONStatus(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", trigger("no-such-omni")))

	// 触发即拒：无任务残留、源素材保持"已采集"、模型未被调用
	refineColl, err := mgo.GetCollection("toresa_test", mdb.RefineTaskCollection)
	require.NoError(t, err)
	count, err := refineColl.CountDocuments(context.Background(), bson.D{})
	require.NoError(t, err)
	require.Equal(t, int64(0), count, "被拒绝的触发不应残留任务")

	sourceColl, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	var sm mdb.SourceMaterial
	require.NoError(t, sourceColl.FindOne(context.Background(),
		bson.D{{Key: "_id", Value: audioID}}).Decode(&sm))
	require.Equal(t, mdb.SourceMaterialCollected, sm.Status, "被拒绝的触发不应改动源素材状态")

	require.Empty(t, fakeGen.captionReqs, "被拒绝的触发不应调用模型")

	// 对照组：image 任务引用 caption 型 profile 不受影响（既有语义不回归）
	imageIDs := collectSomeSources(t, h, mgo, "dog", 1)
	body := map[string]interface{}{
		"sourceIDs":       []string{imageIDs[0]},
		"captionProfile":  "vlm-caption",
		"generateProfile": "image-gen",
		"variantCount":    4,
	}
	require.Equal(t, http.StatusOK,
		doJSONStatus(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", body))
}

// TestRefineAudioSourceWithoutStorageObject 音频源素材缺本地对象（storage_key
// 为空，如异常老数据）：caption 阶段明确报错，源素材停留"改造中"可重试，
// 不静默把空载荷喂给模型。
func TestRefineAudioSourceWithoutStorageObject(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	// 不落 MinIO 对象：直接插一条 storage_key 为空的 audio 源素材
	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	now := time.Now()
	_, err = coll.InsertOne(context.Background(), mdb.SourceMaterial{
		Id_:         "audio-src-noobj",
		MediaType:   mdb.MediaTypeAudio,
		Title:       "Broken tone",
		SourceURL:   "https://example.org/audio/noobj.mp3",
		License:     "cc0",
		Filetype:    "mp3",
		Status:      mdb.SourceMaterialCollected,
		CollectedAt: now,
		UpdatedAt:   now,
	})
	require.NoError(t, err)

	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       []string{"audio-src-noobj"},
		"mediaType":       mdb.MediaTypeAudio,
		"mode":            mdb.ModeRegeneration,
		"captionProfile":  "omni-caption",
		"generateProfile": "ace-step-local",
		"variantCount":    4,
	})
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)
	terminal := waitRefinementTerminal(t, h, taskID)
	require.Equal(t, mdb.RefineTaskFailed, terminal["status"], "task data: %v", terminal)

	var sm mdb.SourceMaterial
	require.NoError(t, coll.FindOne(context.Background(),
		bson.D{{Key: "_id", Value: "audio-src-noobj"}}).Decode(&sm))
	require.Equal(t, mdb.SourceMaterialRefining, sm.Status, "失败源素材停留改造中可重试")
	require.Contains(t, sm.RefineError, "storage_key empty", "refine_error 应指明缺本地对象")
	require.Empty(t, fakeGen.captionReqs, "缺对象的音频不应构造 caption 请求")
}
