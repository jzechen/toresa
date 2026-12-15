/**
 * @Time: 2026/12/11
 * @Author: jzechen
 * @File: dashscope_image.go
 * @Software: GoLand toresa
 */

package generation

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"k8s.io/klog/v2"
)

// dashscopeGeneratePath 百炼原生 multimodal-generation 端点路径，
// 相对原生协议根地址（如 https://dashscope.aliyuncs.com）。
const dashscopeGeneratePath = "/api/v1/services/aigc/multimodal-generation/generation"

// maxProviderBodySize provider 响应体与生成图片的读取上限（与源文件代理的
// 20 MiB 同量级）：地址来自配置/服务端返回，对恶意或异常端点不做无界 ReadAll。
const maxProviderBodySize = 20 << 20

// Generator 按 Provider Profile 构造生成客户端的统一入口（ADR-0002）：
// profile 未配 adapter 走 OpenAI 兼容协议主干（Client），配了 adapter 走
// 同名 Adapter。adapter 名未注册时返回错误，调用方在任务触发时即可发现
// 配置问题，而不是等到生成环节才报含糊的协议错误。
func NewGenerator(profile ProviderProfile) (Interface, error) {
	switch profile.Adapter {
	case "":
		return NewClient(profile), nil
	case "dashscope-image":
		return NewDashscopeImageAdapter(profile), nil
	case AdapterNameComfyUI:
		return NewComfyUIAdapter(profile), nil
	case AdapterNameACEStep:
		return NewACEStepAdapter(profile), nil
	case AdapterNameGPTSoVITS:
		return NewGPTSoVITSAdapter(profile), nil
	default:
		return nil, fmt.Errorf("unknown generation adapter %q (profile %q)", profile.Adapter, profile.Name)
	}
}

// DashscopeImageAdapter 百炼生图原生协议适配器（ADR-0002/ADR-0007）。
//
// 百炼的图片生成模型（z-image-turbo 等）没有 OpenAI 兼容的
// /images/generations 端点，走原生 multimodal-generation 的 messages 协议：
// POST {baseURL}/api/v1/services/aigc/multimodal-generation/generation，
// 请求头 Authorization: Bearer <apiKey>，请求体
//
//	{"model": <model>,
//	 "input": {"messages": [{"role": "user", "content": [{"text": <prompt>}]}]},
//	 "parameters": {"seed": <seed>, "size": "<宽>*<高>"}}
//
// 响应从 output.choices[0].message.content 取 image_url（临时 URL，有效期
// 24h），由本 Adapter 下载为图片字节。地址/密钥/模型仍从同一套 profile 读取；
// baseURL 须为原生协议根地址（如 https://dashscope.aliyuncs.com），不是
// compatible-mode 端点。
type DashscopeImageAdapter struct {
	profile ProviderProfile
	http    *http.Client
}

var _ Interface = (*DashscopeImageAdapter)(nil)

// NewDashscopeImageAdapter 按 profile 构造百炼生图原生协议适配器。
func NewDashscopeImageAdapter(profile ProviderProfile) *DashscopeImageAdapter {
	return &DashscopeImageAdapter{
		profile: profile,
		http:    &http.Client{Timeout: DefaultTimeout},
	}
}

// dashscopeRequest / dashscopeResponse 仅覆盖百炼原生 multimodal-generation
// 协议的最小子集。
type dashscopeRequest struct {
	Model      string          `json:"model"`
	Input      dashscopeInput  `json:"input"`
	Parameters dashscopeParams `json:"parameters,omitempty"`
}

type dashscopeInput struct {
	Messages []dashscopeMessage `json:"messages"`
}

type dashscopeMessage struct {
	Role    string                   `json:"role"`
	Content []map[string]interface{} `json:"content"`
}

type dashscopeParams struct {
	Seed int64  `json:"seed"`
	Size string `json:"size,omitempty"`
}

