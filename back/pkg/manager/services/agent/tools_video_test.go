/**
 * @Time: 2026/12/15
 * @Author: jzechen
 * @File: tools_video_test.go
 * @Software: GoLand toresa
 */

package agent_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/jzechen/toresa/pkg/manager/storage"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// ---- A-T14：视频改造工具（#74）：链路未就绪即时拒绝，不出确认卡 ----

func TestAgentVideoRefineLinkNotReadyRefused(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	llm := newToolLLM(t, func(seq int, req toolLLMRequest) toolLLMStep {
		if seq == 0 {
			return toolLLMStep{ToolCalls: []toolLLMCall{{
				// mode/variantCount 缺省（transform/4 由服务端解析补齐）
				ID: "call-v", Name: "trigger_video_refinement",
				Args: `{"sourceIDs":["s1","s2"]}`,
			}}}
		}
		return toolLLMStep{Content: "视频改造链路还未就绪，已向用户说明。"}
	})
	h, mgo := newToolEngine(t, llm, fakeOV, fakeGen, 0, 0)

	d := doJSON(t, h, http.MethodPost, agentBase+"/chats", nil)
	chatID, _ := d["chatID"].(string)
	frames, _ := postMessage(t, h, chatID, map[string]string{"content": "把这段视频改造成 4 个变体"})
	_, hasPending := frameOf(t, frames, "pending_confirm")
	require.False(t, hasPending, "链路未就绪不应出示确认卡（即时失败不静默）")
	_, hasDone := frameOf(t, frames, "done")
	require.True(t, hasDone)

	// 拒绝原因回灌给模型（role=tool 消息含未就绪说明）
	results := llm.toolResultContents(1)
	require.NotEmpty(t, results)
	require.Contains(t, results[0], "未就绪")
	require.EqualValues(t, 0, countDocs(t, mgo, mdb.RefineTaskCollection), "不应产生改造任务")
}

// ---- A-T15：视频改造链路已就绪（#74）：agent 工具按 GenerationSnapshot 真实
// 解析 caption/generate profile，确认后端到端执行（i2v 变换，缺省 mode），
// 任务按服务端解析的 profile 落库 ----

// agentVideoClip 视频源素材夹具字节（与 fake 产物同字节即可，链路断言不比画质）。
var agentVideoClip = []byte("fake-agent-video-clip-bytes")

// agentComfyVideo ComfyUI workflow 异步协议的最小假服务端（agent 视频链路用）：
// /prompt 受理、/history 产出 gifs 键产物、/view 返回视频字节、/upload/image
// 记录 i2v 源上传（#74）。
type agentComfyVideo struct {
	mu        sync.Mutex
	server    *httptest.Server
	prompts   []map[string]interface{}
	uploads   int
	viewCalls int
}

func newAgentComfyVideo(t *testing.T) *agentComfyVideo {
	t.Helper()
	f := &agentComfyVideo{}
	mux := http.NewServeMux()

	mux.HandleFunc("/prompt", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Prompt map[string]interface{} `json:"prompt"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		f.mu.Lock()
		f.prompts = append(f.prompts, body.Prompt)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"prompt_id": "p1", "number": 1}`))
	})
	mux.HandleFunc("/history/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"p1": {"status": {"status_str": "success", "completed": true, "messages": []}, "outputs": {"37": {"gifs": [{"filename": "out.mp4", "subfolder": "", "type": "output"}]}}}}`))
	})
	mux.HandleFunc("/view", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.viewCalls++
		f.mu.Unlock()
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write(agentVideoClip)
	})
	mux.HandleFunc("/upload/image", func(w http.ResponseWriter, r *http.Request) {
		if _, _, err := r.FormFile("image"); err != nil {
			http.Error(w, "missing image field", http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.uploads++
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name": "ComfyUI_source.mp4", "subfolder": "", "type": "input"}`))
	})

	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

func (f *agentComfyVideo) submitted() []map[string]interface{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]interface{}(nil), f.prompts...)
}

