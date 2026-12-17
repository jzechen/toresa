/**
 * @Time: 2026/12/11 10:00
 * @Author: jzechen
 * @File: material_test.go
 * @Software: GoLand toresa
 */

package material_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	managergin "github.com/jzechen/toresa/pkg/manager/server/engine/gin"
	"github.com/jzechen/toresa/pkg/manager/server/rate"
	"github.com/jzechen/toresa/pkg/manager/services"
	"github.com/jzechen/toresa/pkg/manager/storage"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	miniocontainer "github.com/testcontainers/testcontainers-go/modules/minio"
	"github.com/testcontainers/testcontainers-go/modules/mongodb"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// fakeOpenverse 记录收到的请求，并按 (q, page) 确定性地返回 page_size 条结果。
type fakeOpenverse struct {
	mu           sync.Mutex
	server       *httptest.Server
	failWith     int            // >0 时图片搜索返回该状态码，模拟故障
	failAudio    int            // >0 时音频搜索返回该状态码，模拟故障
	badAudioFile map[string]int // 音频文件名 → 状态码，模拟源站单条文件下载失败
	reqs         []url.Values   // 按到达顺序记录的 query
	times        []time.Time    // 按到达顺序记录的请求时间
	authHdrs     []string       // 搜索请求携带的 Authorization 头
	tokens       []tokenReq     // 换取 token 的请求
}

// failAudioFile 让指定文件名的音频文件下载返回指定状态码（源站故障替身）。
func (f *fakeOpenverse) failAudioFile(name string, status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.badAudioFile == nil {
		f.badAudioFile = make(map[string]int)
	}
	f.badAudioFile[name] = status
}

// failImages 让图片搜索返回指定状态码。
func (f *fakeOpenverse) failImages(status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failWith = status
}

// failAudio 让音频搜索返回指定状态码。
func (f *fakeOpenverse) failAudioWith(status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failAudio = status
}

type tokenReq struct {
	clientID  string
	grantType string
}

func (f *fakeOpenverse) record(q url.Values) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reqs = append(f.reqs, q)
	f.times = append(f.times, time.Now())
}

func (f *fakeOpenverse) recordAuth(auth string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.authHdrs = append(f.authHdrs, auth)
}

func (f *fakeOpenverse) recordToken(tr tokenReq) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tokens = append(f.tokens, tr)
}

func (f *fakeOpenverse) requestCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.reqs)
}

func (f *fakeOpenverse) queryParamAll(key string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, q := range f.reqs {
		out = append(out, q.Get(key))
	}
	return out
}

// requestGaps 返回相邻两次请求的间隔，用于校验限速。
func (f *fakeOpenverse) requestGaps() []time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	var gaps []time.Duration
	for i := 1; i < len(f.times); i++ {
		gaps = append(gaps, f.times[i].Sub(f.times[i-1]))
	}
	return gaps
}

func (f *fakeOpenverse) tokenRequests() []tokenReq {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]tokenReq(nil), f.tokens...)
}

func (f *fakeOpenverse) authorizationHeaders() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.authHdrs...)
}

// baseURL 与官方 BaseURL 形态一致：https://api.openverse.org/v1
func (f *fakeOpenverse) baseURL() string {
	return f.server.URL + "/v1"
}

