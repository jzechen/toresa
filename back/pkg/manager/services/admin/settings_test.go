/**
 * @Time: 2026/12/12 00:20
 * @Author: jzechen
 * @File: settings_test.go
 * @Software: GoLand toresa
 */

package admin_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/jzechen/toresa/pkg/manager/storage"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	miniocontainer "github.com/testcontainers/testcontainers-go/modules/minio"
	"go.mongodb.org/mongo-driver/bson"
)

const settingsGenerationPath = "/v1/collector/manager/admin/settings/generation"

// newSettingsTestConfig 在最小管理端配置上叠加 generation 配置段。
func newSettingsTestConfig() *config.CollectorManager {
	cfg := newAdminTestConfig("admin", "settings-pass-1", "test-jwt-secret")
	cfg.Generation = config.GenerationConfig{
		Profiles: []config.ProviderProfile{
			{Name: "vlm-caption", Type: config.ProviderTypeCaption, BaseURL: "https://llm.example.com/v1", APIKey: "sk-caption-secret-1234", Model: "qwen3-vl-plus"},
			{Name: "image-gen", Type: config.ProviderTypeGenerate, BaseURL: "https://img.example.com/v1", APIKey: "sk-generate-secret-5678", Model: "z-image-turbo", Adapter: "dashscope-image"},
		},
		Screening: config.ScreeningConfig{Profile: "aesthetic", AestheticThreshold: 5, DedupDistance: 8},
	}
	return cfg
}

// authedRaw 发起携带 Bearer 的请求，返回原始响应记录器（不解析响应壳），
// 供掩码等需要检查完整响应体的断言使用。
func authedRaw(t *testing.T, h http.Handler, method, path, token string, body interface{}) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	req := httptest.NewRequest(method, path, bytesReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// bytesReader io.Reader 的小别名，保持调用处一行。
func bytesReader(raw []byte) *bytes.Reader {
	return bytes.NewReader(raw)
}

// ctxBackground 测试用背景 context 小别名。
func ctxBackground() context.Context {
	return context.Background()
}

// decodeData 解析响应壳并返回 data 字段。
func decodeData(t *testing.T, rec *httptest.ResponseRecorder) map[string]interface{} {
	t.Helper()
	var envelope struct {
		Code int         `json:"code"`
		Msg  string      `json:"msg"`
		Data interface{} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &envelope))
	require.Equal(t, 0, envelope.Code, "body: %s", rec.Body.String())
	raw, err := json.Marshal(envelope.Data)
	require.NoError(t, err)
	data := map[string]interface{}{}
	require.NoError(t, json.Unmarshal(raw, &data))
	return data
}

// TestGetGenerationSettingsMasksApiKeys GET 配置返回 yaml 初始值，
// 密钥只以掩码（含末 4 位）出现，响应体任何位置不回明文。
func TestGetGenerationSettingsMasksApiKeys(t *testing.T) {
	mgo := startMongo(t)
	cfg := newSettingsTestConfig()
	h := newAdminTestEngine(t, cfg, mgo)
	token, _ := login(t, h, "admin", "settings-pass-1")

	rec := authedRaw(t, h, http.MethodGet, settingsGenerationPath, token, nil)
	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
	require.NotContains(t, rec.Body.String(), "sk-caption-secret-1234", "明文密钥不得出现在响应中")
	require.NotContains(t, rec.Body.String(), "sk-generate-secret-5678", "明文密钥不得出现在响应中")

	data := decodeData(t, rec)
	profiles, ok := data["profiles"].([]interface{})
	require.True(t, ok, "profiles should be a list, got: %v", data)
	require.Len(t, profiles, 2)

	first, _ := profiles[0].(map[string]interface{})
	require.Equal(t, "vlm-caption", first["name"])
	require.Equal(t, config.ProviderTypeCaption, first["type"])
	require.Equal(t, "https://llm.example.com/v1", first["baseURL"])
	require.Equal(t, "qwen3-vl-plus", first["model"])
	require.Equal(t, "***1234", first["apiKeyMasked"], "掩码应保留末 4 位")
	require.Empty(t, first["apiKey"], "GET 不得返回 apiKey 字段")

	second, _ := profiles[1].(map[string]interface{})
	require.Equal(t, "image-gen", second["name"])
	require.Equal(t, "dashscope-image", second["adapter"])
	require.Equal(t, "***5678", second["apiKeyMasked"])

	screening, _ := data["screening"].(map[string]interface{})
	require.Equal(t, "aesthetic", screening["profile"])
	require.Equal(t, float64(5), screening["aestheticThreshold"])
	require.Equal(t, float64(8), screening["dedupDistance"])
}

