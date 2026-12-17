/**
 * @Time: 2026/12/11 15:10
 * @Author: jzechen
 * @File: generation.go
 * @Software: GoLand toresa
 */

package generation

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	openai "github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/openai/openai-go/v4/packages/param"
	"github.com/openai/openai-go/v4/shared"

	"github.com/jzechen/toresa/pkg/manager/config"
	"k8s.io/klog/v2"
)

// ProviderProfile 生成配置（Provider Profile），别名自 config 包。
type ProviderProfile = config.ProviderProfile

// 请求默认值
const (
	DefaultTimeout = 5 * time.Minute
)

// Interface 生成客户端接缝（缝隙 B，ADR-0002：OpenAI 兼容协议主干）。
// 实现按 Provider Profile 构造请求，可被假服务端（httptest）替换。
// 各实现只支持自己的产出形态：不支持的方法返回明确错误（与 Caption 在
// 生图 Adapter 上不可用的既有语义一致），调用方按任务媒体类型选方法。
type Interface interface {
	// Caption 调用视觉理解模型生成源素材的特征描述（Caption）
	Caption(ctx context.Context, req *CaptionRequest) (string, error)
	// GenerateImage 以固定 seed 调用图片生成服务，产出一张变体图片
	GenerateImage(ctx context.Context, req *GenerateRequest) (*GeneratedImage, error)
}

// AudioGenerator 文生音频能力接口（#81）：音频改造任务在触发时按此断言
// generate profile 是否具备产出音频的能力，配生图型 profile 触发即拒。
type AudioGenerator interface {
	// GenerateAudio 以固定 seed 调用音频生成服务，产出一个变体音频
	//（t2a 再生成：Caption 驱动文生音乐/音效；req.SourceAudio 非空时为
	// a2a 变换，见 AudioTransformer）
	GenerateAudio(ctx context.Context, req *GenerateAudioRequest) (*GeneratedAudio, error)
}

// AudioTransformer 音频到音频变换能力接缝（#82）：transform 模式的生成端
// 断言，支持 t2a 但不支持 a2a 的音频生成 profile 不实现它——配置不匹配在
// 触发时即拒（与生图 profile 配音频任务同语义），不静默把 a2a 降级为 t2a
// （把源音频描述当提示词重生成不是变换，#81 触发即拒的同一条纪律）。
type AudioTransformer interface {
	AudioGenerator
	// SupportAudio2Audio 报告本实现是否支持以源音频为底的 a2a 变换
	SupportAudio2Audio() bool
}

// ModelGenerator 图生 3D 能力接口（#75）：3D 改造任务（transform，源为
// image 型素材、无 caption 腿）在触发时按此断言 generate profile 是否具备
// 产出网格模型的能力，配生图/生音频型 profile 触发即拒（#81 触发即拒的
// 同一纪律）。不塞进 Interface：塞进去则所有 adapter「名义支持」，触发侧
// 断言失效（ace-step #81 决策 3）。
type ModelGenerator interface {
	// GenerateModel 以源图驱动 3D 生成服务，产出一个网格模型变体
	//（glTF/glb），快照图（预览帧）随产物一并返回供初筛打分
	GenerateModel(ctx context.Context, req *GenerateModelRequest) (*GeneratedModel, error)
}

// VideoGenerator 文生视频能力接口（#74）：视频改造任务（t2v 再生成）在触发
// 时按此断言 generate profile 是否具备产出视频的能力，配生图型 OpenAI 兼容
// profile 触发即拒。comfyui Adapter 是当前唯一实现（视频/生图同走 ComfyUI
// 单实例，workflow 模板决定实际产物形态，触发侧无法静态区分图文 workflow）。
type VideoGenerator interface {
	// TextToVideo 以固定 seed 调用视频生成服务，产出一个变体视频
	//（t2v 再生成：Caption 驱动文生视频，≤5s 480P 级）
	TextToVideo(ctx context.Context, req *GenerateVideoRequest) (*GeneratedVideo, error)
}

