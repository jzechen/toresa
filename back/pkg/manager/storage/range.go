/**
 * @Time: 2026/12/16 10:00
 * @Author: jzechen
 * @File: range.go
 * @Software: GoLand toresa
 */

package storage

import (
	"strconv"
	"strings"
)

// ByteRange 单段字节范围（Start 含、Length 为字节数），供对象存储按偏移
// 读取与服务端 206 响应共用。Range 解析是纯函数，可复用于任何文件端点。
type ByteRange struct {
	Start  int64
	Length int64
}

// End 返回范围末字节的偏移（含）。
func (r ByteRange) End() int64 {
	return r.Start + r.Length - 1
}

// ParseRange 解析 HTTP Range 头中的单段 bytes 范围（RFC 7233）：
//
//	bytes=0-1023  取前 1024 字节
//	bytes=4000-   从偏移 4000 到对象末尾
//	bytes=-500    取末尾 500 字节
//
// size 为对象完整字节数。返回 ok=false 表示「按整文件 200 处理」：
// 头缺失/语法非法/多段范围/起点越界/空对象。end 超出对象时按 RFC
// 收敛到对象末尾；suffix 大于对象时取整段。调用方据此决定 206 或
// 回退整文件，不把不可满足的范围当成服务器错误。
func ParseRange(header string, size int64) (ByteRange, bool) {
	header = strings.TrimSpace(header)
	const prefix = "bytes="
	if size <= 0 || !strings.HasPrefix(header, prefix) {
		return ByteRange{}, false
	}
	spec := strings.TrimSpace(strings.TrimPrefix(header, prefix))
	if spec == "" || strings.Contains(spec, ",") {
		return ByteRange{}, false // 多段范围不在支持范围，回退整文件
	}
	startRaw, endRaw, ok := strings.Cut(spec, "-")
	if !ok {
		return ByteRange{}, false
	}

	// bytes=-N：请求末尾 N 字节
	if startRaw == "" {
		suffix, ok := parseDigits(endRaw)
		if !ok || suffix <= 0 {
			return ByteRange{}, false
		}
		if suffix > size {
			suffix = size
		}
		return ByteRange{Start: size - suffix, Length: suffix}, true
	}

	start, ok := parseDigits(startRaw)
	if !ok || start >= size {
		return ByteRange{}, false // 起点越界：不可满足，调用方回退整文件
	}
	if endRaw == "" {
		return ByteRange{Start: start, Length: size - start}, true
	}
	end, ok := parseDigits(endRaw)
	if !ok || end < start {
		return ByteRange{}, false
	}
	if end >= size {
		end = size - 1
	}
	return ByteRange{Start: start, Length: end - start + 1}, true
}

// parseDigits 只接受非空十进制数字串（拒绝符号、空白与进制前缀）。
func parseDigits(raw string) (int64, bool) {
	if raw == "" {
		return 0, false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}
