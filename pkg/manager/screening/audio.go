/**
 * @Time: 2026/12/14 10:00
 * @Author: jzechen
 * @File: audio.go
 * @Software: GoLand toresa
 */

package screening

import (
	"encoding/binary"
	"fmt"
	"math"

	"github.com/alexgorbatchev/gochromaprint"
)

// 音频规则检测的样本级常量（#84）：规则阈值（时长范围、静音占比、削波占比）
// 由初筛配置下发，这里的常量只定义"什么算静音/削波"的样本级判定基准。
const (
	// silenceThreshold 线性 16bit 采样幅值低于该值视为静音样本（256/32768
	// ≈ -42 dBFS，覆盖数字静音与底噪以下的近静音段）。
	silenceThreshold = 256
	// clipThreshold 线性 16bit 采样幅值达到该值视为削波样本（已顶满或接近
	// 满幅；int16 满幅为 32767）。
	clipThreshold = 32767
)

// WavAudio 解码后的 PCM 音频：音频初筛（规则检测与 chromaprint 指纹）的输入。
type WavAudio struct {
	Samples    []int16 // 交错排列的 PCM 样本（立体声为 L/R 交错）
	SampleRate int
	Channels   int
}

// AudioStats 音频规则检测结果：时长与静音/削波样本占比（#84 三件套第一层）。
type AudioStats struct {
	// DurationMs 时长（毫秒）
	DurationMs int
	// SilenceRatio 静音样本占比（0~1）
	SilenceRatio float64
	// ClipRatio 削波样本占比（0~1）
	ClipRatio float64
}

// DecodeWav 解析 WAV（RIFF/WAVE）字节为 PCM。变体与源素材以 wav 为主
// （ACE-Step 产物、自有素材上传），支持 16bit 整型与 32bit 浮点、单/双声道；
// 其余容器（mp3/ogg…）与位深返回错误，调用方跳过规则检测与指纹判重
// （打分层不依赖解码，音频字节直接喂云端 omni）。
func DecodeWav(data []byte) (*WavAudio, error) {
	// RIFF 头：'RIFF' + len + 'WAVE'
	if len(data) < 12 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return nil, fmt.Errorf("not a RIFF/WAVE stream")
	}

	var (
		format   uint16 // 1 = PCM 整型，3 = IEEE float
		channels int
		rate     int
		bits     int
		PCM      []byte
		haveFmt  bool
	)
	// 逐 chunk 走到 data 块：不假设 fmt 在 data 之前且长度恰为 16
	for pos := 12; pos+8 <= len(data); {
		id := string(data[pos : pos+4])
		size := int(binary.LittleEndian.Uint32(data[pos+4 : pos+8]))
		body := pos + 8
		if body+size > len(data) {
			size = len(data) - body // 截断流：按实际可用长度取
		}
		switch id {
		case "fmt ":
			if size < 16 {
				return nil, fmt.Errorf("wav fmt chunk truncated")
			}
			format = binary.LittleEndian.Uint16(data[body : body+2])
			channels = int(binary.LittleEndian.Uint16(data[body+2 : body+4]))
			rate = int(binary.LittleEndian.Uint32(data[body+4 : body+8]))
			bits = int(binary.LittleEndian.Uint16(data[body+14 : body+16]))
			haveFmt = true
		case "data":
			PCM = data[body : body+size]
		}
		// chunk 按 2 字节对齐（RIFF 规范）
		pos = body + size
		if size%2 == 1 {
			pos++
		}
	}
	if !haveFmt {
		return nil, fmt.Errorf("wav fmt chunk missing")
	}
	if PCM == nil {
		return nil, fmt.Errorf("wav data chunk missing")
	}
	if channels != 1 && channels != 2 {
		return nil, fmt.Errorf("unsupported channel count %d", channels)
	}
	// 采样率为 0 的畸形 fmt 块：拒绝而非留到 Stats()/指纹层除零 panic
	if rate <= 0 {
		return nil, fmt.Errorf("wav sample rate 0")
	}

	samples, err := decodeSamples(PCM, format, bits)
	if err != nil {
		return nil, err
	}
	return &WavAudio{Samples: samples, SampleRate: rate, Channels: channels}, nil
}

