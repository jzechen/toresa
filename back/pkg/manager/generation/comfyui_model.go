/**
 * @Time: 2026/12/15
 * @Author: jzechen
 * @File: comfyui_model.go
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
	"path"
	"strings"
	"time"

	"k8s.io/klog/v2"
)

// ComfyUI 图生 3D 协议常量（#75）。模型产物（glb）与快照 PNG 都经 /view
// 下载，但模型文件可能远大于通用响应体上限（readLimited 的 20MiB），模型
// 下载单独给限界（评审规则 7；对照采集侧 MaxDownloadBytes 的量级）。
const (
	comfyUploadPath   = "/upload/image"
	comfyMaxModelSize = 200 << 20 // 200MiB：glb 下载上限
)

// 模型/快照产物的扩展名分类（history outputs 的文件名后缀）：
// modelExts 命中视为网格模型产物，imageExts 命中视为快照图。
var (
	modelExts = map[string]bool{".glb": true, ".gltf": true}
	imageExts = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".webp": true}
)

// GenerateModel 实现见 ModelGenerator（#75）：上传源图 → 渲染 workflow →
// 提交 → 轮询 history → 下载 glb 与快照。模型 workflow 的占位符是
// ${image}（上传后的源图文件名）与 ${seed}（数字），无 ${prompt}——
// 3D 变换源图直驱，无 caption 腿（GLOSSARY「图生 3D」）。
func (a *ComfyUIAdapter) GenerateModel(ctx context.Context, req *GenerateModelRequest) (*GeneratedModel, error) {
	if strings.TrimSpace(a.profile.Workflow) == "" {
		return nil, fmt.Errorf("comfyui adapter requires a workflow template in profile %q (workflow field)", a.profile.Name)
	}
	if len(req.SourceImage) == 0 {
		return nil, fmt.Errorf("generate model request requires a source image (image source material has no local object)")
	}

	imageName, err := a.uploadImage(ctx, req.SourceImage)
	if err != nil {
		return nil, err
	}

	workflow, err := renderComfyModelWorkflow(a.profile.Workflow, imageName, int(req.Seed), a.profile.Model)
	if err != nil {
		return nil, err
	}

	promptID, err := a.submitModelWorkflow(ctx, workflow)
	if err != nil {
		return nil, err
	}

	modelFile, snapshotFile, err := a.waitModelOutput(ctx, promptID)
	if err != nil {
		return nil, err
	}

	// 模型文件按独立上限下载（glb 可能超出通用 20MiB 响应上限）
	data, err := a.viewLimited(ctx, *modelFile, comfyMaxModelSize)
	if err != nil {
		return nil, fmt.Errorf("download comfyui model output failed with %w", err)
	}
	out := &GeneratedModel{
		Data:   data,
		Seed:   req.Seed,
		Format: strings.TrimPrefix(strings.ToLower(path.Ext(modelFile.Filename)), "."),
	}
	if snapshotFile != nil {
		snap, err := a.view(ctx, snapshotFile.Filename, snapshotFile.Subfolder, snapshotFile.Type)
		if err != nil {
			return nil, fmt.Errorf("download comfyui snapshot output failed with %w", err)
		}
		out.Snapshot = snap
	}
	return out, nil
}

// uploadImage 经 POST /upload/image（multipart，字段 image）把源图送进
// ComfyUI 的 input 目录，返回 LoadImage 节点 image 参数所需的文件名
// （有子目录时为 "subfolder/name" 形态）。overwrite=true 保证重试同名覆盖
// 不堆积孤儿文件（评审规则 5）。响应形状按 ComfyUI 官方 API 文档 fake 验证，
// 真机核对项见 docs/integrations/comfyui-adapter.md（CODING_STANDARDS 规则 8）。
func (a *ComfyUIAdapter) uploadImage(ctx context.Context, data []byte) (string, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("image", "source.png")
	if err != nil {
		return "", fmt.Errorf("build comfyui upload form failed with %w", err)
	}
	if _, err := fw.Write(data); err != nil {
		return "", fmt.Errorf("write comfyui upload form failed with %w", err)
	}
	if err := mw.WriteField("overwrite", "true"); err != nil {
		return "", fmt.Errorf("write comfyui upload form failed with %w", err)
	}
	if err := mw.Close(); err != nil {
		return "", fmt.Errorf("close comfyui upload form failed with %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.profile.BaseURL+comfyUploadPath, bytes.NewReader(buf.Bytes()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())

	klog.V(4).InfoS("comfyui adapter upload", "url", a.profile.BaseURL+comfyUploadPath, "bytes", len(data))
	rsp, err := a.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("upload comfyui source image failed with %w", err)
	}
	defer rsp.Body.Close()
	raw, err := readLimitedBody(rsp.Body, maxProviderBodySize)
	if err != nil {
		return "", err
	}
	if rsp.StatusCode < 200 || rsp.StatusCode >= 300 {
		return "", fmt.Errorf("comfyui upload returned %d: %s", rsp.StatusCode, truncate(string(raw), 512))
	}
	var uploaded struct {
		Name      string `json:"name"`
		Subfolder string `json:"subfolder"`
	}
	if err := json.Unmarshal(raw, &uploaded); err != nil || uploaded.Name == "" {
		return "", fmt.Errorf("decode comfyui upload response failed (want name field) with %v", err)
	}
	if uploaded.Subfolder != "" {
		return uploaded.Subfolder + "/" + uploaded.Name, nil
	}
	return uploaded.Name, nil
}

// submitModelWorkflow 提交渲染后的 workflow（POST /prompt），语义与
// GenerateImage 的提交腿一致：node_errors 非空或无 prompt_id 报错。
func (a *ComfyUIAdapter) submitModelWorkflow(ctx context.Context, workflow map[string]interface{}) (string, error) {
	raw, err := a.post(ctx, comfyPromptPath, map[string]interface{}{
		"prompt":    workflow,
		"client_id": a.clientID,
	})
	if err != nil {
		return "", fmt.Errorf("submit comfyui workflow failed with %w", err)
	}
	var submitted comfyPromptResponse
	if err := json.Unmarshal(raw, &submitted); err != nil {
		return "", fmt.Errorf("decode comfyui prompt response failed with %w", err)
	}
	if len(submitted.NodeErrors) > 0 {
		return "", fmt.Errorf("comfyui rejected workflow (profile %q): node errors %s",
			a.profile.Name, truncate(string(mustJSON(submitted.NodeErrors)), 512))
	}
	if submitted.PromptID == "" {
		return "", fmt.Errorf("comfyui prompt response has no prompt_id")
	}
	return submitted.PromptID, nil
}

// comfyOutputFile history outputs 里的一个产物文件坐标（/view 下载参数）。
type comfyOutputFile struct {
	Filename  string
	Subfolder string
	Type      string
}

// comfyHistoryOutputs history 单条记录的 outputs 通用解码形态：产物键名依
// 节点而定（生图在 images、VHS 视频在 gifs/videos、3D 节点各命名），不逐一
// 枚举——逐节点扫全部键，凡文件对象数组（含 filename 字段）都收进来。
type comfyHistoryOutputs = map[string]map[string]json.RawMessage

// scanComfyFiles 从通用解码的 outputs 里收集全部产物文件（不锁定产物键名）。
func scanComfyFiles(outputs comfyHistoryOutputs) []comfyOutputFile {
	var files []comfyOutputFile
	for _, node := range outputs {
		for _, raw := range node {
			var list []struct {
				Filename  string `json:"filename"`
				Subfolder string `json:"subfolder"`
				Type      string `json:"type"`
			}
			if json.Unmarshal(raw, &list) != nil || len(list) == 0 {
				continue
			}
			for _, f := range list {
				if f.Filename != "" {
					files = append(files, comfyOutputFile{Filename: f.Filename, Subfolder: f.Subfolder, Type: f.Type})
				}
			}
		}
	}
	return files
}

// waitModelOutput 轮询 /history/{prompt_id} 直到产出模型产物或执行失败；
// 提取不锁定 outputs 键名（见 scanComfyFiles），按扩展名分类：第一个模型
// 文件为产物，首个图片文件为快照（快照缺省为 nil，不阻断链路）。已完成却
// 无模型产物立即报错而非空等到超时——否则每个变体白占本地 GPU 域槽整个
// 等待上限（与 waitOutput 的无产物报错同语义）。
func (a *ComfyUIAdapter) waitModelOutput(ctx context.Context, promptID string) (model *comfyOutputFile, snapshot *comfyOutputFile, err error) {
	deadline := time.Now().Add(a.waitTimeout)
	for {
		raw, err := a.get(ctx, comfyHistoryPath+url.PathEscape(promptID))
		if err != nil {
			return nil, nil, fmt.Errorf("poll comfyui history failed with %w", err)
		}
		var history map[string]struct {
			Status *struct {
				StatusStr string                   `json:"status_str"`
				Completed bool                     `json:"completed"`
				Messages  []map[string]interface{} `json:"messages"`
			} `json:"status"`
			Outputs comfyHistoryOutputs `json:"outputs"`
		}
		if err := json.Unmarshal(raw, &history); err != nil {
			return nil, nil, fmt.Errorf("decode comfyui history failed with %w", err)
		}
		entry, ok := history[promptID]
		if ok {
			if entry.Status != nil && entry.Status.StatusStr == "error" {
				return nil, nil, fmt.Errorf("comfyui workflow execution failed (profile %q): %s",
					a.profile.Name, truncate(string(mustJSON(entry.Status.Messages)), 512))
			}
			for _, f := range scanComfyFiles(entry.Outputs) {
				ext := strings.ToLower(path.Ext(f.Filename))
				if model == nil && modelExts[ext] {
					model = &f
				} else if snapshot == nil && imageExts[ext] {
					snapshot = &f
				}
			}
			if model != nil {
				return model, snapshot, nil
			}
			// 已完成却没有模型产物：模板缺 SaveGLB 类输出节点（或产物键名
			// 形态超出通用扫描），立即报错
			if entry.Status != nil && entry.Status.Completed {
				return nil, nil, fmt.Errorf("comfyui workflow %s completed but produced no model output (profile %q: template has no SaveGLB-style output node?)",
					promptID, a.profile.Name)
			}
		}
		if time.Now().After(deadline) {
			return nil, nil, fmt.Errorf("comfyui workflow %s did not finish within %s", promptID, a.waitTimeout)
		}
		select {
		case <-ctx.Done():
			return nil, nil, fmt.Errorf("poll comfyui history canceled with %w", ctx.Err())
		case <-time.After(a.pollInterval):
		}
	}
}

// viewLimited 拉取产物文件（/view），响应体按 limit 限界读取（glb 走
// comfyMaxModelSize，快照走通用上限）。
func (a *ComfyUIAdapter) viewLimited(ctx context.Context, f comfyOutputFile, limit int64) ([]byte, error) {
	q := url.Values{}
	q.Set("filename", f.Filename)
	q.Set("subfolder", f.Subfolder)
	q.Set("type", f.Type)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.profile.BaseURL+comfyViewPath+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	rsp, err := a.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer rsp.Body.Close()
	data, err := readLimitedBody(rsp.Body, limit)
	if err != nil {
		return nil, err
	}
	if rsp.StatusCode < 200 || rsp.StatusCode >= 300 {
		return nil, fmt.Errorf("comfyui returned %d: %s", rsp.StatusCode, truncate(string(data), 512))
	}
	return data, nil
}

// renderComfyModelWorkflow 渲染模型 workflow 模板：占位符 ${image}（上传后
// 的源图文件名，可内嵌）、${seed}（必须独占整值，替换为数字）、${model}
// （可内嵌）。模型模板不应含 ${prompt}（无 caption 腿）——残留即报错，
// 不让残缺 workflow 进服务端。
func renderComfyModelWorkflow(template, image string, seed int, model string) (map[string]interface{}, error) {
	var parsed map[string]interface{}
	if err := json.Unmarshal([]byte(template), &parsed); err != nil {
		return nil, fmt.Errorf("decode comfyui workflow template failed with %w", err)
	}
	rendered, err := renderComfyModelValue(parsed, image, seed, model)
	if err != nil {
		return nil, err
	}
	nodes, ok := rendered.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("comfyui workflow template must be a JSON object of nodes")
	}
	return nodes, nil
}

func renderComfyModelValue(v interface{}, image string, seed int, model string) (interface{}, error) {
	switch val := v.(type) {
	case string:
		switch val {
		case "${seed}":
			return seed, nil
		}
		out := strings.ReplaceAll(val, "${image}", image)
		out = strings.ReplaceAll(out, "${model}", model)
		// 残留占位符检查作用于替换后原文（模型 workflow 无自由文本注入，
		// 无误判面）：模板写错占位符名时提交前即失败
		if strings.Contains(out, "${") {
			return nil, fmt.Errorf("comfyui workflow template has unresolved placeholder in %q", truncate(val, 64))
		}
		return out, nil
	case map[string]interface{}:
		out := make(map[string]interface{}, len(val))
		for k, item := range val {
			rendered, err := renderComfyModelValue(item, image, seed, model)
			if err != nil {
				return nil, err
			}
			out[k] = rendered
		}
		return out, nil
	case []interface{}:
		out := make([]interface{}, len(val))
		for i, item := range val {
			rendered, err := renderComfyModelValue(item, image, seed, model)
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
