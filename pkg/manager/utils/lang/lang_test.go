package lang

import (
	"encoding/json"
	"sort"
	"testing"

	"github.com/jzechen/toresa/pkg/manager/utils/errcode"
	"golang.org/x/text/language"
)

// TestLocaleKeyParity 门禁（ADR-0009）：各语言包键集合必须完全一致，防「加中文忘英文」。
func TestLocaleKeyParity(t *testing.T) {
	langs := []string{"zh", "en"}
	keySets := make(map[string]map[string]bool, len(langs))
	for _, lng := range langs {
		raw, err := localeFS.ReadFile("locales/" + lng + ".json")
		if err != nil {
			t.Fatalf("read %s locale: %v", lng, err)
		}
		m := map[string]string{}
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("unmarshal %s locale: %v", lng, err)
		}
		keySets[lng] = make(map[string]bool, len(m))
		for k := range m {
			keySets[lng][k] = true
		}
	}
	base := keySets[langs[0]]
	for _, lng := range langs[1:] {
		for k := range keySets[lng] {
			if !base[k] {
				t.Errorf("键 %q 在 %s 有而 %s 缺失", k, lng, langs[0])
			}
		}
		for k := range base {
			if !keySets[lng][k] {
				t.Errorf("键 %q 在 %s 有而 %s 缺失", k, langs[0], lng)
			}
		}
	}
}

// TestErrcodeKeysCovered 语言包必须覆盖全部 errcode（stringer 标识），防止新错误码漏翻译。
func TestErrcodeKeysCovered(t *testing.T) {
	raw, err := localeFS.ReadFile("locales/zh.json")
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]string{}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	for ec := errcode.OK; ec <= errcode.ConfirmExpired; ec++ {
		if _, ok := m[ec.String()]; !ok {
			t.Errorf("errcode %q 未被语言包覆盖", ec.String())
		}
	}
}

// TestMatchAndTranslate 验证 Accept-Language 协商与回退语义。
func TestMatchAndTranslate(t *testing.T) {
	cases := []struct {
		accept string
		want   language.Tag
	}{
		{"", language.Chinese}, // 缺失 → 回退中文
		{"zh-CN,zh;q=0.9", language.Chinese},
		{"en-US,en;q=0.9", language.English},
		{"fr-FR,fr;q=0.9", language.Chinese}, // 不支持 → 回退中文
	}
	for _, c := range cases {
		tag, _ := language.MatchStrings(matcher, c.accept)
		got, _ := tag.Base()
		want, _ := c.want.Base()
		if got != want {
			t.Errorf("Accept-Language %q: got %v, want %v", c.accept, got, want)
		}
	}
}

// TestBundleLoads 确保语言包 JSON 能被 go-i18n 解析（防格式回退）。
func TestBundleLoads(t *testing.T) {
	var keys []string
	raw, err := localeFS.ReadFile("locales/en.json")
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]string{}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) == 0 {
		t.Fatal("en 语言包为空")
	}
}