// VideoTransformer 图生视频（i2v）变换能力接缝（#74）：transform 模式的生成
// 端断言（源视频为底 + Caption 驱动变换方向），镜像 AudioTransformer 的
// 「内嵌 + 显式能力声明」模式——仅 t2v 的视频 profile 不实现它，触发即拒。
// 源视频按字节随请求下发（i2v 的首帧在服务端抽取：纯 Go 抽帧不可行下的
// 取舍，Adapter 经 /upload/image 上传源视频、workflow 内 VHS_LoadVideo
// 抽帧，见 docs/integrations/comfyui-adapter.md 真机核对项）。
type VideoTransformer interface {
	VideoGenerator
	// ImageToVideo 以源视频为底的 i2v 变换，产出一个变体视频
	ImageToVideo(ctx context.Context, req *GenerateVideoRequest) (*GeneratedVideo, error)
}

// maxCaptionAudioB64 音频型多模态请求（caption 与初筛评分，#84）的 base64
// 载荷上限：云端 omni 模型对 input_audio 的 base64 编码串要求 < 10MB（本地
// 文件形态），超限在客户端即报错，不让含糊的 provider 4xx 出现在异步任务里。
const maxCaptionAudioB64 = 10 << 20

// MaxCaptionAudioRaw 上述 base64 上限对应的原始音频字节上限（base64 编码
// 膨胀 4/3 倍，向上取整计入余量）：调用方在编码前用原始尺寸预判，如上传
// 链路（#79）的链路消费能力提示、初筛规则层（#84）的载荷上限守卫。
const MaxCaptionAudioRaw = maxCaptionAudioB64 / 4 * 3

// AudioPayloadTooLarge 报告原始音频字节编码为 base64 后是否超过 provider
// 的 input_audio 载荷上限（不实际编码，按 4/3 膨胀估算）。
func AudioPayloadTooLarge(data []byte) bool {
	return base64.StdEncoding.EncodedLen(len(data)) >= maxCaptionAudioB64
}

// maxCaptionVideoB64 视频型多模态请求（caption 与初筛评分，#74）的 base64
// 载荷上限：480P/5s 短片段与采集源视频（源站下载上限量级）覆盖有余；云端
// vl 模型对内嵌视频的真实接受上限按模型卡核对（CODING_STANDARDS 规则 8，
// docs/integrations/comfyui-adapter.md），超限在客户端即报错，不让含糊的
// provider 4xx 出现在异步任务里。
const maxCaptionVideoB64 = 40 << 20

// MaxCaptionVideoRaw 上述 base64 上限对应的原始视频字节上限（语义同
// MaxCaptionAudioRaw）：初筛规则层的载荷上限守卫用。
const MaxCaptionVideoRaw = maxCaptionVideoB64 / 4 * 3

// maxCaptionImageB64 图像型多模态请求（caption，#66）的 base64 载荷上限：
// 云端 vl 模型（DashScope qwen-vl 系模型卡）要求内嵌图片 base64 < 10MB；
// Openverse 采集图（~1024px JPEG，百 KB 级）覆盖有余。超限在客户端即报错，
// 不让含糊的 provider 4xx 出现在异步任务里。
const maxCaptionImageB64 = 10 << 20

// MaxCaptionImageRaw 上述 base64 上限对应的原始图片字节上限（语义同
// MaxCaptionAudioRaw）：调用方在编码前用原始尺寸预判。
const MaxCaptionImageRaw = maxCaptionImageB64 / 4 * 3

// VideoPayloadTooLarge 报告原始视频字节编码为 base64 后是否超过 provider
// 的视频载荷上限（不实际编码，按 4/3 膨胀估算）。
func VideoPayloadTooLarge(data []byte) bool {
	return base64.StdEncoding.EncodedLen(len(data)) >= maxCaptionVideoB64
}

