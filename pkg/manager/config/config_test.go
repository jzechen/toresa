/**
 * @Time: 2026/12/11 11:30
 * @Author: jzechen
 * @File: config_test.go
 * @Software: GoLand toresa
 */

package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jzechen/toresa/cmd/manager/cmd/options"
	"github.com/stretchr/testify/require"
)

// TestBuildConfigOpenverse 配置文件可定义 Openverse API key、限速参数与许可范围。
func TestBuildConfigOpenverse(t *testing.T) {
	yaml := `
openverse:
  baseURL: "https://fake.openverse/v1"
  clientID: "cid"
  clientSecret: "csecret"
  pageSize: 10
  requestInterval: 800ms
  licenses:
    - cc0
    - pdm
`
	dir := t.TempDir()
	file := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(file, []byte(yaml), 0o600))

	cfg, _, err := BuildConfig(&options.CollectorManagerOptions{CfgFile: file})
	require.NoError(t, err)
	require.Equal(t, "https://fake.openverse/v1", cfg.Openverse.BaseURL)
	require.Equal(t, "cid", cfg.Openverse.ClientID)
	require.Equal(t, "csecret", cfg.Openverse.ClientSecret)
	require.Equal(t, 10, cfg.Openverse.PageSize)
	require.Equal(t, 800*time.Millisecond, cfg.Openverse.RequestInterval)
	require.Equal(t, []string{"cc0", "pdm"}, cfg.Openverse.Licenses)
}

// TestBuildConfigGeneration 配置文件可定义多个 Provider Profile
// （类型 caption/generate，地址、密钥、模型），任务按 profile 名引用。
func TestBuildConfigGeneration(t *testing.T) {
	yaml := `
generation:
  profiles:
    - name: "vlm-caption"
      type: "caption"
      baseURL: "https://fake.vlm/v1"
      apiKey: "sk-caption"
      model: "qwen-vl-max"
    - name: "image-gen"
      type: "generate"
      baseURL: "https://fake.gen/v1"
      apiKey: "sk-generate"
      model: "wanx-v1"
`
	dir := t.TempDir()
	file := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(file, []byte(yaml), 0o600))

	cfg, _, err := BuildConfig(&options.CollectorManagerOptions{CfgFile: file})
	require.NoError(t, err)
	require.Len(t, cfg.Generation.Profiles, 2)

	caption := cfg.Generation.Profiles[0]
	require.Equal(t, "vlm-caption", caption.Name)
	require.Equal(t, "caption", caption.Type)
	require.Equal(t, "https://fake.vlm/v1", caption.BaseURL)
	require.Equal(t, "sk-caption", caption.APIKey)
	require.Equal(t, "qwen-vl-max", caption.Model)

	generate := cfg.Generation.Profiles[1]
	require.Equal(t, "image-gen", generate.Name)
	require.Equal(t, "generate", generate.Type)
	require.Equal(t, "wanx-v1", generate.Model)
}

// TestGenerationProfileLookup 任务按 profile 名引用生成配置，按类型取用。
func TestGenerationProfileLookup(t *testing.T) {
	cfg := &CollectorManager{Generation: GenerationConfig{
		Profiles: []ProviderProfile{
			{Name: "vlm-caption", Type: ProviderTypeCaption, BaseURL: "https://a/v1", Model: "vlm"},
			{Name: "image-gen", Type: ProviderTypeGenerate, BaseURL: "https://b/v1", Model: "img"},
		},
	}}

	p, err := cfg.Generation.Profile("vlm-caption", ProviderTypeCaption)
	require.NoError(t, err)
	require.Equal(t, "https://a/v1", p.BaseURL)

	// 类型不匹配视为配置错误
	_, err = cfg.Generation.Profile("vlm-caption", ProviderTypeGenerate)
	require.Error(t, err)

	// 未定义的 profile 名
	_, err = cfg.Generation.Profile("no-such", ProviderTypeCaption)
	require.Error(t, err)
}

// TestSetDefaultConfigOpenverse openverse 配置缺省时填充安全默认值。
func TestSetDefaultConfigOpenverse(t *testing.T) {
	cfg := &CollectorManager{}
	cfg.SetDefaultConfig()
	require.Equal(t, "https://api.openverse.org/v1", cfg.Openverse.BaseURL)
	require.Equal(t, 20, cfg.Openverse.PageSize)
	require.Equal(t, 500*time.Millisecond, cfg.Openverse.RequestInterval)
	require.Equal(t, []string{"by", "by-sa", "cc0", "pdm"}, cfg.Openverse.Licenses)
}

// TestBuildConfigLocalOverride 同目录存在 config.local.yaml 时，其同名字段深合并覆盖
// config.yaml（用于本地凭据隔离，*.local.yaml 被 .gitignore 排除）；无 local 文件时不报错。
func TestBuildConfigLocalOverride(t *testing.T) {
	base := `
openverse:
  baseURL: "https://fake.openverse/v1"
  clientID: ""
  clientSecret: ""
  pageSize: 20
  licenses:
    - cc0
`
	dir := t.TempDir()
	file := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(file, []byte(base), 0o600))

	// 无 config.local.yaml：原值生效
	cfg, _, err := BuildConfig(&options.CollectorManagerOptions{CfgFile: file})
	require.NoError(t, err)
	require.Equal(t, "", cfg.Openverse.ClientID)

	// 有 config.local.yaml：凭据字段被覆盖，其余字段保留
	local := `
openverse:
  clientID: "local-cid"
  clientSecret: "local-csecret"
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.local.yaml"), []byte(local), 0o600))
	cfg, _, err = BuildConfig(&options.CollectorManagerOptions{CfgFile: file})
	require.NoError(t, err)
	require.Equal(t, "local-cid", cfg.Openverse.ClientID)
	require.Equal(t, "local-csecret", cfg.Openverse.ClientSecret)
	require.Equal(t, "https://fake.openverse/v1", cfg.Openverse.BaseURL)
	require.Equal(t, 20, cfg.Openverse.PageSize)
	require.Equal(t, []string{"cc0"}, cfg.Openverse.Licenses)
}
