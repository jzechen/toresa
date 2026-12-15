/**
 * @Time: 2026/12/14
 * @Author: jzechen
 * @File: ace_step.go
 * @Software: GoLand toresa
 */

package generation

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"time"

	"k8s.io/klog/v2"
)

// AdapterNameACEStep ACE-Step 本地文生音频 Adapter 名（ADR-0002）。
const AdapterNameACEStep = "ace-step"

// ACE-Step Gradio 协议端点与等待参数。本地服务只听 127.0.0.1 回环（#62 部署
// 约定），manager 容器内经 host.containers.internal 访问宿主机。
//
// 端点前缀 /gradio_api：Gradio 5.x 起全部 API 路由挂在该前缀下
// （gradio/route_utils.py API_PREFIX = "/gradio_api"，5.x/6.x 一致）。
const (
	aceStepAPISubmitPath = "/gradio_api/call/" + aceStepAPIName
	// aceStepUploadPath Gradio 文件上传端点（a2a 源音频先上传为服务端临时
	// 文件再以 FileData 引用，与官方 gradio_client 的 LocalFilePath 预处理
	// 同构；multipart 表单字段名 files，响应为服务端路径数组）
	aceStepUploadPath  = "/gradio_api/upload"
	aceStepWaitTimeout = 10 * time.Minute
	// aceStepMaxAudioSize 生成音频的读取上限：4 分钟 44.1kHz 16bit 立体声
	// wav 约 42MB，留出余量；地址来自服务端响应，不做无界 ReadAll（评审规则 7）
	aceStepMaxAudioSize = 64 << 20
	// aceStepRefAudioStrength a2a 变换的参考音频强度（官方默认 0.5）：越高
	// 越保留源结构。ADR-0003 参数可追溯性要求固定值入库，本票不做强度配置
	aceStepRefAudioStrength = 0.5
)

// aceStepAPIName Gradio 端点名。ACE-Step 官方 Gradio（7865）的 text2music
// 提交按钮绑定 `ACEStepPipeline.__call__`（acestep/ui/components.py
// text2music_bnt.click），未显式指定 api_name 时 Gradio 取函数名
// `fn.__name__`（"__call__"）派生端点名（gradio/blocks.py：仅剔除
// string.punctuation 中除 -_ 外的字符，下划线保留），故为 "__call__"。
// Gradio 版本升级若改变派生规则，以 GET /gradio_api/config 的
// named_endpoints 键为准核对（对应 HTTP 端点 /gradio_api/call/__call__）。
const aceStepAPIName = "__call__"

// ACEStepAdapter ACE-Step 本地音频生成适配器（t2a 再生成 + a2a 变换，
// ADR-0002，选型依据 #60/#67）。
//
// ACE-Step 没有 OpenAI 兼容端点，官方服务形态是 Gradio（7865 端口），走其
// simple API 异步队列协议：
//  1. POST {baseURL}/gradio_api/call/{api_name}，请求体 {"data": [24 个组件
//     入参]}，响应返回 {"event_id"}；
//  2. GET {baseURL}/gradio_api/call/{api_name}/{event_id} 为 SSE 事件流，
//     等 event: complete（data 为输出数组）或 event: error（任务执行失败）；
//  3. 输出数组首项是产物音频的 FileData（含 url/path），GET 该 url 下载音频。
//
// a2a 变换（#82）：请求携带 SourceAudio 时先经 POST /gradio_api/upload 上传
// 源音频（官方 gradio_client 对本地文件输入的预处理同构），data[19] 打开
// audio2audio、[21] 以 FileData 引用服务端路径——即 v1 Audio2Audio 工作流
// （remix 语义：源音频为底 + caption 驱动 prompt 变换方向）；v1 Edit Tab 的
// repaint（局部重绘）与 retake（同 prompt 变体）走同一入参族，repaint 需
// 时间掩码参数，本票不实现（ACE-Step 1.5 补测结论见 #82 票评论）。
//
// data 数组形状固定为官方 text2music 的 24 个组件入参（顺序即
// acestep/ui/components.py text2music_bnt.click 的 inputs 列表）：
//
//	[0] format 容器格式（wav/mp3/ogg/flac，请求 Format）
//	[1] audio_duration 时长秒（请求 Duration，<=0 下发 -1 = 官方随机 30~240s；
//	    a2a 变换由编排层下发源音频时长，保留源结构）
//	[2] prompt 生成提示词（Caption 驱动，ADR-0003；a2a 时驱动变换方向）
//	[3] lyrics 歌词：v1 恒空串——caption 驱动的器乐/音效再生成不做歌词，
//	    空歌词 = 纯 prompt 条件（官方 pipeline 对空歌词不做歌词编码）
//	[4]~[23] 采样参数与开关，全部取官方默认值；[9] manual_seeds 下发请求
//	    seed（变体可复现，ADR-0003），[19]~[21] audio2audio 组随请求携带
//	    SourceAudio 打开（t2a 恒关）
type ACEStepAdapter struct {
	profile ProviderProfile
	// submit 提交用客户端（连接拒绝即时失败）；stream 等待 SSE 事件流用
	// 客户端（不带整体 Timeout，等待上限由 waitTimeout 控制——默认 5 分钟
	// 客户端超时会掐断尚未完成的生成长连接）
	submit *http.Client
	stream *http.Client
	// waitTimeout SSE 事件流等待上限（远大于 8GB cpu_offload 单曲生成耗时，
	// 覆盖排队；构造期设默认值，测试可调短）
	waitTimeout time.Duration
}

