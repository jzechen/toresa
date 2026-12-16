/**
 * @Time: 2026/12/16 14:00
 * @Author: jzechen
 * @File: source_test.go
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

// sourceFileStub 记录 GetSourceMaterialFile 收到的原始 Range 头，返回预设结果。
type sourceFileStub struct {
	services.Interface
	rsp      *dto.SourceFileRsp
	gotRange string
}

func (s *sourceFileStub) GetSourceMaterialFile(_ context.Context, req *dto.GetSourceMaterialReq) (*dto.SourceFileRsp, error) {
	s.gotRange = req.Range
	return s.rsp, nil
}

// TestSourceFileRangeResponses 源素材文件端点的 Range 契约（与素材文件端点同构）：
// 合法片段 206 + Content-Range，整文件 200，Range 头原样进入服务层。
func TestSourceFileRangeResponses(t *testing.T) {
	full := func() *dto.SourceFileRsp {
		return &dto.SourceFileRsp{Data: []byte("0123456789"), ContentType: "video/mp4", TotalSize: 10}
	}
	partial := func() *dto.SourceFileRsp {
		return &dto.SourceFileRsp{Data: []byte("2345"), ContentType: "video/mp4", TotalSize: 10, Start: 2, Partial: true}
	}

	tests := []struct {
		name             string
		rangeHeader      string
		rsp              *dto.SourceFileRsp
		wantStatus       int
		wantBody         string
		wantContentRange string
	}{
		{name: "no range keeps whole file", rsp: full(), wantStatus: http.StatusOK, wantBody: "0123456789"},
		{name: "valid range returns partial", rangeHeader: "bytes=2-5", rsp: partial(), wantStatus: http.StatusPartialContent, wantBody: "2345", wantContentRange: "bytes 2-5/10"},
		{name: "unsatisfiable range falls back to whole file", rangeHeader: "bytes=99-", rsp: full(), wantStatus: http.StatusOK, wantBody: "0123456789"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := &sourceFileStub{rsp: tt.rsp}
			h := NewGinEngine(stub).CreateHandler()

			req := httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/sources/src-1/file", nil)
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

// sourceZipStub 记录 GetSourceZipEntry 收到的通配符路径，返回预设条目。
type sourceZipStub struct {
	services.Interface
	rsp      *dto.SourceZipEntryRsp
	gotPath  string
	gotSrcID string
}

func (s *sourceZipStub) GetSourceZipEntry(_ context.Context, req *dto.GetSourceZipEntryReq) (*dto.SourceZipEntryRsp, error) {
	s.gotPath = req.Path
	s.gotSrcID = req.SourceID
	return s.rsp, nil
}

// TestSourceZipEntryHandlerWiring zip 条目端点的路由装配：通配符路径（含前导
// 斜杠）与 sourceID 原样进入服务层，条目按 200 + Content-Type 直出。
func TestSourceZipEntryHandlerWiring(t *testing.T) {
	stub := &sourceZipStub{rsp: &dto.SourceZipEntryRsp{Data: []byte(`{}`), ContentType: "model/gltf+json"}}
	h := NewGinEngine(stub).CreateHandler()

	req := httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/sources/src-1/files/textures/diffuse.png", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "model/gltf+json", rec.Header().Get("Content-Type"))
	require.Equal(t, "/textures/diffuse.png", stub.gotPath)
	require.Equal(t, "src-1", stub.gotSrcID)

	// 根路径（/files/）：通配符为 /
	req = httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/sources/src-1/files/", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "/", stub.gotPath)
}