// TestPutGenerationSettings PUT 保存：apiKey 传 "" 保留旧值、传新值覆盖；
// settings 文档落库（后续重启以库内为准）；运行中配置立即更新（热生效）。
func TestPutGenerationSettings(t *testing.T) {
	mgo := startMongo(t)
	cfg := newSettingsTestConfig()
	h := newAdminTestEngine(t, cfg, mgo)
	token, _ := login(t, h, "admin", "settings-pass-1")

	// vlm-caption 改端点但 apiKey 传空（保留旧值）；新增 score profile 带新密钥
	put := map[string]interface{}{
		"profiles": []map[string]interface{}{
			{"name": "vlm-caption", "type": config.ProviderTypeCaption, "baseURL": "https://llm2.example.com/v1", "apiKey": "", "model": "qwen3-vl-plus"},
			{"name": "image-gen", "type": config.ProviderTypeGenerate, "baseURL": "https://img.example.com/v1", "apiKey": "sk-generate-secret-5678", "model": "z-image-turbo", "adapter": "dashscope-image"},
			{"name": "aesthetic", "type": config.ProviderTypeScore, "baseURL": "https://score.example.com", "apiKey": "sk-score-secret-9999", "model": "aesthetic-v1"},
		},
		"screening": map[string]interface{}{"profile": "aesthetic", "aestheticThreshold": 6.5, "dedupDistance": 10},
	}
	data := authedJSON(t, h, http.MethodPut, settingsGenerationPath, token, put)
	require.Equal(t, true, data["applied"])

	// GET 回读：新值生效；保留的旧密钥掩码不变；新密钥只回掩码不回明文
	rec := authedRaw(t, h, http.MethodGet, settingsGenerationPath, token, nil)
	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
	require.NotContains(t, rec.Body.String(), "sk-score-secret-9999", "明文密钥不得出现在响应中")

	gen := decodeData(t, rec)
	profiles, _ := gen["profiles"].([]interface{})
	require.Len(t, profiles, 3)
	byName := map[string]map[string]interface{}{}
	for _, p := range profiles {
		m, _ := p.(map[string]interface{})
		byName[m["name"].(string)] = m
	}
	require.Equal(t, "https://llm2.example.com/v1", byName["vlm-caption"]["baseURL"], "PUT 应更新端点")
	require.Equal(t, "***1234", byName["vlm-caption"]["apiKeyMasked"], "apiKey 传空应保留旧值")
	require.Equal(t, "***9999", byName["aesthetic"]["apiKeyMasked"])
	screening, _ := gen["screening"].(map[string]interface{})
	require.Equal(t, float64(6.5), screening["aestheticThreshold"])

	// settings 文档落库：明文密钥只在库内（供重启后加载），旧值保留
	coll, err := mgo.GetCollection("toresa_test", mdb.SettingsCollection)
	require.NoError(t, err)
	var doc mdb.GenerationSettingsDoc
	require.NoError(t, coll.FindOne(ctxBackground(), bson.D{{Key: "_id", Value: "generation"}}).Decode(&doc))
	require.Len(t, doc.Profiles, 3)
	require.Equal(t, "sk-caption-secret-1234", doc.Profiles[0].APIKey, "库内保留旧密钥明文")
	require.Equal(t, "sk-score-secret-9999", doc.Profiles[2].APIKey)

	// 热生效：运行中组件读到的配置段立即更新（无需重启）
	gen2 := cfg.GenerationSnapshot()
	p, err := gen2.Profile("vlm-caption", config.ProviderTypeCaption)
	require.NoError(t, err)
	require.Equal(t, "https://llm2.example.com/v1", p.BaseURL)
	require.Equal(t, "sk-caption-secret-1234", p.APIKey, "热更新同样保留旧密钥")

	// 未登录访问：401（走 T2 的 JWT 中间件）
	rec = authedRaw(t, h, http.MethodGet, settingsGenerationPath, "", nil)
	require.Equal(t, http.StatusUnauthorized, rec.Code)
}

// TestGenerationSettingsScreeningAudioRoundTrip 音频初筛配置（#84）随 settings
// 往返不丢：yaml 引导值 GET 可见、PUT 回写不丢（库内 + 热生效）、整体替换
// 语义下未配置时归零（音频初筛关闭，零值语义与 config 层一致）。
func TestGenerationSettingsScreeningAudioRoundTrip(t *testing.T) {
	mgo := startMongo(t)
	cfg := newSettingsTestConfig()
	cfg.Generation.Screening.Audio = config.AudioScreeningConfig{
		Profile:         "aesthetic",
		ScoreThreshold:  6.0,
		MinDurationMs:   3000,
		MaxDurationMs:   240000,
		MaxSilenceRatio: 0.6,
		MaxClipRatio:    0.02,
		DedupDistance:   6,
	}
	h := newAdminTestEngine(t, cfg, mgo)
	token, _ := login(t, h, "admin", "settings-pass-1")

	screeningAudio := func(rec *httptest.ResponseRecorder) map[string]interface{} {
		s, _ := decodeData(t, rec)["screening"].(map[string]interface{})
		a, _ := s["audio"].(map[string]interface{})
		return a
	}

	// GET（无 settings 文档）：yaml 引导的 audio 配置可见
	rec := authedRaw(t, h, http.MethodGet, settingsGenerationPath, token, nil)
	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
	audio := screeningAudio(rec)
	require.NotNil(t, audio, "GET 应携带 screening.audio")
	require.Equal(t, "aesthetic", audio["profile"])
	require.Equal(t, float64(240000), audio["maxDurationMs"])
	require.Equal(t, float64(0.6), audio["maxSilenceRatio"])

	// PUT 带 audio 回写：库内与热生效都不丢
	put := map[string]interface{}{
		"profiles": []map[string]interface{}{
			{"name": "aesthetic", "type": config.ProviderTypeScore, "baseURL": "https://score.example.com", "apiKey": "sk-score-secret-9999", "model": "aesthetic-v1"},
		},
		"screening": map[string]interface{}{
			"profile": "aesthetic", "aestheticThreshold": 5.0, "dedupDistance": 8,
			"audio": map[string]interface{}{
				"profile": "aesthetic", "scoreThreshold": 6.0, "minDurationMs": 3000,
				"maxDurationMs": 240000, "maxSilenceRatio": 0.6, "maxClipRatio": 0.02, "dedupDistance": 6,
			},
		},
	}
	data := authedJSON(t, h, http.MethodPut, settingsGenerationPath, token, put)
	require.Equal(t, true, data["applied"])

	rec = authedRaw(t, h, http.MethodGet, settingsGenerationPath, token, nil)
	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
	audio = screeningAudio(rec)
	require.Equal(t, "aesthetic", audio["profile"], "PUT 回写后 GET 不丢 audio")
	require.Equal(t, float64(3000), audio["minDurationMs"])
	require.Equal(t, float64(0.02), audio["maxClipRatio"])

	coll, err := mgo.GetCollection("toresa_test", mdb.SettingsCollection)
	require.NoError(t, err)
	var doc mdb.GenerationSettingsDoc
	require.NoError(t, coll.FindOne(ctxBackground(), bson.D{{Key: "_id", Value: "generation"}}).Decode(&doc))
	require.Equal(t, "aesthetic", doc.Screening.Audio.Profile, "audio 配置落库（重启叠加不丢）")
	require.Equal(t, 240000, doc.Screening.Audio.MaxDurationMs)

	snap := cfg.GenerationSnapshot()
	require.Equal(t, "aesthetic", snap.Screening.Audio.Profile, "热生效保留 audio 初筛")
	require.Equal(t, 0.6, snap.Screening.Audio.MaxSilenceRatio)
	require.Equal(t, 6, snap.Screening.Audio.DedupDistance)

	// 整体替换语义：PUT 不带 audio → 归零（音频初筛关闭，与"未配置"零值一致）
	putNoAudio := map[string]interface{}{
		"profiles": []map[string]interface{}{
			{"name": "aesthetic", "type": config.ProviderTypeScore, "baseURL": "https://score.example.com", "apiKey": "", "model": "aesthetic-v1"},
		},
		"screening": map[string]interface{}{"profile": "aesthetic", "aestheticThreshold": 5.0, "dedupDistance": 8},
	}
	authedJSON(t, h, http.MethodPut, settingsGenerationPath, token, putNoAudio)
	snap = cfg.GenerationSnapshot()
	require.Empty(t, snap.Screening.Audio.Profile, "未配置的 audio 归零，音频初筛关闭")
	require.Zero(t, snap.Screening.Audio.MaxDurationMs)
}