var _ Interface = (*ACEStepAdapter)(nil)

// NewACEStepAdapter 按 profile 构造 ACE-Step 适配器。
func NewACEStepAdapter(profile ProviderProfile) *ACEStepAdapter {
	return &ACEStepAdapter{
		profile:     profile,
		submit:      &http.Client{Timeout: DefaultTimeout},
		stream:      &http.Client{},
		waitTimeout: aceStepWaitTimeout,
	}
}

// Caption ACE-Step 只产出音频，不支持特征描述；caption 走 OpenAI 兼容主干
// （音频任务另配 audio-caption 类 profile，#80），误配时给出明确错误。
func (a *ACEStepAdapter) Caption(ctx context.Context, req *CaptionRequest) (string, error) {
	return "", fmt.Errorf("ace-step adapter only supports audio generation, caption requires an OpenAI compatible provider")
}

// GenerateImage ACE-Step 只产出音频，不支持生图；图像变体走 OpenAI 兼容主干
// 或 comfyui Adapter，误配时给出明确错误而非产出废文件。
func (a *ACEStepAdapter) GenerateImage(ctx context.Context, req *GenerateRequest) (*GeneratedImage, error) {
	return nil, fmt.Errorf("ace-step adapter only supports audio generation, image generation requires an OpenAI compatible provider or comfyui")
}

// aceStepSubmitResponse POST 提交响应：event_id 供事件流等待。
type aceStepSubmitResponse struct {
	EventID string `json:"event_id"`
}

// SupportAudio2Audio 实现见 AudioTransformer（#82）：ACE-Step v1 的
// Audio2Audio 入参族即 a2a 变换能力。
func (a *ACEStepAdapter) SupportAudio2Audio() bool { return true }

// GenerateAudio 实现见类型注释：提交 t2a/a2a 任务 → 等 SSE 事件流 → 下载
// 音频；a2a 时先上传源音频再以 audio2audio 入参提交。
func (a *ACEStepAdapter) GenerateAudio(ctx context.Context, req *GenerateAudioRequest) (*GeneratedAudio, error) {
	duration := req.Duration
	if duration <= 0 {
		duration = -1 // 官方语义：-1 = 随机时长（30~240s）
	}
	format := strings.ToLower(strings.TrimSpace(req.Format))
	if format == "" {
		format = "wav"
	}

	data := a.generateData(req, format, duration)
	if len(req.SourceAudio) > 0 {
		path, err := a.uploadSource(ctx, req.SourceAudio, req.SourceAudioFormat)
		if err != nil {
			return nil, fmt.Errorf("upload ace-step source audio failed with %w", err)
		}
		data[19] = true // audio2audio_enable：打开 a2a（t2a 恒 false）
		data[21] = map[string]interface{}{
			"path": path,
			"meta": map[string]string{"_type": "gradio.FileData"},
		}
	}

	body := map[string]interface{}{"data": data}
	raw, err := a.post(ctx, aceStepAPISubmitPath, body)
	if err != nil {
		return nil, fmt.Errorf("submit ace-step task failed with %w", err)
	}
	var submitted aceStepSubmitResponse
	if err := json.Unmarshal(raw, &submitted); err != nil {
		return nil, fmt.Errorf("decode ace-step submit response failed with %w", err)
	}
	if submitted.EventID == "" {
		return nil, fmt.Errorf("ace-step submit response has no event_id")
	}

	payload, err := a.waitEvent(ctx, submitted.EventID)
	if err != nil {
		return nil, err
	}

	outputs, err := aceStepOutputs(payload)
	if err != nil {
		return nil, fmt.Errorf("ace-step task %s produced no downloadable audio (profile %q): %w",
			submitted.EventID, a.profile.Name, err)
	}
	audioURL, err := aceStepOutputURL(outputs)
	if err != nil {
		return nil, fmt.Errorf("ace-step task %s produced no downloadable audio (profile %q): %w",
			submitted.EventID, a.profile.Name, err)
	}
	audio, err := a.download(ctx, audioURL)
	if err != nil {
		return nil, fmt.Errorf("download ace-step output failed with %w", err)
	}
	return &GeneratedAudio{Data: audio, Seed: req.Seed, Format: format}, nil
}

