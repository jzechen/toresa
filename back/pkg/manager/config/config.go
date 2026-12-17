/**
 * @Time: 2023/10/20 16:29
 * @Author: jzechen
 * @File: dto.go
 * @Software: GoLand collector
 */

package config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/jzechen/toresa/cmd/manager/cmd/options"
	"github.com/jzechen/toresa/pkg/manager/config/scrape"
	. "github.com/jzechen/toresa/pkg/manager/contants"
	"github.com/jzechen/toresa/pkg/manager/utils"
	"github.com/spf13/viper"
	"k8s.io/klog/v2"
	"os"
	"path"
	"path/filepath"
	"sync"
	"time"
)

type CollectorManager struct {
	OriginConf *viper.Viper
	Server     ServerConfig     `yaml:"server"`
	Mongo      MongoConfig      `yaml:"mongo"`
	Scraper    ScrapeConfig     `yaml:"scraper"`
	Drive      DriveConfig      `yaml:"drive"`
	Openverse  OpenverseConfig  `yaml:"openverse"`
	Sources    SourcesConfig    `yaml:"sources"`
	Generation GenerationConfig `yaml:"generation"`
	Storage    StorageConfig    `yaml:"storage"`
	Admin      AdminConfig      `yaml:"admin"`
	Agent      AgentConfig      `yaml:"agent"`

	// runtimeMu 保护可热更新配置段（Generation 等，见 runtime.go）：
	// settings 集合写后整段替换，读侧取快照
	runtimeMu sync.RWMutex
}

// AdminConfig 管理端管理员（ADR-0006）：单管理员账号密码登录。
// Password 仅作首启引导值——settings 集合无 admin 文档时以 bcrypt 落库，
// 之后以库内账号为准；留空表示不引导（管理端登录关闭）。
// JWTSecret 为 HS256 签名密钥，留空则启动期随机生成（重启后全部会话失效）。
type AdminConfig struct {
	Username  string        `yaml:"username"`
	Password  string        `yaml:"password"`
	JWTSecret string        `yaml:"jwtSecret"`
	TokenTTL  time.Duration `yaml:"tokenTTL"`
}

type ServerConfig struct {
	Addr           string        `yaml:"addr"`
	Port           int           `yaml:"port"`
	Limit          int           `yaml:"limit"`
	Burst          int           `yaml:"burst"`
	RequestTimeout time.Duration `yaml:"requestTimeout"`
	// CORSOrigins 跨域白名单：为空时不启用 CORS（生产同源托管）；
	// 开发期配置 vite dev 来源（如 http://localhost:5173 或端口通配 http://localhost:*）
	CORSOrigins []string `yaml:"corsOrigins"`
	// WebRoot 前端构建产物目录（如 web/dist）：非空时 gin 同进程托管前端并
	// 提供 SPA fallback（深链/刷新不 404，票 #54）；留空 = API-only
	// （开发期前端由 vite dev server 提供）。目录不存在时启动告警并退回 API-only。
	WebRoot string `yaml:"webRoot"`
}

type MongoConfig struct {
	Addr        string        `yaml:"addr"`
	Database    string        `yaml:"database"`
	DialTimeout time.Duration `yaml:"dialTimeout"`
}

type ScrapeConfig struct {
	RuntimePath string                 `yaml:"runtimePath"`
	Sina        scrape.SinaWeiboConfig `yaml:"sina"`
}

type DriveConfig struct {
	Type string `yaml:"type"`
	Path string `yaml:"path"`
	Port int    `yaml:"port"`
}

func BuildConfig(opts *options.CollectorManagerOptions) (*CollectorManager, *viper.Viper, error) {
	conf := viper.New()

	if opts.CfgFile != "" {
		// Use config file from the flag.
		conf.SetConfigFile(opts.CfgFile)
	} else {
		// Find work directory
		var wd string
		wd, err := os.Getwd()
		if err != nil {
			return nil, nil, err
		}
		// Search config in work directory with name "config" (without extension).
		conf.AddConfigPath(wd)
		conf.SetConfigType("yaml")
		conf.SetConfigName("config")
	}
	conf.AutomaticEnv()
	err := conf.ReadInConfig()
	if err != nil {
		return nil, nil, err
	}
	klog.Infoln("Using config file:", conf.ConfigFileUsed())

	// config.local.yaml（被 .gitignore 的 *.local.yaml 规则隔离）可选覆盖 config.yaml
	// 同名字段，用于携带本地凭据（如 Openverse client_id/secret），不进 git。
	if used := conf.ConfigFileUsed(); used != "" {
		localPath := filepath.Join(filepath.Dir(used), "config.local.yaml")
		if _, statErr := os.Stat(localPath); statErr == nil {
			local := viper.New()
			local.SetConfigFile(localPath)
			local.SetConfigType("yaml")
			if readErr := local.ReadInConfig(); readErr != nil {
				return nil, nil, fmt.Errorf("read local config %s: %w", localPath, readErr)
			}
			conf.MergeConfigMap(local.AllSettings())
			klog.Infoln("Merged local config file:", localPath)
		}
	}

	var _config CollectorManager
	err = conf.Unmarshal(&_config)
	if err != nil {
		return nil, nil, err
	}
	if klog.V(4).Enabled() {
		klog.Infoln("Using config: ", &_config)
	}

	return &_config, conf, nil
}