// insertAgentVideoSource 直插一条 video 类型源素材（MinIO 对象为夹具字节）。
func insertAgentVideoSource(t *testing.T, mgo mdb.Interface, storageCfg config.StorageConfig, keyword string) string {
	t.Helper()
	store, err := storage.NewClient(&storageCfg)
	require.NoError(t, err)
	require.NoError(t, store.EnsureBucket(context.Background()))
	key := "sources/agent-video-" + keyword + ".mp4"
	require.NoError(t, store.Put(context.Background(), key, agentVideoClip, "video/mp4"))

	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	now := time.Now()
	sm := mdb.SourceMaterial{
		Id_:         "agent-video-" + keyword,
		MediaType:   mdb.MediaTypeVideo,
		Keyword:     keyword,
		Title:       "Agent clip " + keyword,
		SourceURL:   "https://example.org/" + keyword + ".mp4",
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

func TestAgentVideoRefineConfirmedExecutesI2V(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	comfy := newAgentComfyVideo(t)
	llm := newToolLLM(t, func(seq int, req toolLLMRequest) toolLLMStep {
		if seq == 0 {
			return toolLLMStep{ToolCalls: []toolLLMCall{{
				// mode/variantCount 缺省：transform/4 由服务端解析补齐
				ID: "call-v", Name: "trigger_video_refinement",
				Args: `{"sourceIDs":["agent-video-cover"]}`,
			}}}
		}
		return toolLLMStep{Content: "视频变换任务已发起。"}
	})
	storageCfg := startMinIOStorage(t)
	h, mgo := newToolEngineWithStorage(t, llm, fakeOV, fakeGen, 0, 0, storageCfg,
		config.ProviderProfile{Name: "vlm-video", Type: "video-caption", BaseURL: fakeGen.server.URL, APIKey: "sk-vlm", Model: "qwen-vl-max"},
		config.ProviderProfile{Name: "comfyui-video", Type: "generate", BaseURL: comfy.server.URL, Model: "wan2.2_ti2v_5b", Adapter: "comfyui",
			Workflow: `{"7": {"class_type": "VHS_LoadVideo", "inputs": {"video": "${source}"}},
				"37": {"class_type": "VHS_VideoCombine", "inputs": {"images": ["8", 0]}}}`},
	)
	// 夹具源素材 ID = agent-video-cover，与 LLM 脚本参数中的 sourceIDs 对齐
	insertAgentVideoSource(t, mgo, storageCfg, "cover")

	d := doJSON(t, h, http.MethodPost, agentBase+"/chats", nil)
	chatID, _ := d["chatID"].(string)
	frames, _ := postMessage(t, h, chatID, map[string]string{"content": "把这段视频变换成 4 个变体"})

	// 链路就绪：profile 解析通过，出示确认卡（不再被「未就绪」拒绝）
	cf, ok := frameOf(t, frames, "pending_confirm")
	require.True(t, ok, "链路就绪应出确认卡，实际帧: %+v", frames)
	cid, tool, _, _ := confirmPayload(t, cf)
	require.Equal(t, "trigger_video_refinement", tool)
	require.EqualValues(t, 0, countDocs(t, mgo, mdb.RefineTaskCollection), "确认前不落任务")

	// 确认后真实执行：改造任务落库，mode=transform（缺省）、profile 为服务端解析值
	frames, _ = postConfirm(t, h, chatID, fmt.Sprintf(`{"confirmID":%q,"action":"confirm"}`, cid))
	_, hasDone := frameOf(t, frames, "done")
	require.True(t, hasDone)

	coll, err := mgo.GetCollection("toresa_test", mdb.RefineTaskCollection)
	require.NoError(t, err)
	var task mdb.RefineTask
	require.NoError(t, coll.FindOne(context.Background(), bson.D{}).Decode(&task))
	require.Equal(t, mdb.MediaTypeVideo, task.MediaType)
	require.Equal(t, mdb.ModeTransform, task.Mode, "mode 缺省 transform（#71：保留源主体）")
	require.Equal(t, "vlm-video", task.CaptionProfile, "caption profile 由服务端解析")
	require.Equal(t, "comfyui-video", task.GenerateProfile, "generate profile 由服务端解析")

	// ComfyUI 收到 i2v 提交（每变体先上传源视频，${source} 注入服务端引用名）
	deadline := time.Now().Add(30 * time.Second)
	for len(comfy.submitted()) < 4 {
		require.True(t, time.Now().Before(deadline), "comfyui not called in time")
		time.Sleep(20 * time.Millisecond)
	}
	require.GreaterOrEqual(t, comfy.uploads, 4, "每变体先上传源视频")
	load := comfy.submitted()[0]["7"].(map[string]interface{})["inputs"].(map[string]interface{})
	require.Equal(t, "ComfyUI_source.mp4", load["video"])
}
