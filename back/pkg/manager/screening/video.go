/**
 * @Time: 2026/12/15
 * @Author: jzechen
 * @File: video.go
 * @Software: GoLand toresa
 */

package screening

import (
	"encoding/binary"
	"fmt"
	"math"
)

// 视频初筛的容器元数据解析（#74 三件套第一层「可解码/时长/分辨率」规则）。
//
// 取舍（票-resolution 记录）：纯 Go 抽帧（解 H.264/VP9）不可行且部署约束禁
// ffmpeg CLI，视频 v1 的规则层降级为**容器级解析**——只走 box/EBML 结构取
// 时长与分辨率，不解码任何帧。容器解析失败 = 不可解码（生成链路产物必然是
// 合法 mp4/webm，解析失败说明产物坏了，规则淘汰）；打分层不依赖本地解码，
// 视频字节直接交云端 vl（video_url，#74）；指纹层 v1 缺席（Asset.Vfp 恒 0，
// 判重跳过，取舍同上）。

// VideoStats 视频规则检测结果：容器时长与分辨率。取不到的字段为 0，
// 规则层对 0 跳过对应规则（与音频不可解码跳过规则同构）。
type VideoStats struct {
	// DurationMs 时长（毫秒）
	DurationMs int
	// Width/Height 视频分辨率（像素）
	Width  int
	Height int
}

// DecodeVideoMeta 解析视频容器元数据（纯 Go，不涉编解码）：mp4 走 box 遍历
// （mvhd 时长、tkhd 宽高），webm 走最小 EBML 解析（TimestampScale+Duration、
// PixelWidth/PixelHeight）。不是合法 mp4/webm 容器返回错误（规则层按
// 「不可解码」淘汰）。
func DecodeVideoMeta(data []byte) (*VideoStats, error) {
	if len(data) >= 12 && string(data[4:8]) == "ftyp" {
		return decodeMp4Meta(data)
	}
	if len(data) >= 4 && data[0] == 0x1A && data[1] == 0x45 && data[2] == 0xDF && data[3] == 0xA3 {
		return decodeWebMMeta(data)
	}
	return nil, fmt.Errorf("not an mp4/webm container")
}

// ---- mp4：ISO BMFF box 遍历 ----

// decodeMp4Meta 遍历顶层 box 找 moov，从 mvhd 取时长、tkhd 取分辨率。
// 只读结构字段，不解码媒体数据；坏结构（box 越界/moov 缺失）报错。
func decodeMp4Meta(data []byte) (*VideoStats, error) {
	moov, err := findMp4Box(data, "moov")
	if err != nil {
		return nil, err
	}
	stats := &VideoStats{}

	// mvhd：movie 时长。version 0 的 timescale/duration 为 32bit，
	// version 1（64bit 时间戳形态）为 32/64。
	if mvhd, err := findMp4Box(moov, "mvhd"); err == nil {
		version := mvhd[0]
		if version == 1 {
			if len(mvhd) < 28 {
				return nil, fmt.Errorf("mp4 mvhd truncated")
			}
			timescale := binary.BigEndian.Uint32(mvhd[20:24])
			duration := binary.BigEndian.Uint64(mvhd[24:32])
			stats.DurationMs = mp4DurationMs(timescale, duration)
		} else {
			if len(mvhd) < 20 {
				return nil, fmt.Errorf("mp4 mvhd truncated")
			}
			timescale := binary.BigEndian.Uint32(mvhd[12:16])
			duration := binary.BigEndian.Uint32(mvhd[16:20])
			stats.DurationMs = mp4DurationMs(timescale, uint64(duration))
		}
	}

	// tkhd：宽高为 box 末 8 字节（16.16 定点）；音轨的 tkhd 宽高为 0，
	// 取所有轨道的最大值即视频轨（视频轨道尺寸恒 ≥ 音频轨道的 0）
	pos := 0
	for pos+8 <= len(moov) {
		box, ok := mp4BoxAt(moov, pos)
		if !ok {
			break
		}
		if string(box[4:8]) == "trak" {
			if tkhd, err := findMp4Box(box[8:], "tkhd"); err == nil && len(tkhd) >= 8 {
				w := binary.BigEndian.Uint32(tkhd[len(tkhd)-8 : len(tkhd)-4])
				h := binary.BigEndian.Uint32(tkhd[len(tkhd)-4:])
				if v := int(w >> 16); v > stats.Width {
					stats.Width = v
				}
				if v := int(h >> 16); v > stats.Height {
					stats.Height = v
				}
			}
		}
		pos += len(box)
	}
	return stats, nil
}

