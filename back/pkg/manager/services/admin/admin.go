/**
 * @Time: 2026/12/11 23:30
 * @Author: jzechen
 * @File: admin.go
 * @Software: GoLand toresa
 */

package admin

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/jzechen/toresa/pkg/manager/utils/errcode"
	"github.com/jzechen/toresa/pkg/manager/utils/jwtoken"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"golang.org/x/crypto/bcrypt"
	"k8s.io/klog/v2"
)

// settingsAdminID settings 集合中管理员账号文档的固定 `_id`
const settingsAdminID = "admin"

// Handler 管理端域服务实现。
type Handler struct {
	conf     *config.CollectorManager
	settings *mongo.Collection // settings 集合（admin 节）
	secret   []byte            // JWT HS256 签名密钥
	ttl      time.Duration     // 会话有效期
}

// NewAdminHandler 构造管理端域服务；集合在构造期一次性取好
// （mdb.GetCollection 每次调用都会 Ping，不在请求路径反复调用），
// 并在首启无账号时从 yaml/env 引导初始化（ADR-0006）。
func NewAdminHandler(cfg *config.CollectorManager, mongo mdb.Interface) *Handler {
	settings, err := mongo.GetCollection(cfg.Mongo.Database, mdb.SettingsCollection)
	if err != nil {
		klog.Fatal(err)
	}

	h := &Handler{
		conf:     cfg,
		settings: settings,
		secret:   []byte(cfg.Admin.JWTSecret),
		ttl:      cfg.Admin.TokenTTL,
	}
	h.bootstrapAdmin()
	h.applyStoredSettings()
	return h
}

// bootstrapAdmin 首启无账号时从 yaml/env 引导初始化管理员账号，密码 bcrypt。
// Password 留空表示不引导（管理端登录关闭，登录一律 401）。
func (h *Handler) bootstrapAdmin() {
	if h.conf.Admin.Password == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	count, err := h.settings.CountDocuments(ctx, bson.D{{Key: "_id", Value: settingsAdminID}})
	if err != nil {
		klog.Fatalf("check admin account failed with %v", err)
	}
	if count > 0 {
		return // 库内已有账号，yaml 引导值不再生效（以库内为准）
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(h.conf.Admin.Password), bcrypt.DefaultCost)
	if err != nil {
		klog.Fatalf("hash admin password failed with %v", err)
	}
	now := time.Now()
	if _, err := h.settings.InsertOne(ctx, mdb.AdminAccount{
		Id_:          settingsAdminID,
		Username:     h.conf.Admin.Username,
		PasswordHash: string(hash),
		CreatedAt:    now,
		UpdatedAt:    now,
	}); err != nil {
		klog.Fatalf("bootstrap admin account failed with %v", err)
	}
	klog.InfoS("admin account bootstrapped from config", "username", h.conf.Admin.Username)
}

// AdminLogin 校验管理员账号密码，成功签发 HS256 JWT。
// 账号不存在与密码错误统一返回 Unauthorized，不泄露账号是否存在。
func (h *Handler) AdminLogin(ctx context.Context, req *dto.AdminLoginReq) (*dto.AdminLoginRsp, error) {
	var account mdb.AdminAccount
	err := h.settings.FindOne(ctx, bson.D{{Key: "_id", Value: settingsAdminID}}).Decode(&account)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, errcode.Unauthorized
	}
	if err != nil {
		return nil, fmt.Errorf("find admin account failed with %w", err)
	}

	if bcrypt.CompareHashAndPassword([]byte(account.PasswordHash), []byte(req.Password)) != nil ||
		account.Username != req.Username {
		return nil, errcode.Unauthorized
	}

	token, expiresAt, err := jwtoken.Sign(h.secret, account.Username, h.ttl)
	if err != nil {
		return nil, fmt.Errorf("sign admin token failed with %w", err)
	}
	klog.V(2).InfoS("admin login succeeded", "username", account.Username)
	return &dto.AdminLoginRsp{Token: token, ExpiresAt: expiresAt}, nil
}

// Ping 受保护路由占位：验证 JWT 中间件链路，T3/T4 的管理端端点挂同一组。
func (h *Handler) Ping(ctx context.Context, req *dto.NullRsp) (*dto.NullRsp, error) {
	return &dto.NullRsp{}, nil
}
