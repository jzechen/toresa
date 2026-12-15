/**
 * @Time: 2026/12/15
 * @Author: jzechen
 * @File: video_test.go
 * @Software: GoLand toresa
 */

package screening

import (
	"encoding/binary"
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

// ---- 测试夹具：手工构造最小 mp4/webm 容器（不涉编解码，只摆对盒子结构）----

// mp4Box 拼一个 mp4 box：size + type + payload。
func mp4Box(typ string, payload []byte) []byte {
	out := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint32(out[0:4], uint32(8+len(payload)))
	copy(out[4:8], typ)
	copy(out[8:], payload)
	return out
}

// testMP4 构造带 mvhd（时长）与 tkhd（宽高）的最小 mp4：moov 在前（真实
// 文件里 moov 可能在 mdat 之后，本函数只覆盖解析路径的形状）。
func testMP4(timescale, duration uint32, width, height uint16) []byte {
	mvhd := make([]byte, 100)
	mvhd[0] = 0 // version 0
	binary.BigEndian.PutUint32(mvhd[12:16], timescale)
	binary.BigEndian.PutUint32(mvhd[16:20], duration)

	tkhd := make([]byte, 84)
	binary.BigEndian.PutUint32(tkhd[76:80], uint32(width)<<16)  // 16.16 定点宽
	binary.BigEndian.PutUint32(tkhd[80:84], uint32(height)<<16) // 16.16 定点高

	moov := mp4Box("moov", append(mp4Box("mvhd", mvhd), mp4Box("trak", mp4Box("tkhd", tkhd))...))
	return append(mp4Box("ftyp", []byte("isomiso2avc1mp41")), moov...)
}

// ebmlVint 编码 EBML vint（size 字段，去标记位）。
func ebmlVint(v uint64) []byte {
	switch {
	case v < 1<<7:
		return []byte{byte(v) | 0x80}
	case v < 1<<14:
		b := make([]byte, 2)
		binary.BigEndian.PutUint16(b, uint16(v)|0x4000)
		return b
	case v < 1<<21:
		b := make([]byte, 3)
		b[0] = byte(v>>16) | 0x20
		b[1] = byte(v >> 8)
		b[2] = byte(v)
		return b
	default:
		b := make([]byte, 4)
		b[0] = byte(v>>24) | 0x10
		b[1] = byte(v >> 16)
		b[2] = byte(v >> 8)
		b[3] = byte(v)
		return b
	}
}

// ebmlEl 拼一个 EBML element：ID + size + payload。
func ebmlEl(id []byte, payload []byte) []byte {
	return append(append([]byte{}, id...), append(ebmlVint(uint64(len(payload))), payload...)...)
}

// testWebM 构造带 Segment/Info（TimestampScale+Duration）与 TrackEntry/Video
// （PixelWidth/PixelHeight）的最小 webm。
func testWebM(timescaleNs uint32, durationUnits float64, width, height uint16) []byte {
	timestampScale := ebmlEl([]byte{0x2A, 0xD7, 0xB1}, beUint(uint64(timescaleNs)))
	// Duration 是 8 字节 float（EBML float 形态）
	duration := make([]byte, 8)
	binary.BigEndian.PutUint64(duration, math.Float64bits(durationUnits))
	durationEl := ebmlEl([]byte{0x44, 0x89}, duration)
	info := ebmlEl([]byte{0x15, 0x49, 0xA9, 0x66}, append(timestampScale, durationEl...))
	pixelWidth := ebmlEl([]byte{0xB0}, beUint(uint64(width)))
	pixelHeight := ebmlEl([]byte{0xBA}, beUint(uint64(height)))
	video := ebmlEl([]byte{0xE0}, append(pixelWidth, pixelHeight...))
	track := ebmlEl([]byte{0xAE}, video)
	segment := ebmlEl([]byte{0x18, 0x53, 0x80, 0x67}, append(info, track...))
	// 真实 webm 以 EBML header 开头（解析按 magic 识别容器）
	header := ebmlEl([]byte{0x1A, 0x45, 0xDF, 0xA3}, ebmlEl([]byte{0x42, 0x82}, []byte("webm")))
	return append(header, segment...)
}

// beUint EBML 无符号整数的存储形态：普通大端（元素值不带 vint 标记位）。
func beUint(v uint64) []byte {
	out := make([]byte, 8)
	binary.BigEndian.PutUint64(out, v)
	// 去前导零（EBML 值按最短字节序存储，解析按变长读取）
	i := 0
	for i < 7 && out[i] == 0 {
		i++
	}
	return out[i:]
}

// TestDecodeVideoMetaMP4 mp4 容器元数据解析：时长（mvhd）与分辨率（tkhd）。
func TestDecodeVideoMetaMP4(t *testing.T) {
	stats, err := DecodeVideoMeta(testMP4(1000, 5000, 832, 480))
	require.NoError(t, err)
	require.Equal(t, 5000, stats.DurationMs)
	require.Equal(t, 832, stats.Width)
	require.Equal(t, 480, stats.Height)

	// moov 在文件尾（流式写入的真实 mp4 形态）同样可解析
	withMDat := append(testMP4(1000, 2500, 640, 360), mp4Box("mdat", make([]byte, 128))...)
	stats, err = DecodeVideoMeta(withMDat)
	require.NoError(t, err)
	require.Equal(t, 2500, stats.DurationMs)
	require.Equal(t, 640, stats.Width)
	require.Equal(t, 360, stats.Height)
}

// TestDecodeVideoMetaWebM webm 容器元数据解析：Duration（float，单位
// TimestampScale）折算毫秒，分辨率取 PixelWidth/PixelHeight。
func TestDecodeVideoMetaWebM(t *testing.T) {
	// TimestampScale=1000000ns（1ms）、Duration=4200 单位 → 4200ms
	stats, err := DecodeVideoMeta(testWebM(1000000, 4200, 1280, 720))
	require.NoError(t, err)
	require.Equal(t, 4200, stats.DurationMs)
	require.Equal(t, 1280, stats.Width)
	require.Equal(t, 720, stats.Height)
}

// TestDecodeVideoMetaRejects 坏数据在规则层即报错（可解码规则的淘汰依据）：
// 非 mp4/webm 字节、截断的 mp4。
func TestDecodeVideoMetaRejects(t *testing.T) {
	_, err := DecodeVideoMeta([]byte("not a video at all"))
	require.Error(t, err)

	_, err = DecodeVideoMeta([]byte{0x66, 0x74, 0x79, 0x70, 0x00})
	require.Error(t, err, "截断的 box 头报错")

	_, err = DecodeVideoMeta(nil)
	require.Error(t, err)
}
