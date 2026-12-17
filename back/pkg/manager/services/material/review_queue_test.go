/**
 * @Time: 2026/12/11 21:00
 * @Author: jzechen
 * @File: review_queue_test.go
 * @Software: GoLand toresa
 */

package material_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	managergin "github.com/jzechen/toresa/pkg/manager/server/engine/gin"
	"github.com/jzechen/toresa/pkg/manager/server/engine/gin/middleware"
	"github.com/jzechen/toresa/pkg/manager/services"
	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// 终审队列 JSON 端点（GET /material/review-queue，管理端 JWT 门禁，spec §7.3）。
// 数据来自真实流水线序列：采集 → 改造 → 待审（复用 refineOneSource，缝隙 A）。

const reviewQueueTestSecret = "review-queue-test-secret"

// newAdminRefineTestEngine 在缝隙 A 装配（Mongo + fakeOpenverse + fakeGeneration +
// fakeACEStep + MinIO）之上补管理端配置并初始化 JWT 中间件，供终审队列（JWT
// 端点）测试使用。需向 ace-step 假服务注入故障时（服务不可用等场景），由调用方
// 传入自有 fakeACEStep（可变参数省略时引擎自建一个）。
func newAdminRefineTestEngine(t *testing.T, fakeOV *fakeOpenverse, fakeGen *fakeGeneration, storageCfg config.StorageConfig, fakes ...*fakeACEStep) (http.Handler, mdb.Interface) {
	t.Helper()
	middleware.InitJWT([]byte(reviewQueueTestSecret))
	var ace *fakeACEStep
	if len(fakes) > 0 && fakes[0] != nil {
		ace = fakes[0]
	} else {
		ace = newFakeACEStep(t)
	}
	mgo := startMongo(t)
	cfg := newTestConfig(fakeOV.baseURL())
	cfg.Generation = config.GenerationConfig{
		Profiles: []config.ProviderProfile{
			{Name: "vlm-caption", Type: "caption", BaseURL: fakeGen.server.URL, APIKey: "sk-cap", Model: "qwen-vl"},
			{Name: "omni-caption", Type: "audio-caption", BaseURL: fakeGen.server.URL, APIKey: "sk-omni", Model: "qwen3.8-omni-flash"},
			{Name: "image-gen", Type: "generate", BaseURL: fakeGen.server.URL, APIKey: "sk-gen", Model: "wanx-v1"},
			{Name: "ace-step-local", Type: "generate", BaseURL: ace.server.URL, Model: "ACE-Step-v1-3.5B", Adapter: "ace-step"},
		},
	}
	cfg.Storage = storageCfg
	cfg.Admin = config.AdminConfig{
		Username:  "admin",
		Password:  "review-pass",
		JWTSecret: reviewQueueTestSecret,
		TokenTTL:  time.Hour,
	}
	disableTestRateLimit()
	svc := services.NewHandler(cfg, mgo)
	return managergin.NewGinEngine(svc).CreateHandler(), mgo
}

