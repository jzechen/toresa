/**
 * @Time: 2026/12/11 23:30
 * @Author: jzechen
 * @File: admin_test.go
 * @Software: GoLand toresa
 */

package admin_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/jzechen/toresa/pkg/manager/utils/jwtoken"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"golang.org/x/crypto/bcrypt"
)

// TestAdminLoginFlow 缝隙 A 完整引擎 HTTP JSON 序列：
// 正确凭据 → token + expiresAt；错误密码/未知用户 → 401 JSON；库中密码为 bcrypt 哈希。
func TestAdminLoginFlow(t *testing.T) {
	mgo := startMongo(t)
	cfg := newAdminTestConfig("admin", "s3cret-pass", "test-jwt-secret")
	h := newAdminTestEngine(t, cfg, mgo)

	// 正确凭据：200 + token + expiresAt
	token, expiresAt := login(t, h, "admin", "s3cret-pass")
	require.NotEmpty(t, token)
	exp, err := time.Parse(time.RFC3339, expiresAt)
	require.NoError(t, err, "expiresAt should be RFC3339: %s", expiresAt)
	require.True(t, exp.After(time.Now()), "expiresAt should be in the future: %s", expiresAt)

	// 错误密码：401 JSON（统一响应壳）
	rec := postLogin(t, h, "admin", "wrong-pass")
	require.Equal(t, http.StatusUnauthorized, rec.Code, "body: %s", rec.Body.String())
	require.Contains(t, rec.Body.String(), `"code"`)

	// 未知用户名：同样 401，不泄露账号是否存在
	rec2 := postLogin(t, h, "ghost", "whatever")
	require.Equal(t, http.StatusUnauthorized, rec2.Code, "body: %s", rec2.Body.String())

	// 库中密码为 bcrypt 哈希，无明文
	coll, err := mgo.GetCollection("toresa_test", mdb.SettingsCollection)
	require.NoError(t, err)
	var doc bson.M
	require.NoError(t, coll.FindOne(context.Background(), bson.D{{Key: "_id", Value: "admin"}}).Decode(&doc))
	hash, _ := doc["password_hash"].(string)
	require.NotEmpty(t, hash)
	require.NotContains(t, hash, "s3cret-pass", "password must not be stored in plaintext")
	require.NoError(t, bcrypt.CompareHashAndPassword([]byte(hash), []byte("s3cret-pass")),
		"stored hash should match the bootstrap password")
}

// postLogin 发起一次登录请求，返回原始响应记录。
func postLogin(t *testing.T, h http.Handler, username, password string) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(map[string]string{"username": username, "password": password})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/v1/collector/manager/admin/auth/login", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestAdminJWTProtectedRoute 管理端路由组的 JWT 门禁：
// 无 token / 过期 token / 伪造 token → 401 JSON；登录所得 token → 200。
// 业务端路由不受影响（同引擎仍匿名可达）。
func TestAdminJWTProtectedRoute(t *testing.T) {
	mgo := startMongo(t)
	cfg := newAdminTestConfig("admin", "s3cret-pass", "test-jwt-secret")
	h := newAdminTestEngine(t, cfg, mgo)

	const ping = "/v1/collector/manager/admin/ping"

	// 无 token：401 JSON
	rec := httptest.NewRequest(http.MethodGet, ping, nil)
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, rec)
	require.Equal(t, http.StatusUnauthorized, rec2.Code, "body: %s", rec2.Body.String())
	require.Contains(t, rec2.Body.String(), `"code"`)

	// 过期 token：401
	expired, _, err := jwtoken.Sign([]byte("test-jwt-secret"), "admin", -time.Minute)
	require.NoError(t, err)
	rec3 := doBare(t, h, http.MethodGet, ping, expired)
	require.Equal(t, http.StatusUnauthorized, rec3.Code, "body: %s", rec3.Body.String())

	// 伪造 token（错误密钥签发）：401
	forged, _, err := jwtoken.Sign([]byte("another-secret"), "admin", time.Hour)
	require.NoError(t, err)
	rec4 := doBare(t, h, http.MethodGet, ping, forged)
	require.Equal(t, http.StatusUnauthorized, rec4.Code, "body: %s", rec4.Body.String())

	// 登录所得 token：200 进入受保护端点
	token, _ := login(t, h, "admin", "s3cret-pass")
	authedJSON(t, h, http.MethodGet, ping, token, nil)

	// 业务端路由保持匿名：同引擎无 token 仍可达
	doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/assets", nil)
}

// doBare 携带 Bearer token 发起请求，返回原始响应记录。
func doBare(t *testing.T, h http.Handler, method, path, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}