// CaptionRequest 特征描述请求。图像型（ImageData 优先，ImageURL 为外部 URL
// 直传的兼容形态）、音频型（AudioData）与视频型（VideoData，#74）三选一，
// 都给或都不给是调用方错误。
type CaptionRequest struct {
	// ImageURL 源素材原图 URL（源站 CDN）。Openverse/Flickr 类 CDN 以
	// chunked 响应（无 Content-Length）居多，云端多模态模型按 URL 回源拉取
	// 会拒收（DashScope 400 "Missing Content-Length of multimodal url"，
	// #66 真机验收实测）——生产路径应传 ImageData 字节内嵌，URL 形态保留给
	// 可直传的外部场景与既有调用方。
	ImageURL string
	// ImageData 源素材原图字节（#66：图像 caption 与音频/视频同构，不依赖
	// 外部 URL 可达性，随 image_url 以 data URI 内嵌下发）
	ImageData []byte
	// ImageFormat 图像容器格式（jpg/png/webp…，随 data URI 的 MIME 下发）
	ImageFormat string
	// AudioData 音频源素材字节（#80：音频不依赖外部 URL，按 storage_key
	// 从 MinIO 取流后随请求下发）
	AudioData []byte
	// AudioFormat 音频容器格式（wav/mp3/ogg…，随 input_audio 下发）
	AudioFormat string
	// VideoData 视频源素材字节（#74：视频不依赖外部 URL，按 storage_key
	// 从 MinIO 取流后以 data URI 内嵌 video_url 下发）
	VideoData []byte
	// VideoFormat 视频容器格式（mp4/webm…，随 data URI 的 MIME 下发）
	VideoFormat string
	// Prompt 特征描述指令
	Prompt string
}

// GenerateRequest 图片生成请求。
type GenerateRequest struct {
	// Prompt 由 Caption 驱动的生成提示词
	Prompt string
	// Seed 随机种子，保证产物可追溯可复现（ADR-0003）
	Seed int64
	// Size 生成尺寸，如 1024x1024；空则用服务端默认
	Size string
}

// GeneratedImage 生成的图片。
type GeneratedImage struct {
	// Data 图片字节
	Data []byte
	// Seed 本次生成实际使用的种子（响应未回传时等于请求值）
	Seed int64
	// URL 生成服务的临时 URL（b64 响应时为空）
	URL string
}

// GenerateAudioRequest 文生音频请求（#81 t2a 再生成）。
type GenerateAudioRequest struct {
	// Prompt 由 Caption 驱动的生成提示词（音频特征描述）
	Prompt string
	// Seed 随机种子，保证产物可追溯可复现（ADR-0003）
	Seed int64
	// Duration 音频时长（秒）；<=0 用服务端默认/随机
	Duration float64
	// Format 产物容器格式（wav/mp3/ogg/flac）；空用服务端默认。
	// 变体 MinIO key 由请求的 format 决定（确定性，重试覆盖同一对象）
	Format string
	// SourceAudio a2a 变换的源音频字节（#82，按 storage_key 从 MinIO 取流）；
	// 非空时请求为 a2a（remix/repaint），空为 t2a 再生成。仅实现
	// AudioTransformer 的 Adapter 接受，编排层按任务 mode 决定是否携带
	SourceAudio []byte
	// SourceAudioFormat 源音频容器格式（wav/mp3/ogg/flac，随 a2a 上传）
	SourceAudioFormat string
	// RefAudioPath 语音克隆参考音频在推理服务端的路径（#83 GPT-SoVITS：
	// api_v2 的 ref_audio_path 只接受服务端本地文件，无音频上传端点）；
	// t2a 文生音频（ace-step）无此概念，忽略该字段
	RefAudioPath string
}

// GeneratedAudio 生成的音频。
type GeneratedAudio struct {
	// Data 音频字节
	Data []byte
	// Seed 本次生成实际使用的种子（响应未回传时等于请求值）
	Seed int64
	// Format 实际容器格式（扩展名，无点）：Content-Type 与入库存档推导用
	Format string
}

