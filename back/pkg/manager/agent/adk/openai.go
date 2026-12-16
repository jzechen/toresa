package adk

import (
	"context"

	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/model/openaimodel"
)

// OpenAIEndpoint OpenAI 兼容协议端点（与 config.AgentEndpoint 同构；本包不依赖
// config，避免把领域配置拽进组件）。
type OpenAIEndpoint struct {
	// BaseURL 协议根地址（明文 HTTP 与 HTTPS 均可，见 openai_test.go 验证）
	BaseURL string
	// APIKey 服务密钥
	APIKey string
	// Model 模型名
	Model string
}

// NewOpenAIModel 构造 ADK 内置的 OpenAI 兼容模型（Chat Completions API 面，
// 与现状 agent/loop.go 的请求面一致；Responses API 是 OpenAI 专有形态，第三方
// 兼容端点不实现）。Failover 由装配处组合：NewFailover(NewOpenAIModel(primary), NewOpenAIModel(fallback))。
func NewOpenAIModel(ep OpenAIEndpoint) (model.LLM, error) {
	return openaimodel.NewModel(context.Background(), ep.Model, &openaimodel.ClientConfig{
		APIKey:  ep.APIKey,
		BaseURL: ep.BaseURL,
		API:     openaimodel.APIChatCompletions,
	})
}