func newFakeOpenverse(t *testing.T) *fakeOpenverse {
	t.Helper()
	f := &fakeOpenverse{}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/images/", func(w http.ResponseWriter, r *http.Request) {
		if status := func() int {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.failWith
		}(); status > 0 {
			http.Error(w, "injected failure", status)
			return
		}
		q := r.URL.Query()
		f.record(q)
		f.recordAuth(r.Header.Get("Authorization"))

		page, _ := strconv.Atoi(q.Get("page"))
		pageSize, _ := strconv.Atoi(q.Get("page_size"))
		if page <= 0 {
			page = 1
		}
		if pageSize <= 0 {
			pageSize = 20
		}
		keyword := q.Get("q")

		results := make([]map[string]interface{}, 0, pageSize)
		for i := 1; i <= pageSize; i++ {
			id := fmt.Sprintf("%s-p%d-r%d", keyword, page, i)
			results = append(results, map[string]interface{}{
				"id":                  id,
				"title":               "title of " + id,
				"foreign_landing_url": "https://www.flickr.com/photos/example/" + id,
				"url":                 f.server.URL + "/image-files/" + id + ".jpg",
				"thumbnail":           "https://api.openverse.org/v1/images/" + id + "/thumb/",
				"creator":             "creator-" + id,
				"creator_url":         "https://www.flickr.com/photos/creator",
				"license":             "by",
				"license_version":     "4.0",
				"license_url":         "https://creativecommons.org/licenses/by/4.0/",
				"provider":            "flickr",
				"source":              "flickr",
				"attribution":         "\"title of " + id + "\" by creator-" + id + " is licensed under CC BY 4.0",
				"width":               1024,
				"height":              683,
			})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"result_count": 240,
			"page_count":   12,
			"page_size":    pageSize,
			"page":         page,
			"results":      results,
		})
	})
	// 音频搜索（GET /v1/audio/，#63）：与图片端点同构，结果带音频元数据字段
	mux.HandleFunc("/v1/audio/", func(w http.ResponseWriter, r *http.Request) {
		if status := func() int {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.failAudio
		}(); status > 0 {
			http.Error(w, "injected failure", status)
			return
		}
		q := r.URL.Query()
		f.record(q)
		f.recordAuth(r.Header.Get("Authorization"))

		page, _ := strconv.Atoi(q.Get("page"))
		pageSize, _ := strconv.Atoi(q.Get("page_size"))
		if page <= 0 {
			page = 1
		}
		if pageSize <= 0 {
			pageSize = 20
		}
		keyword := q.Get("q")

		results := make([]map[string]interface{}, 0, pageSize)
		for i := 1; i <= pageSize; i++ {
			id := fmt.Sprintf("audio-%s-p%d-r%d", keyword, page, i)
			results = append(results, map[string]interface{}{
				"id":                  id,
				"title":               "audio title of " + id,
				"foreign_landing_url": "https://commons.wikimedia.org/wiki/File:" + id,
				"url":                 f.server.URL + "/audio-files/" + id + ".mp3",
				"thumbnail":           "https://api.openverse.org/v1/audio/" + id + "/thumb/",
				"creator":             "audio-creator-" + id,
				"creator_url":         "https://commons.wikimedia.org/wiki/User:creator",
				"license":             "cc0",
				"license_version":     "1.0",
				"license_url":         "https://creativecommons.org/publicdomain/zero/1.0/",
				"provider":            "wikimedia_audio",
				"source":              "wikimedia_audio",
				"attribution":         "\"audio title of " + id + "\" by audio-creator-" + id + " is marked with CC0 1.0",
				"duration":            183500,
				"bit_rate":            128000,
				"sample_rate":         "44100",
				"filetype":            "mp3",
			})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"result_count": 120,
			"page_count":   12,
			"page_size":    pageSize,
			"page":         page,
			"results":      results,
		})
	})
	// 音频文件本体（源站 CDN 替身）：确定性字节 + audio/mpeg
	mux.HandleFunc("/audio-files/", func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/audio-files/")
		if status := func() int {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.badAudioFile[name]
		}(); status > 0 {
			http.Error(w, "injected file failure", status)
			return
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("fake-mp3-bytes-of-" + name))
	})

	// 图像文件本体（源站 CDN 替身，#66）：图像 caption 已改为取流内嵌
	// （sourceImage 真实拉取源站 URL），假源站必须能服务图像字节
	mux.HandleFunc("/image-files/", func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/image-files/")
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("fake-jpeg-bytes-of-" + name))
	})

	// OAuth2 client credentials 换 token：仅接受 application/x-www-form-urlencoded
	mux.HandleFunc("/v1/auth_tokens/token/", func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "application/x-www-form-urlencoded", r.Header.Get("Content-Type"))
		if err := r.ParseForm(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		f.recordToken(tokenReq{clientID: r.PostForm.Get("client_id"), grantType: r.PostForm.Get("grant_type")})
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"access_token": "test-access-token",
			"token_type":   "Bearer",
			"expires_in":   36000,
			"scope":        "read write groups",
		})
	})

	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

