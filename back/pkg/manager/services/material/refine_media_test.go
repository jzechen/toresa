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
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/jzechen/toresa/pkg/manager/storage"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// fakeAudioClip 测试音频字节：仅用于 MinIO 落对象与 caption 请求回放断言，
// 不要求可解码。
var fakeAudioClip = []byte("RIFF0000WAVEfmt fake-audio-clip-bytes")

// insertAudioSource 直插一条 audio 类型源素材（采集端 audio 接入归 #63，
// 这里只为改造任务校验与查询过滤提供同类型夹具）。音频源素材一律落 MinIO
// （#61 第 6 条），夹具同步落对象（key 与采集端同构 sources/{id}.{filetype}），
// 供 audio caption 按 storage_key 取流（#80）。
func insertAudioSource(t *testing.T, mgo mdb.Interface, store *storage.Client, keyword string) string {
	t.Helper()
	key := "sources/audio-src-" + keyword + ".mp3"
	// 桶是惰性创建的（runRefinement 才 EnsureBucket），夹具先自建
	require.NoError(t, store.EnsureBucket(context.Background()))
	require.NoError(t, store.Put(context.Background(), key, fakeAudioClip, "audio/mpeg"))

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
		Duration:    1500,
		Filetype:    "mp3",
		StorageKey:  key,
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

// TestTriggerRefinementAudioTaskModeScope 覆盖：audio 任务的两种改造方式
// （票 #78 任务创建 + #81/#82 生成编排）——regeneration 走 t2a、transform
// 走 a2a（#82），均贯通到 ace-step 生成并在任务记录按 mode 区分；
// caption 走 audio-caption 型 profile（#80），描述文本落源素材 Caption。
func TestTriggerRefinementAudioTaskModeScope(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	store, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	// 两条源素材分别走 transform（a2a，#82）与 regeneration（t2a，#81）：
	// 任务后源素材进待审不可重复触发，两 mode 各用一条
	transformID := insertAudioSource(t, mgo, store, "tone")
	regenID := insertAudioSource(t, mgo, store, "tone-regen")

	// transform：a2a 变换任务创建成功并跑到终态（生成腿走 ace-step a2a，#82）
	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       []string{transformID},
		"mediaType":       mdb.MediaTypeAudio,
		"mode":            mdb.ModeTransform,
		"captionProfile":  "omni-caption",
		"generateProfile": "ace-step-local",
		"variantCount":    4,
	})
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)
	terminal := waitRefinementTerminal(t, h, taskID)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)
	require.Equal(t, mdb.MediaTypeAudio, terminal["mediaType"], "task data: %v", terminal)
	require.Equal(t, mdb.ModeTransform, terminal["mode"], "task data: %v", terminal)

	// regeneration：t2a 再生成任务同样贯通（#81），任务记录 mode 可区分
	data = doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       []string{regenID},
		"mediaType":       mdb.MediaTypeAudio,
		"mode":            mdb.ModeRegeneration,
		"captionProfile":  "omni-caption",
		"generateProfile": "ace-step-local",
		"variantCount":    4,
	})
	taskID, _ = data["taskID"].(string)
	require.NotEmpty(t, taskID)
	terminal = waitRefinementTerminal(t, h, taskID)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)
	require.Equal(t, mdb.ModeRegeneration, terminal["mode"], "task data: %v", terminal)

	// caption 请求形状（#80）：音频按 storage_key 从 MinIO 取流，以 input_audio
	// 内容块（裸 base64 + 格式）喂模型，不是把 minio:// 或源站 URL 当图片传
	//（transform 与 regeneration 两次任务各跑一次 caption）
	require.Len(t, fakeGen.captionReqs, 2)
	msg := fakeGen.captionReqs[0]["messages"].([]interface{})[0].(map[string]interface{})
	content := msg["content"].([]interface{})
	require.Len(t, content, 2)
	require.Equal(t, "text", content[0].(map[string]interface{})["type"])
	audioPart := content[1].(map[string]interface{})
	require.Equal(t, "input_audio", audioPart["type"])
	inputAudio := audioPart["input_audio"].(map[string]interface{})
	require.Equal(t, base64.StdEncoding.EncodeToString(fakeAudioClip), inputAudio["data"], "裸 base64，无 data URI 前缀")
	require.Equal(t, "mp3", inputAudio["format"])

	// 描述文本落源素材 Caption，业务端详情可见（#80 验收一）
	detail := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+transformID, nil)
	require.Equal(t, "A watercolor painting of a golden retriever running in a sunny meadow.", detail["caption"])

	// 变体落库继承 audio 类型
	coll, err := mgo.GetCollection("toresa_test", mdb.AssetCollection)
	require.NoError(t, err)
	cur, err := coll.Find(context.Background(), bson.D{{Key: "source_id", Value: transformID}})
	require.NoError(t, err)
	var assets []mdb.Asset
	require.NoError(t, cur.All(context.Background(), &assets))
	require.Len(t, assets, 4)
	for _, a := range assets {
		require.Equal(t, mdb.MediaTypeAudio, a.MediaType, "asset %s", a.Id_)
	}

	// trace 列表可区分音频任务与图像任务：单源单任务，各自携带自己的 mode
	for _, id := range []string{transformID, regenID} {
		trace := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/trace/"+id, nil)
		refinements := trace["refinements"].([]interface{})
		require.Len(t, refinements, 1)
		refine := refinements[0].(map[string]interface{})
		require.Equal(t, mdb.MediaTypeAudio, refine["mediaType"])
	}
	traceTransform := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/trace/"+transformID, nil)
	require.Equal(t, mdb.ModeTransform,
		traceTransform["refinements"].([]interface{})[0].(map[string]interface{})["mode"])
	traceRegen := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/trace/"+regenID, nil)
	require.Equal(t, mdb.ModeRegeneration,
		traceRegen["refinements"].([]interface{})[0].(map[string]interface{})["mode"])

	// 源素材列表 mediaType=audio 过滤生效：只命中音频源素材
	sources := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources?mediaType=audio", nil)
	require.Equal(t, float64(2), sources["total"])
	items := sources["sources"].([]interface{})
	ids := make([]string, 0, 2)
	for _, it := range items {
		ids = append(ids, it.(map[string]interface{})["sourceID"].(string))
	}
	require.ElementsMatch(t, []string{transformID, regenID}, ids)

	sources = doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources?mediaType=image", nil)
	for _, it := range sources["sources"].([]interface{}) {
		require.NotEqual(t, transformID, it.(map[string]interface{})["sourceID"])
	}
}

// TestTriggerRefinementMediaTypeMismatch 覆盖：sourceIDs 与 mediaType 类型
// 不匹配整批拒绝；非法 mediaType/mode 取值被参数校验拒绝（票 #78）。
func TestTriggerRefinementMediaTypeMismatch(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	store, storageCfg := startMinIOStorage(t)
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
	audioID := insertAudioSource(t, mgo, store, "tone")
	require.Equal(t, http.StatusBadRequest,
		doJSONStatus(t, h, http.MethodPost, "/v1/collector/manager/material/refinements",
			triggerBody(mdb.MediaTypeAudio, "", append(imageIDs, audioID))))

	// mediaType=video（#74 起合法取值）配 image 源素材：源类型映射不匹配
	// 服务端拒绝；mode=repaint 仍是参数校验层拒绝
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