// findMp4Box 在数据中返回第一个指定类型的 box 体（不含 8 字节头）。
func findMp4Box(data []byte, typ string) ([]byte, error) {
	pos := 0
	for pos+8 <= len(data) {
		box, ok := mp4BoxAt(data, pos)
		if !ok {
			break
		}
		if string(box[4:8]) == typ {
			return box[8:], nil
		}
		pos += len(box)
	}
	return nil, fmt.Errorf("mp4 %s box missing", typ)
}

// mp4BoxAt 取 pos 处的完整 box 字节切片（共享底层数组）；size=0 表示到
// 文件尾，size=1 时读 64bit largesize。结构非法返回 false。
func mp4BoxAt(data []byte, pos int) ([]byte, bool) {
	if pos+8 > len(data) {
		return nil, false
	}
	size := int(binary.BigEndian.Uint32(data[pos : pos+4]))
	header := 8
	switch size {
	case 0:
		size = len(data) - pos // 到文件尾
	case 1:
		if pos+16 > len(data) {
			return nil, false
		}
		size = int(binary.BigEndian.Uint64(data[pos+8 : pos+16]))
		header = 16
	}
	if size < header || pos+size > len(data) {
		return nil, false
	}
	return data[pos : pos+size], true
}

func mp4DurationMs(timescale uint32, duration uint64) int {
	if timescale == 0 {
		return 0
	}
	return int(duration * 1000 / uint64(timescale))
}

// ---- webm：最小 EBML 解析 ----

// decodeWebMMeta 最小 EBML 遍历：Segment → Info（TimestampScale/Duration）与
// TrackEntry → Video（PixelWidth/PixelHeight）。缺 Duration/分辨率字段时对应
// 值为 0（规则层跳过）；结构完全不是 EBML 报错。
func decodeWebMMeta(data []byte) (*VideoStats, error) {
	stats := &VideoStats{}
	timescaleNs := uint64(1000000) // EBML 缺省 TimestampScale（纳秒）

	// 顶层：EBML header（跳过）与 Segment（其 size 可能是 unknown：全 1）
	pos := 0
	segment := []byte(nil)
	found := false
	for pos < len(data) {
		id, size, next, ok := ebmlElementAt(data, pos)
		if !ok {
			break
		}
		if id == 0x18538067 { // Segment
			end := len(data)
			if size != ebmlUnknownSize && pos+next+int(size) <= len(data) {
				end = pos + next + int(size)
			}
			segment = data[pos+next : end]
			found = true
			break
		}
		pos += next + size
	}
	if !found {
		return nil, fmt.Errorf("webm segment element missing")
	}

	// Segment 子元素（SeekHead/Cues/Cluster 等跳过）
	pos = 0
	for pos < len(segment) {
		id, size, next, ok := ebmlElementAt(segment, pos)
		if !ok {
			break
		}
		bodyEnd := len(segment)
		if size != ebmlUnknownSize && pos+next+int(size) <= len(segment) {
			bodyEnd = pos + next + int(size)
		}
		body := segment[pos+next : bodyEnd]
		switch id {
		case 0x1549A966: // Info
			parseWebMInfo(body, &timescaleNs, &stats.DurationMs)
		case 0xAE: // TrackEntry
			parseWebMTrack(body, stats)
		}
		if size == ebmlUnknownSize {
			break
		}
		pos += next + int(size)
	}
	return stats, nil
}

// ebmlUnknownSize vint 全 1 形态（流式元素的「长度未知」标记）。
const ebmlUnknownSize = int(^uint(0) >> 1)

