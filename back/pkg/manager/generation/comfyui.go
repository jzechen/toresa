/**
 * @Time: 2026/12/14
 * @Author: jzechen
 * @File: comfyui.go
 * @Software: GoLand toresa
 */

package generation

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jzechen/toresa/pkg/common/limitread"
	"k8s.io/klog/v2"
)

// AdapterNameComfyUI ComfyUI 本地生图 Adapter 名（ADR-0002）。
const AdapterNameComfyUI = "comfyui"

// 模态域（ADR-0010）：本地 GPU 按「推理服务实例」分域互斥，不按任务全局互斥。
// comfyui 域 = 生图/视频/3D 同走 ComfyUI 单实例，域内不互斥（并发提交入队，
// 串行由 ComfyUI 自身任务队列保证）；ace-step 域 = 音乐/音效。域与域之间互斥
// （8GB 单卡显存换班：ComfyUI 与 ACE-Step 不能同时占卡），gpt-sovits 常驻
// （2–4GB）不参与互斥。新增本地 Adapter 时同步维护本映射。
const (
	// DomainComfyUI comfyui 域：生图 / 视频 / 3D（同走 ComfyUI 单实例）
	DomainComfyUI = "comfyui"
	// DomainACEStep ace-step 域：音乐 / 音效
	DomainACEStep = "ace-step"
)

// LocalAdapterDomain adapter → 模态域映射（ADR-0010）：调度层据此决定改造
// 任务占用哪个域槽。ok=false 表示该 Adapter 不参与域互斥（云端 Adapter、
// OpenAI 兼容主干，以及常驻的 gpt-sovits）。
func LocalAdapterDomain(name string) (domain string, ok bool) {
	switch name {
	case AdapterNameComfyUI:
		return DomainComfyUI, true
	case AdapterNameACEStep:
		return DomainACEStep, true
	}
	return "", false
}

// ComfyUI 协议端点与等待参数。本地服务只听 127.0.0.1 回环（无内建鉴权，
// 禁止 --listen 0.0.0.0 裸奔），轮询间隔取小值不构成负担；等待上限远大于
// 8GB 单图 ≤60s 硬约束，覆盖批内排队（ComfyUI 内部串行执行，Go 侧逐张提交）。
const (
	comfyPromptPath   = "/prompt"
	comfyHistoryPath  = "/history/"
	comfyViewPath     = "/view"
	comfyUploadPath   = "/upload/image"
	comfyPollInterval = 500 * time.Millisecond
	comfyWaitTimeout  = 10 * time.Minute
	comfyDefaultSize  = "1024x1024"
)

// comfySourceUploadName 上传腿（uploadSourceImage/uploadSourceVideo）的确定性
// 输入文件名：toresa-<清洗后的源素材 ID>.<ext>（评审规则 5：同一源素材的重试/
// 多变体上传覆盖同一服务端文件，不残留孤儿）。sourceID 为空（非编排链路直调）
// 回退随机名。源素材 ID 本为 ObjectID hex，清洗只为防御异常字符进文件名
// （路径分隔符等）。
func comfySourceUploadName(sourceID, ext string) string {
	ext = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ext)), ".")
	if ext == "" {
		ext = "bin"
	}
	safe := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			return r
		default:
			return '-'
		}
	}, sourceID)
	if safe == "" {
		return "toresa-" + uuid.NewString() + "." + ext
	}
	return "toresa-" + safe + "." + ext
}