func startMongo(t *testing.T) mdb.Interface {
	t.Helper()
	ctx := context.Background()
	container, err := mongodb.RunContainer(ctx, testcontainers.WithImage("mongo:6"))
	if err != nil {
		t.Fatalf("start mongodb testcontainer: %v", err)
	}
	t.Cleanup(func() { _ = container.Terminate(ctx) })

	uri, err := container.ConnectionString(ctx)
	if err != nil {
		t.Fatalf("get mongodb connection string: %v", err)
	}
	mgo, err := mdb.NewMongoDBImpl(ctx, &config.MongoConfig{
		Addr:        uri,
		Database:    "toresa_test",
		DialTimeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatalf("connect mongodb: %v", err)
	}
	t.Cleanup(func() { _ = mgo.Close() })
	return mgo
}

// newTestEngine 装配真实的 gin 引擎 + 素材域服务，供 HTTP API 序列驱动。
func newTestEngine(t *testing.T, cfg *config.CollectorManager, mgo mdb.Interface) http.Handler {
	t.Helper()
	disableTestRateLimit()
	svc := services.NewHandler(cfg, mgo)
	return managergin.NewGinEngine(svc).CreateHandler()
}

// disableTestRateLimit 解除进程级限流共享桶：限流器为全进程单例（默认
// 10/s 突发 100），HTTP 驱动的用例共享同一桶，高频轮询用例累计消耗后
// 会在后续用例上偶发 429（TestRefinementValidation 等基线 flake 的成因，
// #118 新增导出用例后触发更频繁）。测试引擎一律解除限流。
func disableTestRateLimit() {
	rate.InitRateLimiter(&config.ServerConfig{Limit: 100000, Burst: 1000000})
}

func newTestConfig(baseURL string) *config.CollectorManager {
	return &config.CollectorManager{
		Mongo: config.MongoConfig{
			Database:    "toresa_test",
			DialTimeout: 10 * time.Second,
		},
		Openverse: config.OpenverseConfig{
			BaseURL:         baseURL,
			PageSize:        2,
			RequestInterval: time.Millisecond,
			Licenses:        []string{"by", "cc0"},
		},
	}
}

// doJSON 发起请求并解析统一响应壳，返回 data 字段。
func doJSON(t *testing.T, h http.Handler, method, path string, body interface{}) map[string]interface{} {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())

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

// waitTaskDone 轮询任务直到终态，返回终态时的 data。
func waitTaskDone(t *testing.T, h http.Handler, taskID string) map[string]interface{} {
	t.Helper()
	data := waitTaskTerminal(t, h, taskID)
	require.Equal(t, mdb.CollectTaskSucceeded, data["status"], "task should succeed, got: %v", data)
	return data
}

// waitTaskTerminal 轮询任务直到 succeeded 或 failed，返回终态时的 data。
func waitTaskTerminal(t *testing.T, h http.Handler, taskID string) map[string]interface{} {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	for {
		data := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/collections/"+taskID, nil)
		switch data["status"] {
		case mdb.CollectTaskSucceeded, mdb.CollectTaskFailed:
			return data
		}
		if time.Now().After(deadline) {
			t.Fatalf("task %s not done in time, last: %v", taskID, data)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func countSourceMaterials(t *testing.T, mgo mdb.Interface) int64 {
	t.Helper()
	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	n, err := coll.CountDocuments(context.Background(), bson.D{})
	require.NoError(t, err)
	return n
}

// TestCollectTaskFlow 覆盖：创建任务 → 查询进度 → 源素材入库（含来源 URL/许可证/作者）。
func TestCollectTaskFlow(t *testing.T) {
	fake := newFakeOpenverse(t)
	mgo := startMongo(t)
	h := newTestEngine(t, newTestConfig(fake.baseURL()), mgo)

	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/collections", map[string]interface{}{
		"keyword":  "dog",
		"pages":    2,
		"licenses": []string{"by", "cc0"},
	})
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID, "create task should return taskID")

	done := waitTaskDone(t, h, taskID)
	require.Equal(t, float64(2), done["donePages"], "two pages should be done")
	require.Equal(t, float64(2), done["pages"])
	require.Equal(t, float64(4), done["foundCount"], "page_size=2, 2 pages")
	require.Equal(t, float64(4), done["savedCount"])
	require.Equal(t, "dog", done["keyword"])

	// Openverse 请求应带上关键词、许可范围与分页参数
	require.Equal(t, []string{"dog", "dog"}, fake.queryParamAll("q"))
	require.Equal(t, []string{"by,cc0", "by,cc0"}, fake.queryParamAll("license"))

	// 源素材入库：每条含来源 URL、许可证、作者
	require.Equal(t, int64(4), countSourceMaterials(t, mgo))
	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	var stored []mdb.SourceMaterial
	cur, err := coll.Find(context.Background(), bson.D{})
	require.NoError(t, err)
	require.NoError(t, cur.All(context.Background(), &stored))
	require.Len(t, stored, 4)
	for _, s := range stored {
		require.NotEmpty(t, s.SourceURL)
		require.NotEmpty(t, s.License)
		require.NotEmpty(t, s.LicenseURL)
		require.NotEmpty(t, s.Creator)
		require.NotEmpty(t, s.Attribution)
		require.NotEmpty(t, s.ForeignLandingURL)
		require.Equal(t, "image", s.MediaType)
		require.Equal(t, "collected", s.Status)
		require.Equal(t, taskID, s.TaskID)
	}
}

// TestCollectTaskDedup 重复触发同一采集任务不产生重复源素材（来源 URL 唯一约束）。
func TestCollectTaskDedup(t *testing.T) {
	fake := newFakeOpenverse(t)
	mgo := startMongo(t)
	h := newTestEngine(t, newTestConfig(fake.baseURL()), mgo)

	create := func() string {
		data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/collections", map[string]interface{}{
			"keyword":  "dog",
			"pages":    2,
			"licenses": []string{"by", "cc0"},
		})
		taskID, _ := data["taskID"].(string)
		require.NotEmpty(t, taskID)
		return taskID
	}

	waitTaskDone(t, h, create())
	require.Equal(t, int64(4), countSourceMaterials(t, mgo))

	// 第二次触发同一任务：发现 4 条但全部命中唯一约束，不应新增
	second := waitTaskDone(t, h, create())
	require.Equal(t, float64(4), second["foundCount"])
	require.Equal(t, float64(0), second["savedCount"], "all results should be duplicates")
	require.Equal(t, int64(4), countSourceMaterials(t, mgo), "no duplicated source material should be inserted")
}