func (conf *CollectorManager) SetDefaultConfig() {
	// server
	if conf.Server.Addr == "" {
		conf.Server.Addr = DefaultServerAddr
	}
	if conf.Server.Port == 0 {
		conf.Server.Port = DefaultServerPort
	}
	if conf.Server.Limit < 0 {
		conf.Server.Limit = 10
	}
	if conf.Server.Burst < conf.Server.Limit {
		conf.Server.Burst = conf.Server.Limit
	}
	if conf.Server.RequestTimeout == 0 {
		conf.Server.RequestTimeout = time.Duration(60) * time.Second
	}

	// openverse
	if conf.Openverse.BaseURL == "" {
		conf.Openverse.BaseURL = DefaultOpenverseBaseURL
	}
	if conf.Openverse.PageSize <= 0 {
		conf.Openverse.PageSize = DefaultOpenversePageSize
	}
	if conf.Openverse.RequestInterval <= 0 {
		conf.Openverse.RequestInterval = DefaultOpenverseRequestInterval
	}
	if len(conf.Openverse.Licenses) == 0 {
		conf.Openverse.Licenses = append(conf.Openverse.Licenses, DefaultOpenverseLicenses...)
	}

	// 视频/3D 采集源（#73）
	if conf.Sources.UserAgent == "" {
		conf.Sources.UserAgent = DefaultSourcesUserAgent
	}
	if conf.Sources.RequestInterval <= 0 {
		conf.Sources.RequestInterval = DefaultSourcesRequestInterval
	}
	if conf.Sources.PageSize <= 0 {
		conf.Sources.PageSize = DefaultSourcesPageSize
	}
	if conf.Sources.MaxDownloadBytes <= 0 {
		conf.Sources.MaxDownloadBytes = DefaultSourcesMaxDownloadBytes
	}
	if conf.Sources.NASABaseURL == "" {
		conf.Sources.NASABaseURL = DefaultNASABaseURL
	}
	if conf.Sources.ArchiveBaseURL == "" {
		conf.Sources.ArchiveBaseURL = DefaultArchiveBaseURL
	}
	if conf.Sources.CommonsBaseURL == "" {
		conf.Sources.CommonsBaseURL = DefaultCommonsBaseURL
	}
	if conf.Sources.PolyHavenBaseURL == "" {
		conf.Sources.PolyHavenBaseURL = DefaultPolyHavenBaseURL
	}

	// drive
	if conf.Drive.Type == "" {
		conf.Drive.Type = DefaultDriveType
	}
	if conf.Drive.Port == 0 {
		conf.Drive.Port = DefaultDrivePort
	}
	if conf.Drive.Path == "" {
		conf.Drive.Path = DefaultDrivePath
	}
	_, err := os.Stat(conf.Drive.Path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		panic(err)
	}
	if errors.Is(err, os.ErrNotExist) {
		conf.Drive.Path = path.Join(utils.ExecPath, conf.Drive.Path)
	}

	// webRoot（票 #54）：先按工作目录解析相对路径，不存在再退回可执行文件目录
	// （与 drive.path 同套路）；最终仍不是有效目录（含 ENOTDIR/EACCES 等异常
	// stat 错误）则告警并退回 API-only——前端托管不可用不应阻塞 manager 启动
	if conf.Server.WebRoot != "" {
		info, statErr := os.Stat(conf.Server.WebRoot)
		if errors.Is(statErr, os.ErrNotExist) {
			conf.Server.WebRoot = path.Join(utils.ExecPath, conf.Server.WebRoot)
			info, statErr = os.Stat(conf.Server.WebRoot)
		}
		if statErr != nil || !info.IsDir() {
			klog.Warningf("server.webRoot %q not usable, serving API only: %v", conf.Server.WebRoot, statErr)
			conf.Server.WebRoot = ""
		}
	}

	// admin（ADR-0006）：jwtSecret 留空则启动期随机生成（会话不跨重启），
	// 随机值在 config 层生成，保证 gin 中间件与服务层取到同一密钥
	if conf.Admin.Username == "" {
		conf.Admin.Username = DefaultAdminUsername
	}
	if conf.Admin.JWTSecret == "" {
		buf := make([]byte, 32)
		if _, err := rand.Read(buf); err != nil {
			klog.Fatalf("generate admin jwt secret failed with %v", err)
		}
		conf.Admin.JWTSecret = hex.EncodeToString(buf)
		klog.InfoS("admin jwtSecret not configured, generated ephemeral secret (sessions will not survive restart)")
	}
	if conf.Admin.TokenTTL <= 0 {
		conf.Admin.TokenTTL = DefaultAdminTokenTTL
	}

	// agent（spec §8）：护栏上限留空取默认；端点连接参数无默认（未配置即 agent 不可用）
	if conf.Agent.MaxToolRounds <= 0 {
		conf.Agent.MaxToolRounds = DefaultAgentMaxToolRounds
	}
	if conf.Agent.MaxRefineSources <= 0 {
		conf.Agent.MaxRefineSources = DefaultAgentMaxRefineSources
	}
}
