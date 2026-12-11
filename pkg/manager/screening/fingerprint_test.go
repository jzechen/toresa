/**
 * @Time: 2026/12/11 20:10
 * @Author: jzechen
 * @File: fingerprint_test.go
 * @Software: GoLand toresa
 */

package screening

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/stretchr/testify/require"
)

// halfPNG 编码一张 w x h 图片：x < split 像素为 left 色，其余为 right 色。
// （纯色图的 pHash 会退化为常量，结构化图案才能区分不同内容）
func halfPNG(t *testing.T, w, h, split int, left, right color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		for y := 0; y < h; y++ {
			if x < split {
				img.Set(x, y, left)
			} else {
				img.Set(x, y, right)
			}
		}
	}
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

var (
	white = color.RGBA{R: 230, G: 230, B: 230, A: 255}
	black = color.RGBA{R: 20, G: 20, B: 20, A: 255}
)

// TestPerceptualHashIdentical 雷同图片（内容相同）感知指纹相同，判重距离为 0。
func TestPerceptualHashIdentical(t *testing.T) {
	img := halfPNG(t, 64, 64, 32, white, black)
	// 同一内容重新编码（字节不同、像素相同），指纹必须一致
	imgAgain := halfPNG(t, 64, 64, 32, white, black)

	h1, err := PerceptualHash(img)
	require.NoError(t, err)
	h2, err := PerceptualHash(imgAgain)
	require.NoError(t, err)
	require.Equal(t, h1, h2, "identical pixels should yield identical fingerprints")
	require.Equal(t, 0, HammingDistance(h1, h2))
}

// TestPerceptualHashDistinct 不同图片感知指纹不同，判重距离大于 0。
func TestPerceptualHashDistinct(t *testing.T) {
	// 左白右黑 vs 左黑右白：构图相反，指纹应明显不同
	h1, err := PerceptualHash(halfPNG(t, 64, 64, 32, white, black))
	require.NoError(t, err)
	h2, err := PerceptualHash(halfPNG(t, 64, 64, 32, black, white))
	require.NoError(t, err)
	require.NotEqual(t, h1, h2, "different images should yield different fingerprints")
	require.Greater(t, HammingDistance(h1, h2), 0)
}

// TestHammingDistance 判重距离即 64 位指纹的汉明距离（独立算例验证）。
func TestHammingDistance(t *testing.T) {
	// 0b1010 ^ 0b0110 = 0b1100 → 距离 2
	require.Equal(t, 2, HammingDistance(0b1010, 0b0110))
	require.Equal(t, 64, HammingDistance(0, ^uint64(0)))
	require.Equal(t, 0, HammingDistance(42, 42))
}

// TestPerceptualHashRejectsNonImage 非图片数据不能算出指纹，返回错误。
func TestPerceptualHashRejectsNonImage(t *testing.T) {
	_, err := PerceptualHash([]byte("this is not an image"))
	require.Error(t, err)
}