// GenerateModelRequest 图生 3D 请求（#75）：源图是唯一驱动输入（变换直驱，
// 无 caption——GLOSSARY「图生 3D」），seed 保证产物可追溯可复现（ADR-0003）。
type GenerateModelRequest struct {
	// SourceImage 源素材图片字节（image 源素材无 MinIO 对象，实时代理，
	// 由编排层从 SourceURL 现取后传入）
	SourceImage []byte
	// Seed 随机种子，保证产物可追溯可复现（ADR-0003）
	Seed int64
	// SourceID 源素材 ID：上传腿按其推导确定性输入文件名（重试覆盖同一
	// 服务端文件，不产生孤儿，评审规则 5）
	SourceID string
}

// GeneratedModel 生成的网格模型（glTF/glb）。
type GeneratedModel struct {
	// Data 模型文件字节（glb 容器）
	Data []byte
	// Seed 本次生成实际使用的种子（响应未回传时等于请求值）
	Seed int64
	// Format 模型容器格式（扩展名，无点，如 glb）：Content-Type 与入库
	// key 推导用
	Format string
	// Snapshot 快照图字节（生成服务顺带产出的预览帧，PNG/JPG），供 3D 初筛
	// 的 vl 打分输入（Asset.SnapshotKey 仅打分用与备查，#71）；工作流未产出
	// 快照时为空，初筛按「无快照可打分」跳过评分
	Snapshot []byte
}

// GenerateVideoRequest 文生视频/图生视频请求（#74，t2v 再生成与 i2v 变换）。
//
// 时长约束（#71 定稿的「≤5s 480P 级」产物）不由本请求下发：请求形状没有
// 时长参数，≤5s 由 ComfyUI workflow 模板自身保证（模板内的帧数/时长与
// 480P 尺寸是模板职责），调度层初筛的 videoPolicy.MaxDurationMs 仅作事后
// 兜底（超时产物被淘汰，不入待审）。
type GenerateVideoRequest struct {
	// Prompt 由 Caption 驱动的生成提示词（视频特征描述）
	Prompt string
	// Seed 随机种子，保证产物可追溯可复现（ADR-0003）
	Seed int64
	// Size 生成尺寸「宽x高」（如 832x480）；空用视频缺省尺寸（480P 级）
	Size string
	// Format 期望的产物容器格式（mp4/webm）；空用服务端默认。
	// 变体 MinIO key 由产物实际 format 决定（确定性，重试覆盖同一对象）
	Format string
	// SourceVideo i2v 变换的源视频字节（#74，按 storage_key 从 MinIO 取流）；
	// 仅实现 VideoTransformer 的 Adapter 接受（先经 /upload/image 上传为
	// 服务端输入文件，${source} 占位符注入引用名），空为 t2v 再生成
	SourceVideo []byte
	// SourceVideoFormat 源视频容器格式（mp4/webm…，随上传扩展名）
	SourceVideoFormat string
	// SourceID 源素材 ID：i2v 上传腿按其推导确定性输入文件名（重试覆盖
	// 同一服务端文件，不产生孤儿，评审规则 5）
	SourceID string
}

// GeneratedVideo 生成的视频。
type GeneratedVideo struct {
	// Data 视频字节
	Data []byte
	// Seed 本次生成实际使用的种子（响应未回传时等于请求值）
	Seed int64
	// Format 实际容器格式（扩展名，无点）：Content-Type 与入库存档推导用
	Format string
}

// Client OpenAI 兼容协议生成客户端：chat/completions 与 images 请求/响应的
// 协议编码由 openai-go v4（ADR-0008 同款 SDK）承担，本包只保留领域请求到
// SDK 参数的互转与下载腿。
type Client struct {
	profile ProviderProfile
	// client OpenAI 兼容协议客户端（chat/completions、images 腿）
	client openai.Client
	// http 下载腿：生成服务返回的临时图片 URL 为普通 HTTP GET，非 OpenAI 协议
	http *http.Client
}

var _ Interface = (*Client)(nil)