// uploadInputFile 上传腿共享实现（uploadSourceImage/uploadSourceVideo 同构：
// 多媒体源素材经 POST /upload/image 送进 ComfyUI input 目录）：multipart 字段
// image 携带 name，限界读响应、校验 2xx 与 name 字段，返回 LoadImage/
// LoadVideo 类节点 ${source} 占位符所需的引用值——子目录非空时为
// 「name [subfolder]」（ComfyUI 的文件引用约定）。leg 仅用于错误信息区分
// 调用方（image/video）。覆盖语义由确定性文件名保证（comfySourceUploadName）。
func (a *ComfyUIAdapter) uploadInputFile(ctx context.Context, data []byte, name, leg string) (string, error) {
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	part, err := writer.CreateFormFile("image", name)
	if err != nil {
		return "", fmt.Errorf("build comfyui upload form failed with %w", err)
	}
	if _, err := part.Write(data); err != nil {
		return "", fmt.Errorf("write comfyui upload form failed with %w", err)
	}
	if err := writer.Close(); err != nil {
		return "", fmt.Errorf("close comfyui upload form failed with %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.profile.BaseURL+comfyUploadPath, &buf)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())

	klog.V(4).InfoS("comfyui adapter upload", "url", a.profile.BaseURL+comfyUploadPath, "bytes", len(data))
	rsp, err := a.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("upload comfyui source %s failed with %w", leg, err)
	}
	defer rsp.Body.Close()
	raw, err := limitread.Read(rsp.Body, maxProviderBodySize)
	if err != nil {
		return "", err
	}
	if rsp.StatusCode < 200 || rsp.StatusCode >= 300 {
		return "", fmt.Errorf("comfyui upload returned %d: %s", rsp.StatusCode, truncate(string(raw), 512))
	}
	var uploaded comfyUploadResponse
	if err := json.Unmarshal(raw, &uploaded); err != nil {
		return "", fmt.Errorf("decode comfyui upload response failed with %w", err)
	}
	if uploaded.Name == "" {
		return "", fmt.Errorf("comfyui upload response has no name")
	}
	if uploaded.Subfolder != "" {
		return uploaded.Name + " [" + uploaded.Subfolder + "]", nil
	}
	return uploaded.Name, nil
}

// ComfyUIAdapter ComfyUI 本地生图服务适配器（ADR-0002，选型依据 #59）。
//
// ComfyUI 没有 OpenAI 兼容端点，走 workflow JSON 异步协议：
//  1. POST {baseURL}/prompt 提交 workflow（API 格式），服务端返回 prompt_id；
//  2. 轮询 GET {baseURL}/history/{prompt_id} 直到该任务产出 outputs 或报错
//     （官方 WebSocket 通知的同构替代，免长连接依赖）；
//  3. GET {baseURL}/view 下载产物图片。
//
// workflow 模板从 profile.Workflow 读取（ComfyUI API 格式导出的 JSON），
// 占位符由本 Adapter 注入后提交：
//
//	${prompt} 生成提示词（Caption 驱动，ADR-0003）   ${model}  profile.Model
//	${seed}   变体种子（整型，可复现，ADR-0003）     ${width} / ${height} 生成尺寸
//	${source} i2v 源视频上传后的服务端引用名（#74，仅视频变换请求注入，见 comfyui_video.go）
//
// seed/width/height 占位符必须独占一个字符串值（替换为数字）；prompt/model
// 可内嵌在更长字符串中。存在未注入的占位符时报错，不让残缺 workflow 进服务端。
type ComfyUIAdapter struct {
	profile  ProviderProfile
	http     *http.Client
	clientID string
	// pollInterval/waitTimeout 轮询节奏与等待上限（构造期设默认值，测试可调短）
	pollInterval time.Duration
	waitTimeout  time.Duration
	// downloadLimit 视频产物（/view）下载读取上限（构造期设缺省值，测试可收窄）
	downloadLimit int64
}

var _ Interface = (*ComfyUIAdapter)(nil)

// NewComfyUIAdapter 按 profile 构造 ComfyUI 适配器。等待上限随 profile 的
// WaitTimeout（秒，ADR-0010）配置：非零时覆盖缺省值——域内多任务并发提交后
// 单张产物的轮询等待含其他任务的排队耗时，视频等长任务 profile 取大值。
func NewComfyUIAdapter(profile ProviderProfile) *ComfyUIAdapter {
	waitTimeout := comfyWaitTimeout
	if profile.WaitTimeout > 0 {
		waitTimeout = time.Duration(profile.WaitTimeout) * time.Second
	}
	return &ComfyUIAdapter{
		profile:       profile,
		http:          &http.Client{Timeout: DefaultTimeout},
		clientID:      uuid.NewString(),
		pollInterval:  comfyPollInterval,
		waitTimeout:   waitTimeout,
		downloadLimit: maxGeneratedVideoSize,
	}
}

// WaitTimeout 本 Adapter 的产物等待上限（构造期确定，含 profile 覆盖）。
func (a *ComfyUIAdapter) WaitTimeout() time.Duration {
	return a.waitTimeout
}

// Caption ComfyUI workflow 只产出图片，不支持特征描述；caption 走 OpenAI 兼容
// 主干（另配 caption 类 profile），误配时给出明确错误而非含糊失败。
func (a *ComfyUIAdapter) Caption(ctx context.Context, req *CaptionRequest) (string, error) {
	return "", fmt.Errorf("comfyui adapter only supports image generation, caption requires an OpenAI compatible provider")
}

// comfyPromptResponse POST /prompt 响应：prompt_id 供轮询；node_errors 非空
// 表示 workflow 校验失败（节点缺失/参数非法），提交流程直接报错。
type comfyPromptResponse struct {
	PromptID   string                     `json:"prompt_id"`
	NodeErrors map[string]json.RawMessage `json:"node_errors"`
}

// comfyOutputFile history outputs 里的单条产物坐标（/view 下载参数）。
type comfyOutputFile struct {
	Filename  string `json:"filename"`
	Subfolder string `json:"subfolder"`
	Type      string `json:"type"`
}

// comfyHistoryEntry GET /history/{prompt_id} 的单条记录：outputs 携带产物
// 坐标（/view 下载参数），status.status_str 为 "error" 时执行失败。
// status.messages 用 json.RawMessage 宽松解码：ComfyUI v0.48 真机实测为
// 元组数组形态 [["execution_success", {...}]]（#66 真机核对项——离线推导
// 假设的 []map 形状会导致整条 history 解码失败）；该字段仅用于错误日志
// 转储，不参与成败判定（status_str/outputs 才是）。
// 产物键不只 images：视频节点（VHS Video Combine，#74）把产物记在 gifs
// （新版键名 videos）下，glb 等自定义输出节点亦可能用其他键（#75）——
// 提取按 images → gifs → videos 顺序取第一个，键缺一不报错。
type comfyHistoryEntry struct {
	Status *struct {
		StatusStr string            `json:"status_str"`
		Completed bool              `json:"completed"`
		Messages  []json.RawMessage `json:"messages"`
	} `json:"status"`
	Outputs map[string]struct {
		Images []comfyOutputFile `json:"images"`
		Gifs   []comfyOutputFile `json:"gifs"`
		Videos []comfyOutputFile `json:"videos"`
	} `json:"outputs"`
}

// firstOutput 按 images → gifs → videos 顺序取第一条产物坐标；
// 三键皆空返回 false。
func firstComfyOutput(entry *comfyHistoryEntry) (comfyOutputFile, bool) {
	for _, out := range entry.Outputs {
		for _, f := range [][]comfyOutputFile{out.Images, out.Gifs, out.Videos} {
			if len(f) > 0 {
				return f[0], true
			}
		}
	}
	return comfyOutputFile{}, false
}

// GenerateImage 实现见类型注释：渲染 workflow 模板 → 提交 → 轮询 → 下载。
func (a *ComfyUIAdapter) GenerateImage(ctx context.Context, req *GenerateRequest) (*GeneratedImage, error) {
	if strings.TrimSpace(a.profile.Workflow) == "" {
		return nil, fmt.Errorf("comfyui adapter requires a workflow template in profile %q (workflow field)", a.profile.Name)
	}
	width, height, err := comfySize(req.Size)
	if err != nil {
		return nil, err
	}

	workflow, err := renderComfyWorkflow(a.profile.Workflow, req.Prompt, int(req.Seed), width, height, a.profile.Model, "")
	if err != nil {
		return nil, err
	}

	file, err := a.submitAndAwait(ctx, workflow)
	if err != nil {
		return nil, err
	}

	data, err := a.viewLimited(ctx, file, maxProviderBodySize)
	if err != nil {
		return nil, fmt.Errorf("download comfyui output failed with %w", err)
	}
	return &GeneratedImage{Data: data, Seed: req.Seed}, nil
}

// submitAndAwait 提交 workflow 并轮询到产物就绪，返回产物坐标（/view 下载
// 参数）。t2v/i2v（comfyui_video.go）与生图共用提交与等待链路。
func (a *ComfyUIAdapter) submitAndAwait(ctx context.Context, workflow map[string]interface{}) (comfyOutputFile, error) {
	raw, err := a.post(ctx, comfyPromptPath, map[string]interface{}{
		"prompt":    workflow,
		"client_id": a.clientID,
	})
	if err != nil {
		return comfyOutputFile{}, fmt.Errorf("submit comfyui workflow failed with %w", err)
	}
	var submitted comfyPromptResponse
	if err := json.Unmarshal(raw, &submitted); err != nil {
		return comfyOutputFile{}, fmt.Errorf("decode comfyui prompt response failed with %w", err)
	}
	if len(submitted.NodeErrors) > 0 {
		return comfyOutputFile{}, fmt.Errorf("comfyui rejected workflow (profile %q): node errors %s",
			a.profile.Name, truncate(string(mustJSON(submitted.NodeErrors)), 512))
	}
	if submitted.PromptID == "" {
		return comfyOutputFile{}, fmt.Errorf("comfyui prompt response has no prompt_id")
	}
	return a.waitOutput(ctx, submitted.PromptID)
}

// waitOutput 轮询 /history/{prompt_id} 直到产出产物或执行失败；条目未出现
// （队列中/执行中）继续等，超过等待上限报错（连接拒绝即时失败语义不变，
// 这里是已受理任务的执行侧超时）。产物提取见 comfyHistoryEntry（images/
// gifs/videos 三键，#74 视频节点产物不再误判「无产物」）。
func (a *ComfyUIAdapter) waitOutput(ctx context.Context, promptID string) (comfyOutputFile, error) {
	return pollComfyOutput(ctx, a, promptID, func() (comfyOutputFile, bool, error) {
		raw, err := a.get(ctx, comfyHistoryPath+url.PathEscape(promptID))
		if err != nil {
			return comfyOutputFile{}, false, fmt.Errorf("poll comfyui history failed with %w", err)
		}
		var history map[string]comfyHistoryEntry
		if err := json.Unmarshal(raw, &history); err != nil {
			return comfyOutputFile{}, false, fmt.Errorf("decode comfyui history failed with %w", err)
		}
		entry, ok := history[promptID]
		if ok {
			if entry.Status != nil && entry.Status.StatusStr == "error" {
				return comfyOutputFile{}, false, fmt.Errorf("comfyui workflow execution failed (profile %q): %s",
					a.profile.Name, truncate(string(mustJSON(entry.Status.Messages)), 512))
			}
			if file, found := firstComfyOutput(&entry); found {
				return file, true, nil
			}
			// 已完成却没有可下载的产物：workflow 模板缺 SaveImage/VHS 类输出
			// 节点。立即报错而非空等到超时——否则每个变体白占本地 GPU 信号量
			// 整个等待上限。
			if entry.Status != nil && entry.Status.Completed {
				return comfyOutputFile{}, false, fmt.Errorf("comfyui workflow %s completed but produced no output images (profile %q: template has no SaveImage/VHS-style output node?)",
					promptID, a.profile.Name)
			}
		}
		return comfyOutputFile{}, false, nil
	})
}

// viewLimited 拉取产物字节，limit 为该次下载的读取上限（评审规则第 7 条）：
// 图片产物 20MiB（maxProviderBodySize），视频产物按 maxGeneratedVideoSize
// 放宽（见 comfyui_video.go）。
func (a *ComfyUIAdapter) viewLimited(ctx context.Context, file comfyOutputFile, limit int64) ([]byte, error) {
	q := url.Values{}
	q.Set("filename", file.Filename)
	q.Set("subfolder", file.Subfolder)
	q.Set("type", file.Type)
	return a.getLimited(ctx, comfyViewPath+"?"+q.Encode(), limit)
}

// get 发送 GET 请求并返回 2xx 响应体（限界读取，评审规则第 7 条）。
func (a *ComfyUIAdapter) get(ctx context.Context, pathAndQuery string) ([]byte, error) {
	return a.getLimited(ctx, pathAndQuery, maxProviderBodySize)
}

// getLimited get 的带上限版本：读 limit+1 字节探测超限，超限报错而不返回
// 截断数据（limitread.Read 同款语义，#104 收敛）。
func (a *ComfyUIAdapter) getLimited(ctx context.Context, pathAndQuery string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.profile.BaseURL+pathAndQuery, nil)
	if err != nil {
		return nil, err
	}
	rsp, err := a.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer rsp.Body.Close()
	data, err := limitread.Read(rsp.Body, limit)
	if err != nil {
		return nil, err
	}
	if rsp.StatusCode < 200 || rsp.StatusCode >= 300 {
		return nil, fmt.Errorf("comfyui returned %d: %s", rsp.StatusCode, truncate(string(data), 512))
	}
	return data, nil
}