// TestCollectTaskRateLimit 采集请求遵循限速配置（相邻请求间隔不低于 requestInterval）。
func TestCollectTaskRateLimit(t *testing.T) {
	fake := newFakeOpenverse(t)
	mgo := startMongo(t)
	cfg := newTestConfig(fake.baseURL())
	cfg.Openverse.RequestInterval = 100 * time.Millisecond
	h := newTestEngine(t, cfg, mgo)

	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/collections", map[string]interface{}{
		"keyword":  "cat",
		"pages":    3,
		"licenses": []string{"cc0"},
	})
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)
	waitTaskDone(t, h, taskID)

	require.Equal(t, 3, fake.requestCount())
	gaps := fake.requestGaps()
	require.Len(t, gaps, 2)
	for i, gap := range gaps {
		require.GreaterOrEqual(t, gap, 95*time.Millisecond,
			"request #%d came sooner than the configured interval", i+1)
	}
}

// TestCollectTaskWithAPIKey 配置 API key 后按 OAuth2 client credentials 换取
// token，并以 Bearer 头访问搜索接口；未配置时保持匿名（无 Authorization 头）。
func TestCollectTaskWithAPIKey(t *testing.T) {
	fake := newFakeOpenverse(t)
	mgo := startMongo(t)
	cfg := newTestConfig(fake.baseURL())
	cfg.Openverse.ClientID = "test-client-id"
	cfg.Openverse.ClientSecret = "test-client-secret"
	h := newTestEngine(t, cfg, mgo)

	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/collections", map[string]interface{}{
		"keyword":  "rain",
		"pages":    1,
		"licenses": []string{"cc0"},
	})
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)
	waitTaskDone(t, h, taskID)

	tokens := fake.tokenRequests()
	require.Len(t, tokens, 1, "token should be fetched once and cached")
	require.Equal(t, "test-client-id", tokens[0].clientID)
	require.Equal(t, "client_credentials", tokens[0].grantType)

	hdrs := fake.authorizationHeaders()
	require.Len(t, hdrs, 1)
	require.Equal(t, "Bearer test-access-token", hdrs[0])
}

// TestAnonymousNoAuthHeader 匿名模式不携带 Authorization 头。
func TestAnonymousNoAuthHeader(t *testing.T) {
	fake := newFakeOpenverse(t)
	mgo := startMongo(t)
	h := newTestEngine(t, newTestConfig(fake.baseURL()), mgo)

	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/collections", map[string]interface{}{
		"keyword":  "cloud",
		"pages":    1,
		"licenses": []string{"cc0"},
	})
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)
	waitTaskDone(t, h, taskID)

	require.Empty(t, fake.tokenRequests(), "anonymous mode should not fetch a token")
	hdrs := fake.authorizationHeaders()
	require.Len(t, hdrs, 1)
	require.Empty(t, hdrs[0])
}