// NewClient 按 profile 构造 OpenAI 兼容客户端。
func NewClient(profile ProviderProfile) *Client {
	opts := []option.RequestOption{
		option.WithBaseURL(profile.BaseURL),
		// 请求级超时（平移自 http.Client.Timeout 语义）：覆盖请求与响应体读取全程
		option.WithRequestTimeout(DefaultTimeout),
		// 关闭 SDK 内建重试（默认 2 次）：手写版无重试，保持故障语义与
		// 异步任务超时形态不变
		option.WithMaxRetries(0),
	}
	// 凭证注入下沉到自定义 Doer（同 agent/loop.go，ADR-0008）：SDK 的凭证
	// 守卫对带凭证请求强制 HTTPS，而本地明文 HTTP 的 OpenAI 兼容端点是既有
	// 用法；守卫仅拦"带凭证"请求，故不走 WithAPIKey，改由 Doer 在守卫下层
	// 注入 Authorization 头，明文 HTTP 与 HTTPS 端点均可直连。
	if profile.APIKey != "" {
		opts = append(opts, option.WithHTTPClient(bearerDoer(profile.APIKey)))
	}
	return &Client{
		profile: profile,
		client:  openai.NewClient(opts...),
		http:    &http.Client{Timeout: DefaultTimeout},
	}
}

// bearerDoer SDK 自定义 Doer：在 SDK 凭证守卫下层为每个请求注入
// `Authorization: Bearer <key>`（见 NewClient 选项处的说明）。实现 SDK 的
// option.HTTPClient 接口（仅需 Do）；SDK 检查凭证时该请求尚未带
// Authorization，守卫不生效。
type bearerDoer string

func (d bearerDoer) Do(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+string(d))
	return http.DefaultClient.Do(req)
}

// Caption 实现见接口注释：user 消息携带 text 内容块加一个媒体内容块——
// 图像型为 image_url（源站 URL），音频型为 input_audio（裸 base64 + 容器
// 格式字段，OpenAI 兼容多模态消息形态；DashScope compatible-mode 真机
// 联调（#66）时需核对其实际接受形态）。
func (c *Client) Caption(ctx context.Context, req *CaptionRequest) (string, error) {
	content, err := c.captionContent(req)
	if err != nil {
		return "", err
	}
	params := openai.ChatCompletionNewParams{
		Model: shared.ChatModel(c.profile.Model),
		Messages: []openai.ChatCompletionMessageParamUnion{{
			OfUser: &openai.ChatCompletionUserMessageParam{
				Content: openai.ChatCompletionUserMessageParamContentUnion{OfArrayOfContentParts: content},
			},
		}},
	}

	klog.V(4).InfoS("generation chat request", "baseURL", c.profile.BaseURL, "model", c.profile.Model)
	rsp, err := c.client.Chat.Completions.New(ctx, params)
	if err != nil {
		return "", fmt.Errorf("caption request failed with %w", providerError(err))
	}
	if len(rsp.Choices) == 0 {
		return "", fmt.Errorf("caption response has no choices")
	}
	return rsp.Choices[0].Message.Content, nil
}

