/**
 * @Time: 2026/12/15
 * @Author: jzechen
 * @File: refine_video_test.go
 * @Software: GoLand toresa
 */

package material_test

import (
	"context"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	managergin "github.com/jzechen/toresa/pkg/manager/server/engine/gin"
	"github.com/jzechen/toresa/pkg/manager/services"
	"github.com/jzechen/toresa/pkg/manager/storage"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// ---------------------------------------------------------------------------
// 视频改造链路（#74：video 源素材 → video caption → ComfyUI t2v/i2v →
// 初筛 → 变体入库）。数据形状与真实流水线同构（缝隙 A）。

// testMP4Box 拼一个 mp4 box：size + type + payload。
func testMP4Box(typ string, payload []byte) []byte {
	out := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint32(out[0:4], uint32(8+len(payload)))
	copy(out[4:8], typ)
	copy(out[8:], payload)
	return out
}

// testMP4Clip 构造带 mvhd/tkhd 的最小 mp4（可被初筛规则层容器解析）：
// 时长/宽高由调用方指定，缺省 480P 级 5s（与 #71 产物约束对齐）。
func testMP4Clip(t *testing.T, durationMs int, width, height uint16) []byte {
	t.Helper()
	mvhd := make([]byte, 100)
	binary.BigEndian.PutUint32(mvhd[12:16], 1000) // timescale
	binary.BigEndian.PutUint32(mvhd[16:20], uint32(durationMs))
	tkhd := make([]byte, 84)
	binary.BigEndian.PutUint32(tkhd[76:80], uint32(width)<<16)
	binary.BigEndian.PutUint32(tkhd[80:84], uint32(height)<<16)
	moov := testMP4Box("moov", append(testMP4Box("mvhd", mvhd), testMP4Box("trak", testMP4Box("tkhd", tkhd))...))
	return append(testMP4Box("ftyp", []byte("isomiso2avc1mp41")), moov...)
}

func testVideoClip(t *testing.T) []byte {
	t.Helper()
	return testMP4Clip(t, 5000, 832, 480)
}

// insertVideoSource 直插一条 video 类型源素材（采集端 video 接入已由 #73
// 落地，这里直插夹具），MinIO 对象为 mp4 字节（caption 按 storage_key 取流）。
func insertVideoSource(t *testing.T, mgo mdb.Interface, store *storage.Client, keyword string, data []byte) string {
	t.Helper()
	key := "sources/nasa/video-src-" + keyword + ".mp4"
	require.NoError(t, store.EnsureBucket(context.Background()))
	require.NoError(t, store.Put(context.Background(), key, data, "video/mp4"))

	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	now := time.Now()
	sm := mdb.SourceMaterial{
		Id_:         "nasa:video-src-" + keyword,
		MediaType:   mdb.MediaTypeVideo,
		Keyword:     keyword,
		Title:       "Test clip " + keyword,
		SourceURL:   "https://example.org/video/" + keyword + ".mp4",
		License:     "pd",
		Attribution: "NASA",
		Duration:    5000,
		Filetype:    "mp4",
		StorageKey:  key,
		Status:      mdb.SourceMaterialCollected,
		CollectedAt: now,
		UpdatedAt:   now,
	}
	_, err = coll.InsertOne(context.Background(), sm)
	require.NoError(t, err)
	return sm.Id_
}

// videoRefineEngine 组装视频改造链路测试环境：video caption（video-caption 型
// profile，复用 OpenAI 兼容假服务端）+ comfyui 视频 Adapter + 可选评分假服务端
// + MinIO；初筛配置由调用方下发。
func videoRefineEngine(t *testing.T, comfy *fakeLocalComfyUI, score *fakeAudioScore, screeningCfg config.ScreeningConfig) (http.Handler, mdb.Interface, *storage.Client, *fakeGeneration) {
	t.Helper()
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	mgo := startMongo(t)
	cfg := newTestConfig(fakeOV.baseURL())
	cfg.Generation = config.GenerationConfig{
		Profiles: []config.ProviderProfile{
			{Name: "vlm-video", Type: config.ProviderTypeVideoCaption, BaseURL: fakeGen.server.URL, APIKey: "sk-vlm", Model: "qwen-vl-max"},
			{Name: "comfyui-video", Type: "generate", BaseURL: comfy.server.URL, Model: "wan2.2_ti2v_5b", Adapter: "comfyui", Workflow: comfyVideoWorkflowTemplate},
			{Name: "comfyui-video-i2v", Type: "generate", BaseURL: comfy.server.URL, Model: "wan2.2_ti2v_5b", Adapter: "comfyui", Workflow: comfyVideoI2VWorkflowTemplate},
		},
		Screening: screeningCfg,
	}
	if score != nil {
		cfg.Generation.Profiles = append(cfg.Generation.Profiles,
			config.ProviderProfile{Name: "video-score", Type: config.ProviderTypeScore, BaseURL: score.server.URL, APIKey: "sk-score", Model: "qwen-vl"})
	}
	store, storageCfg := startMinIOStorage(t)
	cfg.Storage = storageCfg
	svc := services.NewHandler(cfg, mgo)
	return managergin.NewGinEngine(svc).CreateHandler(), mgo, store, fakeGen
}

// comfyVideoWorkflowTemplate t2v 视频 workflow 模板：VHS_VideoCombine 产物
// 记在 gifs 键（不叫 images，#74 产物提取改造的回归锚点）。
const comfyVideoWorkflowTemplate = `{
  "4": {"class_type": "CheckpointLoaderSimple", "inputs": {"ckpt_name": "${model}"}},
  "6": {"class_type": "CLIPTextEncode", "inputs": {"text": "${prompt}", "clip": ["4", 1]}},
  "5": {"class_type": "EmptyHunyuanLatentVideo", "inputs": {"width": "${width}", "height": "${height}", "length": 121, "batch_size": 1}},
  "3": {"class_type": "KSampler", "inputs": {"seed": "${seed}", "steps": 4, "cfg": 1.0, "denoise": 1,
         "model": ["4", 0], "positive": ["6", 0], "negative": ["6", 0], "latent_image": ["5", 0]}},
  "8": {"class_type": "VAEDecode", "inputs": {"samples": ["3", 0], "vae": ["4", 2]}},
  "37": {"class_type": "VHS_VideoCombine", "inputs": {"frame_rate": 24, "images": ["8", 0], "format": "video/h264-mp4"}}
}`

// comfyVideoI2VWorkflowTemplate i2v 视频 workflow 模板：VHS_LoadVideo 的
// ${source} 注入点（源视频上传后在服务端抽帧，#74）。
const comfyVideoI2VWorkflowTemplate = `{
  "4": {"class_type": "CheckpointLoaderSimple", "inputs": {"ckpt_name": "${model}"}},
  "6": {"class_type": "CLIPTextEncode", "inputs": {"text": "${prompt}", "clip": ["4", 1]}},
  "7": {"class_type": "VHS_LoadVideo", "inputs": {"video": "${source}"}},
  "5": {"class_type": "EmptyHunyuanLatentVideo", "inputs": {"width": "${width}", "height": "${height}", "length": 121, "batch_size": 1}},
  "3": {"class_type": "KSampler", "inputs": {"seed": "${seed}", "steps": 4, "cfg": 1.0, "denoise": 1,
         "model": ["4", 0], "positive": ["6", 0], "negative": ["6", 0], "latent_image": ["5", 0]}},
  "8": {"class_type": "VAEDecode", "inputs": {"samples": ["3", 0], "vae": ["4", 2]}},
  "37": {"class_type": "VHS_VideoCombine", "inputs": {"frame_rate": 24, "images": ["8", 0], "format": "video/h264-mp4"}}
}`

// triggerVideoRefinement 对单条视频源素材触发改造并等待任务终态。
func triggerVideoRefinement(t *testing.T, h http.Handler, sourceID, mode, generateProfile string) map[string]interface{} {
	t.Helper()
	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       []string{sourceID},
		"mediaType":       mdb.MediaTypeVideo,
		"mode":            mode,
		"captionProfile":  "vlm-video",
		"generateProfile": generateProfile,
		"variantCount":    4,
	})
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)
	return waitRefinementTerminal(t, h, taskID)
}

