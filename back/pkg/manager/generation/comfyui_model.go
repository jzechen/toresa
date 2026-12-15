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

	"github.com/google/uuid"
	"k8s.io/klog/v2"
)

// ComfyUI 图生 3D 下载限界（#75）：glb 模型产物可能远大于通用响应体上限
// （readLimited 的 20MiB），模型下载单独给限界（评审规则 7；量级对照采集侧
// MaxDownloadBytes 与视频侧 maxGeneratedVideoSize）。
const comfyMaxModelSize = 200 << 20 // 200MiB

// 模型/快照产物的扩展名分类（history outputs 的文件名后缀）：
// modelExts 命中视为网格模型产物，imageExts 命中视为快照图。
var (
	modelExts = map[string]bool{".glb": true, ".gltf": true}
	imageExts = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".webp": true}
)

// GenerateModel 实现见 ModelGenerator（#75）：上传源图 → 渲染 workflow →
// 提交 → 轮询 history → 下载 glb 与快照。模型 workflow 的占位符是
// ${source}（上传后的源图引用名，与 i2v 源素材同一占位符）与 ${seed}
// （数字），无 ${prompt}——3D 变换源图直驱，无 caption 腿（GLOSSARY
// 「图生 3D」）。提交/轮询/下载复用 comfyui.go 的共享腿（#74 抽取）。
func (a *ComfyUIAdapter) GenerateModel(ctx context.Context, req *GenerateModelRequest) (*GeneratedModel, error) {
	if strings.TrimSpace(a.profile.Workflow) == "" {
		return nil, fmt.Errorf("comfyui adapter requires a workflow template in profile %q (workflow field)", a.profile.Name)
	}
	if len(req.SourceImage) == 0 {
		return nil, fmt.Errorf("generate model request requires a source image (image source material has no local object)")
	}

	imageName, err := a.uploadSourceImage(ctx, req.SourceImage)
	if err != nil {
		return nil, err
	}

	workflow, err := renderComfyWorkflow(a.profile.Workflow, "", int(req.Seed), 0, 0, a.profile.Model, imageName)
	if err != nil {
		return nil, err
	}

	// 共享提交/轮询腿拿到的首个产物不区分类型（images/gifs/videos 三键），
	// 3D 需要按扩展名分类（glb 在自定键下、快照在 images 下），独立轮询
	promptID, err := a.submitWorkflow(ctx, workflow)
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
		snap, err := a.viewLimited(ctx, *snapshotFile, maxProviderBodySize)
		if err != nil {
			return nil, fmt.Errorf("download comfyui snapshot output failed with %w", err)
		}
		out.Snapshot = snap
	}
	return out, nil
}

// uploadSourceImage 经 POST /upload/image（multipart，字段 image）把源图送进
// ComfyUI 的 input 目录，返回 LoadImage 类节点 ${source} 占位符所需的引用名
// （子目录非空时为「name [subfolder]」形态，ComfyUI 的文件引用约定，与
// uploadSourceVideo 同款）。确定性文件名 + 覆盖语义：重试不产生孤儿文件
// （评审规则 5）。响应形状按 ComfyUI 官方 API 文档 fake 验证，真机核对项见
// docs/integrations/comfyui-adapter.md（CODING_STANDARDS 规则 8）。
func (a *ComfyUIAdapter) uploadSourceImage(ctx context.Context, data []byte) (string, error) {
	name := "toresa-" + uuid.NewString() + ".png"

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
		return "", fmt.Errorf("upload comfyui source image failed with %w", err)
	}
	defer rsp.Body.Close()
	raw, err := readLimitedSize(rsp.Body, maxProviderBodySize)
	if err != nil {
		return "", err
	}
	if rsp.StatusCode < 200 || rsp.StatusCode >= 300 {
		return "", fmt.Errorf("comfyui upload returned %d: %s", rsp.StatusCode, truncate(string(raw), 512))
	}
	var uploaded comfyUploadResponse
	if err := json.Unmarshal(raw, &uploaded); err != nil || uploaded.Name == "" {
		return "", fmt.Errorf("decode comfyui upload response failed (want name field) with %v", err)
	}
	if uploaded.Subfolder != "" {
		return uploaded.Name + " [" + uploaded.Subfolder + "]", nil
	}
	return uploaded.Name, nil
}

// submitWorkflow 提交渲染后的 workflow（POST /prompt），校验语义与共享
// submitAndAwait 一致（node_errors 非空或无 prompt_id 报错），只提交不等待
// ——3D 的轮询按扩展名分类产物（waitModelOutput），不走首产物短路。
func (a *ComfyUIAdapter) submitWorkflow(ctx context.Context, workflow map[string]interface{}) (string, error) {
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

// comfyHistoryOutputs history 单条记录的 outputs 通用解码形态：产物键名依
// 节点而定（生图在 images、VHS 视频在 gifs/videos、3D 节点各命名），不逐一
// 枚举——逐节点扫全部键，凡文件对象数组（含 filename 字段）都收进来
// （comfyHistoryEntry 的三键枚举覆盖不到自定键，3D 提取用通用扫描）。
type comfyHistoryOutputs = map[string]map[string]json.RawMessage

// scanComfyFiles 从通用解码的 outputs 里收集全部产物文件（不锁定产物键名）。
func scanComfyFiles(outputs comfyHistoryOutputs) []comfyOutputFile {
	var files []comfyOutputFile
	for _, node := range outputs {
		for _, raw := range node {
			var list []comfyOutputFile
			if json.Unmarshal(raw, &list) != nil || len(list) == 0 {
				continue
			}
			for _, f := range list {
				if f.Filename != "" {
					files = append(files, f)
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