// captionContent 按 CaptionRequest 的媒体形态构造多模态内容块：
// 图像型 text + image_url（ImageData 字节 data URI 内嵌优先，#66——Openverse
// 类源站 CDN 多为 chunked 无 Content-Length，云端模型按 URL 回源会被拒收；
// ImageURL 为兼容形态），音频型 text + input_audio，视频型（#74）text +
// video_url（data URI 内嵌 base64——视频源不依赖外部 URL 可达性，与音频
// input_audio 同一取舍）；三者互斥。
// 注：image_url/video_url 的 data URI 形态以 DashScope qwen-vl 系模型卡为准核对
// （CODING_STANDARDS 规则 8，docs/integrations/comfyui-adapter.md 真机核对项）。
func (c *Client) captionContent(req *CaptionRequest) ([]openai.ChatCompletionContentPartUnionParam, error) {
	hasVideo := len(req.VideoData) > 0
	hasAudio := len(req.AudioData) > 0
	hasImage := req.ImageURL != "" || len(req.ImageData) > 0
	switch {
	case hasVideo && (hasAudio || hasImage), hasAudio && hasImage:
		return nil, fmt.Errorf("caption request accepts either ImageData/ImageURL, AudioData or VideoData, not both")
	case hasImage:
		imageURL := req.ImageURL
		if len(req.ImageData) > 0 {
			part, err := imageContentPart(req.ImageData, req.ImageFormat)
			if err != nil {
				return nil, err
			}
			return []openai.ChatCompletionContentPartUnionParam{
				openai.TextContentPart(req.Prompt),
				part,
			}, nil
		}
		return []openai.ChatCompletionContentPartUnionParam{
			openai.TextContentPart(req.Prompt),
			openai.ImageContentPart(openai.ChatCompletionContentPartImageImageURLParam{URL: imageURL}),
		}, nil
	case hasAudio:
		audio, err := audioContentPart(req.AudioData, req.AudioFormat)
		if err != nil {
			return nil, err
		}
		return []openai.ChatCompletionContentPartUnionParam{
			openai.TextContentPart(req.Prompt),
			audio,
		}, nil
	case hasVideo:
		video, err := videoContentPart(req.VideoData, req.VideoFormat)
		if err != nil {
			return nil, err
		}
		return []openai.ChatCompletionContentPartUnionParam{
			openai.TextContentPart(req.Prompt),
			video,
		}, nil
	default:
		return nil, fmt.Errorf("caption request requires ImageURL, AudioData or VideoData")
	}
}

// audioContentPart 构造 input_audio 内容块：data 字段为 data URI 内嵌
// base64（"data:audio/<fmt>;base64,…"），容器格式同时在单独的 format 字段。
// 真机核对结论（#66，DashScope qwen3.8-omni-flash）：裸 base64（OpenAI
// 规范形态）被拒——400 "The provided URL does not appear to be valid"；
// data URI 形态才被接受。载荷上限 maxCaptionAudioB64 对 caption 与评分
// （#84）同样适用——超限在客户端即报错，不让含糊的 provider 4xx 出现在
// 异步任务里。
func audioContentPart(data []byte, format string) (openai.ChatCompletionContentPartUnionParam, error) {
	b64 := base64.StdEncoding.EncodeToString(data)
	if len(b64) >= maxCaptionAudioB64 {
		return openai.ChatCompletionContentPartUnionParam{}, fmt.Errorf("audio payload exceeds provider limit (base64 %d bytes, limit %d)",
			len(b64), maxCaptionAudioB64)
	}
	mime := format
	if mime == "" {
		mime = "mp3"
	}
	return openai.InputAudioContentPart(openai.ChatCompletionContentPartInputAudioInputAudioParam{
		Data:   "data:audio/" + mime + ";base64," + b64,
		Format: format,
	}), nil
}

// videoContentPart 构造 video_url 内容块（#74）：url 字段为 data URI 内嵌
// base64（云端 vl 模型不依赖 MinIO/源站可达性），容器格式进 MIME 段；缺省
// mp4。载荷上限 maxCaptionVideoB64 对 caption 与评分（#74 初筛）同样适用。
// video_url 是 DashScope vl 系的 provider 扩展内容块（OpenAI 规范外，SDK
// 尚无对应变体）：借 text 变体的 extra fields 逃逸口下发——Omit 掉 text
// 字段、覆盖 type、注入 video_url，线上报文与手写版逐键一致。
func videoContentPart(data []byte, format string) (openai.ChatCompletionContentPartUnionParam, error) {
	b64 := base64.StdEncoding.EncodeToString(data)
	if len(b64) >= maxCaptionVideoB64 {
		return openai.ChatCompletionContentPartUnionParam{}, fmt.Errorf("video payload exceeds provider limit (base64 %d bytes, limit %d)",
			len(b64), maxCaptionVideoB64)
	}
	mime := format
	if mime == "" {
		mime = "mp4"
	}
	part := openai.ChatCompletionContentPartUnionParam{OfText: &openai.ChatCompletionContentPartTextParam{}}
	part.OfText.SetExtraFields(map[string]any{
		"text": param.Omit,
		"type": "video_url",
		"video_url": map[string]string{
			"url": "data:video/" + mime + ";base64," + b64,
		},
	})
	return part, nil
}

