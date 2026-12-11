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

// TestSetDefaultConfigOpenverse openverse 配置缺省时填充安全默认值。
func TestSetDefaultConfigOpenverse(t *testing.T) {
	cfg := &CollectorManager{}
	cfg.SetDefaultConfig()
	require.Equal(t, "https://api.openverse.org/v1", cfg.Openverse.BaseURL)
	require.Equal(t, 20, cfg.Openverse.PageSize)
	require.Equal(t, 500*time.Millisecond, cfg.Openverse.RequestInterval)
	require.Equal(t, []string{"by", "by-sa", "cc0", "pdm"}, cfg.Openverse.Licenses)
}
