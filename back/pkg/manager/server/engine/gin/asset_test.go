/**
 * @Time: 2026/12/16 10:00
 * @Author: jzechen
 * @File: asset_test.go
 * @Software: GoLand toresa
 */

package gin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/jzechen/toresa/pkg/manager/services"
	"github.com/stretchr/testify/require"
)

// doGinJSON 发起 GET 并返回响应体（路由层补全断言用）。
func doGinJSON(t *testing.T, h http.Handler, path string) []byte {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
	return rec.Body.Bytes()
}

// assetURLsStub 返回预设的变体/上架列表，用于断言路由层 URL 补全。
type assetURLsStub struct {
	services.Interface
	trace    *dto.MaterialTraceRsp
	variants *dto.ListVariantsRsp
	browse   *dto.BrowseAssetsRsp
}

func (s *assetURLsStub) GetMaterialTrace(_ context.Context, _ *dto.GetMaterialTraceReq) (*dto.MaterialTraceRsp, error) {
	return s.trace, nil
}

func (s *assetURLsStub) ListVariants(_ context.Context, _ *dto.ListVariantsReq) (*dto.ListVariantsRsp, error) {
	return s.variants, nil
}

func (s *assetURLsStub) BrowseAssets(_ context.Context, _ *dto.BrowseAssetsReq) (*dto.BrowseAssetsRsp, error) {
	return s.browse, nil
}

// assetURLChecks 对响应里的每个变体断言 fileURL/snapshotURL 路由层补全。
func assetURLChecks(t *testing.T, body []byte, assetIDs []string) {
	t.Helper()
	var envelope struct {
		Data struct {
			Assets []struct {
				AssetID     string `json:"assetID"`
				MediaType   string `json:"mediaType"`
				FileURL     string `json:"fileURL"`
				SnapshotURL string `json:"snapshotURL"`
			} `json:"assets"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &envelope))
	require.Len(t, envelope.Data.Assets, len(assetIDs))
	for i, asset := range envelope.Data.Assets {
		require.Equal(t, assetIDs[i], asset.AssetID)
		require.Equal(t, "/v1/collector/manager/material/assets/"+asset.AssetID+"/file", asset.FileURL)
		require.Equal(t, "/v1/collector/manager/material/assets/"+asset.AssetID+"/snapshot", asset.SnapshotURL)
	}
}

// TestAssetRouteFilledURLs 素材文件/快照地址由路由层补全（先例：thumbnailURL、
// browseAssets 的 fileURL/downloadURL）：trace、variants 与上架浏览三类响应
// 的变体都带 fileURL 与 snapshotURL，服务层只出业务字段。
func TestAssetRouteFilledURLs(t *testing.T) {
	stub := &assetURLsStub{
		trace: &dto.MaterialTraceRsp{
			Assets: []dto.AssetRsp{
				{AssetID: "a-1", MediaType: "image"},
				{AssetID: "a-2", MediaType: "model"},
			},
		},
		variants: &dto.ListVariantsRsp{
			Assets: []dto.AssetRsp{{AssetID: "b-1", MediaType: "model"}},
		},
		browse: &dto.BrowseAssetsRsp{
			Assets: []dto.PublishedAssetRsp{{AssetID: "c-1", MediaType: "model"}},
		},
	}
	h := NewGinEngine(stub).CreateHandler()

	assetURLChecks(t, doGinJSON(t, h, "/v1/collector/manager/material/trace/src-1"), []string{"a-1", "a-2"})
	assetURLChecks(t, doGinJSON(t, h, "/v1/collector/manager/material/sources/src-1/variants"), []string{"b-1"})

	// 上架浏览：fileURL/downloadURL 之外补充 snapshotURL
	var envelope struct {
		Data struct {
			Assets []struct {
				AssetID     string `json:"assetID"`
				FileURL     string `json:"fileURL"`
				DownloadURL string `json:"downloadURL"`
				SnapshotURL string `json:"snapshotURL"`
			} `json:"assets"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(doGinJSON(t, h, "/v1/collector/manager/material/assets"), &envelope))
	require.Len(t, envelope.Data.Assets, 1)
	published := envelope.Data.Assets[0]
	require.Equal(t, "c-1", published.AssetID)
	require.Equal(t, "/v1/collector/manager/material/assets/c-1/file", published.FileURL)
	require.Equal(t, "/v1/collector/manager/material/assets/c-1/download", published.DownloadURL)
	require.Equal(t, "/v1/collector/manager/material/assets/c-1/snapshot", published.SnapshotURL)
}

// assetFileStub 记录 GetAssetFile 收到的原始 Range 头，并返回预设结果。
type assetFileStub struct {
	services.Interface
	rsp      *dto.AssetFileRsp
	gotRange string
}

func (s *assetFileStub) GetAssetFile(_ context.Context, req *dto.GetAssetFileReq) (*dto.AssetFileRsp, error) {
	s.gotRange = req.Range
	return s.rsp, nil
}

// TestAssetFileRangeResponses 文件端点的 HTTP Range 契约：合法片段返回
// 206 + Content-Range，整文件保持 200；服务层判定回退（非法/越界）时即使
// 请求带 Range 头也按 200 整文件返回。Range 头原样进入服务层解析。
func TestAssetFileRangeResponses(t *testing.T) {
	full := func() *dto.AssetFileRsp {
		return &dto.AssetFileRsp{Data: []byte("0123456789"), ContentType: "audio/wav", TotalSize: 10}
	}
	partial := func() *dto.AssetFileRsp {
		return &dto.AssetFileRsp{Data: []byte("2345"), ContentType: "audio/wav", TotalSize: 10, Start: 2, Partial: true}
	}

	tests := []struct {
		name             string
		rangeHeader      string
		rsp              *dto.AssetFileRsp
		wantStatus       int
		wantBody         string
		wantContentRange string
	}{
		{name: "no range keeps whole file", rsp: full(), wantStatus: http.StatusOK, wantBody: "0123456789"},
		{name: "valid range returns partial", rangeHeader: "bytes=2-5", rsp: partial(), wantStatus: http.StatusPartialContent, wantBody: "2345", wantContentRange: "bytes 2-5/10"},
		{name: "invalid range falls back to whole file", rangeHeader: "bytes=99-", rsp: full(), wantStatus: http.StatusOK, wantBody: "0123456789"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := &assetFileStub{rsp: tt.rsp}
			h := NewGinEngine(stub).CreateHandler()

			req := httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/assets/a-1/file", nil)
			if tt.rangeHeader != "" {
				req.Header.Set("Range", tt.rangeHeader)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			require.Equal(t, tt.wantStatus, rec.Code, "body: %s", rec.Body.String())
			require.Equal(t, tt.wantBody, rec.Body.String())
			require.Equal(t, "bytes", rec.Header().Get("Accept-Ranges"))
			require.Equal(t, tt.wantContentRange, rec.Header().Get("Content-Range"))
			require.Equal(t, tt.rangeHeader, stub.gotRange, "raw Range header should reach the service")
		})
	}
}
