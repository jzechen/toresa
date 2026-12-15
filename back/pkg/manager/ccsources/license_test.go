/**
 * @Time: 2026/12/15 12:00
 * @Author: jzechen
 * @File: license_test.go
 * @Software: GoLand toresa
 */

package ccsources

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLicenseFromDeedURL(t *testing.T) {
	cases := []struct {
		url     string
		license string
		version string
		ok      bool
	}{
		{"https://creativecommons.org/licenses/by/4.0/", "by", "4.0", true},
		{"https://creativecommons.org/licenses/by-sa/3.0/", "by-sa", "3.0", true},
		{"https://creativecommons.org/publicdomain/zero/1.0/", "cc0", "1.0", true},
		{"https://creativecommons.org/publicdomain/mark/1.0/", "pdm", "1.0", true},
		// NC/ND 及组合一律拒绝（非商用定位 ADR-0001）
		{"https://creativecommons.org/licenses/by-nc/4.0/", "", "", false},
		{"https://creativecommons.org/licenses/by-nc-nd/4.0/", "", "", false},
		{"https://creativecommons.org/licenses/by-nd/4.0/", "", "", false},
		// 无 licenseurl / 非 deed URL / 未知许可码
		{"", "", "", false},
		{"https://archive.org/details/foo", "", "", false},
		{"https://opensource.org/licenses/MIT", "", "", false},
	}
	for _, c := range cases {
		license, version, ok := LicenseFromDeedURL(c.url)
		require.Equal(t, c.ok, ok, "url: %s", c.url)
		if c.ok {
			require.Equal(t, c.license, license, "url: %s", c.url)
			require.Equal(t, c.version, version, "url: %s", c.url)
		}
	}
}

func TestLicenseFromCommonsName(t *testing.T) {
	cases := []struct {
		name    string
		license string
		version string
		ok      bool
	}{
		{"Public domain", "pdm", "", true},
		{"<a href='https://x'>CC BY 4.0</a>", "by", "4.0", true}, // extmetadata 实测为 HTML
		{"CC BY-SA 4.0", "by-sa", "4.0", true},
		{"CC BY-SA 3.0", "by-sa", "3.0", true},
		{"CC0 1.0", "cc0", "1.0", true},
		// NC/ND 与组合拒绝
		{"CC BY-NC 4.0", "", "", false},
		{"CC BY-NC-SA 4.0", "", "", false},
		{"CC BY-ND 4.0", "", "", false},
		// 许可不明拒绝
		{"", "", "", false},
		{"Some unknown license", "", "", false},
		{"GFDL", "", "", false},
	}
	for _, c := range cases {
		license, version, ok := LicenseFromCommonsName(c.name)
		require.Equal(t, c.ok, ok, "name: %q", c.name)
		if c.ok {
			require.Equal(t, c.license, license, "name: %q", c.name)
			require.Equal(t, c.version, version, "name: %q", c.name)
		}
	}
}

func TestStripHTML(t *testing.T) {
	require.Equal(t, "Jane Doe", stripHTML("<a href=\"https://commons.wikimedia.org/wiki/User:Jane\">Jane Doe</a>"))
	require.Equal(t, "unknown", stripHTML("unknown"))
	require.Equal(t, "A & B", stripHTML("A &amp; B"))
}
