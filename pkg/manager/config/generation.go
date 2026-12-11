/**
 * @Time: 2026/12/11 15:00
 * @Author: jzechen
 * @File: generation.go
 * @Software: GoLand toresa
 */

package config

import "fmt"

// Provider Profile 类型（ADR-0002：OpenAI 兼容协议主干；score 类型由初筛票扩展）
const (
	ProviderTypeCaption  = "caption"  // 视觉理解：源素材特征描述
	ProviderTypeGenerate = "generate" // 图片生成：变体产出
)

// ProviderProfile 生成配置（Provider Profile）：指向某个生成服务的连接配置
// （地址、密钥、模型），任务按 profile 名引用，可随时切换服务而不改代码。
type ProviderProfile struct {
	// Name profile 名，任务按此引用，需唯一
	Name string `yaml:"name"`
	// Type 服务类型：caption / generate
	Type string `yaml:"type"`
	// BaseURL OpenAI 兼容协议根地址
	BaseURL string `yaml:"baseURL"`
	// APIKey 服务密钥
	APIKey string `yaml:"apiKey"`
	// Model 模型名
	Model string `yaml:"model"`
}

// GenerationConfig 生成配置段：多个 Provider Profile 的集合。
type GenerationConfig struct {
	Profiles []ProviderProfile `yaml:"profiles"`
}

// Profile 按 profile 名与期望类型查找配置；名字不存在或类型不匹配均为配置错误。
func (g *GenerationConfig) Profile(name, typ string) (*ProviderProfile, error) {
	for i := range g.Profiles {
		p := &g.Profiles[i]
		if p.Name == name {
			if p.Type != typ {
				return nil, fmt.Errorf("provider profile %q is type %q, want %q", name, p.Type, typ)
			}
			return p, nil
		}
	}
	return nil, fmt.Errorf("provider profile %q (type %s) not configured", name, typ)
}
