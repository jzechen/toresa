/**
 * @Time: 2026/12/14 10:30
 * @Author: jzechen
 * @File: audio_test.go
 * @Software: GoLand toresa
 */

package screening

import (
	"encoding/binary"
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

// tonePCM 生成正弦波 PCM（16bit 交错）：hz 频率、seconds 时长、amp 幅值
// （0~1）、channels 声道数。
func tonePCM(hz float64, seconds float64, amp float64, channels int) []int16 {
	n := int(seconds * 44100)
	out := make([]int16, 0, n*channels)
	for i := 0; i < n; i++ {
		v := int16(amp * 30000 * math.Sin(2*math.Pi*hz*float64(i)/44100))
		for c := 0; c < channels; c++ {
			out = append(out, v)
		}
	}
	return out
}

// wavBytes 把 16bit PCM 样本装进 RIFF/WAVE 容器。
func wavBytes(t *testing.T, samples []int16, rate, channels int, float32Fmt bool) []byte {
	t.Helper()
	var data []byte
	if float32Fmt {
		for _, s := range samples {
			data = binary.LittleEndian.AppendUint32(data, math.Float32bits(float32(s)/32767))
		}
	} else {
		for _, s := range samples {
			data = binary.LittleEndian.AppendUint16(data, uint16(s))
		}
	}
	format := uint16(1)
	bitsPerSample := uint16(16)
	if float32Fmt {
		format, bitsPerSample = 3, 32
	}
	byteRate := rate * channels * int(bitsPerSample/8)
	blockAlign := uint16(channels * int(bitsPerSample/8))

	body := make([]byte, 0, 36+len(data))
	body = append(body, "WAVE"...)
	body = append(body, "fmt "...)
	body = binary.LittleEndian.AppendUint32(body, 16)
	body = binary.LittleEndian.AppendUint16(body, format)
	body = binary.LittleEndian.AppendUint16(body, uint16(channels))
	body = binary.LittleEndian.AppendUint32(body, uint32(rate))
	body = binary.LittleEndian.AppendUint32(body, uint32(byteRate))
	body = binary.LittleEndian.AppendUint16(body, blockAlign)
	body = binary.LittleEndian.AppendUint16(body, bitsPerSample)
	body = append(body, "data"...)
	body = binary.LittleEndian.AppendUint32(body, uint32(len(data)))
	body = append(body, data...)

	out := append([]byte("RIFF"), binary.LittleEndian.AppendUint32(nil, uint32(len(body)))...)
	return append(out, body...)
}

func TestDecodeWavInt16(t *testing.T) {
	pcm := tonePCM(440, 1.5, 0.5, 2)
	w, err := DecodeWav(wavBytes(t, pcm, 44100, 2, false))
	require.NoError(t, err)
	require.Equal(t, 44100, w.SampleRate)
	require.Equal(t, 2, w.Channels)
	require.Equal(t, pcm, w.Samples)
}

func TestDecodeWavFloat32(t *testing.T) {
	pcm := tonePCM(440, 0.5, 0.5, 1)
	w, err := DecodeWav(wavBytes(t, pcm, 44100, 1, true))
	require.NoError(t, err)
	require.Equal(t, 1, w.Channels)
	// 浮点装回整型允许 ±1 量化误差
	require.Len(t, w.Samples, len(pcm))
	for i := range pcm {
		require.InDelta(t, pcm[i], w.Samples[i], 1)
	}
}

func TestDecodeWavErrors(t *testing.T) {
	pcm := tonePCM(440, 0.1, 0.5, 1)
	good := wavBytes(t, pcm, 44100, 1, false)

	// 非 RIFF 流
	_, err := DecodeWav([]byte("not a wav file at all"))
	require.Error(t, err)

	// 缺 fmt 块（直接 data）
	broken := append([]byte("RIFF"), binary.LittleEndian.AppendUint32(nil, 4)...)
	broken = append(broken, "WAVE"...)
	broken = append(broken, "data"...)
	broken = binary.LittleEndian.AppendUint32(broken, 4)
	broken = append(broken, 0, 0, 0, 0)
	_, err = DecodeWav(broken)
	require.Error(t, err)

	// 8bit 位深不支持
	eight := wavBytes(t, pcm, 44100, 1, false)
	eight[20] = 0 // PCM
	eight[34] = 8 // bitsPerSample
	_, err = DecodeWav(eight)
	require.Error(t, err)

	// 采样率为 0 的畸形 fmt 块：拒绝而非留到 Stats()/指纹层除零 panic
	zero := wavBytes(t, pcm, 44100, 1, false)
	for i := 24; i < 28; i++ { // fmt 块 body 的 sample_rate 字段（body 起点 20 + 4）
		zero[i] = 0
	}
	_, err = DecodeWav(zero)
	require.ErrorContains(t, err, "sample rate")

	_ = good
}

func TestWavStats(t *testing.T) {
	// 1 秒 44.1kHz 单声道：前半正常正弦、后半数字静音
	pcm := tonePCM(440, 0.5, 0.9, 1)
	pcm = append(pcm, make([]int16, 22050)...)
	w, err := DecodeWav(wavBytes(t, pcm, 44100, 1, false))
	require.NoError(t, err)

	stats := w.Stats()
	require.Equal(t, 1000, stats.DurationMs)
	require.InDelta(t, 0.5, stats.SilenceRatio, 0.01)
	require.InDelta(t, 0, stats.ClipRatio, 0.0001)

	// 满幅方波：全部样本削波
	var square []int16
	for i := 0; i < 4410; i++ {
		if (i/441)%2 == 0 {
			square = append(square, 32767)
		} else {
			square = append(square, -32768)
		}
	}
	w2, err := DecodeWav(wavBytes(t, square, 44100, 1, false))
	require.NoError(t, err)
	stats2 := w2.Stats()
	require.Equal(t, 100, stats2.DurationMs)
	require.InDelta(t, 1, stats2.ClipRatio, 0.0001)
	// -32768 幅值同样高于静音阈值，不视为静音
	require.InDelta(t, 0, stats2.SilenceRatio, 0.0001)
}

func TestWavStatsEmpty(t *testing.T) {
	require.Equal(t, AudioStats{}, (&WavAudio{}).Stats())
}

// TestAudioFingerprintStable 指纹只取决于音频内容：同一音频重复计算一致，
// 音量变化（整体缩放）不改变指纹（chromaprint 音量不变性）。
func TestAudioFingerprintStable(t *testing.T) {
	pcm := tonePCM(440, 3, 0.8, 1)
	w, err := DecodeWav(wavBytes(t, pcm, 44100, 1, false))
	require.NoError(t, err)
	fp, err := AudioFingerprint(w)
	require.NoError(t, err)

	w2, err := DecodeWav(wavBytes(t, pcm, 44100, 1, false))
	require.NoError(t, err)
	fp2, err := AudioFingerprint(w2)
	require.NoError(t, err)
	require.Equal(t, fp, fp2)

	// 音量减半：内容相同，指纹距离应为 0
	quiet := make([]int16, len(pcm))
	for i, v := range pcm {
		quiet[i] = v / 4
	}
	w3, err := DecodeWav(wavBytes(t, quiet, 44100, 1, false))
	require.NoError(t, err)
	fp3, err := AudioFingerprint(w3)
	require.NoError(t, err)
	require.Zero(t, HammingDistance(fp, fp3))
}

func TestAudioFingerprintStereoMatchesMono(t *testing.T) {
	pcm := tonePCM(440, 3, 0.8, 1)
	stereo := make([]int16, 0, len(pcm)*2)
	for _, v := range pcm {
		stereo = append(stereo, v, v)
	}
	wm, err := DecodeWav(wavBytes(t, pcm, 44100, 1, false))
	require.NoError(t, err)
	ws, err := DecodeWav(wavBytes(t, stereo, 44100, 2, false))
	require.NoError(t, err)
	fpm, err := AudioFingerprint(wm)
	require.NoError(t, err)
	fps, err := AudioFingerprint(ws)
	require.NoError(t, err)
	require.LessOrEqual(t, HammingDistance(fpm, fps), 2)
}

func TestAudioFingerprintDiscriminates(t *testing.T) {
	// 不同旋律（音符序列不同）：距离应远大于雷同阈值（随机 64bit 距离
	// 集中在 32 附近，实测不同内容 ≥ 15）
	a, err := AudioFingerprint(mustWav(t, tonePCM(440, 5, 0.8, 1)))
	require.NoError(t, err)
	b, err := AudioFingerprint(mustWav(t, tonePCM(523, 5, 0.8, 1)))
	require.NoError(t, err)
	require.Greater(t, HammingDistance(a, b), 10)
}

func TestAudioFingerprintTooShort(t *testing.T) {
	// 极短音频产不出子指纹：报错，调用方按"无指纹"处理（落 0，不判重）
	w, err := DecodeWav(wavBytes(t, tonePCM(440, 0.05, 0.8, 1), 44100, 1, false))
	require.NoError(t, err)
	_, err = AudioFingerprint(w)
	require.Error(t, err)
}

func mustWav(t *testing.T, pcm []int16) *WavAudio {
	t.Helper()
	w, err := DecodeWav(wavBytes(t, pcm, 44100, 1, false))
	require.NoError(t, err)
	return w
}