// ---- 热生效端到端：fake 生成服务 + MinIO，验证运行中的改造组件用到新配置 ----

// fakeSettingsGen OpenAI 兼容生成服务假件：记录每次 caption 请求的
// Authorization 头与 model（热生效断言点），返回固定 caption 与 2x2 PNG。
type fakeSettingsGen struct {
	mu     sync.Mutex
	server *httptest.Server
	auths  []string // caption 请求的 Authorization 头
	models []string // caption 请求体中的 model
}

func newSettingsFakeGen(t *testing.T) *fakeSettingsGen {
	t.Helper()
	f := &fakeSettingsGen{}
	mux := http.NewServeMux()

	mux.HandleFunc("/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		model, _ := body["model"].(string)
		f.mu.Lock()
		f.auths = append(f.auths, r.Header.Get("Authorization"))
		f.models = append(f.models, model)
		f.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"choices": []map[string]interface{}{
				{"message": map[string]interface{}{"role": "assistant", "content": "水彩画：金色 retriever 在阳光草地上奔跑。"}},
			},
		})
	})

	mux.HandleFunc("/images/generations", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"data": []map[string]interface{}{
				{"b64_json": base64.StdEncoding.EncodeToString(settingsTestPNG(t))},
			},
		})
	})

	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

// fakeSettingsACEStep ACE-Step Gradio simple API 的最小假服务端（audio 改造
// 生成腿用）：POST 受理返回 event_id，GET 事件流回 complete（FileData url），
// /gradio_api/file= 返回音频字节。
type fakeSettingsACEStep struct {
	server *httptest.Server
}

func newSettingsACEStep(t *testing.T) *fakeSettingsACEStep {
	t.Helper()
	f := &fakeSettingsACEStep{}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /gradio_api/call/__call__", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"event_id": "ev-1"}`))
	})
	mux.HandleFunc("GET /gradio_api/call/__call__/ev-1", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		data, _ := json.Marshal([]interface{}{map[string]interface{}{
			"path": "/tmp/gradio/abc/output.wav",
			"url":  fmt.Sprintf("http://%s/gradio_api/file=/tmp/gradio/abc/output.wav", r.Host),
			"meta": map[string]string{"_type": "gradio.FileData"},
		}})
		_, _ = fmt.Fprintf(w, "event: complete\ndata: %s\n\n", data)
	})
	mux.HandleFunc("/gradio_api/", func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/gradio_api/file=") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write([]byte("RIFF0000WAVEfmt fake-ace-step-output"))
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeSettingsGen) captionAuths() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.auths...)
}

func (f *fakeSettingsGen) captionModels() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.models...)
}

// settingsTestPNG 确定性 2x2 红色 PNG（改造产物走 MinIO 落盘，内容仅要求合法）。
func settingsTestPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for x := 0; x < 2; x++ {
		for y := 0; y < 2; y++ {
			img.Set(x, y, color.RGBA{R: 200, G: 30, B: 30, A: 255})
		}
	}
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

// insertCollectedSource 直接落库一条已采集源素材，作为改造触发输入。
func insertCollectedSource(t *testing.T, mgo mdb.Interface, id, sourceURL string) string {
	t.Helper()
	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	now := time.Now()
	_, err = coll.InsertOne(context.Background(), mdb.SourceMaterial{
		Id_:         id,
		MediaType:   "image",
		SourceURL:   sourceURL,
		License:     "cc0",
		Attribution: "test",
		Status:      mdb.SourceMaterialCollected,
		CollectedAt: now,
		UpdatedAt:   now,
	})
	require.NoError(t, err)
	return id
}

