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
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	managergin "github.com/jzechen/toresa/pkg/manager/server/engine/gin"
	"github.com/jzechen/toresa/pkg/manager/services"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/mongodb"
	"go.mongodb.org/mongo-driver/bson"
)

// fakeOpenverse 记录收到的请求，并按 (q, page) 确定性地返回 page_size 条结果。
type fakeOpenverse struct {
	mu       sync.Mutex
	server   *httptest.Server
	failWith int          // >0 时图片搜索返回该状态码，模拟故障
	reqs     []url.Values // 按到达顺序记录的 query
	times    []time.Time  // 按到达顺序记录的请求时间
	authHdrs []string     // 图片搜索请求携带的 Authorization 头
	tokens   []tokenReq   // 换取 token 的请求
}

// failImages 让图片搜索返回指定状态码。
func (f *fakeOpenverse) failImages(status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failWith = status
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
				"url":                 "https://live.staticflickr.com/" + id + ".jpg",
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
	svc := services.NewHandler(cfg, mgo)
	return managergin.NewGinEngine(svc).CreateHandler()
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
	deadline := time.Now().Add(30 * time.Second)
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
