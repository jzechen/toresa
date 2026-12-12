/**
 * @Time: 2026/12/11 23:30
 * @Author: jzechen
 * @File: harness_test.go
 * @Software: GoLand toresa
 */

package admin_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	managergin "github.com/jzechen/toresa/pkg/manager/server/engine/gin"
	"github.com/jzechen/toresa/pkg/manager/server/engine/gin/middleware"
	"github.com/jzechen/toresa/pkg/manager/services"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/mongodb"
)

// startMongo 启动一次性 MongoDB testcontainer，返回 mdb 实现，测试结束自动清理。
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

// newAdminTestEngine 装配完整 gin 引擎（含管理端 JWT 鉴权中间件），供 HTTP API 序列驱动。
func newAdminTestEngine(t *testing.T, cfg *config.CollectorManager, mgo mdb.Interface) http.Handler {
	t.Helper()
	// JWT 中间件通过包级密钥校验 token，与 CORS 白名单同为启动期注入
	middleware.InitJWT([]byte(cfg.Admin.JWTSecret))
	svc := services.NewHandler(cfg, mgo)
	return managergin.NewGinEngine(svc).CreateHandler()
}

// newAdminTestConfig 最小配置：管理员引导账号与 JWT 密钥。
func newAdminTestConfig(username, password, secret string) *config.CollectorManager {
	return &config.CollectorManager{
		Mongo: config.MongoConfig{
			Database:    "toresa_test",
			DialTimeout: 10 * time.Second,
		},
		Admin: config.AdminConfig{
			Username:  username,
			Password:  password,
			JWTSecret: secret,
			TokenTTL:  time.Hour,
		},
	}
}

// doJSON 发起请求并解析统一响应壳，返回 data 字段。
func doJSON(t *testing.T, h http.Handler, method, path string, body interface{}) map[string]interface{} {
	t.Helper()
	return doRequest(t, h, method, path, "", body, http.StatusOK)
}

// authedJSON 携带 Bearer token 的请求：缝隙 A 的 JWT 注入工具，
// 后续管理端票（settings / review-queue）复用。
func authedJSON(t *testing.T, h http.Handler, method, path, token string, body interface{}) map[string]interface{} {
	t.Helper()
	return doRequest(t, h, method, path, token, body, http.StatusOK)
}

// login 以指定凭据走登录端点换取 token，失败即终止测试。
// 返回 token 与过期时间字符串（RFC3339）。
func login(t *testing.T, h http.Handler, username, password string) (string, string) {
	t.Helper()
	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/admin/auth/login", map[string]string{
		"username": username,
		"password": password,
	})
	token, ok := data["token"].(string)
	require.True(t, ok, "token should be string, got: %v", data)
	expiresAt, ok := data["expiresAt"].(string)
	require.True(t, ok, "expiresAt should be string, got: %v", data)
	return token, expiresAt
}

// doRequest 发起请求，断言期望的 HTTP 状态码与 code==0 响应壳，返回 data 字段。
func doRequest(t *testing.T, h http.Handler, method, path, token string, body interface{}, wantCode int) map[string]interface{} {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, wantCode, rec.Code, "body: %s", rec.Body.String())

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