// imageContentPart 构造 image_url 内容块（#66）：url 字段为 data URI 内嵌
// base64（与 video_url 同构，云端 vl 模型不依赖源站可达性——Openverse/
// Flickr 类 CDN chunked 无 Content-Length，URL 回源会被拒收），容器格式进
// MIME 段；缺省 jpeg。载荷上限 maxCaptionImageB64 对 caption 与初筛快照
// 评分同样适用；超限在客户端即报错，不让含糊的 provider 4xx 出现在异步任务里。
func imageContentPart(data []byte, format string) (openai.ChatCompletionContentPartUnionParam, error) {
	b64 := base64.StdEncoding.EncodeToString(data)
	if len(b64) >= maxCaptionImageB64 {
		return openai.ChatCompletionContentPartUnionParam{}, fmt.Errorf("image payload exceeds provider limit (base64 %d bytes, limit %d)",
			len(b64), maxCaptionImageB64)
	}
	mime := format
	if mime == "" || mime == "bin" {
		mime = "jpeg"
	}
	part := openai.ChatCompletionContentPartUnionParam{OfText: &openai.ChatCompletionContentPartTextParam{}}
	part.OfText.SetExtraFields(map[string]any{
		"text": param.Omit,
		"type": "image_url",
		"image_url": map[string]string{
			"url": "data:image/" + mime + ";base64," + b64,
		},
	})
	return part, nil
}

// GenerateImage 实现见接口注释：单图请求（n=1），seed 随请求下发。
// seed 为大量 OpenAI 兼容网关（DashScope/SiliconFlow 等）共用的扩展参数，
// 保证产物可复现（ADR-0003），SDK 尚无对应字段，经 extra fields 逃逸下发。
func (c *Client) GenerateImage(ctx context.Context, req *GenerateRequest) (*GeneratedImage, error) {
	params := openai.ImageGenerateParams{
		Model:          openai.ImageModel(c.profile.Model),
		Prompt:         req.Prompt,
		N:              param.NewOpt(int64(1)),
		Size:           openai.ImageGenerateParamsSize(req.Size),
		ResponseFormat: openai.ImageGenerateParamsResponseFormatB64JSON,
	}
	params.SetExtraFields(map[string]any{"seed": req.Seed})

	klog.V(4).InfoS("generation image request", "baseURL", c.profile.BaseURL, "model", c.profile.Model)
	rsp, err := c.client.Images.Generate(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("generate image request failed with %w", providerError(err))
	}
	if len(rsp.Data) == 0 {
		return nil, fmt.Errorf("generate response has no data")
	}

	item := rsp.Data[0]
	img := &GeneratedImage{Seed: req.Seed, URL: item.URL}
	switch {
	case item.B64JSON != "":
		data, err := base64.StdEncoding.DecodeString(item.B64JSON)
		if err != nil {
			return nil, fmt.Errorf("decode b64 image failed with %w", err)
		}
		img.Data = data
	case item.URL != "":
		data, err := c.download(ctx, item.URL)
		if err != nil {
			return nil, fmt.Errorf("download generated image failed with %w", err)
		}
		img.Data = data
	default:
		return nil, fmt.Errorf("generate response item has neither b64_json nor url")
	}
	return img, nil
}

// providerError 把 SDK 错误翻译回既有错误形态：非 2xx 的 API 错误保留
// 状态码与截断后的响应体（异步任务日志可读），其余错误（网络/编码）原样透传。
func providerError(err error) error {
	var apiErr *openai.Error
	if errors.As(err, &apiErr) {
		return fmt.Errorf("provider returned %d: %s", apiErr.StatusCode, truncate(apiErr.RawJSON(), 512))
	}
	return err
}

// download 拉取生成服务返回的临时图片 URL。
func (c *Client) download(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	rsp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer rsp.Body.Close()
	if rsp.StatusCode < 200 || rsp.StatusCode >= 300 {
		return nil, fmt.Errorf("download returned %d", rsp.StatusCode)
	}
	return io.ReadAll(rsp.Body)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