type dashscopeResponse struct {
	Output struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content []map[string]interface{} `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	} `json:"output"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Caption 百炼生图协议只产出图片，不支持特征描述；caption 走 OpenAI 兼容
// 主干（另配 caption 类 profile），误配时给出明确错误而非含糊失败。
func (a *DashscopeImageAdapter) Caption(ctx context.Context, req *CaptionRequest) (string, error) {
	return "", fmt.Errorf("dashscope-image adapter only supports image generation, caption requires an OpenAI compatible provider")
}

// GenerateImage 实现见类型注释：单条 user 消息携带提示词，seed 随 parameters
// 下发保证产物可复现（ADR-0003）；size 从 OpenAI 的「宽x高」转为百炼原生
// 「宽*高」格式。
func (a *DashscopeImageAdapter) GenerateImage(ctx context.Context, req *GenerateRequest) (*GeneratedImage, error) {
	body := dashscopeRequest{
		Model: a.profile.Model,
		Input: dashscopeInput{
			Messages: []dashscopeMessage{{
				Role: "user",
				Content: []map[string]interface{}{
					{"text": req.Prompt},
				},
			}},
		},
		Parameters: dashscopeParams{Seed: req.Seed, Size: dashscopeSize(req.Size)},
	}

	raw, err := a.post(ctx, body)
	if err != nil {
		return nil, fmt.Errorf("generate image request failed with %w", err)
	}

	var rsp dashscopeResponse
	if err := json.Unmarshal(raw, &rsp); err != nil {
		return nil, fmt.Errorf("decode generate response failed with %w", err)
	}
	imageURL := ""
	if len(rsp.Output.Choices) > 0 {
		for _, part := range rsp.Output.Choices[0].Message.Content {
			if u, ok := part["image_url"].(string); ok && u != "" {
				imageURL = u
				break
			}
		}
	}
	if imageURL == "" {
		return nil, fmt.Errorf("generate response has no image_url (finish_reason %q, code %q, message %q)",
			finishReason(&rsp), rsp.Code, rsp.Message)
	}

	data, err := a.download(ctx, imageURL)
	if err != nil {
		return nil, fmt.Errorf("download generated image failed with %w", err)
	}
	return &GeneratedImage{Data: data, Seed: req.Seed, URL: imageURL}, nil
}

// finishReason 取首个 choice 的结束原因（仅用于错误信息，无 choice 时为空）。
func finishReason(rsp *dashscopeResponse) string {
	if len(rsp.Output.Choices) > 0 {
		return rsp.Output.Choices[0].FinishReason
	}
	return ""
}

// dashscopeSize 把 OpenAI 风格尺寸「1024x1024」转为百炼原生「1024*1024」；
// 空串原样返回（用服务端默认尺寸）。
func dashscopeSize(size string) string {
	return strings.ReplaceAll(size, "x", "*")
}

// post 发送 JSON 请求并返回 2xx 响应体；非 2xx 时把百炼错误结构（code/message）
// 一并带回，报错语义保持清晰。
func (a *DashscopeImageAdapter) post(ctx context.Context, body interface{}) ([]byte, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("marshal request failed with %w", err)
	}

	url := a.profile.BaseURL + dashscopeGeneratePath
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if a.profile.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+a.profile.APIKey)
	}

	klog.V(4).InfoS("generation adapter request", "url", url, "model", a.profile.Model)
	rsp, err := a.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer rsp.Body.Close()

	data, err := readLimited(rsp.Body)
	if err != nil {
		return nil, err
	}
	if rsp.StatusCode < 200 || rsp.StatusCode >= 300 {
		var errRsp dashscopeResponse
		_ = json.Unmarshal(data, &errRsp)
		if errRsp.Code != "" || errRsp.Message != "" {
			return nil, fmt.Errorf("dashscope returned %d %s: %s", rsp.StatusCode, errRsp.Code, errRsp.Message)
		}
		return nil, fmt.Errorf("dashscope returned %d: %s", rsp.StatusCode, truncate(string(data), 512))
	}
	return data, nil
}

// download 拉取百炼返回的临时图片 URL（有效期 24h，即时下载落存储）。
func (a *DashscopeImageAdapter) download(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	rsp, err := a.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer rsp.Body.Close()
	if rsp.StatusCode < 200 || rsp.StatusCode >= 300 {
		return nil, fmt.Errorf("download returned %d", rsp.StatusCode)
	}
	return readLimited(rsp.Body)
}

// readLimited 读取响应体并限制大小上限：读 limit+1 字节探测超限，
// 超限报错而不返回截断数据。
func readLimited(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxProviderBodySize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxProviderBodySize {
		return nil, fmt.Errorf("provider response body exceeds %d bytes limit", maxProviderBodySize)
	}
	return data, nil
}
