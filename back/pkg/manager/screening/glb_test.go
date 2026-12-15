/**
 * @Time: 2026/12/15
 * @Author: jzechen
 * @File: glb_test.go
 * @Software: GoLand toresa
 */

package screening_test

import (
	"encoding/binary"
	"testing"

	"github.com/jzechen/toresa/pkg/manager/screening"
	"github.com/stretchr/testify/require"
)

// buildGLB 用给定 JSON chunk 组装最小合法 glb 容器（12 字节 header + JSON
// chunk，无 BIN chunk——面数解析只依赖 JSON）。
func buildGLB(t *testing.T, js []byte) []byte {
	t.Helper()
	out := make([]byte, 0, 20+len(js))
	out = append(out, "glTF"...)
	out = binary.LittleEndian.AppendUint32(out, 2)             // version
	out = binary.LittleEndian.AppendUint32(out, 0)             // length（占位，末尾回填）
	out = binary.LittleEndian.AppendUint32(out, uint32(len(js)))
	out = append(out, "JSON"...)
	out = append(out, js...)
	// JSON chunk 需 4 字节对齐（spec）：不足补空格
	for len(out)%4 != 0 {
		out = append(out, ' ')
	}
	binary.LittleEndian.PutUint32(out[8:12], uint32(len(out)))
	return out
}

// glbJSON 两个 mesh、共 3 个 primitive：24+36 顶点、72+2+36 索引（第二个
// primitive 无 indices，按 POSITION 数折算三角形；第三个 primitive mode=7
// 非三角形模式跳过）。
const glbJSON = `{
  "asset": {"version": "2.0"},
  "scenes": [{"nodes": [0]}],
  "nodes": [{"mesh": 0}],
  "meshes": [
    {"primitives": [
      {"mode": 4, "attributes": {"POSITION": 0}, "indices": 1},
      {"mode": 4, "attributes": {"POSITION": 2}}
    ]},
    {"primitives": [
      {"mode": 4, "attributes": {"POSITION": 3}, "indices": 4},
      {"mode": 7, "attributes": {"POSITION": 0}, "indices": 1}
    ]}
  ],
  "accessors": [
    {"type": "VEC3", "componentType": 5126, "count": 24},
    {"type": "SCALAR", "componentType": 5125, "count": 72},
    {"type": "VEC3", "componentType": 5126, "count": 36},
    {"type": "VEC3", "componentType": 5126, "count": 12},
    {"type": "SCALAR", "componentType": 5125, "count": 36}
  ]
}`

// TestParseGLB 合法 glb：面数 = Σ(indices count)/3 + 无 indices 的按
// POSITION 折算；顶点数 = Σ POSITION count。
func TestParseGLB(t *testing.T) {
	info, err := screening.ParseGLB(buildGLB(t, []byte(glbJSON)))
	require.NoError(t, err)
	// prim1: indices 72/3=24；prim2: 无 indices，POSITION 36/3=12；prim3: indices 36/3=12 → 48
	require.Equal(t, 48, info.Triangles)
	// POSITION：24+36+12 = 72
	require.Equal(t, 72, info.Vertices)
}

// TestParseGLBEmptyMeshes 空 meshes/无 accessors：合法但零面数（超薄模型，
// 规则层按面数阈值处置，不在此报错）。
func TestParseGLBEmptyMeshes(t *testing.T) {
	info, err := screening.ParseGLB(buildGLB(t, []byte(`{"asset": {"version": "2.0"}, "meshes": []}`)))
	require.NoError(t, err)
	require.Equal(t, 0, info.Triangles)
	require.Equal(t, 0, info.Vertices)
}

// TestParseGLBErrors 非法载荷报错：坏 magic、短 header、坏 JSON chunk、
// 截断的 chunk。
func TestParseGLBErrors(t *testing.T) {
	// 非 glb 魔数（PNG 头等）
	_, err := screening.ParseGLB([]byte("\x89PNG\r\n\x1a\n lots of bytes here"))
	require.ErrorContains(t, err, "not a glb")

	// 短于 12 字节 header
	_, err = screening.ParseGLB([]byte("glTF\x02\x00"))
	require.ErrorContains(t, err, "too short")

	// JSON chunk 解析失败
	_, err = screening.ParseGLB(buildGLB(t, []byte(`{"meshes": [`)))
	require.ErrorContains(t, err, "json chunk")

	// glTF 版本非 2
	bad := buildGLB(t, []byte(`{"meshes": []}`))
	binary.LittleEndian.PutUint32(bad[4:8], 1)
	_, err = screening.ParseGLB(bad)
	require.ErrorContains(t, err, "version")

	// 声明长度超出实际载荷（截断文件）
	trunc := buildGLB(t, []byte(`{"meshes": []}`))
	binary.LittleEndian.PutUint32(trunc[8:12], uint32(len(trunc))+100)
	_, err = screening.ParseGLB(trunc)
	require.ErrorContains(t, err, "length")
}