// TestCollectTaskFailure 采集失败时任务记录错误并停留在 failed 状态（可重试）。
func TestCollectTaskFailure(t *testing.T) {
	fake := newFakeOpenverse(t)
	fake.failImages(http.StatusInternalServerError)
	mgo := startMongo(t)
	h := newTestEngine(t, newTestConfig(fake.baseURL()), mgo)

	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/collections", map[string]interface{}{
		"keyword":  "storm",
		"pages":    2,
		"licenses": []string{"cc0"},
	})
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)

	terminal := waitTaskTerminal(t, h, taskID)
	require.Equal(t, mdb.CollectTaskFailed, terminal["status"])
	require.NotEmpty(t, terminal["error"], "failure reason should be recorded")
	require.Equal(t, int64(0), countSourceMaterials(t, mgo))
}

// TestGetUnknownTask 查询不存在的任务返回 404。
func TestGetUnknownTask(t *testing.T) {
	fake := newFakeOpenverse(t)
	mgo := startMongo(t)
	h := newTestEngine(t, newTestConfig(fake.baseURL()), mgo)

	req := httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/collections/no-such-task", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusNotFound, rec.Code)
}

// ---------------------------------------------------------------------------
// 改造（Caption → 再生成）：fake 生成服务端 + testcontainers MinIO

// fakeGeneration 按 OpenAI 兼容协议响应 /chat/completions 与 /images/generations，
// 记录请求供断言；可注入故障。
type fakeGeneration struct {
	mu            sync.Mutex
	server        *httptest.Server
	captionReqs   []map[string]interface{}
	generateReqs  []map[string]interface{}
	failCaption   int    // >0 时 caption 返回该状态码
	failGenerate  int    // >0 时生成返回该状态码
	generateCalls int    // 生成调用计数
	captionText   string // caption 响应文本（可注入，尝试留史测试按尝试改写）
}

func newFakeGeneration(t *testing.T) *fakeGeneration {
	t.Helper()
	f := &fakeGeneration{
		captionText: "A watercolor painting of a golden retriever running in a sunny meadow.",
	}
	mux := http.NewServeMux()

	mux.HandleFunc("/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		if f.captionFailure() > 0 {
			http.Error(w, "injected caption failure", f.captionFailure())
			return
		}
		var body map[string]interface{}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		f.mu.Lock()
		f.captionReqs = append(f.captionReqs, body)
		text := f.captionText
		f.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"choices": []map[string]interface{}{
				{"message": map[string]interface{}{
					"role":    "assistant",
					"content": text,
				}},
			},
		})
	})

	mux.HandleFunc("/images/generations", func(w http.ResponseWriter, r *http.Request) {
		if f.generateFailure() > 0 {
			http.Error(w, "injected generate failure", f.generateFailure())
			return
		}
		var body map[string]interface{}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		f.mu.Lock()
		f.generateReqs = append(f.generateReqs, body)
		f.generateCalls++
		f.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"data": []map[string]interface{}{
				{"b64_json": base64.StdEncoding.EncodeToString(testPNG(t))},
			},
		})
	})

	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

// testPNG 用 png.Encode 生成确定性的 2x2 红色 PNG。
func testPNG(t *testing.T) []byte {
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

func (f *fakeGeneration) captionFailure() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.failCaption
}

func (f *fakeGeneration) generateFailure() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.failGenerate
}

func (f *fakeGeneration) setFailures(captionStatus, generateStatus int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failCaption = captionStatus
	f.failGenerate = generateStatus
}

// setCaptionText 注入 caption 响应文本（尝试留史测试按尝试改写，
// 使两次改造的特征描述可区分）。
func (f *fakeGeneration) setCaptionText(text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.captionText = text
}

func (f *fakeGeneration) captions() []map[string]interface{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]interface{}(nil), f.captionReqs...)
}

func (f *fakeGeneration) generates() []map[string]interface{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]interface{}(nil), f.generateReqs...)
}

