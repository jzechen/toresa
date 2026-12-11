/**
 * @Time: 2026/12/11 20:00
 * @Author: jzechen
 * @File: screening_test.go
 * @Software: GoLand toresa
 */

package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jzechen/toresa/cmd/manager/cmd/options"
	"github.com/stretchr/testify/require"
)

// TestBuildConfigScreening 配置文件可定义 score 类 Provider Profile 与美学阈值
// （初筛：变体进入待审前自动评分，低于阈值淘汰；感知指纹判重距离可配）。
func TestBuildConfigScreening(t *testing.T) {
	yaml := `
generation:
  profiles:
    - name: "aesthetic"
      type: "score"
      baseURL: "https://fake.score/v1"
      apiKey: "sk-score"
      model: "aesthetic-predictor"
  screening:
    profile: "aesthetic"
    aestheticThreshold: 5.5
    dedupDistance: 8
`
	dir := t.TempDir()
	file := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(file, []byte(yaml), 0o600))

	cfg, _, err := BuildConfig(&options.CollectorManagerOptions{CfgFile: file})
	require.NoError(t, err)
	require.Len(t, cfg.Generation.Profiles, 1)

	score := cfg.Generation.Profiles[0]
	require.Equal(t, "aesthetic", score.Name)
	require.Equal(t, ProviderTypeScore, score.Type)
	require.Equal(t, "https://fake.score/v1", score.BaseURL)
	require.Equal(t, "sk-score", score.APIKey)
	require.Equal(t, "aesthetic-predictor", score.Model)

	require.Equal(t, "aesthetic", cfg.Generation.Screening.Profile)
	require.Equal(t, 5.5, cfg.Generation.Screening.AestheticThreshold)
	require.Equal(t, 8, cfg.Generation.Screening.DedupDistance)

	// score 类 profile 按类型取用，类型不匹配视为配置错误
	p, err := cfg.Generation.Profile("aesthetic", ProviderTypeScore)
	require.NoError(t, err)
	require.Equal(t, "aesthetic-predictor", p.Model)
	_, err = cfg.Generation.Profile("aesthetic", ProviderTypeGenerate)
	require.Error(t, err)
}
