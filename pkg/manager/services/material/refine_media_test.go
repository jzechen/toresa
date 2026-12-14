/**
 * @Time: 2026/12/14
 * @Author: jzechen
 * @File: refine_media_test.go
 * @Software: GoLand toresa
 */

package material_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// insertAudioSource 直插一条 audio 类型源素材（采集端 audio 接入归 #63，
// 这里只为改造任务校验与查询过滤提供同类型夹具）。
func insertAudioSource(t *testing.T, mgo mdb.Interface, keyword string) string {
	t.Helper()
	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	now := time.Now()
	sm := mdb.SourceMaterial{
		Id_:         "audio-src-" + keyword,
		MediaType:   mdb.MediaTypeAudio,
		TaskID:      "",
		Keyword:     keyword,
		Title:       "Test tone " + keyword,
		SourceURL:   "https://example.org/audio/" + keyword + ".mp3",
		License:     "cc0",
		Attribution: "Test tone",
		Status:      mdb.SourceMaterialCollected,
		CollectedAt: now,
		UpdatedAt:   now,
	}
	_, err = coll.InsertOne(context.Background(), sm)
	require.NoError(t, err)
	return sm.Id_
}

// doJSONStatus 请求并返回 HTTP 状态码（不要求成功），用于校验拒绝路径。
func doJSONStatus(t *testing.T, h http.Handler, method, path string, body interface{}) int {
	t.Helper()
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

// TestTriggerRefinementMediaTypeDefaults 覆盖：不带 mediaType/mode 的触发
// 与既有图像链路行为完全一致（缺省 image/regeneration，票 #78）。
func TestTriggerRefinementMediaTypeDefaults(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	sourceIDs := collectSomeSources(t, h, mgo, "dog", 1)
	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       []string{sourceIDs[0]},
		"captionProfile":  "vlm-caption",
		"generateProfile": "image-gen",
		"variantCount":    4,
	})
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)
	terminal := waitRefinementTerminal(t, h, taskID)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)

	// 任务详情：缺省类型/方式与既有语义一致
	require.Equal(t, mdb.MediaTypeImage, terminal["mediaType"], "task data: %v", terminal)
	require.Equal(t, mdb.ModeRegeneration, terminal["mode"], "task data: %v", terminal)

	// 变体落库 media_type=image（缺省继承任务类型）
	variants := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+sourceIDs[0]+"/variants", nil)
	assets := variants["assets"].([]interface{})
	require.Len(t, assets, 4)
}

// TestTriggerRefinementAudioTask 覆盖：audio 任务创建贯通（票 #78）——
// 同类型 sourceIDs 可建任务、任务详情/trace 可区分音频任务、变体继承
// audio 类型、源素材 mediaType=audio 过滤生效。
func TestTriggerRefinementAudioTask(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	audioID := insertAudioSource(t, mgo, "tone")

	// audio 任务（transform 方式）创建成功并跑到终态
	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       []string{audioID},
		"mediaType":       mdb.MediaTypeAudio,
		"mode":            mdb.ModeTransform,
		"captionProfile":  "vlm-caption",
		"generateProfile": "image-gen",
		"variantCount":    4,
	})
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)
	terminal := waitRefinementTerminal(t, h, taskID)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)
	require.Equal(t, mdb.MediaTypeAudio, terminal["mediaType"], "task data: %v", terminal)
	require.Equal(t, mdb.ModeTransform, terminal["mode"], "task data: %v", terminal)

	// 变体落库继承 audio 类型
	coll, err := mgo.GetCollection("toresa_test", mdb.AssetCollection)
	require.NoError(t, err)
	cur, err := coll.Find(context.Background(), bson.D{{Key: "source_id", Value: audioID}})
	require.NoError(t, err)
	var assets []mdb.Asset
	require.NoError(t, cur.All(context.Background(), &assets))
	require.Len(t, assets, 4)
	for _, a := range assets {
		require.Equal(t, mdb.MediaTypeAudio, a.MediaType, "asset %s", a.Id_)
	}

	// trace 列表可区分音频任务与图像任务
	trace := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/trace/"+audioID, nil)
	refinements := trace["refinements"].([]interface{})
	require.Len(t, refinements, 1)
	refine := refinements[0].(map[string]interface{})
	require.Equal(t, mdb.MediaTypeAudio, refine["mediaType"])
	require.Equal(t, mdb.ModeTransform, refine["mode"])

	// 源素材列表 mediaType=audio 过滤生效：只命中音频源素材
	sources := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources?mediaType=audio", nil)
	require.Equal(t, float64(1), sources["total"])
	items := sources["sources"].([]interface{})
	require.Equal(t, audioID, items[0].(map[string]interface{})["sourceID"])

	sources = doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources?mediaType=image", nil)
	for _, it := range sources["sources"].([]interface{}) {
		require.NotEqual(t, audioID, it.(map[string]interface{})["sourceID"])
	}
}

// TestTriggerRefinementMediaTypeMismatch 覆盖：sourceIDs 与 mediaType 类型
// 不匹配整批拒绝；非法 mediaType/mode 取值被参数校验拒绝（票 #78）。
func TestTriggerRefinementMediaTypeMismatch(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	imageIDs := collectSomeSources(t, h, mgo, "dog", 1)

	triggerBody := func(mediaType, mode string, sourceIDs []string) map[string]interface{} {
		body := map[string]interface{}{
			"sourceIDs":       sourceIDs,
			"captionProfile":  "vlm-caption",
			"generateProfile": "image-gen",
			"variantCount":    4,
		}
		if mediaType != "" {
			body["mediaType"] = mediaType
		}
		if mode != "" {
			body["mode"] = mode
		}
		return body
	}

	// image 源素材 + mediaType=audio：类型不匹配整批拒绝
	require.Equal(t, http.StatusBadRequest,
		doJSONStatus(t, h, http.MethodPost, "/v1/collector/manager/material/refinements",
			triggerBody(mdb.MediaTypeAudio, "", imageIDs)))

	// 混合批次（image + audio 源素材）：同样拒绝
	audioID := insertAudioSource(t, mgo, "tone")
	require.Equal(t, http.StatusBadRequest,
		doJSONStatus(t, h, http.MethodPost, "/v1/collector/manager/material/refinements",
			triggerBody(mdb.MediaTypeAudio, "", append(imageIDs, audioID))))

	// 非法取值：mediaType=video / mode=repaint（参数校验层拒绝）
	require.Equal(t, http.StatusBadRequest,
		doJSONStatus(t, h, http.MethodPost, "/v1/collector/manager/material/refinements",
			triggerBody("video", "", imageIDs)))
	require.Equal(t, http.StatusBadRequest,
		doJSONStatus(t, h, http.MethodPost, "/v1/collector/manager/material/refinements",
			triggerBody(mdb.MediaTypeImage, "repaint", imageIDs)))

	// 拒绝后无任务残留、源素材未被打上"改造中"
	refineColl, err := mgo.GetCollection("toresa_test", mdb.RefineTaskCollection)
	require.NoError(t, err)
	count, err := refineColl.CountDocuments(context.Background(), bson.D{})
	require.NoError(t, err)
	require.Equal(t, int64(0), count, "被拒绝的触发不应残留任务")

	sourceColl, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	var sm mdb.SourceMaterial
	require.NoError(t, sourceColl.FindOne(context.Background(),
		bson.D{{Key: "_id", Value: imageIDs[0]}}).Decode(&sm))
	require.Equal(t, mdb.SourceMaterialCollected, sm.Status, "被拒绝的触发不应改动源素材状态")
}