// generateData 构造 text2music 的 24 个组件入参（顺序与形状见类型注释）。
func (a *ACEStepAdapter) generateData(req *GenerateAudioRequest, format string, duration float64) []interface{} {
	return []interface{}{
		format,                  // 0 format
		duration,                // 1 audio_duration（请求值，<=0 换 -1 = 官方随机时长）
		req.Prompt,              // 2 prompt（tags/描述）
		"",                      // 3 lyrics：空 = 器乐/音效，无歌词条件
		60,                      // 4 infer_step（官方默认）
		15.0,                    // 5 guidance_scale（官方默认）
		"euler",                 // 6 scheduler_type（官方推荐）
		"apg",                   // 7 cfg_type（官方推荐）
		10.0,                    // 8 omega_scale（官方默认）
		req.Seed,                // 9 manual_seeds（可复现，ADR-0003）
		0.5,                     // 10 guidance_interval（官方默认）
		0.0,                     // 11 guidance_interval_decay（官方默认）
		3.0,                     // 12 min_guidance_scale（官方默认）
		true,                    // 13 use_erg_tag（官方默认）
		false,                   // 14 use_erg_lyric（官方默认）
		true,                    // 15 use_erg_diffusion（官方默认）
		nil,                     // 16 oss_steps（官方默认 None）
		0.0,                     // 17 guidance_scale_text（官方默认）
		0.0,                     // 18 guidance_scale_lyric（官方默认）
		false,                   // 19 audio2audio_enable（a2a 时由 GenerateAudio 置 true）
		aceStepRefAudioStrength, // 20 ref_audio_strength（官方默认）
		nil,                     // 21 ref_audio_input（a2a 时由 GenerateAudio 置 FileData）
		"none",                  // 22 lora_name_or_path（官方默认）
		1.0,                     // 23 lora_weight（官方默认）
	}
}

// waitEvent 等 SSE 事件流直到 complete（返回 data 载荷原文，输出数组解析
// 归调用方）或 error；流断开/超时均报错（已受理任务的执行侧超时，连接拒绝
// 即时失败语义不受影响）。
func (a *ACEStepAdapter) waitEvent(ctx context.Context, eventID string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, a.waitTimeout)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet,
		a.profile.BaseURL+aceStepAPISubmitPath+"/"+url.PathEscape(eventID), nil)
	if err != nil {
		return "", err
	}
	httpReq.Header.Set("Accept", "text/event-stream")
	rsp, err := a.stream.Do(httpReq)
	if err != nil {
		return "", fmt.Errorf("wait ace-step event stream failed with %w", err)
	}
	defer rsp.Body.Close()
	if rsp.StatusCode < 200 || rsp.StatusCode >= 300 {
		return "", fmt.Errorf("ace-step event stream returned %d", rsp.StatusCode)
	}

	// SSE 逐行解析：event 行标记事件名，其后 data 行携带载荷（Gradio 单行 JSON）
	scanner := bufio.NewScanner(rsp.Body)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	event := ""
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case strings.HasPrefix(line, "event:"):
			event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			switch event {
			case "error":
				return "", fmt.Errorf("ace-step task execution failed (profile %q): %s", a.profile.Name, truncate(payload, 512))
			case "complete":
				return payload, nil
			}
			// heartbeat / process_starts / progress 等过程事件：继续等
		}
	}
	if err := scanner.Err(); err != nil {
		return "", fmt.Errorf("read ace-step event stream failed with %w", err)
	}
	return "", fmt.Errorf("ace-step event stream ended without completion (profile %q)", a.profile.Name)
}

// aceStepOutputs 解析 complete 事件的 data 载荷：输出数组，首项为产物音频
// 的 FileData（url/path）；无产物立即报错，不让调用方空等。
func aceStepOutputs(payload string) ([]interface{}, error) {
	if payload == "" || payload == "null" {
		return nil, fmt.Errorf("empty completion payload")
	}
	var outputs []interface{}
	if err := json.Unmarshal([]byte(payload), &outputs); err != nil {
		return nil, fmt.Errorf("decode ace-step completion payload failed with %w", err)
	}
	return outputs, nil
}

