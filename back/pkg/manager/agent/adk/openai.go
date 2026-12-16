package adk

import (
	"context"
	"iter"
	"strings"

	openaiopt "github.com/openai/openai-go/v3/option"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/model/openaimodel"
	"google.golang.org/genai"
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
//
// 空流平价：上游只回 `data: [DONE]`、无任何 chunk 时，原 loop 层返回空文本
// 而非报错；openaimodel 对无 choices 的快照报「no choices」错误，此处吸收为
// 零内容的完成回合（与原 loop「空流与手写版行为平价」语义一致）。
//
// 关闭 openai-go 内建重试（默认 2 次）：单端点内不重试，故障语义由主备切换
// 承担（语义照搬原 loop 层；重试会放大 429/超时的恢复等待且改变切换语义）。
func NewOpenAIModel(ep OpenAIEndpoint) (model.LLM, error) {
	m, err := openaimodel.NewModel(context.Background(), ep.Model, &openaimodel.ClientConfig{
		APIKey:  ep.APIKey,
		BaseURL: ep.BaseURL,
		API:     openaimodel.APIChatCompletions,
		Options: []openaiopt.RequestOption{openaiopt.WithMaxRetries(0)},
	})
	if err != nil {
		return nil, err
	}
	return emptyStreamTolerant{m}, nil
}

// errNoChoicesText openaimodel 空流快照的错误特征（internal 包哨兵不可引用，
// 按错误文本识别；该文本来自固定哨兵 ErrNoChoices，非端点可控）。
const errNoChoicesText = "openai: response included no choices"

// emptyStreamTolerant 吸收「无 choices」错误为空回合的模型包装。
// 仅当未产出任何响应时吸收（流中段失败照常上报，交由 Failover 的切换语义）。
type emptyStreamTolerant struct {
	model.LLM
}

func (e emptyStreamTolerant) GenerateContent(ctx context.Context, req *model.LLMRequest, stream bool) iter.Seq2[*model.LLMResponse, error] {
	return func(yield func(*model.LLMResponse, error) bool) {
		emitted := false
		for resp, err := range e.LLM.GenerateContent(ctx, req, stream) {
			if stream && err != nil && !emitted && strings.Contains(err.Error(), errNoChoicesText) {
				// 空流：产出零内容完成回合，不再向下游报错
				yield(&model.LLMResponse{Content: &genai.Content{Role: genai.RoleModel}}, nil)
				return
			}
			emitted = true
			if !yield(resp, err) {
				return
			}
		}
	}
}
