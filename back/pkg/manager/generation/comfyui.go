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
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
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
	comfyPollInterval = 500 * time.Millisecond
	comfyWaitTimeout  = 10 * time.Minute
	comfyDefaultSize  = "1024x1024"
)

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
		profile:      profile,
		http:         &http.Client{Timeout: DefaultTimeout},
		clientID:     uuid.NewString(),
		pollInterval: comfyPollInterval,
		waitTimeout:  waitTimeout,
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

// comfyHistoryEntry GET /history/{prompt_id} 的单条记录：outputs 携带产物
// 图片坐标（/view 下载参数），status.status_str 为 "error" 时执行失败。
type comfyHistoryEntry struct {
	Status *struct {
		StatusStr string                   `json:"status_str"`
		Completed bool                     `json:"completed"`
		Messages  []map[string]interface{} `json:"messages"`
	} `json:"status"`
	Outputs map[string]struct {
		Images []struct {
			Filename  string `json:"filename"`
			Subfolder string `json:"subfolder"`
			Type      string `json:"type"`
		} `json:"images"`
	} `json:"outputs"`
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

	workflow, err := renderComfyWorkflow(a.profile.Workflow, req.Prompt, int(req.Seed), width, height, a.profile.Model)
	if err != nil {
		return nil, err
	}

	raw, err := a.post(ctx, comfyPromptPath, map[string]interface{}{
		"prompt":    workflow,
		"client_id": a.clientID,
	})
	if err != nil {
		return nil, fmt.Errorf("submit comfyui workflow failed with %w", err)
	}
	var submitted comfyPromptResponse
	if err := json.Unmarshal(raw, &submitted); err != nil {
		return nil, fmt.Errorf("decode comfyui prompt response failed with %w", err)
	}
	if len(submitted.NodeErrors) > 0 {
		return nil, fmt.Errorf("comfyui rejected workflow (profile %q): node errors %s",
			a.profile.Name, truncate(string(mustJSON(submitted.NodeErrors)), 512))
	}
	if submitted.PromptID == "" {
		return nil, fmt.Errorf("comfyui prompt response has no prompt_id")
	}

	filename, subfolder, fileType, err := a.waitOutput(ctx, submitted.PromptID)
	if err != nil {
		return nil, err
	}

	data, err := a.view(ctx, filename, subfolder, fileType)
	if err != nil {
		return nil, fmt.Errorf("download comfyui output failed with %w", err)
	}
	return &GeneratedImage{Data: data, Seed: req.Seed}, nil
}

// waitOutput 轮询 /history/{prompt_id} 直到产出图片或执行失败；条目未出现
// （队列中/执行中）继续等，超过等待上限报错（连接拒绝即时失败语义不变，
// 这里是已受理任务的执行侧超时）。
func (a *ComfyUIAdapter) waitOutput(ctx context.Context, promptID string) (filename, subfolder, fileType string, err error) {
	deadline := time.Now().Add(a.waitTimeout)
	for {
		raw, err := a.get(ctx, comfyHistoryPath+url.PathEscape(promptID))
		if err != nil {
			return "", "", "", fmt.Errorf("poll comfyui history failed with %w", err)
		}
		var history map[string]comfyHistoryEntry
		if err := json.Unmarshal(raw, &history); err != nil {
			return "", "", "", fmt.Errorf("decode comfyui history failed with %w", err)
		}
		entry, ok := history[promptID]
		if ok {
			if entry.Status != nil && entry.Status.StatusStr == "error" {
				return "", "", "", fmt.Errorf("comfyui workflow execution failed (profile %q): %s",
					a.profile.Name, truncate(string(mustJSON(entry.Status.Messages)), 512))
			}
			for _, out := range entry.Outputs {
				if len(out.Images) > 0 {
					img := out.Images[0]
					return img.Filename, img.Subfolder, img.Type, nil
				}
			}
			// 已完成却没有可下载的图片产物：workflow 模板缺 SaveImage 类输出
			// 节点（或产物记录在 images 之外的键下）。立即报错而非空等到超时
			// ——否则每个变体白占本地 GPU 信号量整个等待上限。
			if entry.Status != nil && entry.Status.Completed {
				return "", "", "", fmt.Errorf("comfyui workflow %s completed but produced no output images (profile %q: template has no SaveImage-style output node?)",
					promptID, a.profile.Name)
			}
		}
		if time.Now().After(deadline) {
			return "", "", "", fmt.Errorf("comfyui workflow %s did not finish within %s", promptID, a.waitTimeout)
		}
		select {
		case <-ctx.Done():
			return "", "", "", fmt.Errorf("poll comfyui history canceled with %w", ctx.Err())
		case <-time.After(a.pollInterval):
		}
	}
}

// view 拉取产物图片（/view 的 filename/subfolder/type 参数来自 history）。
func (a *ComfyUIAdapter) view(ctx context.Context, filename, subfolder, fileType string) ([]byte, error) {
	q := url.Values{}
	q.Set("filename", filename)
	q.Set("subfolder", subfolder)
	q.Set("type", fileType)
	return a.get(ctx, comfyViewPath+"?"+q.Encode())
}

// get 发送 GET 请求并返回 2xx 响应体（限界读取，评审规则第 7 条）。
func (a *ComfyUIAdapter) get(ctx context.Context, pathAndQuery string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.profile.BaseURL+pathAndQuery, nil)
	if err != nil {
		return nil, err
	}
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
func renderComfyWorkflow(template, prompt string, seed, width, height int, model string) (map[string]interface{}, error) {
	var parsed map[string]interface{}
	if err := json.Unmarshal([]byte(template), &parsed); err != nil {
		return nil, fmt.Errorf("decode comfyui workflow template failed with %w", err)
	}
	rendered, err := renderComfyValue(parsed, prompt, seed, width, height, model)
	if err != nil {
		return nil, err
	}
	nodes, ok := rendered.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("comfyui workflow template must be a JSON object of nodes")
	}
	return nodes, nil
}

func renderComfyValue(v interface{}, prompt string, seed, width, height int, model string) (interface{}, error) {
	switch val := v.(type) {
	case string:
		switch val {
		case "${seed}":
			return seed, nil
		case "${width}":
			return width, nil
		case "${height}":
			return height, nil
		}
		// 残留占位符检查只作用于模板原文：注入的 prompt 是 Caption 模型生成
		// 的自由文本，本身可能包含 "${...}"，不得误判为模板写错
		rest := strings.ReplaceAll(val, "${prompt}", "")
		rest = strings.ReplaceAll(rest, "${model}", "")
		if strings.Contains(rest, "${") {
			return nil, fmt.Errorf("comfyui workflow template has unresolved placeholder in %q", truncate(val, 64))
		}
		out := strings.ReplaceAll(val, "${prompt}", prompt)
		out = strings.ReplaceAll(out, "${model}", model)
		return out, nil
	case map[string]interface{}:
		out := make(map[string]interface{}, len(val))
		for k, item := range val {
			rendered, err := renderComfyValue(item, prompt, seed, width, height, model)
			if err != nil {
				return nil, err
			}
			out[k] = rendered
		}
		return out, nil
	case []interface{}:
		out := make([]interface{}, len(val))
		for i, item := range val {
			rendered, err := renderComfyValue(item, prompt, seed, width, height, model)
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
