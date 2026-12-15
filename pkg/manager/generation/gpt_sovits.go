/**
 * @Time: 2026/12/14
 * @Author: jzechen
 * @File: gpt_sovits.go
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

// AdapterNameGPTSoVITS GPT-SoVITS 本地语音克隆 Adapter 名（ADR-0002）。
const AdapterNameGPTSoVITS = "gpt-sovits"

// GPT-SoVITS api_v2（Windows 一键包，9880 端口）的调用形状。本地服务只听
// 127.0.0.1 回环（#62 部署约定），manager 容器内经 host.containers.internal
// 访问宿主机。
const (
	gptsovitsTTSPath = "/tts"
	// gptsovitsMaxAudioSize 产物音频的读取上限：长文本转写可合成数分钟语音，
	// 4 分钟 44.1kHz 16bit 立体声 wav 约 42MB，留出余量做限界读取（评审规则 7）
	gptsovitsMaxAudioSize = 64 << 20
	// gptsovitsLang text_lang/prompt_lang 语言标记。api_v2 的语言集合由
	// tts_config.languages 定义（v2 起含 auto/auto_yue/en/zh/ja/yue/ko 等），
	// "auto" 让服务端自动判别——转写文本与源语音的语言不受 v1 固定；
	// 真机联调若 auto 判别不稳再按素材语种固化
	gptsovitsLang = "auto"
)

// GPTSoVITSAdapter GPT-SoVITS 本地语音克隆（TTS）适配器（ADR-0002，选型依据
// #60：GPT-SoVITS v2Pro/v5，官方一键包 api_v2 HTTP 服务是唯一常驻本地服务）。
//
// api_v2 是 FastAPI 服务（api_v2.py -a 127.0.0.1 -p 9880），/tts 同时提供
// GET（query 参数）与 POST（JSON 体）两种调用形态，本 Adapter 走 POST：
//
//	POST {baseURL}/tts
//	{"text": <转写文本>, "text_lang": "auto",
//	 "ref_audio_path": <服务端参考音频路径>, "prompt_text": <转写文本>,
//	 "prompt_lang": "auto", "media_type": "wav", "seed": <seed>,
//	 "streaming_mode": false}
//
// 成功直接返回音频字节流（HTTP 200，Content-Type audio/{media_type}）；
// 失败返回 400 + JSON {"message": ..., "Exception": ...}。非流式（streaming_mode
// false）一次性返回完整音频，单请求 5 分钟超时兜底（#62）。
//
// 两个关键服务端约束（api_v2.py 源码推导，真机联调待回填
// docs/integrations/gpt-sovits-adapter.md）：
//   - ref_audio_path 必须是 GPT-SoVITS 服务端可读的本地文件路径（官方无音频
//     上传端点，/set_refer_audio 同样按路径加载），所以参考音频由编排层先把
//     源素材落 MinIO 的字节导出到与 GPT-SoVITS 侧 bind mount 的共享目录
//     （profile.RefAudioDir/RefAudioRemote 目录映射，见 config.ProviderProfile），
//     再把服务端路径随请求下发；
//   - 语音克隆的语义是「同源语音 × 同转写文本」（#61 第 3 条）：text 与
//     prompt_text 都下发转写文本——prompt_text 是参考音频的准确转写（克隆
//     音色的条件输入），text 是合成内容（转写文本即克隆输出内容与查重参照）。
type GPTSoVITSAdapter struct {
	profile ProviderProfile
	http    *http.Client
}

var (
	_ Interface      = (*GPTSoVITSAdapter)(nil)
	_ AudioGenerator = (*GPTSoVITSAdapter)(nil)
)

// NewGPTSoVITSAdapter 按 profile 构造 GPT-SoVITS 适配器。
func NewGPTSoVITSAdapter(profile ProviderProfile) *GPTSoVITSAdapter {
	return &GPTSoVITSAdapter{
		profile: profile,
		http:    &http.Client{Timeout: DefaultTimeout},
	}
}

// Caption GPT-SoVITS 只产出克隆语音，不支持特征描述；caption（音频任务为
// 转写）走 OpenAI 兼容主干（另配 audio-caption 类 profile，#80），误配时给出
// 明确错误。
func (a *GPTSoVITSAdapter) Caption(ctx context.Context, req *CaptionRequest) (string, error) {
	return "", fmt.Errorf("gpt-sovits adapter only supports voice cloning, caption requires an OpenAI compatible provider")
}

// GenerateImage GPT-SoVITS 只产出克隆语音，不支持生图；图像变体走 OpenAI
// 兼容主干或 comfyui Adapter，误配时给出明确错误而非产出废文件。
func (a *GPTSoVITSAdapter) GenerateImage(ctx context.Context, req *GenerateRequest) (*GeneratedImage, error) {
	return nil, fmt.Errorf("gpt-sovits adapter only supports voice cloning, image generation requires an OpenAI compatible provider or comfyui")
}

// gptsovitsTTSRequest /tts 请求体：仅覆盖 api_v2 TTS_Request 的克隆链路所需
// 子集，其余采样参数（top_k/top_p/temperature 等）用服务端默认。
type gptsovitsTTSRequest struct {
	Text          string `json:"text"`
	TextLang      string `json:"text_lang"`
	RefAudioPath  string `json:"ref_audio_path"`
	PromptText    string `json:"prompt_text"`
	PromptLang    string `json:"prompt_lang"`
	MediaType     string `json:"media_type"`
	Seed          int64  `json:"seed"`
	StreamingMode bool   `json:"streaming_mode"`
}

// gptsovitsErrorResponse /tts 失败响应：HTTP 400 + {"message", "Exception"}。
type gptsovitsErrorResponse struct {
	Message   string `json:"message"`
	Exception string `json:"Exception"`
}

// GenerateAudio 实现见类型注释：POST /tts 一次拿到完整音频字节。
func (a *GPTSoVITSAdapter) GenerateAudio(ctx context.Context, req *GenerateAudioRequest) (*GeneratedAudio, error) {
	if strings.TrimSpace(req.Prompt) == "" {
		return nil, fmt.Errorf("voice cloning requires the transcription text (prompt)")
	}
	if req.RefAudioPath == "" {
		return nil, fmt.Errorf("voice cloning requires RefAudioPath (server-side reference audio path; check the profile refAudioDir/refAudioRemote mapping)")
	}
	mediaType := strings.ToLower(strings.TrimSpace(req.Format))
	switch mediaType {
	case "":
		mediaType = "wav"
	case "wav", "ogg", "aac": // api_v2 media_type 合法集（raw 为无容器 PCM，不入库）
	default:
		return nil, fmt.Errorf("gpt-sovits media_type %q is not supported (wav/ogg/aac)", mediaType)
	}

	body := gptsovitsTTSRequest{
		Text:          req.Prompt,
		TextLang:      gptsovitsLang,
		RefAudioPath:  req.RefAudioPath,
		PromptText:    req.Prompt, // 同转写文本：prompt_text = 参考音频的准确转写
		PromptLang:    gptsovitsLang,
		MediaType:     mediaType,
		Seed:          req.Seed, // >=0 服务端固定种子（变体可复现，ADR-0003）
		StreamingMode: false,    // 非流式：一次性返回完整音频
	}
	data, err := a.post(ctx, body)
	if err != nil {
		return nil, err
	}
	return &GeneratedAudio{Data: data, Seed: req.Seed, Format: mediaType}, nil
}

// post 发送 /tts JSON 请求并返回音频字节：2xx 响应体即音频流；非 2xx 解析
// {"message","Exception"} 错误结构带回（连接拒绝即时失败语义，#62）。
func (a *GPTSoVITSAdapter) post(ctx context.Context, body gptsovitsTTSRequest) ([]byte, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("marshal request failed with %w", err)
	}
	url := a.profile.BaseURL + gptsovitsTTSPath
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")

	klog.V(4).InfoS("gpt-sovits adapter request", "url", url, "model", a.profile.Model)
	rsp, err := a.http.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer rsp.Body.Close()

	data, err := readLimitedBody(rsp.Body, gptsovitsMaxAudioSize)
	if err != nil {
		return nil, err
	}
	if rsp.StatusCode < 200 || rsp.StatusCode >= 300 {
		var errRsp gptsovitsErrorResponse
		_ = json.Unmarshal(data, &errRsp)
		msg := errRsp.Message
		if errRsp.Exception != "" {
			msg += ": " + errRsp.Exception
		}
		if msg == "" {
			msg = truncate(string(data), 512)
		}
		return nil, fmt.Errorf("gpt-sovits returned %d: %s", rsp.StatusCode, msg)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("gpt-sovits returned empty audio (profile %q)", a.profile.Name)
	}
	return data, nil
}

// readLimitedBody readLimitedSize 的中性命名版本：读 limit+1 字节探测超限，
// 超限报错而不返回截断数据（评审规则 7）。
func readLimitedBody(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("response body exceeds %d bytes limit", limit)
	}
	return data, nil
}
