/**
 * @Time: 2026/12/15
 * @Author: jzechen
 * @File: comfyui_video.go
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
	"path"
	"strings"

	"github.com/google/uuid"
)

// ComfyUI 视频链路（#74）专属参数。视频产物（VHS VideoCombine 的 gifs/videos
// 输出）体积随时长与码率增长，读取上限按模态放宽：480P/5s H.264 mp4 通常
// 数 MB，60s 1080P 量级留出充分余量；地址来自服务端响应，不做无界 ReadAll
// （评审规则 7）。上传/i2v 请求形状仅经假服务端按官方 API 形状验证，真机
// 核对项见 docs/integrations/comfyui-adapter.md（CODING_STANDARDS 规则 8）。
const (
	// maxGeneratedVideoSize 视频产物（/view 下载）的读取上限
	maxGeneratedVideoSize = 256 << 20
	// comfyDefaultVideoSize 视频生成的缺省尺寸（480P 级）：调度层未下发
	// Size 时生效，与 #71 定稿的「≤5s 480P 级」产物约束对齐
	comfyDefaultVideoSize = "832x480"
)

var (
	_ VideoGenerator   = (*ComfyUIAdapter)(nil)
	_ VideoTransformer = (*ComfyUIAdapter)(nil)
)

// comfyUploadResponse POST /upload/image 响应：上传后的服务端文件坐标。
// LoadImage/LoadVideo 类节点的输入值即为 name（子目录非空时「name [subfolder]」）。
type comfyUploadResponse struct {
	Name      string `json:"name"`
	Subfolder string `json:"subfolder"`
	Type      string `json:"type"`
}

// TextToVideo 文生视频（t2v 再生成，#74）：渲染视频 workflow 模板（${prompt}/
// ${seed}/${width}/${height}/${model}）→ 提交 → 轮询 → /view 下载视频产物。
// 产物提取认 VHS 节点的 gifs/videos 键（见 comfyHistoryEntry）。
func (a *ComfyUIAdapter) TextToVideo(ctx context.Context, req *GenerateVideoRequest) (*GeneratedVideo, error) {
	return a.generateVideo(ctx, req, "")
}

// ImageToVideo 图生视频（i2v 变换，#74）：源视频先经 POST /upload/image 上传
// 为 ComfyUI 服务端输入文件（LoadImage 类节点不接受裸字节，先例同 ACE-Step
// 的 gradio 上传腿），再以 ${source} 占位符把服务端引用名注入 workflow——
// 首帧抽取交给 workflow 内的 VHS_LoadVideo 节点在服务端完成（纯 Go 抽帧
// 不可行下的取舍，取舍记录见票据 resolution）。
func (a *ComfyUIAdapter) ImageToVideo(ctx context.Context, req *GenerateVideoRequest) (*GeneratedVideo, error) {
	if len(req.SourceVideo) == 0 {
		return nil, fmt.Errorf("comfyui i2v request requires source video bytes (profile %q)", a.profile.Name)
	}
	uploaded, err := a.uploadSourceVideo(ctx, req.SourceVideo, req.SourceVideoFormat)
	if err != nil {
		return nil, err
	}
	return a.generateVideo(ctx, req, uploaded)
}

// generateVideo t2v/i2v 共用腿：渲染 → 提交 → 轮询 → 下载（source 为上传
// 后的服务端引用名，t2v 传空）。
func (a *ComfyUIAdapter) generateVideo(ctx context.Context, req *GenerateVideoRequest, source string) (*GeneratedVideo, error) {
	if strings.TrimSpace(a.profile.Workflow) == "" {
		return nil, fmt.Errorf("comfyui adapter requires a workflow template in profile %q (workflow field)", a.profile.Name)
	}
	width, height, err := comfySize(orDefaultSize(req.Size, comfyDefaultVideoSize))
	if err != nil {
		return nil, err
	}

	workflow, err := renderComfyWorkflow(a.profile.Workflow, req.Prompt, int(req.Seed), width, height, a.profile.Model, source)
	if err != nil {
		return nil, err
	}

	file, err := a.submitAndAwait(ctx, workflow)
	if err != nil {
		return nil, err
	}
	data, err := a.viewLimited(ctx, file, a.downloadLimit)
	if err != nil {
		return nil, fmt.Errorf("download comfyui output failed with %w", err)
	}
	return &GeneratedVideo{
		Data:   data,
		Seed:   req.Seed,
		Format: videoFormatOf(file.Filename, req.Format),
	}, nil
}

// orDefaultSize 空尺寸回退默认值（视频与图片缺省尺寸不同）。
func orDefaultSize(size, fallback string) string {
	if strings.TrimSpace(size) == "" {
		return fallback
	}
	return size
}

// videoFormatOf 推导产物容器格式：优先 history 产物文件名扩展名（服务端
// 实际产出为准），缺失回退请求期望值，再回退 mp4。
func videoFormatOf(filename, fallback string) string {
	if ext := strings.TrimPrefix(strings.ToLower(path.Ext(filename)), "."); ext != "" {
		return ext
	}
	if fallback != "" {
		return fallback
	}
	return "mp4"
}

// uploadSourceVideo 把源视频上传为 ComfyUI 服务端输入文件（multipart 字段
// image，覆盖同名文件——确定性文件名，重试复写不产生孤儿，CODING_STANDARDS
// 规则 5），返回 LoadImage/LoadVideo 类节点的输入引用值：
// 子目录非空时为「name [subfolder]」（ComfyUI 的文件引用约定）。
func (a *ComfyUIAdapter) uploadSourceVideo(ctx context.Context, data []byte, format string) (string, error) {
	ext := format
	if ext == "" {
		ext = "mp4"
	}
	name := "toresa-" + uuid.NewString() + "." + strings.TrimPrefix(ext, ".")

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

	rsp, err := a.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("upload comfyui source video failed with %w", err)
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