// aceStepOutputURL 从输出数组首项（FileData）取产物下载地址：优先 url
// （服务端按请求 Host 拼的绝对/相对地址），否则回退 path 走 /gradio_api/file=。
func aceStepOutputURL(outputs []interface{}) (string, error) {
	if len(outputs) == 0 {
		return "", fmt.Errorf("outputs array is empty")
	}
	file, ok := outputs[0].(map[string]interface{})
	if !ok {
		return "", fmt.Errorf("first output is %T, not a file", outputs[0])
	}
	if u, _ := file["url"].(string); u != "" {
		return u, nil
	}
	if p, _ := file["path"].(string); p != "" {
		return "/gradio_api/file=" + p, nil
	}
	return "", fmt.Errorf("file data has neither url nor path")
}

// download 拉取产物音频（绝对 URL 或相对路径，限界读取，评审规则 7）。
func (a *ACEStepAdapter) download(ctx context.Context, ref string) ([]byte, error) {
	if !strings.HasPrefix(ref, "http://") && !strings.HasPrefix(ref, "https://") {
		ref = a.profile.BaseURL + ref
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, ref, nil)
	if err != nil {
		return nil, err
	}
	rsp, err := a.submit.Do(httpReq) // 下载走带整体超时的客户端（64MB 内网传输分钟级余量足）
	if err != nil {
		return nil, err
	}
	defer rsp.Body.Close()
	if rsp.StatusCode < 200 || rsp.StatusCode >= 300 {
		return nil, fmt.Errorf("download returned %d", rsp.StatusCode)
	}
	data, err := readLimitedSize(rsp.Body, aceStepMaxAudioSize)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// uploadSource 上传 a2a 源音频到服务端临时目录：multipart files 表单，响应
// 为服务端路径数组；取首项作为 FileData 引用（本 Adapter 只上传单文件）。
func (a *ACEStepAdapter) uploadSource(ctx context.Context, audio []byte, format string) (string, error) {
	ext := strings.ToLower(strings.TrimSpace(format))
	if ext == "" {
		ext = "wav"
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("files", "source."+ext)
	if err != nil {
		return "", err
	}
	if _, err := fw.Write(audio); err != nil {
		return "", err
	}
	if err := mw.Close(); err != nil {
		return "", err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, a.profile.BaseURL+aceStepUploadPath, &buf)
	if err != nil {
		return "", err
	}
	httpReq.Header.Set("Content-Type", mw.FormDataContentType())

	klog.V(4).InfoS("ace-step adapter upload", "url", a.profile.BaseURL+aceStepUploadPath, "bytes", len(audio))
	rsp, err := a.submit.Do(httpReq)
	if err != nil {
		return "", err
	}
	defer rsp.Body.Close()
	raw, err := readLimited(rsp.Body)
	if err != nil {
		return "", err
	}
	if rsp.StatusCode < 200 || rsp.StatusCode >= 300 {
		return "", fmt.Errorf("ace-step upload returned %d: %s", rsp.StatusCode, truncate(string(raw), 512))
	}
	var paths []string
	if err := json.Unmarshal(raw, &paths); err != nil {
		return "", fmt.Errorf("decode ace-step upload response failed with %w", err)
	}
	if len(paths) == 0 || paths[0] == "" {
		return "", fmt.Errorf("ace-step upload response has no file path")
	}
	return paths[0], nil
}

// post 发送 JSON 请求并返回 2xx 响应体。
func (a *ACEStepAdapter) post(ctx context.Context, path string, body interface{}) ([]byte, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("marshal request failed with %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.profile.BaseURL+path, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	klog.V(4).InfoS("ace-step adapter request", "url", a.profile.BaseURL+path, "model", a.profile.Model)
	rsp, err := a.submit.Do(req)
	if err != nil {
		return nil, err
	}
	defer rsp.Body.Close()
	data, err := readLimited(rsp.Body)
	if err != nil {
		return nil, err
	}
	if rsp.StatusCode < 200 || rsp.StatusCode >= 300 {
		return nil, fmt.Errorf("ace-step returned %d: %s", rsp.StatusCode, truncate(string(data), 512))
	}
	return data, nil
}

// readLimitedSize readLimited 的带上限版本：读 limit+1 字节探测超限，
// 超限报错而不返回截断数据（评审规则 7）。
func readLimitedSize(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("ace-step response body exceeds %d bytes limit", limit)
	}
	return data, nil
}