func startMinIOStorage(t *testing.T) (*storage.Client, config.StorageConfig) {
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

// collectSomeSources 先跑一次采集任务，返回落库的源素材 ID 列表。
func collectSomeSources(t *testing.T, h http.Handler, mgo mdb.Interface, keyword string, pages int) []string {
	t.Helper()
	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/collections", map[string]interface{}{
		"keyword":  keyword,
		"pages":    pages,
		"licenses": []string{"by", "cc0"},
	})
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)
	waitTaskDone(t, h, taskID)

	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	cur, err := coll.Find(context.Background(), bson.D{{Key: "keyword", Value: keyword}}, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
	require.NoError(t, err)
	var sources []mdb.SourceMaterial
	require.NoError(t, cur.All(context.Background(), &sources))
	require.NotEmpty(t, sources)

	ids := make([]string, 0, len(sources))
	for _, s := range sources {
		ids = append(ids, s.Id_)
	}
	return ids
}

// waitRefinementTerminal 轮询改造任务直到终态。
func waitRefinementTerminal(t *testing.T, h http.Handler, taskID string) map[string]interface{} {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	for {
		data := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/refinements/"+taskID, nil)
		switch data["status"] {
		case mdb.RefineTaskSucceeded, mdb.RefineTaskFailed:
			return data
		}
		if time.Now().After(deadline) {
			t.Fatalf("refine task %s not done in time, last: %v", taskID, data)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// newRefineTestEngine 组装采集+改造完整测试环境。
func newRefineTestEngine(t *testing.T, fakeOV *fakeOpenverse, fakeGen *fakeGeneration, storageCfg config.StorageConfig) (http.Handler, mdb.Interface) {
	t.Helper()
	mgo := startMongo(t)
	cfg := newTestConfig(fakeOV.baseURL())
	cfg.Generation = config.GenerationConfig{
		Profiles: []config.ProviderProfile{
			{Name: "vlm-caption", Type: "caption", BaseURL: fakeGen.server.URL, APIKey: "sk-cap", Model: "qwen-vl"},
			{Name: "image-gen", Type: "generate", BaseURL: fakeGen.server.URL, APIKey: "sk-gen", Model: "wanx-v1"},
			// 未注册的 adapter 名：触发改造时应立即拒绝，不进异步流程
			{Name: "image-gen-bad-adapter", Type: "generate", BaseURL: fakeGen.server.URL, APIKey: "sk-gen", Model: "wanx-v1", Adapter: "no-such-adapter"},
		},
	}
	cfg.Storage = storageCfg
	disableTestRateLimit()
	svc := services.NewHandler(cfg, mgo)
	return managergin.NewGinEngine(svc).CreateHandler(), mgo
}

// TestRefinementFlow 端到端：采集入库 → 触发改造 → Caption 生成 → 变体入库
// （MinIO 文件 + 完整生成参数）→ 源素材进入待审。
func TestRefinementFlow(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	store, storageCfg := startMinIOStorage(t)
	h, mgo := newRefineTestEngine(t, fakeOV, fakeGen, storageCfg)
	ctx := context.Background()

	// 采集：pageSize=2、1 页 → 2 条源素材
	sourceIDs := collectSomeSources(t, h, mgo, "dog", 1)
	require.Len(t, sourceIDs, 2)

	// 触发改造：4 个变体/源素材
	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       sourceIDs,
		"captionProfile":  "vlm-caption",
		"generateProfile": "image-gen",
		"variantCount":    4,
	})
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID, "trigger should return taskID")

	// 等待任务成功
	terminal := waitRefinementTerminal(t, h, taskID)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)
	require.Equal(t, float64(2), terminal["doneCount"])
	require.Equal(t, float64(2), terminal["succeededCount"])
	require.Equal(t, float64(0), terminal["failedCount"])
	require.Equal(t, "vlm-caption", terminal["captionProfile"])
	require.Equal(t, "image-gen", terminal["generateProfile"])

	// Caption 请求应携带源素材原图字节（data URI 内嵌，#66：不依赖源站
	// URL 可达性——chunked 无 Content-Length 的 CDN 会被云端模型拒收）
	captions := fakeGen.captions()
	require.Len(t, captions, 2)
	for _, cap := range captions {
		msgs := cap["messages"].([]interface{})
		content := msgs[0].(map[string]interface{})["content"].([]interface{})
		imageURL := content[1].(map[string]interface{})["image_url"].(map[string]interface{})["url"]
		require.Contains(t, imageURL, "data:image/jpeg;base64,", "caption input should embed the source image bytes")
	}

	// 每条源素材：状态待审、Caption 持久化可查询
	for _, id := range sourceIDs {
		src := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+id, nil)
		require.Equal(t, mdb.SourceMaterialPendingReview, src["status"])
		require.Equal(t, "A watercolor painting of a golden retriever running in a sunny meadow.", src["caption"])
		require.Empty(t, src["refineError"])
	}

	// 变体：4 个/源素材，完整生成参数持久化
	for _, id := range sourceIDs {
		variants := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+id+"/variants", nil)
		assets := variants["assets"].([]interface{})
		require.Len(t, assets, 4)

		seeds := map[float64]bool{}
		for i, a := range assets {
			asset := a.(map[string]interface{})
			require.Equal(t, mdb.AssetPendingReview, asset["status"])
			require.Equal(t, "image-gen", asset["profile"])
			require.Equal(t, "wanx-v1", asset["model"])
			require.Equal(t, "A watercolor painting of a golden retriever running in a sunny meadow.", asset["prompt"])
			seed, ok := asset["seed"].(float64)
			require.True(t, ok, "seed should be persisted")
			require.Greater(t, seed, float64(0))
			require.False(t, seeds[seed], "seeds should differ between variants")
			seeds[seed] = true
			require.Equal(t, fmt.Sprintf("%d", i+1), fmt.Sprintf("%d", int(asset["variantNo"].(float64))))

			// 变体文件真实存在于 MinIO
			key, _ := asset["storageKey"].(string)
			require.NotEmpty(t, key)
			stored, err := store.Get(ctx, key)
			require.NoError(t, err, "object %s should exist", key)
			require.Equal(t, testPNG(t), stored)
		}
	}

	// 生成请求：每条源素材 4 次，seed 随请求下发
	gens := fakeGen.generates()
	require.Len(t, gens, 8)
	for _, g := range gens {
		require.Equal(t, "wanx-v1", g["model"])
		require.Greater(t, g["seed"], float64(0))
	}
}

