/**
 * @Time: 2026/12/11 20:10
 * @Author: jzechen
 * @File: fingerprint.go
 * @Software: GoLand toresa
 */

// Package screening 初筛环节的支撑能力：感知指纹（Perceptual Fingerprint）
// 计算与判重距离。初筛流程（评分、淘汰、入库判重）在素材域 service 内编排。
package screening

import (
	"bytes"
	"fmt"
	"image"
	"math/bits"

	_ "image/gif"  // 注册解码器：变体文件可能为任意常见图片格式
	_ "image/jpeg" // 注册解码器
	_ "image/png"  // 注册解码器

	"github.com/corona10/goimagehash"
)

// PerceptualHash 计算图片字节的感知指纹（pHash，64 位）。
// 指纹只取决于像素内容，与编码字节无关；同一图片重复编码指纹一致。
func PerceptualHash(data []byte) (uint64, error) {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return 0, fmt.Errorf("decode image for fingerprint failed with %w", err)
	}
	hash, err := goimagehash.PerceptionHash(img)
	if err != nil {
		return 0, fmt.Errorf("compute perceptual hash failed with %w", err)
	}
	return hash.GetHash(), nil
}

// HammingDistance 两个感知指纹的判重距离（64 位汉明距离）：
// 距离越小内容越雷同，0 表示指纹完全相同。
func HammingDistance(a, b uint64) int {
	return bits.OnesCount64(a ^ b)
}