// ebmlElementAt 解析 pos 处的 EBML element：返回元素 ID（保留标记位）、
// 内容长度、ID+size 的总字节数。不是合法 vint 返回 false。
func ebmlElementAt(data []byte, pos int) (id uint32, size, next int, ok bool) {
	if pos >= len(data) {
		return 0, 0, 0, false
	}
	first := data[pos]
	idLen := ebmlVintLen(first)
	if pos+idLen+1 > len(data) {
		return 0, 0, 0, false
	}
	id = 0
	for i := 0; i < idLen; i++ {
		id = id<<8 | uint32(data[pos+i])
	}

	// size vint：去标记位后按剩余字节累加（EBML 大端）
	szFirst := data[pos+idLen]
	sizeLen := ebmlVintLen(szFirst)
	if pos+idLen+sizeLen > len(data) {
		return 0, 0, 0, false
	}
	size = int(szFirst &^ vintMarker(sizeLen))
	for i := 1; i < sizeLen; i++ {
		size = size<<8 | int(data[pos+idLen+i])
	}
	// 全 1 视为 unknown size（流式 Segment 的「长度未知」标记）
	if size == 1<<uint(7*sizeLen)-1 {
		size = ebmlUnknownSize
	}
	return id, size, idLen + sizeLen, true
}

// ebmlVintLen 按首字节前导 1 的个数取 vint/ID 长度（EBML vint 编码规则）。
func ebmlVintLen(first byte) int {
	for i := 0; i < 8; i++ {
		if first&(0x80>>i) != 0 {
			return i + 1
		}
	}
	return 8
}

// vintMarker vint 首字节中长度标记位所占的掩码（sizeLen 字节长的 vint）。
func vintMarker(sizeLen int) byte {
	return byte(0xFF << (8 - sizeLen))
}

// parseWebMInfo 从 Info 元素取 TimestampScale 与 Duration（float，单位
// TimestampScale），折算毫秒。
func parseWebMInfo(body []byte, timescaleNs *uint64, durationMs *int) {
	pos := 0
	for pos < len(body) {
		id, size, next, ok := ebmlElementAt(body, pos)
		if !ok {
			break
		}
		val := body[pos+next:]
		if size != ebmlUnknownSize && len(val) > size {
			val = val[:size]
		}
		switch id {
		case 0x2AD7B1: // TimestampScale（uint，纳秒）
			if n, ok := ebmlUint(val); ok {
				*timescaleNs = n
			}
		case 0x4489: // Duration（EBML float，4 或 8 字节）
			if f, ok := ebmlFloat(val); ok {
				*durationMs = int(f * float64(*timescaleNs) / 1e6)
			}
		}
		if size == ebmlUnknownSize {
			break
		}
		pos += next + int(size)
	}
}

// parseWebMTrack 从 TrackEntry 取 Video 的 PixelWidth/PixelHeight。
func parseWebMTrack(body []byte, stats *VideoStats) {
	pos := 0
	for pos < len(body) {
		id, size, next, ok := ebmlElementAt(body, pos)
		if !ok {
			break
		}
		if id == 0xE0 { // Video
			val := body[pos+next:]
			if size != ebmlUnknownSize && len(val) > size {
				val = val[:size]
			}
			inner := 0
			for inner < len(val) {
				vid, vsize, vnext, vok := ebmlElementAt(val, inner)
				if !vok {
					break
				}
				vval := val[inner+vnext:]
				if vsize != ebmlUnknownSize && len(vval) > vsize {
					vval = vval[:vsize]
				}
				switch vid {
				case 0xB0: // PixelWidth
					if n, ok := ebmlUint(vval); ok {
						stats.Width = int(n)
					}
				case 0xBA: // PixelHeight
					if n, ok := ebmlUint(vval); ok {
						stats.Height = int(n)
					}
				}
				if vsize == ebmlUnknownSize {
					break
				}
				inner += vnext + int(vsize)
			}
		}
		if size == ebmlUnknownSize {
			break
		}
		pos += next + int(size)
	}
}

// ebmlUint 解析 EBML 无符号整数 payload（小端序按字节累加，EBML 整数为大端）。
func ebmlUint(val []byte) (uint64, bool) {
	if len(val) == 0 || len(val) > 8 {
		return 0, false
	}
	var v uint64
	for _, b := range val {
		v = v<<8 | uint64(b)
	}
	return v, true
}

// ebmlFloat 解析 EBML float payload（4 或 8 字节）。
func ebmlFloat(val []byte) (float64, bool) {
	switch len(val) {
	case 4:
		return float64(math.Float32frombits(binary.BigEndian.Uint32(val))), true
	case 8:
		return math.Float64frombits(binary.BigEndian.Uint64(val)), true
	}
	return 0, false
}