// reviewQueueLogin 走管理端登录端点换取 JWT。
func reviewQueueLogin(t *testing.T, h http.Handler) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/collector/manager/admin/auth/login",
		strings.NewReader(`{"username":"admin","password":"review-pass"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
	// token 从登录响应中解出
	var envelope struct {
		Code int `json:"code"`
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &envelope))
	require.Equal(t, 0, envelope.Code)
	require.NotEmpty(t, envelope.Data.Token)
	return envelope.Data.Token
}

// TestReviewQueueJSONRequiresAuth 终审属管理端（ADR-0006）：未登录/无效 token
// 访问队列端点一律 401。
func TestReviewQueueJSONRequiresAuth(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, _ := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	// 未携带 Authorization：401
	req := httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/review-queue", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusUnauthorized, rec.Code, "body: %s", rec.Body.String())

	// 无效 token：同样 401
	req = httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/review-queue", nil)
	req.Header.Set("Authorization", "Bearer not-a-jwt")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusUnauthorized, rec.Code, "body: %s", rec.Body.String())
}

// authedQueueGET 携带 Bearer token 请求队列端点，返回 data 字段（断言 200 + code 0）。
func authedQueueGET(t *testing.T, h http.Handler, token, query string) map[string]interface{} {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/review-queue"+query, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())

	var envelope struct {
		Code int         `json:"code"`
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

// queueItemIDs 从队列响应中取出 assetID 列表。
func queueItemIDs(data map[string]interface{}) []string {
	items, _ := data["items"].([]interface{})
	ids := make([]string, 0, len(items))
	for _, it := range items {
		ids = append(ids, it.(map[string]interface{})["assetID"].(string))
	}
	return ids
}

// TestReviewQueueJSONListsPendingWithProvenance 队列端点只返回待审变体，且每条
// 携带 Caption、署名与生成参数对照（数据来自真实流水线：采集 → 改造 → 待审）。
func TestReviewQueueJSONListsPendingWithProvenance(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)
	token := reviewQueueLogin(t, h)

	sourceID, assetIDs := refineOneSource(t, h, mgo, "dog")

	data := authedQueueGET(t, h, token, "?limit=100")
	require.Equal(t, float64(4), data["total"], "total 应为全部待审数")
	items, ok := data["items"].([]interface{})
	require.True(t, ok)
	require.Len(t, items, 4)

	seen := map[string]bool{}
	for _, raw := range items {
		item := raw.(map[string]interface{})
		assetID := item["assetID"].(string)
		seen[assetID] = true
		require.Equal(t, mdb.AssetPendingReview, item["status"], "队列只含待审项")
		require.Equal(t, sourceID, item["sourceID"])
		// Caption 与源素材对照（署名义务信息一并携带）
		require.Equal(t, "A watercolor painting of a golden retriever running in a sunny meadow.", item["caption"])
		require.Equal(t, "by", item["sourceLicense"])
		require.NotEmpty(t, item["sourceCreator"])
		require.NotEmpty(t, item["attribution"])
		require.NotEmpty(t, item["sourceURL"])
		// 生成参数对照
		require.Equal(t, "image-gen", item["profile"])
		require.Equal(t, "wanx-v1", item["model"])
		require.NotZero(t, item["seed"])
		require.NotEmpty(t, item["prompt"])
		require.Contains(t, []interface{}{float64(1), float64(2), float64(3), float64(4)}, item["variantNo"])
	}
	require.Len(t, seen, 4)
	for _, id := range assetIDs {
		require.True(t, seen[id], "四个待审变体都应在队列中")
	}

	// limit 截断：items 取前 limit 条，total 仍是全部待审数
	limited := authedQueueGET(t, h, token, "?limit=2")
	require.Equal(t, float64(4), limited["total"])
	require.Len(t, limited["items"].([]interface{}), 2)
}

// TestReviewQueueAdvancesAfterDecision 覆盖：publish/reject 一键裁决后素材状态
// 正确迁移（上架/淘汰），队列实时前进——已裁决项退出队列，剩余待审项仍在。
func TestReviewQueueAdvancesAfterDecision(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)
	token := reviewQueueLogin(t, h)

	sourceID, assetIDs := refineOneSource(t, h, mgo, "lake")

	// 一键通过：待审 → 上架（裁决端点挂 JWT，票 #39）
	require.Equal(t, http.StatusOK, postDecision(t, h, token, assetIDs[0], "publish", "json"))

	data := authedQueueGET(t, h, token, "")
	require.Equal(t, float64(3), data["total"], "上架后队列前进")
	require.NotContains(t, queueItemIDs(data), assetIDs[0])

	// 一键淘汰：待审 → 淘汰（保留记录，不对外可见）
	require.Equal(t, http.StatusOK, postDecision(t, h, token, assetIDs[1], "reject", "json"))

	data = authedQueueGET(t, h, token, "")
	require.Equal(t, float64(2), data["total"])
	require.NotContains(t, queueItemIDs(data), assetIDs[1])

	// 落库状态迁移核对（变体查询端点视角）
	variants := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+sourceID+"/variants", nil)
	statusOf := map[string]string{}
	for _, a := range variants["assets"].([]interface{}) {
		asset := a.(map[string]interface{})
		statusOf[asset["assetID"].(string)] = asset["status"].(string)
	}
	require.Equal(t, mdb.AssetPublished, statusOf[assetIDs[0]])
	require.Equal(t, mdb.AssetRejected, statusOf[assetIDs[1]])
	require.Equal(t, mdb.AssetPendingReview, statusOf[assetIDs[2]])
	require.Equal(t, mdb.AssetPendingReview, statusOf[assetIDs[3]])

	// 队列剩余项恰为未裁决的两个变体
	require.ElementsMatch(t, []string{assetIDs[2], assetIDs[3]}, queueItemIDs(data))
}
