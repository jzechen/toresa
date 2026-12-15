/**
 * @Time: 2026/12/15
 * @Author: jzechen
 * @File: comfyui_model_test.go
 * @Software: GoLand toresa
 */

package generation_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/jzechen/toresa/pkg/manager/generation"
	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// 图生 3D（#75）：ComfyUIAdapter 的 ModelGenerator 能力接口链路。
// fake 按假定的 Hunyuan3D workflow 协议响应：/upload/image 上传源图、
// /prompt 提交 workflow、/history 产出 glb 与快照 PNG（产物键名按通用扫描
// 断言，不锁定具体节点键——真机键名见 docs/integrations/comfyui-adapter.md
// 的核对项）。

// testGLBBytes 最小 glTF 二进制（12 字节 header + JSON chunk 头），仅作
// 载荷回放断言，不要求可解析。
var testGLBBytes = append([]byte("glTF\x02\x00\x00\x00"), make([]byte, 16)...)

// fakeComfyUI3D 图生 3D 假服务端：记录上传的源图与提交的 workflow，
// history 按 outputs3D 内容返回，/view 按文件名回放字节。
type fakeComfyUI3D struct {
	mu         sync.Mutex
	server     *httptest.Server
	uploads    [][]byte                 // /upload/image 收到的源图字节
	uploadNms  []string                 // /upload/image 收到的文件名（确定性断言）
	prompts    []map[string]interface{} // 提交的 workflow
	history    string                   // history 响应体模板（%s = promptID）
	viewByFile map[string][]byte        // /view 按文件名回放
	failUpload bool
	pend       bool // history 恒返回空（覆盖等待上限用）
}