// decodeSamples 把 data 块字节解码为 16bit 交错样本。float32 按满幅缩放
// 后与整型统一到同一数值域，静音/削波判定共用一套阈值。
func decodeSamples(data []byte, format uint16, depth int) ([]int16, error) {
	switch {
	case format == 1 && depth == 16:
		n := len(data) / 2
		out := make([]int16, n)
		for i := 0; i < n; i++ {
			out[i] = int16(binary.LittleEndian.Uint16(data[i*2 : i*2+2]))
		}
		return out, nil
	case format == 3 && depth == 32:
		n := len(data) / 4
		out := make([]int16, n)
		for i := 0; i < n; i++ {
			f := math.Float32frombits(binary.LittleEndian.Uint32(data[i*4 : i*4+4]))
			if math.IsNaN(float64(f)) {
				f = 0 // 坏样本按静音处理，不让 NaN 进入数值转换
			}
			s := int32(f * 32767)
			if s > 32767 {
				s = 32767
			} else if s < -32768 {
				s = -32768
			}
			out[i] = int16(s)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("unsupported wav sample format (code %d, %d-bit)", format, depth)
	}
}

// Stats 计算规则检测结果：时长、静音占比与削波占比。
func (w *WavAudio) Stats() AudioStats {
	if len(w.Samples) == 0 {
		return AudioStats{}
	}
	silent, clipped := 0, 0
	for _, s := range w.Samples {
		v := int(s) // -32768 的绝对值超出 int16 表示范围，须先升位再取反
		if v < 0 {
			v = -v
		}
		if v < silenceThreshold {
			silent++
		}
		if v >= clipThreshold {
			clipped++
		}
	}
	n := float64(len(w.Samples))
	// 时长按交错样本总数与声道数折算（毫秒，向上取整）
	ms := (len(w.Samples)/w.Channels*1000 + w.SampleRate - 1) / w.SampleRate
	return AudioStats{
		DurationMs:   ms,
		SilenceRatio: float64(silent) / n,
		ClipRatio:    float64(clipped) / n,
	}
}

// AudioFingerprint 计算 chromaprint 音频指纹（#84 三件套第三层）：上游算法
// 产出变长的 32bit 子指纹序列（与 AcoustID 同源，纯 Go 实现，CPU 计算不占
// 生成显存），这里规约为定长 64bit 以与图像 pHash 同构——直接比较汉明距离。
// 规约取两个 32bit SimHash：一个作用于原始子指纹、一个作用于经混淆后的
// 子指纹，拼成 64bit。只做混淆不改上游产物，同一音频指纹恒一致。
func AudioFingerprint(w *WavAudio) (uint64, error) {
	ctx := gochromaprint.New(gochromaprint.AlgorithmDefault)
	if err := ctx.Start(w.SampleRate, w.Channels); err != nil {
		return 0, fmt.Errorf("start fingerprint context failed with %w", err)
	}
	if err := ctx.Feed(w.Samples); err != nil {
		return 0, fmt.Errorf("feed pcm samples failed with %w", err)
	}
	if err := ctx.Finish(); err != nil {
		return 0, fmt.Errorf("finish fingerprint context failed with %w", err)
	}
	raw, err := ctx.RawFingerprint()
	if err != nil {
		return 0, fmt.Errorf("extract raw fingerprint failed with %w", err)
	}
	if len(raw) == 0 {
		return 0, fmt.Errorf("audio too short for fingerprint")
	}
	return uint64(gochromaprint.SimHash(raw))<<32 | uint64(simHashMixed(raw)), nil
}

// simHashMixed 对每个子指纹先做 32bit 雪崩混淆再取 SimHash（AudioFingerprint
// 第二投影）：两路投影对"整体统计相近但内容不同"的音频去相关，把不同音频
// 的指纹距离拉开到与随机 64bit 相当的水平（近雷同音频两路投影一致，距离仍
// 为 0），使固定阈值能同时压住漏判与误杀。
func simHashMixed(raw []uint32) uint32 {
	mixed := make([]uint32, len(raw))
	for i, v := range raw {
		mixed[i] = mix32(v)
	}
	return gochromaprint.SimHash(mixed)
}

// mix32 murmur3 的 32bit 终态混淆。
func mix32(h uint32) uint32 {
	h ^= h >> 16
	h *= 0x85ebca6b
	h ^= h >> 13
	h *= 0xc2b2ae35
	h ^= h >> 16
	return h
}