// TestRefinementFailureAndRetry 改造失败：源素材停留"改造中"并记录错误，
// 可再次触发重试成功。
func TestRefinementFailureAndRetry(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	fakeGen.setFailures(0, http.StatusInternalServerError) // 生成服务故障
	h, mgo := newRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	sourceIDs := collectSomeSources(t, h, mgo, "cat", 1)
	require.Len(t, sourceIDs, 2)

	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       sourceIDs,
		"captionProfile":  "vlm-caption",
		"generateProfile": "image-gen",
		"variantCount":    4,
	})
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)

	terminal := waitRefinementTerminal(t, h, taskID)
	require.Equal(t, mdb.RefineTaskFailed, terminal["status"])
	require.NotEmpty(t, terminal["error"], "failure should be recorded on the task")

	// 源素材停留"改造中"，错误已记录
	src := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+sourceIDs[0], nil)
	require.Equal(t, mdb.SourceMaterialRefining, src["status"])
	require.NotEmpty(t, src["refineError"])

	// 故障恢复后重试：同一源素材再次触发
	fakeGen.setFailures(0, 0)
	retry := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       sourceIDs,
		"captionProfile":  "vlm-caption",
		"generateProfile": "image-gen",
		"variantCount":    4,
	})
	retryTaskID, _ := retry["taskID"].(string)
	require.NotEmpty(t, retryTaskID)

	retryTerminal := waitRefinementTerminal(t, h, retryTaskID)
	require.Equal(t, mdb.RefineTaskSucceeded, retryTerminal["status"], "retry data: %v", retryTerminal)

	// 重试成功后进入待审，变体 4 个
	src = doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+sourceIDs[0], nil)
	require.Equal(t, mdb.SourceMaterialPendingReview, src["status"])
	require.Empty(t, src["refineError"])
	variants := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+sourceIDs[0]+"/variants", nil)
	require.Len(t, variants["assets"].([]interface{}), 4)
}

// TestRefinementCaptionFailure Caption 失败同样停留"改造中"并记录错误。
func TestRefinementCaptionFailure(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	fakeGen.setFailures(http.StatusServiceUnavailable, 0) // 视觉理解服务故障
	h, mgo := newRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	sourceIDs := collectSomeSources(t, h, mgo, "rain", 1)
	require.Len(t, sourceIDs, 2)
	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       sourceIDs,
		"captionProfile":  "vlm-caption",
		"generateProfile": "image-gen",
		"variantCount":    4,
	})
	taskID, _ := data["taskID"].(string)

	terminal := waitRefinementTerminal(t, h, taskID)
	require.Equal(t, mdb.RefineTaskFailed, terminal["status"])

	src := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+sourceIDs[0], nil)
	require.Equal(t, mdb.SourceMaterialRefining, src["status"], "failed source should stay refining")
	require.NotEmpty(t, src["refineError"])
	require.Empty(t, src["caption"], "no caption should be persisted on failure")
}