// post 发送 JSON 请求并返回 2xx 响应体。
func (a *ComfyUIAdapter) post(ctx context.Context, path string, body interface{}) ([]byte, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("marshal request failed with %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.profile.BaseURL+path, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	klog.V(4).InfoS("comfyui adapter request", "url", a.profile.BaseURL+path, "model", a.profile.Model)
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
		return nil, fmt.Errorf("comfyui returned %d: %s", rsp.StatusCode, truncate(string(data), 512))
	}
	return data, nil
}

// comfySize 解析「宽x高」尺寸；空串用默认尺寸（调度层当前不下发 Size，
// workflow 模板可用 ${width}/${height} 占位，未指定时落 1024x1024）。
func comfySize(size string) (width, height int, err error) {
	s := strings.TrimSpace(size)
	if s == "" {
		s = comfyDefaultSize
	}
	parts := strings.SplitN(strings.ToLower(s), "x", 2)
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("invalid generate size %q (want \"宽x高\", e.g. 1024x1024)", size)
	}
	width, err = strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil || width <= 0 {
		return 0, 0, fmt.Errorf("invalid generate size %q: bad width", size)
	}
	height, err = strconv.Atoi(strings.TrimSpace(parts[1]))
	if err != nil || height <= 0 {
		return 0, 0, fmt.Errorf("invalid generate size %q: bad height", size)
	}
	return width, height, nil
}

