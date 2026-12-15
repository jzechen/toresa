/**
 * @Time: 2026/12/15
 * @Author: jzechen
 * @File: comfyui_video_internal_test.go
 * @Software: GoLand toresa
 */

package generation

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestComfyUIVideoDownloadOverLimit 视频产物超过 /view 下载上限：报错，
// 不做无界 ReadAll（评审规则 7）。用内部测试把上限调小，避免在测试里
// 实际生成 256MiB 响应体。
func TestComfyUIVideoDownloadOverLimit(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/prompt", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"prompt_id": "p1"}`))
	})
	mux.HandleFunc("/history/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"p1": {"status": {"status_str": "success", "completed": true}, "outputs": {"9": {"gifs": [{"filename": "out.mp4", "subfolder": "", "type": "output"}]}}}}`))
	})
	mux.HandleFunc("/view", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(make([]byte, 64))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	a := NewComfyUIAdapter(ProviderProfile{
		Name:     "comfyui-video",
		Type:     "generate",
		BaseURL:  srv.URL,
		Adapter:  AdapterNameComfyUI,
		Workflow: `{"9": {"class_type": "VHS_VideoCombine", "inputs": {"images": ["8", 0]}}}`,
	})
	a.downloadLimit = 32 // 测试内收窄上限（构造期缺省 maxGeneratedVideoSize）

	_, err := a.TextToVideo(context.Background(), &GenerateVideoRequest{Prompt: "p", Seed: 1})
	require.ErrorContains(t, err, "exceeds")
}