// triggerRefinement 触发一批改造（业务端匿名端点），返回任务 ID。
func triggerRefinement(t *testing.T, h http.Handler, sourceIDs ...string) string {
	t.Helper()
	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       sourceIDs,
		"captionProfile":  "vlm-caption",
		"generateProfile": "image-gen",
		"variantCount":    4,
	})
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)
	return taskID
}

// waitRefineSucceeded 轮询改造任务直到 succeeded（failed 即失败并展示错误）。
func waitRefineSucceeded(t *testing.T, h http.Handler, taskID string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		data := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/refinements/"+taskID, nil)
		status, _ := data["status"].(string)
		if status == mdb.RefineTaskSucceeded {
			return
		}
		if status == mdb.RefineTaskFailed {
			t.Fatalf("refine task %s failed: %v", taskID, data)
		}
		if time.Now().After(deadline) {
			t.Fatalf("refine task %s not done in time, last: %v", taskID, data)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestPutGenerationSettingsHotReload 保存配置后运行中的模型调用组件立即拿到
// 新值：两次改造分别以 PUT 前后的密钥/模型请求 fake 生成服务，无需重启。
// TestGenerationSettingsWaitTimeoutRoundTrip comfyui profile 等待上限（#89，
// ADR-0010）随 settings 三面贯通：yaml 引导值 GET 可见、PUT 回写落库并热生效
// （config 层 WaitTimeout，秒）；缺省 0 的「10 分钟」语义由 Adapter 构造期落。
func TestGenerationSettingsWaitTimeoutRoundTrip(t *testing.T) {
	mgo := startMongo(t)
	cfg := newSettingsTestConfig()
	cfg.Generation.Profiles = append(cfg.Generation.Profiles, config.ProviderProfile{
		Name: "comfyui-local", Type: config.ProviderTypeGenerate, BaseURL: "http://127.0.0.1:8188",
		Model: "flux2_klein_4b_fp8.safetensors", Adapter: "comfyui", Workflow: "{}", WaitTimeout: 3600,
	})
	h := newAdminTestEngine(t, cfg, mgo)
	token, _ := login(t, h, "admin", "settings-pass-1")

	// GET（无 settings 文档）：yaml 引导的 waitTimeout 可见
	rec := authedRaw(t, h, http.MethodGet, settingsGenerationPath, token, nil)
	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
	profiles, _ := decodeData(t, rec)["profiles"].([]interface{})
	waitTimeout := float64(-1)
	found := false
	for _, p := range profiles {
		m, _ := p.(map[string]interface{})
		if m["name"] == "comfyui-local" {
			waitTimeout, _ = m["waitTimeout"].(float64)
			found = true
		}
	}
	require.True(t, found, "GET 应携带 comfyui profile")
	require.EqualValues(t, 3600, waitTimeout)

	// PUT 回写：等待上限改 1800（30 分钟，视频档）
	put := map[string]interface{}{
		"profiles": []map[string]interface{}{
			{"name": "vlm-caption", "type": config.ProviderTypeCaption, "baseURL": "https://llm.example.com/v1", "apiKey": "", "model": "qwen3-vl-plus"},
			{"name": "comfyui-local", "type": config.ProviderTypeGenerate, "baseURL": "http://127.0.0.1:8188", "model": "flux2_klein_4b_fp8.safetensors", "adapter": "comfyui", "workflow": "{}", "waitTimeout": 1800},
		},
		"screening": map[string]interface{}{},
	}
	data := authedJSON(t, h, http.MethodPut, settingsGenerationPath, token, put)
	require.Equal(t, true, data["applied"])

	// 库内：waitTimeout 落 settings 文档（重启后加载同一形状）
	coll, err := mgo.GetCollection("toresa_test", mdb.SettingsCollection)
	require.NoError(t, err)
	var doc mdb.GenerationSettingsDoc
	require.NoError(t, coll.FindOne(ctxBackground(), bson.D{{Key: "_id", Value: "generation"}}).Decode(&doc))
	require.Len(t, doc.Profiles, 2)
	require.Equal(t, 1800, doc.Profiles[1].WaitTimeout)

	// 热生效：运行中配置的 profile 立即携带新等待上限（Adapter 构造期读取）
	genSnap := cfg.GenerationSnapshot()
	p, err := genSnap.Profile("comfyui-local", config.ProviderTypeGenerate)
	require.NoError(t, err)
	require.Equal(t, 1800, p.WaitTimeout)
}

func TestPutGenerationSettingsHotReload(t *testing.T) {
	mgo := startMongo(t)
	fake := newSettingsFakeGen(t)
	_, storageCfg := startSettingsMinIO(t)

	cfg := newAdminTestConfig("admin", "settings-pass-1", "test-jwt-secret")
	cfg.Generation = config.GenerationConfig{
		Profiles: []config.ProviderProfile{
			{Name: "vlm-caption", Type: config.ProviderTypeCaption, BaseURL: fake.server.URL, APIKey: "sk-caption-secret-1234", Model: "vlm-old"},
			{Name: "image-gen", Type: config.ProviderTypeGenerate, BaseURL: fake.server.URL, APIKey: "sk-gen-secret-4321", Model: "image-old"},
		},
	}
	cfg.Storage = storageCfg
	h := newAdminTestEngine(t, cfg, mgo)
	token, _ := login(t, h, "admin", "settings-pass-1")

	// 第一次改造：旧密钥/旧模型
	src1 := insertCollectedSource(t, mgo, "src-hot-1", "https://img.example.com/src-1.jpg")
	waitRefineSucceeded(t, h, triggerRefinement(t, h, src1))
	require.Equal(t, []string{"Bearer sk-caption-secret-1234"}, fake.captionAuths())
	require.Equal(t, []string{"vlm-old"}, fake.captionModels())

	// PUT：同 profile 换密钥与模型名（apiKey 传新值覆盖）
	put := map[string]interface{}{
		"profiles": []map[string]interface{}{
			{"name": "vlm-caption", "type": config.ProviderTypeCaption, "baseURL": fake.server.URL, "apiKey": "sk-caption-new-8888", "model": "vlm-new"},
			{"name": "image-gen", "type": config.ProviderTypeGenerate, "baseURL": fake.server.URL, "apiKey": "sk-gen-secret-4321", "model": "image-old"},
		},
		"screening": map[string]interface{}{},
	}
	authedJSON(t, h, http.MethodPut, settingsGenerationPath, token, put)

	// 第二次改造：立即以新密钥/新模型请求（热生效，无需重启）
	src2 := insertCollectedSource(t, mgo, "src-hot-2", "https://img.example.com/src-2.jpg")
	waitRefineSucceeded(t, h, triggerRefinement(t, h, src2))
	auths, models := fake.captionAuths(), fake.captionModels()
	require.Len(t, auths, 2)
	require.Equal(t, "Bearer sk-caption-new-8888", auths[1])
	require.Equal(t, "vlm-new", models[1])
}

// TestPutGenerationSettingsAudioCaptionHotReload audio caption profile（#80）：
// 经 settings 配置 audio-caption 型 profile 并热更新——audio 改造任务在 PUT
// 前后分别以旧/新模型请求 fake 服务，无需重启（验收二）。
func TestPutGenerationSettingsAudioCaptionHotReload(t *testing.T) {
	mgo := startMongo(t)
	fake := newSettingsFakeGen(t)
	ace := newSettingsACEStep(t)
	store, storageCfg := startSettingsMinIO(t)

	cfg := newAdminTestConfig("admin", "settings-pass-1", "test-jwt-secret")
	cfg.Generation = config.GenerationConfig{
		Profiles: []config.ProviderProfile{
			{Name: "omni-caption", Type: config.ProviderTypeAudioCaption, BaseURL: fake.server.URL, APIKey: "sk-omni-secret-1111", Model: "omni-old"},
			{Name: "image-gen", Type: config.ProviderTypeGenerate, BaseURL: fake.server.URL, APIKey: "sk-gen-secret-4321", Model: "image-old"},
			{Name: "ace-step-local", Type: config.ProviderTypeGenerate, BaseURL: ace.server.URL, Model: "ACE-Step-v1-3.5B", Adapter: "ace-step"},
		},
	}
	cfg.Storage = storageCfg
	h := newAdminTestEngine(t, cfg, mgo)
	token, _ := login(t, h, "admin", "settings-pass-1")

	// audio 源素材夹具：音频落 MinIO（采集 #63/自有素材 #79 同构），caption 按流取用
	audio := []byte("RIFF0000WAVEfmt fake-audio-clip")
	require.NoError(t, store.EnsureBucket(context.Background()))
	require.NoError(t, store.Put(context.Background(), "sources/src-omni-hot.mp3", audio, "audio/mpeg"))
	insertAudioSourceFixture(t, mgo, "src-omni-hot", "https://example.org/a.mp3", "mp3", "sources/src-omni-hot.mp3")

	triggerAudio := func() string {
		data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
			"sourceIDs":       []string{"src-omni-hot"},
			"mediaType":       "audio",
			"mode":            "regeneration",
			"captionProfile":  "omni-caption",
			"generateProfile": "ace-step-local",
			"variantCount":    4,
		})
		taskID, _ := data["taskID"].(string)
		require.NotEmpty(t, taskID)
		return taskID
	}

	// 第一次改造：旧模型
	waitRefineSucceeded(t, h, triggerAudio())
	require.Equal(t, []string{"omni-old"}, fake.captionModels())

	// 复位源素材状态（改造成功后进入"待审"，二次触发要求"已采集/改造中"）
	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	_, err = coll.UpdateOne(context.Background(), bson.D{{Key: "_id", Value: "src-omni-hot"}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "status", Value: mdb.SourceMaterialCollected}}}})
	require.NoError(t, err)

	// PUT：audio-caption profile 换模型名（apiKey 传空保留旧值）
	put := map[string]interface{}{
		"profiles": []map[string]interface{}{
			{"name": "omni-caption", "type": config.ProviderTypeAudioCaption, "baseURL": fake.server.URL, "apiKey": "", "model": "omni-new"},
			{"name": "ace-step-local", "type": config.ProviderTypeGenerate, "baseURL": ace.server.URL, "model": "ACE-Step-v1-3.5B", "adapter": "ace-step"},
		},
		"screening": map[string]interface{}{},
	}
	authedJSON(t, h, http.MethodPut, settingsGenerationPath, token, put)

	// 第二次改造：立即以新模型请求（热生效，无需重启）
	waitRefineSucceeded(t, h, triggerAudio())
	models := fake.captionModels()
	require.Len(t, models, 2)
	require.Equal(t, "omni-new", models[1])
}