// TestRefinementTaskRecordedWhenTriggerFails 任务先入库再置状态：全部源素材
// 不可改造导致触发失败时，任务记录已存在且为 failed（不会留下"改造中"的
// 源素材却查不到任务的中间态）。
func TestRefinementTaskRecordedWhenTriggerFails(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	raw, err := json.Marshal(map[string]interface{}{
		"sourceIDs":       []string{"no-such-source"},
		"captionProfile":  "vlm-caption",
		"generateProfile": "image-gen",
		"variantCount":    4,
	})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/v1/collector/manager/material/refinements", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusNotFound, rec.Code)

	// 任务已入库且被置为 failed，错误原因可查
	coll, err := mgo.GetCollection("toresa_test", mdb.RefineTaskCollection)
	require.NoError(t, err)
	var task mdb.RefineTask
	require.NoError(t, coll.FindOne(context.Background(), bson.D{}).Decode(&task))
	require.Equal(t, mdb.RefineTaskFailed, task.Status)
	require.NotEmpty(t, task.Error)
}

// TestRefinementValidation 触发改造的参数校验：
// 未配置的 profile、不存在的源素材均被拒绝。
func TestRefinementValidation(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	trigger := func(body map[string]interface{}) int {
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, "/v1/collector/manager/material/refinements", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}

	sourceIDs := collectSomeSources(t, h, mgo, "tree", 1)

	// 未配置的 caption profile
	code := trigger(map[string]interface{}{
		"sourceIDs":       sourceIDs,
		"captionProfile":  "no-such-profile",
		"generateProfile": "image-gen",
		"variantCount":    4,
	})
	require.Equal(t, http.StatusBadRequest, code)

	// caption profile 被误配为 generate 类型
	code = trigger(map[string]interface{}{
		"sourceIDs":       sourceIDs,
		"captionProfile":  "image-gen",
		"generateProfile": "image-gen",
		"variantCount":    4,
	})
	require.Equal(t, http.StatusBadRequest, code)

	// 不存在的源素材
	code = trigger(map[string]interface{}{
		"sourceIDs":       []string{"no-such-source"},
		"captionProfile":  "vlm-caption",
		"generateProfile": "image-gen",
		"variantCount":    4,
	})
	require.Equal(t, http.StatusNotFound, code)

	// 并发触发（规则 5）：Refining 状态按重试语义放行，连续两次触发都应受理
	doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       sourceIDs,
		"captionProfile":  "vlm-caption",
		"generateProfile": "image-gen",
		"variantCount":    4,
	})
	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       sourceIDs,
		"captionProfile":  "vlm-caption",
		"generateProfile": "image-gen",
		"variantCount":    4,
	})
	taskID, _ := data["taskID"].(string)
	terminal := waitRefinementTerminal(t, h, taskID)
	// 先断言本次改造成功：否则源素材未到待审，下面的 404 断言会误报
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "refinement must succeed before sources become pending_review")

	// 待审源素材可再次改造（票 #115 尝试留史：每次改造是一次新尝试，旧待审
	// 变体届时标 superseded，spec §2.1）
	code = trigger(map[string]interface{}{
		"sourceIDs":       sourceIDs,
		"captionProfile":  "vlm-caption",
		"generateProfile": "image-gen",
		"variantCount":    4,
	})
	require.Equal(t, http.StatusOK, code, "pending_review sources are eligible for another attempt (#115)")

	// generate profile 配了未注册的 adapter 名（ADR-0002）：触发时立即拒绝
	code = trigger(map[string]interface{}{
		"sourceIDs":       sourceIDs,
		"captionProfile":  "vlm-caption",
		"generateProfile": "image-gen-bad-adapter",
		"variantCount":    4,
	})
	require.Equal(t, http.StatusBadRequest, code, "unknown generation adapter should be rejected at trigger")
}

// TestListVariantsUnknownSource 查询不存在源素材的变体返回空列表；
// 查询不存在的源素材详情返回 404。
func TestListVariantsUnknownSource(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, _ := newRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	variants := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/no-such/variants", nil)
	require.Empty(t, variants["assets"])

	req := httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/sources/no-such", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusNotFound, rec.Code)
}