// refineTaskCount 改造任务集合的文档数（触发即拒断言：不残留任务记录）。
func refineTaskCount(t *testing.T, mgo mdb.Interface) int64 {
	t.Helper()
	coll, err := mgo.GetCollection("toresa_test", mdb.RefineTaskCollection)
	require.NoError(t, err)
	n, err := coll.CountDocuments(context.Background(), bson.D{})
	require.NoError(t, err)
	return n
}

// TestRefinementFlowComfyUIVideoAdapter 视频改造端到端（#74 完成标准）：
// video 源素材 → video caption（video_url 内容块）→ ComfyUI t2v → 变体
// .mp4 入 MinIO → 待审队列可见 → file 端点 video/mp4 回放。
func TestRefinementFlowComfyUIVideoAdapter(t *testing.T) {
	comfy := newFakeLocalComfyUI(t)
	comfy.enableVideo()
	comfy.open()
	h, mgo, store, fakeGen := videoRefineEngine(t, comfy, nil, config.ScreeningConfig{})
	ctx := context.Background()

	clip := testVideoClip(t)
	sourceID := insertVideoSource(t, mgo, store, "clip", clip)

	terminal := triggerVideoRefinement(t, h, sourceID, mdb.ModeRegeneration, "comfyui-video")
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)
	require.Equal(t, mdb.MediaTypeVideo, terminal["mediaType"])
	require.Equal(t, mdb.ModeRegeneration, terminal["mode"])

	// 变体入库且文件真实存在（comfyui /view 产物）：4 个 .mp4 变体，待审
	variants := variantsOf(t, h, sourceID)
	require.Len(t, variants, 4)
	for _, a := range variants {
		require.Equal(t, mdb.AssetPendingReview, a["status"])
		require.Equal(t, "comfyui-video", a["profile"])
		require.True(t, strings.HasSuffix(a["storageKey"].(string), ".mp4"), "storageKey: %v", a["storageKey"])
		stored, err := store.Get(ctx, a["storageKey"].(string))
		require.NoError(t, err)
		require.Equal(t, clip, stored)
	}

	// 变体落库继承 video 类型
	doc := assetDoc(t, mgo, variants[0]["assetID"].(string))
	require.Equal(t, mdb.MediaTypeVideo, doc["media_type"])

	// caption 请求形状（#74）：视频按 storage_key 取流，以 video_url data URI
	// 内容块喂模型（不是 minio:// 或源站 URL）
	require.Len(t, fakeGen.captions(), 1)
	content := fakeGen.captions()[0]["messages"].([]interface{})[0].(map[string]interface{})["content"].([]interface{})
	require.Len(t, content, 2)
	require.Equal(t, "text", content[0].(map[string]interface{})["type"])
	videoPart := content[1].(map[string]interface{})
	require.Equal(t, "video_url", videoPart["type"])
	url := videoPart["video_url"].(map[string]interface{})["url"].(string)
	require.Contains(t, url, "data:video/mp4;base64,")

	// 源素材进待审
	detail := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+sourceID, nil)
	require.Equal(t, mdb.SourceMaterialPendingReview, detail["status"])

	// file 端点回放：Content-Type video/mp4（终审 <video> 分支依赖）
	req := httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/assets/"+variants[0]["assetID"].(string)+"/file", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "video/mp4", rec.Header().Get("Content-Type"))
}