// insertAudioSourceFixture 直插一条已采集的 audio 源素材（存储对象由调用方落 MinIO）。
func insertAudioSourceFixture(t *testing.T, mgo mdb.Interface, id, sourceURL, filetype, storageKey string) {
	t.Helper()
	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	now := time.Now()
	_, err = coll.InsertOne(context.Background(), mdb.SourceMaterial{
		Id_:         id,
		MediaType:   "audio",
		SourceURL:   sourceURL,
		License:     "cc0",
		Attribution: "test",
		Filetype:    filetype,
		StorageKey:  storageKey,
		Status:      mdb.SourceMaterialCollected,
		CollectedAt: now,
		UpdatedAt:   now,
	})
	require.NoError(t, err)
}

// startSettingsMinIO 启动一次性 MinIO testcontainer，返回存储配置
// （改造产物需真实对象存储落盘，与 material 域测试同一镜像）。
func startSettingsMinIO(t *testing.T) (*storage.Client, config.StorageConfig) {
	t.Helper()
	ctx := context.Background()
	container, err := miniocontainer.RunContainer(ctx, testcontainers.WithImage("minio/minio:RELEASE.2024-01-16T16-07-38Z"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Terminate(ctx) })

	endpoint, err := container.ConnectionString(ctx)
	require.NoError(t, err)

	cfg := config.StorageConfig{
		Endpoint:  endpoint,
		AccessKey: container.Username,
		SecretKey: container.Password,
		Bucket:    "toresa-test",
		UseSSL:    false,
	}
	client, err := storage.NewClient(&cfg)
	require.NoError(t, err)
	return client, cfg
}

