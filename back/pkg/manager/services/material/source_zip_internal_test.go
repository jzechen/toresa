/**
 * @Time: 2026/12/16 13:00
 * @Author: jzechen
 * @File: source_zip_internal_test.go
 * @Software: GoLand toresa
 */

package material

// 票 #114 zip 条目路径规范化纯函数：拒绝 `..`、绝对路径、反斜杠与 NUL；
// 安全的相对路径返回去前导斜杠的干净形态（gin 通配符含前导 /）。

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCleanZipEntryPath(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
		ok   bool
	}{
		{name: "root slash", raw: "/", want: "", ok: true},
		{name: "empty", raw: "", want: "", ok: true},
		{name: "plain entry", raw: "/model.gltf", want: "model.gltf", ok: true},
		{name: "entry without leading slash", raw: "model.gltf", want: "model.gltf", ok: true},
		{name: "nested entry", raw: "/textures/diffuse.png", want: "textures/diffuse.png", ok: true},
		{name: "dot segment collapses", raw: "/textures/./diffuse.png", want: "textures/diffuse.png", ok: true},
		{name: "double slash collapses", raw: "/textures//diffuse.png", want: "textures/diffuse.png", ok: true},
		{name: "parent traversal", raw: "/../secret.txt", ok: false},
		{name: "encoded parent traversal", raw: "/%2e%2e/secret.txt", ok: false},
		{name: "inner traversal", raw: "/a/../../secret.txt", ok: false},
		{name: "bare dotdot", raw: "/..", ok: false},
		{name: "absolute path", raw: "//etc/passwd", ok: false},
		{name: "backslash separator", raw: `/textures\..\secret.txt`, ok: false},
		{name: "nul byte", raw: "/model.gltf\x00.png", ok: false},
		{name: "dot only", raw: "/.", ok: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := cleanZipEntryPath(tt.raw)
			if tt.ok {
				require.True(t, ok, "path %q should be accepted", tt.raw)
				require.Equal(t, tt.want, got)
			} else {
				require.False(t, ok, "path %q should be rejected", tt.raw)
			}
		})
	}
}

func TestZipEntryContentType(t *testing.T) {
	require.Equal(t, "model/gltf+json", zipEntryContentType("model.gltf"))
	require.Equal(t, "image/png", zipEntryContentType("textures/diffuse.png"))
	require.Equal(t, "image/jpeg", zipEntryContentType("textures/base.jpg"))
	require.Equal(t, "image/webp", zipEntryContentType("textures/normal.webp"))
	require.Equal(t, "application/octet-stream", zipEntryContentType("model.bin"))
	require.Equal(t, "application/octet-stream", zipEntryContentType("textures/unknown.xyz"))
}
