/**
 * @Time: 2026/12/15
 * @Author: jzechen
 * @File: glb.go
 * @Software: GoLand toresa
 */

package screening

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
)

// glb 容器常量（glTF 2.0 spec：12 字节 header + chunk 序列）。
var glbMagic = [4]byte{'g', 'l', 'T', 'F'}

const (
	glbVersion       = 2
	glbChunkJSON     = 0x4E4F534A // "JSON"
	glbModeTriangles = 4          // primitive.mode 缺省即 4（TRIANGLES）
)

// GlbInfo glb 可解析出的几何规模（3D 初筛规则层的输入，#71：规则=
// glb 可解析/面数/文件大小；纯 Go 解析，无 cgo/三方依赖——镜像 audio.go
// 的定位）。
type GlbInfo struct {
	// Triangles 三角形数：Σ(indices accessor count)/3；无 indices 的
	// primitive 按 POSITION accessor count/3 折算，非三角形模式跳过
	Triangles int
	// Vertices 顶点数：Σ POSITION accessor count
	Vertices int
}

// glbJSONChunk glTF JSON 结构的最小子集：面数解析只关心 meshes/accessors。
type glbJSONChunk struct {
	Meshes []struct {
		Primitives []struct {
			Mode       *int `json:"mode"` // 缺省 4（TRIANGLES），指针区分「未写」与 0（POINTS）
			Attributes struct {
				Position *int `json:"POSITION"`
			} `json:"attributes"`
			Indices *int `json:"indices"`
		} `json:"primitives"`
	} `json:"meshes"`
	Accessors []struct {
		Count int `json:"count"`
	} `json:"accessors"`
}

// ParseGLB 解析 glTF 二进制容器（glb）：校验 header 与 JSON chunk，统计
// 三角形/顶点数。非 glb 载荷（坏 magic/截断/坏 JSON chunk）报错——规则层
// 据此淘汰（网格模型不可解析是硬缺陷，与图片解码失败跳过不同：模型没有
// 后续云端打分兜底产物本身，快照打分的是预览图）。
func ParseGLB(data []byte) (GlbInfo, error) {
	if len(data) < 12 {
		return GlbInfo{}, fmt.Errorf("glb payload too short (%d bytes)", len(data))
	}
	if data[0] != glbMagic[0] || data[1] != glbMagic[1] || data[2] != glbMagic[2] || data[3] != glbMagic[3] {
		return GlbInfo{}, fmt.Errorf("payload is not a glb (bad magic)")
	}
	if v := binary.LittleEndian.Uint32(data[4:8]); v != glbVersion {
		return GlbInfo{}, fmt.Errorf("unsupported glb version %d (want 2)", v)
	}
	declared := binary.LittleEndian.Uint32(data[8:12])
	if uint64(declared) > uint64(len(data)) {
		return GlbInfo{}, fmt.Errorf("glb declared length %d exceeds payload %d (truncated file)", declared, len(data))
	}

	// 第一个 chunk 必须是 JSON chunk（spec），BIN chunk 不参与面数解析
	off := 12
	if len(data) < off+8 {
		return GlbInfo{}, fmt.Errorf("glb has no chunk header")
	}
	chunkLen := int(binary.LittleEndian.Uint32(data[off : off+4]))
	chunkType := binary.LittleEndian.Uint32(data[off+4 : off+8])
	if chunkType != glbChunkJSON {
		return GlbInfo{}, fmt.Errorf("glb first chunk is not JSON")
	}
	off += 8
	if chunkLen < 0 || off+chunkLen > len(data) {
		return GlbInfo{}, fmt.Errorf("glb json chunk overruns payload")
	}

	var doc glbJSONChunk
	if err := json.Unmarshal(data[off:off+chunkLen], &doc); err != nil {
		return GlbInfo{}, fmt.Errorf("decode glb json chunk failed with %w", err)
	}

	var info GlbInfo
	for _, mesh := range doc.Meshes {
		for _, prim := range mesh.Primitives {
			mode := glbModeTriangles
			if prim.Mode != nil {
				mode = *prim.Mode
			}
			if mode != glbModeTriangles {
				continue
			}
			posCount := 0
			if prim.Attributes.Position != nil && *prim.Attributes.Position >= 0 && *prim.Attributes.Position < len(doc.Accessors) {
				posCount = doc.Accessors[*prim.Attributes.Position].Count
			}
			info.Vertices += posCount
			if prim.Indices != nil && *prim.Indices >= 0 && *prim.Indices < len(doc.Accessors) {
				info.Triangles += doc.Accessors[*prim.Indices].Count / 3
			} else {
				info.Triangles += posCount / 3
			}
		}
	}
	return info, nil
}