// ---- agent 配置节（settings `_id: "agent"`，T10 agent 票的配置来源）----

const settingsAgentPath = "/v1/collector/manager/admin/settings/agent"

// TestPutAgentSettings agent 节读写：主备端点掩码查看、apiKey 留空保留旧值、
// 护栏上限可调；保存后落库并热生效。
func TestPutAgentSettings(t *testing.T) {
	mgo := startMongo(t)
	cfg := newAdminTestConfig("admin", "settings-pass-1", "test-jwt-secret")
	cfg.Agent = config.AgentConfig{
		Primary:          config.AgentEndpoint{BaseURL: "https://glm.example.com/v1", APIKey: "sk-agent-primary-1111", Model: "glm-4"},
		Fallback:         config.AgentEndpoint{BaseURL: "https://dashscope.example.com/compatible-mode/v1", APIKey: "sk-agent-fallback-2222", Model: "qwen-plus"},
		MaxToolRounds:    8,
		MaxRefineSources: 20,
	}
	h := newAdminTestEngine(t, cfg, mgo)
	token, _ := login(t, h, "admin", "settings-pass-1")

	// GET：主备密钥只回掩码
	rec := authedRaw(t, h, http.MethodGet, settingsAgentPath, token, nil)
	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
	require.NotContains(t, rec.Body.String(), "sk-agent-primary-1111", "明文密钥不得出现在响应中")
	require.NotContains(t, rec.Body.String(), "sk-agent-fallback-2222", "明文密钥不得出现在响应中")
	agent := decodeData(t, rec)
	primary, _ := agent["primary"].(map[string]interface{})
	require.Equal(t, "https://glm.example.com/v1", primary["baseURL"])
	require.Equal(t, "***1111", primary["apiKeyMasked"])
	require.Equal(t, "glm-4", primary["model"])
	fallback, _ := agent["fallback"].(map[string]interface{})
	require.Equal(t, "***2222", fallback["apiKeyMasked"])
	require.Equal(t, float64(8), agent["maxToolRounds"])

	// PUT：主端点改模型名但 apiKey 传空（保留旧值）；备端点换新密钥；上限调整
	put := map[string]interface{}{
		"primary":       map[string]interface{}{"baseURL": "https://glm.example.com/v1", "apiKey": "", "model": "glm-4-air"},
		"fallback":      map[string]interface{}{"baseURL": "https://dashscope.example.com/compatible-mode/v1", "apiKey": "sk-agent-fallback-3333", "model": "qwen-flash"},
		"maxToolRounds": 6, "maxRefineSources": 15,
	}
	data := authedJSON(t, h, http.MethodPut, settingsAgentPath, token, put)
	require.Equal(t, true, data["applied"])

	// GET 回读：新模型生效、旧主密钥保留、备密钥已更新
	rec = authedRaw(t, h, http.MethodGet, settingsAgentPath, token, nil)
	require.NotContains(t, rec.Body.String(), "sk-agent-fallback-2222")
	require.NotContains(t, rec.Body.String(), "sk-agent-fallback-3333")
	agent = decodeData(t, rec)
	primary, _ = agent["primary"].(map[string]interface{})
	require.Equal(t, "glm-4-air", primary["model"])
	require.Equal(t, "***1111", primary["apiKeyMasked"], "apiKey 传空应保留旧值")
	fallback, _ = agent["fallback"].(map[string]interface{})
	require.Equal(t, "***3333", fallback["apiKeyMasked"])
	require.Equal(t, float64(6), agent["maxToolRounds"])
	require.Equal(t, float64(15), agent["maxRefineSources"])

	// settings 文档落库：明文密钥只在库内
	coll, err := mgo.GetCollection("toresa_test", mdb.SettingsCollection)
	require.NoError(t, err)
	var raw struct {
		Primary struct {
			APIKey string `bson:"apiKey"`
		} `bson:"primary"`
		Fallback struct {
			APIKey string `bson:"apiKey"`
		} `bson:"fallback"`
	}
	require.NoError(t, coll.FindOne(ctxBackground(), bson.D{{Key: "_id", Value: "agent"}}).Decode(&raw))
	require.Equal(t, "sk-agent-primary-1111", raw.Primary.APIKey, "库内保留旧密钥明文")
	require.Equal(t, "sk-agent-fallback-3333", raw.Fallback.APIKey)

	// 热生效：运行中配置段立即更新（T10 agent 域按快照读取）
	ag := cfg.AgentSnapshot()
	require.Equal(t, "glm-4-air", ag.Primary.Model)
	require.Equal(t, "sk-agent-primary-1111", ag.Primary.APIKey, "热更新同样保留旧密钥")
	require.Equal(t, "sk-agent-fallback-3333", ag.Fallback.APIKey)
	require.Equal(t, 6, ag.MaxToolRounds)
}