func newFakeComfyUI3D(t *testing.T) *fakeComfyUI3D {
	t.Helper()
	f := &fakeComfyUI3D{viewByFile: map[string][]byte{}}
	mux := http.NewServeMux()

	mux.HandleFunc("/upload/image", func(w http.ResponseWriter, r *http.Request) {
		if f.failUpload {
			http.Error(w, "injected upload failure", http.StatusInternalServerError)
			return
		}
		require.Equal(t, http.MethodPost, r.Method)
		require.NoError(t, r.ParseMultipartForm(32<<20))
		file, header, err := r.FormFile("image")
		require.NoError(t, err)
		defer file.Close()
		raw, err := io.ReadAll(file)
		require.NoError(t, err)
		f.mu.Lock()
		f.uploads = append(f.uploads, raw)
		f.uploadNms = append(f.uploadNms, header.Filename)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name": "input.png", "subfolder": ""}`))
	})

	mux.HandleFunc("/prompt", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Prompt map[string]interface{} `json:"prompt"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		f.mu.Lock()
		f.prompts = append(f.prompts, body.Prompt)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"prompt_id": "m3d-1", "number": 1}`))
	})

	mux.HandleFunc("/history/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.pend {
			_, _ = w.Write([]byte(`{}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(f.history))
	})

	mux.HandleFunc("/view", func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Query().Get("filename")
		data, ok := f.viewByFile[name]
		require.True(t, ok, "unexpected /view filename %q", name)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(data)
	})

	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

// modelWorkflow 模型 workflow 模板：LoadImage 引上传的源图（${image}），
// Hunyuan3D 出 mesh，SaveGLB 落 glb、SaveImage 落快照 PNG。
const modelWorkflow = `{
  "10": {"class_type": "LoadImage", "inputs": {"image": "${source}"}},
  "1": {"class_type": "Hunyuan3Dv2", "inputs": {"image": ["10", 0], "seed": "${seed}"}},
  "20": {"class_type": "SaveGLB", "inputs": {"mesh": ["1", 0], "filename_prefix": "toresa3d"}},
  "21": {"class_type": "SaveImage", "inputs": {"filename_prefix": "toresa3d", "images": ["1", 1]}}
}`

// history3D 按 outputs3D 组装 history 响应（entry 已 completed）。
func (f *fakeComfyUI3D) historyWith(outputs string) {
	f.mu.Lock()
	f.history = `{"m3d-1": {"status": {"status_str": "success", "completed": true, "messages": []}, "outputs": ` + outputs + `}}`
	f.mu.Unlock()
}

// model3DProfile 返回指向该 fake 的 comfyui profile（model workflow 模板）。
func (f *fakeComfyUI3D) model3DProfile() generation.ProviderProfile {
	return generation.ProviderProfile{
		Name:     "comfyui-3d",
		Type:     "generate",
		BaseURL:  f.server.URL,
		Model:    "hunyuan3d-2mini",
		Adapter:  "comfyui",
		Workflow: modelWorkflow,
	}
}

// uploaded 记录的源图字节（副本）。
func (f *fakeComfyUI3D) uploaded() [][]byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]byte(nil), f.uploads...)
}

// uploadNames 记录的上传文件名（副本）。
func (f *fakeComfyUI3D) uploadNames() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.uploadNms...)
}

// TestComfyUIGenerateModel 全链路：上传源图 → 提交 workflow（${image}/${seed}
// 注入）→ 轮询 history → 下载 glb 与快照 PNG。
func TestComfyUIGenerateModel(t *testing.T) {
	fake := newFakeComfyUI3D(t)
	fake.viewByFile["mesh_00001_.glb"] = testGLBBytes
	fake.viewByFile["toresa3d_00001_.png"] = fakePNG
	// 产物键不叫 images（Hunyuan3D 类节点键名依节点而定）：glb 在自定键下，
	// 快照在 images 下——提取按通用文件扫描，不锁定键名
	fake.historyWith(`{"20": {"gltf": [{"filename": "mesh_00001_.glb", "subfolder": "", "type": "output"}]},
		"21": {"images": [{"filename": "toresa3d_00001_.png", "subfolder": "", "type": "output"}]}}`)

	gen := generation.NewComfyUIAdapter(fake.model3DProfile())
	var mg generation.ModelGenerator = gen // 能力接口断言（编译期形状）

	out, err := mg.GenerateModel(context.Background(), &generation.GenerateModelRequest{
		SourceImage: fakePNG,
		Seed:        7,
	})
	require.NoError(t, err)
	require.Equal(t, testGLBBytes, out.Data)
	require.Equal(t, "glb", out.Format)
	require.Equal(t, fakePNG, out.Snapshot, "快照 PNG 随产物一并提取")
	require.EqualValues(t, 7, out.Seed)

	// 上传的源图原样到达 /upload/image
	require.Equal(t, [][]byte{fakePNG}, fake.uploaded())

	// 提交的 workflow：${image} 替换为上传响应的文件名、${seed} 为数字
	require.Len(t, fake.prompts, 1)
	load := fake.prompts[0]["10"].(map[string]interface{})["inputs"].(map[string]interface{})
	require.Equal(t, "input.png", load["image"])
	h3d := fake.prompts[0]["1"].(map[string]interface{})["inputs"].(map[string]interface{})
	seed, ok := h3d["seed"].(float64)
	require.True(t, ok, "seed 占位符必须替换为数字, got %T", h3d["seed"])
	require.EqualValues(t, 7, seed)
}

// TestComfyUIModelUploadDeterministicName 上传文件名确定性（评审规则 5）：
// 同一源素材的多次生成（重试/多变体）上传同名输入文件，服务端覆盖不产生
// 孤儿；文件名由源素材 ID 决定，不同源素材互不复用。
func TestComfyUIModelUploadDeterministicName(t *testing.T) {
	fake := newFakeComfyUI3D(t)
	fake.viewByFile["mesh_00001_.glb"] = testGLBBytes
	fake.historyWith(`{"20": {"gltf": [{"filename": "mesh_00001_.glb", "subfolder": "", "type": "output"}]}}`)
	gen := generation.NewComfyUIAdapter(fake.model3DProfile())

	for i := 0; i < 2; i++ {
		_, err := gen.GenerateModel(context.Background(), &generation.GenerateModelRequest{
			SourceImage: fakePNG,
			Seed:        int64(i),
			SourceID:    "665f1c0a9d3e2b4c8a7f0123",
		})
		require.NoError(t, err)
	}
	names := fake.uploadNames()
	require.Len(t, names, 2)
	require.Equal(t, names[0], names[1], "同一源素材重试必须复用同一输入文件名（覆盖语义）")
	require.Equal(t, "toresa-665f1c0a9d3e2b4c8a7f0123.png", names[0], "确定性文件名 toresa-<sourceID>.<ext>")
}

// TestComfyUIModelGltfOutputNotAccepted 初筛的 ParseGLB 只解析 glb 二进制
// 容器（screening.ParseGLB），.gltf 产物入库后必被自动淘汰——接受即自败。
// history 只有 .gltf 产物时报「无模型产物」，模板应落 SaveGLB（glb）。
func TestComfyUIModelGltfOutputNotAccepted(t *testing.T) {
	fake := newFakeComfyUI3D(t)
	fake.historyWith(`{"20": {"gltf": [{"filename": "mesh_00001_.gltf", "subfolder": "", "type": "output"}]}}`)
	gen := generation.NewComfyUIAdapter(fake.model3DProfile())

	_, err := gen.GenerateModel(context.Background(), &generation.GenerateModelRequest{
		SourceImage: fakePNG,
		Seed:        1,
	})
	require.ErrorContains(t, err, "produced no model output")
}

// TestComfyUIGenerateModelErrors 故障路径：模板缺失、空源图、上传失败、
// 完成但无模型产物（立即报错不空等）。
func TestComfyUIGenerateModelErrors(t *testing.T) {
	ctx := context.Background()

	// workflow 模板缺失
	noWF := newFakeComfyUI3D(t)
	p := noWF.model3DProfile()
	p.Workflow = ""
	gen := generation.NewComfyUIAdapter(p)
	_, err := gen.GenerateModel(ctx, &generation.GenerateModelRequest{SourceImage: fakePNG, Seed: 1})
	require.ErrorContains(t, err, "requires a workflow template")

	// 空源图：构造请求即报错，不发起上传
	fake := newFakeComfyUI3D(t)
	fake.historyWith(`{"20": {"gltf": [{"filename": "m.glb", "subfolder": "", "type": "output"}]}}`)
	gen = generation.NewComfyUIAdapter(fake.model3DProfile())
	_, err = gen.GenerateModel(ctx, &generation.GenerateModelRequest{SourceImage: nil, Seed: 1})
	require.ErrorContains(t, err, "source image")
	require.Empty(t, fake.uploaded())

	// 上传失败
	failUp := newFakeComfyUI3D(t)
	failUp.failUpload = true
	gen = generation.NewComfyUIAdapter(failUp.model3DProfile())
	_, err = gen.GenerateModel(ctx, &generation.GenerateModelRequest{SourceImage: fakePNG, Seed: 1})
	require.ErrorContains(t, err, "upload")

	// 完成但无 .glb 产物：立即报错，不空等到超时（白占模态域槽）
	noModel := newFakeComfyUI3D(t)
	noModel.historyWith(`{"21": {"images": [{"filename": "toresa3d_00001_.png", "subfolder": "", "type": "output"}]}}`)
	gen = generation.NewComfyUIAdapter(noModel.model3DProfile())
	_, err = gen.GenerateModel(ctx, &generation.GenerateModelRequest{SourceImage: fakePNG, Seed: 1})
	require.ErrorContains(t, err, "produced no model output")

	// 模板残留未知占位符：提交前即失败，不进服务端
	badTpl := newFakeComfyUI3D(t)
	p2 := badTpl.model3DProfile()
	p2.Workflow = `{"1": {"class_type": "Hunyuan3Dv2", "inputs": {"image": "${oops}"}}}`
	gen = generation.NewComfyUIAdapter(p2)
	_, err = gen.GenerateModel(ctx, &generation.GenerateModelRequest{SourceImage: fakePNG, Seed: 1})
	require.ErrorContains(t, err, "unresolved placeholder")
	require.Empty(t, badTpl.prompts)
}
