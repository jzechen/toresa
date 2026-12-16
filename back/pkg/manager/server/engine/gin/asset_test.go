/**
 * @Time: 2026/12/16 10:00
 * @Author: jzechen
 * @File: asset_test.go
 * @Software: GoLand toresa
 */

package gin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/jzechen/toresa/pkg/manager/services"
	"github.com/stretchr/testify/require"
)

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