// TestSettingsOverrideYamlOnBoot settings 文档覆盖 yaml 同名字段：
// 同一库上重启（新引擎）后，库内配置生效，yaml 退为初始兜底（ADR-0006）。
func TestSettingsOverrideYamlOnBoot(t *testing.T) {
	mgo := startMongo(t)
	cfg := newSettingsTestConfig()
	h := newAdminTestEngine(t, cfg, mgo)
	token, _ := login(t, h, "admin", "settings-pass-1")

	// 保存 generation 与 agent 配置进库
	put := map[string]interface{}{
		"profiles": []map[string]interface{}{
			{"name": "vlm-caption", "type": config.ProviderTypeCaption, "baseURL": "https://from-settings.example.com/v1", "apiKey": "sk-from-settings-7777", "model": "vlm-settings"},
			{"name": "image-gen", "type": config.ProviderTypeGenerate, "baseURL": "https://img.example.com/v1", "apiKey": "sk-generate-secret-5678", "model": "z-image-turbo", "adapter": "dashscope-image"},
		},
		"screening": map[string]interface{}{"profile": "", "aestheticThreshold": 0, "dedupDistance": 0},
	}
	authedJSON(t, h, http.MethodPut, settingsGenerationPath, token, put)
	authedJSON(t, h, http.MethodPut, settingsAgentPath, token, map[string]interface{}{
		"primary":  map[string]interface{}{"baseURL": "https://glm-settings.example.com/v1", "apiKey": "sk-agent-primary-1111", "model": "glm-settings"},
		"fallback": map[string]interface{}{}, "maxToolRounds": 0, "maxRefineSources": 0,
	})

	// 新引擎：同库，yaml 仍是旧值（且把 yaml 端点改成可区分的兜底值）
	cfg2 := newSettingsTestConfig()
	cfg2.Generation.Profiles[0].BaseURL = "https://yaml-fallback.example.com/v1"
	h2 := newAdminTestEngine(t, cfg2, mgo)
	token2, _ := login(t, h2, "admin", "settings-pass-1")

	rec := authedRaw(t, h2, http.MethodGet, settingsGenerationPath, token2, nil)
	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
	gen := decodeData(t, rec)
	profiles, _ := gen["profiles"].([]interface{})
	require.NotEmpty(t, profiles)
	first, _ := profiles[0].(map[string]interface{})
	require.Equal(t, "https://from-settings.example.com/v1", first["baseURL"], "settings 应覆盖 yaml")
	require.Equal(t, "***7777", first["apiKeyMasked"])
	require.Equal(t, "vlm-settings", first["model"])

	agent := authedJSON(t, h2, http.MethodGet, settingsAgentPath, token2, nil)
	primary, _ := agent["primary"].(map[string]interface{})
	require.Equal(t, "https://glm-settings.example.com/v1", primary["baseURL"], "settings 应覆盖 yaml")
	require.Equal(t, "glm-settings", primary["model"])

	// 运行中组件：启动叠加后快照即库内值（yaml 同名字段被覆盖）
	genSnap := cfg2.GenerationSnapshot()
	p, err := genSnap.Profile("vlm-caption", config.ProviderTypeCaption)
	require.NoError(t, err)
	require.Equal(t, "https://from-settings.example.com/v1", p.BaseURL)
	require.Equal(t, "sk-from-settings-7777", p.APIKey)
	agSnap := cfg2.AgentSnapshot()
	require.Equal(t, "glm-settings", agSnap.Primary.Model)
}

