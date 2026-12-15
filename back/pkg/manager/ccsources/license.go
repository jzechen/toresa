/**
 * @Time: 2026/12/15 12:00
 * @Author: jzechen
 * @File: license.go
 * @Software: GoLand toresa
 */

package ccsources

import (
	html "html"
	"net/url"
	"strings"
)

// 许可规范化（#73）：toresa 非商用定位（ADR-0001）只收 PD/CC0/CC BY/BY-SA，
// NC/ND 与许可不明的条目一律不入库。许可码与 Openverse 词汇对齐
// （pdm/cc0/by/by-sa），license/attribution 字段沿既有落库语义。

// LicenseFromDeedURL 从 CC deed URL 解析许可码与版本，如
// https://creativecommons.org/licenses/by-sa/4.0/ → (by-sa, 4.0, true)；
// CC0 / PDM 走 publicdomain 路径。不可解析返回 ok=false。
func LicenseFromDeedURL(raw string) (license, version string, ok bool) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", "", false
	}
	segs := strings.Split(strings.Trim(u.Path, "/"), "/")
	// …/licenses/<code>/<version>/… 或 …/publicdomain/<zero|mark>/<version>/…
	for i, seg := range segs {
		switch seg {
		case "licenses":
			if i+2 > len(segs)-1 {
				return "", "", false
			}
			code := segs[i+1]
			if !allowedLicenseCode(code) {
				return "", "", false
			}
			return code, segs[i+2], true
		case "publicdomain":
			if i+2 > len(segs)-1 {
				return "", "", false
			}
			switch segs[i+1] {
			case "zero":
				return "cc0", segs[i+2], true
			case "mark":
				return "pdm", segs[i+2], true
			}
			return "", "", false
		}
	}
	return "", "", false
}

// LicenseFromCommonsName 从 Wikimedia Commons extmetadata.LicenseShortName
// 解析许可码与版本（"CC BY-SA 4.0" → by-sa/4.0；"Public domain" → pdm）。
// 含 NC/ND 的名字与不认识的名字都拒绝——许可不明不入库。
// LicenseUrl 可解析时优先走 LicenseFromDeedURL，本函数是回退路径。
func LicenseFromCommonsName(name string) (license, version string, ok bool) {
	s := strings.ToLower(strings.TrimSpace(stripHTML(name)))
	if s == "" {
		return "", "", false
	}
	if strings.Contains(s, "public domain") {
		return "pdm", "", true
	}
	if strings.Contains(s, "cc0") || strings.Contains(s, "zero") {
		return "cc0", findVersionToken(s), true
	}
	s = strings.TrimPrefix(s, "cc")
	var by, sa bool
	for _, f := range strings.Fields(strings.ReplaceAll(s, "-", " ")) {
		switch f {
		case "by":
			by = true
		case "sa":
			sa = true
		case "nc", "nd":
			return "", "", false // NC/ND 一律拒收
		}
	}
	if by {
		if sa {
			return "by-sa", findVersionToken(s), true
		}
		return "by", findVersionToken(s), true
	}
	return "", "", false
}

// findVersionToken 取版本号 token（形如 x.y；无小数点的裸数字不作版本，
// 避免把误拆的 "0" 当版本）。
func findVersionToken(s string) string {
	for _, f := range strings.Fields(s) {
		if isVersionToken(f) && strings.Contains(f, ".") {
			return f
		}
	}
	return ""
}

// allowedLicenseCode deed URL 路径中的许可码是否允许入库。
func allowedLicenseCode(code string) bool {
	switch code {
	case "by", "by-sa", "zero", "mark":
		return true
	}
	return false // 含 nc/nd 的 code 与未知 code 都拒绝
}

// isVersionToken 判断是否版本号 token（x.y 或纯数字）。
func isVersionToken(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r != '.' && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// stripHTML 清洗 Commons extmetadata 里的 HTML 片段（Artist/LicenseShortName
// 实测为 HTML），剥标签并反转义实体，保留纯文本。
func stripHTML(s string) string {
	if strings.Contains(s, "<") {
		var b strings.Builder
		depth := 0
		for _, r := range s {
			switch {
			case r == '<':
				depth++
			case r == '>':
				if depth > 0 {
					depth--
				}
			case depth == 0:
				b.WriteRune(r)
			}
		}
		s = b.String()
	}
	if strings.Contains(s, "&") {
		s = html.UnescapeString(s)
	}
	return strings.TrimSpace(s)
}
