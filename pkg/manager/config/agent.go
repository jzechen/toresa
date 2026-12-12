/**
 * @Time: 2026/12/12 01:20
 * @Author: jzechen
 * @File: agent.go
 * @Software: GoLand toresa
 */

package config

// AgentEndpoint agent 模型端点连接配置（OpenAI 兼容协议，spec §5）。
type AgentEndpoint struct {
	// BaseURL OpenAI 兼容协议根地址
	BaseURL string `yaml:"baseURL"`
	// APIKey 服务密钥
	APIKey string `yaml:"apiKey"`
	// Model 模型名
	Model string `yaml:"model"`
}

// AgentConfig agent 配置段（spec §8）：主备端点请求级自动切换与单轮护栏上限。
type AgentConfig struct {
	// Primary 主控端点；失败（连接拒绝/超时/5xx/429）时本轮改走 Fallback 重试一次
	Primary AgentEndpoint `yaml:"primary"`
	// Fallback 后备端点（如 DashScope 兼容端点 qwen-plus/qwen-flash）
	Fallback AgentEndpoint `yaml:"fallback"`
	// MaxToolRounds 单次请求 tool-call 循环上限，超限强制收尾
	MaxToolRounds int `yaml:"maxToolRounds"`
	// MaxRefineSources 单轮触发改造批的 sourceIDs 上限
	MaxRefineSources int `yaml:"maxRefineSources"`
}