// TestRefinementFlowComfyUIVideoTransformI2V 视频变换（i2v，#74）：源视频
// 先经 /upload/image 上传为服务端输入文件（每变体一次），${source} 注入引用
// 名，产物同样入 MinIO 待审。
func TestRefinementFlowComfyUIVideoTransformI2V(t *testing.T) {
	comfy := newFakeLocalComfyUI(t)
	comfy.enableVideo()
	comfy.open()
	h, mgo, store, _ := videoRefineEngine(t, comfy, nil, config.ScreeningConfig{})

	sourceID := insertVideoSource(t, mgo, store, "i2v", testVideoClip(t))

	terminal := triggerVideoRefinement(t, h, sourceID, mdb.ModeTransform, "comfyui-video-i2v")
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)
	require.Equal(t, mdb.ModeTransform, terminal["mode"])

	// 每个变体各上传一次源视频，workflow 以服务端引用名注入
	require.Equal(t, 4, comfy.uploadCount())
	require.Len(t, comfy.workflows, 4)
	load := comfy.workflows[0]["7"].(map[string]interface{})["inputs"].(map[string]interface{})
	require.Equal(t, "ComfyUI_toresa_source.mp4", load["video"], "${source} 注入上传后的服务端引用名")

	variants := variantsOf(t, h, sourceID)
	require.Len(t, variants, 4)
	for _, a := range variants {
		require.Equal(t, mdb.AssetPendingReview, a["status"])
	}
}

// TestTriggerRefinementVideoCapabilityRejected 视频任务触发即拒（#74）：
// 生成端无 VideoGenerator 能力（OpenAI 兼容生图 profile）、源素材类型与
// video 任务不匹配、model 任务未接入（#75）——均 400，不产生任务记录。
func TestTriggerRefinementVideoCapabilityRejected(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	store, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	imageIDs := collectSomeSources(t, h, mgo, "dog", 1)
	audioID := insertAudioSource(t, mgo, store, "tone")

	// 生图型 profile（无 VideoGenerator 能力）配 video 任务：触发即拒
	code := doJSONStatus(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs": []string{imageIDs[0]}, "mediaType": mdb.MediaTypeVideo,
		"mode": mdb.ModeRegeneration, "captionProfile": "vlm-caption",
		"generateProfile": "image-gen", "variantCount": 4,
	})
	require.Equal(t, http.StatusBadRequest, code)

	// video 任务混入 audio 源素材：源类型映射不匹配整批拒绝
	code = doJSONStatus(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs": []string{audioID}, "mediaType": mdb.MediaTypeVideo,
		"mode": mdb.ModeRegeneration, "captionProfile": "vlm-caption",
		"generateProfile": "image-gen", "variantCount": 4,
	})
	require.Equal(t, http.StatusBadRequest, code)

	// model 任务未接入（#75 图生 3D）：触发即拒，不落入图像生成腿
	code = doJSONStatus(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs": []string{imageIDs[0]}, "mediaType": mdb.MediaTypeModel,
		"mode": mdb.ModeTransform, "captionProfile": "vlm-caption",
		"generateProfile": "image-gen", "variantCount": 4,
	})
	require.Equal(t, http.StatusBadRequest, code)

	// 拒绝后无任务残留
	require.EqualValues(t, 0, refineTaskCount(t, mgo), "被拒绝的触发不应残留任务")
}