// renderComfyWorkflow 渲染 workflow 模板：占位符语义见类型注释。
// seed/width/height 占位符独占整值时替换为数字，保证 ComfyUI 节点参数类型正确；
// 替换后仍残留 ${...} 的报错（模板写错占位符名时提交前即失败）。
// source 为上传产物在服务端的引用名（i2v 的 ${source} 注入，#74）；空串表示
// 本次请求不带源素材——模板仍含 ${source} 时报错，不静默替换成空值。
func renderComfyWorkflow(template, prompt string, seed, width, height int, model, source string) (map[string]interface{}, error) {
	var parsed map[string]interface{}
	if err := json.Unmarshal([]byte(template), &parsed); err != nil {
		return nil, fmt.Errorf("decode comfyui workflow template failed with %w", err)
	}
	rendered, err := renderComfyValue(parsed, prompt, seed, width, height, model, source)
	if err != nil {
		return nil, err
	}
	nodes, ok := rendered.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("comfyui workflow template must be a JSON object of nodes")
	}
	return nodes, nil
}

func renderComfyValue(v interface{}, prompt string, seed, width, height int, model, source string) (interface{}, error) {
	switch val := v.(type) {
	case string:
		switch val {
		case "${seed}":
			return seed, nil
		case "${width}":
			return width, nil
		case "${height}":
			return height, nil
		case "${source}":
			if source == "" {
				return nil, fmt.Errorf("comfyui workflow template has ${source} placeholder but request carries no source video (i2v template on a t2v request?)")
			}
			return source, nil
		}
		// 残留占位符检查只作用于模板原文：注入的 prompt 是 Caption 模型生成
		// 的自由文本，本身可能包含 "${...}"，不得误判为模板写错
		rest := strings.ReplaceAll(val, "${prompt}", "")
		rest = strings.ReplaceAll(rest, "${model}", "")
		rest = strings.ReplaceAll(rest, "${source}", "")
		if strings.Contains(rest, "${") {
			return nil, fmt.Errorf("comfyui workflow template has unresolved placeholder in %q", truncate(val, 64))
		}
		out := strings.ReplaceAll(val, "${prompt}", prompt)
		out = strings.ReplaceAll(out, "${model}", model)
		out = strings.ReplaceAll(out, "${source}", source)
		return out, nil
	case map[string]interface{}:
		out := make(map[string]interface{}, len(val))
		for k, item := range val {
			rendered, err := renderComfyValue(item, prompt, seed, width, height, model, source)
			if err != nil {
				return nil, err
			}
			out[k] = rendered
		}
		return out, nil
	case []interface{}:
		out := make([]interface{}, len(val))
		for i, item := range val {
			rendered, err := renderComfyValue(item, prompt, seed, width, height, model, source)
			if err != nil {
				return nil, err
			}
			out[i] = rendered
		}
		return out, nil
	default:
		return v, nil
	}
}

// mustJSON 序列化辅助（仅用于错误信息拼装，失败回退空对象字面量）。
func mustJSON(v interface{}) []byte {
	raw, err := json.Marshal(v)
	if err != nil {
		return []byte("{}")
	}
	return raw
}