// TestPutGenerationSettingsValidation PUT 形状校验：类型非法、profile 重名、
// 初筛引用非 score profile 一律 400（InvalidArgument），不落库不生效。
func TestPutGenerationSettingsValidation(t *testing.T) {
	mgo := startMongo(t)
	cfg := newSettingsTestConfig()
	h := newAdminTestEngine(t, cfg, mgo)
	token, _ := login(t, h, "admin", "settings-pass-1")

	cases := []struct {
		name string
		put  map[string]interface{}
	}{
		{"未知 profile 类型", map[string]interface{}{
			"profiles": []map[string]interface{}{
				{"name": "p1", "type": "translate", "baseURL": "https://x.example.com", "apiKey": "sk-x-1234", "model": "m"},
			},
			"screening": map[string]interface{}{},
		}},
		{"profile 重名", map[string]interface{}{
			"profiles": []map[string]interface{}{
				{"name": "dup", "type": config.ProviderTypeCaption, "baseURL": "https://x.example.com", "apiKey": "sk-x-1234", "model": "m"},
				{"name": "dup", "type": config.ProviderTypeGenerate, "baseURL": "https://x.example.com", "apiKey": "sk-y-5678", "model": "m"},
			},
			"screening": map[string]interface{}{},
		}},
		{"profile 名为空", map[string]interface{}{
			"profiles": []map[string]interface{}{
				{"name": "", "type": config.ProviderTypeCaption, "baseURL": "https://x.example.com", "apiKey": "sk-x-1234", "model": "m"},
			},
			"screening": map[string]interface{}{},
		}},
		{"初筛引用 caption 类 profile", map[string]interface{}{
			"profiles": []map[string]interface{}{
				{"name": "cap", "type": config.ProviderTypeCaption, "baseURL": "https://x.example.com", "apiKey": "sk-x-1234", "model": "m"},
			},
			"screening": map[string]interface{}{"profile": "cap", "aestheticThreshold": 5, "dedupDistance": 8},
		}},
		{"初筛引用不存在的 profile", map[string]interface{}{
			"profiles": []map[string]interface{}{
				{"name": "cap", "type": config.ProviderTypeCaption, "baseURL": "https://x.example.com", "apiKey": "sk-x-1234", "model": "m"},
			},
			"screening": map[string]interface{}{"profile": "no-such", "aestheticThreshold": 5, "dedupDistance": 8},
		}},
		{"音频初筛引用非 score 类 profile", map[string]interface{}{
			"profiles": []map[string]interface{}{
				{"name": "img", "type": config.ProviderTypeGenerate, "baseURL": "https://x.example.com", "apiKey": "sk-x-1234", "model": "m"},
			},
			"screening": map[string]interface{}{"profile": "", "audio": map[string]interface{}{"profile": "img"}},
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := authedRaw(t, h, http.MethodPut, settingsGenerationPath, token, tc.put)
			require.Equal(t, http.StatusBadRequest, rec.Code, "body: %s", rec.Body.String())

			// 校验失败不得落库、不得改动运行中配置
			gen := cfg.GenerationSnapshot()
			require.Len(t, gen.Profiles, 2, "运行中配置不得被非法请求改动")
			coll, err := mgo.GetCollection("toresa_test", mdb.SettingsCollection)
			require.NoError(t, err)
			count, err := coll.CountDocuments(ctxBackground(), bson.D{{Key: "_id", Value: "generation"}})
			require.NoError(t, err)
			require.Equal(t, int64(0), count, "非法请求不得落库")
		})
	}
}

// TestGenerationSettingsScreeningModelRoundTrip 3D 初筛配置（#75）随 settings
// 往返不丢：yaml 引导值 GET 可见、PUT 回写不丢（库内 + 热生效）——settings
// 是 generation 节的整段替换语义，DTO 缺 model 节会把 yaml 配好的 3D 初筛
// 一次 PUT 静默清零。
func TestGenerationSettingsScreeningModelRoundTrip(t *testing.T) {
	mgo := startMongo(t)
	cfg := newSettingsTestConfig()
	cfg.Generation.Screening.Model = config.ModelScreeningConfig{
		Profile:        "vlm-score",
		ScoreThreshold: 6.0,
		MinTriangles:   100,
		MaxTriangles:   500000,
		MaxFileMB:      64,
	}
	h := newAdminTestEngine(t, cfg, mgo)
	token, _ := login(t, h, "admin", "settings-pass-1")

	screeningModel := func(rec *httptest.ResponseRecorder) map[string]interface{} {
		s, _ := decodeData(t, rec)["screening"].(map[string]interface{})
		m, _ := s["model"].(map[string]interface{})
		return m
	}

	// GET（无 settings 文档）：yaml 引导的 model 配置可见
	rec := authedRaw(t, h, http.MethodGet, settingsGenerationPath, token, nil)
	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
	m := screeningModel(rec)
	require.NotNil(t, m, "GET 应携带 screening.model")
	require.Equal(t, "vlm-score", m["profile"])
	require.Equal(t, float64(100), m["minTriangles"])
	require.Equal(t, float64(64), m["maxFileMB"])

	// PUT 带 model 回写：库内与热生效都不丢
	put := map[string]interface{}{
		"profiles": []map[string]interface{}{
			{"name": "vlm-score", "type": config.ProviderTypeScore, "baseURL": "https://score.example.com", "apiKey": "sk-score-secret-9999", "model": "qwen-vl"},
		},
		"screening": map[string]interface{}{
			"model": map[string]interface{}{
				"profile": "vlm-score", "scoreThreshold": 6.0,
				"minTriangles": 100, "maxTriangles": 500000, "maxFileMB": 64,
			},
		},
	}
	data := authedJSON(t, h, http.MethodPut, settingsGenerationPath, token, put)
	require.Equal(t, true, data["applied"])

	rec = authedRaw(t, h, http.MethodGet, settingsGenerationPath, token, nil)
	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
	m = screeningModel(rec)
	require.Equal(t, "vlm-score", m["profile"], "PUT 回写后 GET 不丢 model")
	require.Equal(t, float64(500000), m["maxTriangles"])

	coll, err := mgo.GetCollection("toresa_test", mdb.SettingsCollection)
	require.NoError(t, err)
	var doc mdb.GenerationSettingsDoc
	require.NoError(t, coll.FindOne(ctxBackground(), bson.D{{Key: "_id", Value: "generation"}}).Decode(&doc))
	require.Equal(t, "vlm-score", doc.Screening.Model.Profile, "model 配置落库（重启叠加不丢）")

	// 热生效：运行中配置同步替换
	gen := cfg.GenerationSnapshot()
	require.Equal(t, "vlm-score", gen.Screening.Model.Profile)
	require.Equal(t, 100, gen.Screening.Model.MinTriangles)
}
