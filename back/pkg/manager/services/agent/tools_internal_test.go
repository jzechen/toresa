/**
 * @Time: 2026/12/14 18:40
 * @Author: jzechen
 * @File: tools_internal_test.go
 * @Software: GoLand toresa
 */

package agent

// 音频改造工具（#87）参数解析与确认卡文本的白盒单元测试：
// 链路未就绪（#80/#81 未落地）时确认卡路径无法端到端触达，
// 缺省值/范围校验/Summary 文本契约在此直接验证。

import (
	"testing"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/stretchr/testify/require"
)

func TestParseAudioRefineArgsDefaults(t *testing.T) {
	args, reject := parseAudioRefineArgs(`{"sourceIDs":["a","b"]}`, 0)
	require.Empty(t, reject)
	require.Equal(t, []string{"a", "b"}, args.SourceIDs)
	require.Equal(t, "transform", args.Mode, "mode 缺省 transform（#61 变换优先）")
	require.Equal(t, 4, args.VariantCount, "variantCount 缺省 4")
}

func TestParseAudioRefineArgsExplicitMode(t *testing.T) {
	args, reject := parseAudioRefineArgs(`{"sourceIDs":["a"],"mode":"regeneration","variantCount":8}`, 0)
	require.Empty(t, reject)
	require.Equal(t, "regeneration", args.Mode)
	require.Equal(t, 8, args.VariantCount)
}

func TestParseAudioRefineArgsRejects(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"缺 sourceIDs", `{}`, "缺少 sourceIDs"},
		{"空 sourceIDs", `{"sourceIDs":[]}`, "缺少 sourceIDs"},
		{"非法 mode", `{"sourceIDs":["a"],"mode":"remix"}`, "mode 仅支持"},
		{"variantCount 过小", `{"sourceIDs":["a"],"variantCount":3}`, "variantCount 超出范围"},
		{"variantCount 过大", `{"sourceIDs":["a"],"variantCount":9}`, "variantCount 超出范围"},
		{"非法 JSON", `not-json`, "参数不是合法 JSON 对象"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, reject := parseAudioRefineArgs(tc.raw, 0)
			require.Contains(t, reject, tc.want)
		})
	}
}

func TestParseAudioRefineArgsBatchOverLimit(t *testing.T) {
	_, reject := parseAudioRefineArgs(`{"sourceIDs":["s1","s2","s3"]}`, 2)
	require.Contains(t, reject, "最多 2 条")
}

func TestAudioModeText(t *testing.T) {
	require.Contains(t, audioModeText("transform"), "变换")
	require.Contains(t, audioModeText("regeneration"), "再生成")
}

// 确认卡 Summary 契约（#87）：含媒体类型/改造方式/变体数/源素材数四要素，
// 不含 profile 信息。
func TestAudioRefineSummaryContract(t *testing.T) {
	args, reject := parseAudioRefineArgs(`{"sourceIDs":["a","b","c"]}`, 0)
	require.Empty(t, reject)
	summary := audioRefineSummary(args)
	require.Contains(t, summary, "媒体类型：音频")
	require.Contains(t, summary, "改造方式：变换")
	require.Contains(t, summary, "3 条源素材")
	require.Contains(t, summary, "4 个变体")
	require.NotContains(t, summary, "profile")
}

// resolveAudioProfiles 真实解析（#82）：caption 取 audio-caption 型、generate
// 取 ace-step 型 generate profile；缺任一型即「未就绪」拒绝（不静默）。
func TestResolveAudioProfiles(t *testing.T) {
	h := &Handler{conf: &config.CollectorManager{}}

	// 未配置任何 profile：拒绝且不出名字
	caption, generate, reject := h.resolveAudioProfiles()
	require.Empty(t, caption)
	require.Empty(t, generate)
	require.Contains(t, reject, "未就绪")
	require.Contains(t, reject, "audio-caption")

	// 配了 caption 型但缺 ace-step 生成型：仍拒绝
	h.conf.SetGeneration(config.GenerationConfig{Profiles: []config.ProviderProfile{
		{Name: "omni-caption", Type: "audio-caption", Model: "qwen3.8-omni-flash"},
		{Name: "image-gen", Type: "generate", Model: "wanx-v1"},
	}})
	_, _, reject = h.resolveAudioProfiles()
	require.Contains(t, reject, "未就绪")
	require.Contains(t, reject, "ace-step")

	// 两型齐备：返回第一个匹配 profile（生图型 generate profile 不干扰选名）
	h.conf.SetGeneration(config.GenerationConfig{Profiles: []config.ProviderProfile{
		{Name: "vlm-caption", Type: "caption", Model: "qwen-vl"},
		{Name: "image-gen", Type: "generate", Model: "wanx-v1"},
		{Name: "omni-caption", Type: "audio-caption", Model: "qwen3.8-omni-flash"},
		{Name: "ace-step-local", Type: "generate", Model: "ACE-Step-v1-3.5B", Adapter: "ace-step"},
	}})
	caption, generate, reject = h.resolveAudioProfiles()
	require.Empty(t, reject)
	require.Equal(t, "omni-caption", caption)
	require.Equal(t, "ace-step-local", generate)
}

// ---- 3D 改造工具（#75）：参数解析与确认卡文本契约（与音频工具同构）----

func TestParseModelRefineArgsDefaults(t *testing.T) {
	args, reject := parseModelRefineArgs(`{"sourceIDs":["a","b"]}`, 0)
	require.Empty(t, reject)
	require.Equal(t, []string{"a", "b"}, args.SourceIDs)
	require.Equal(t, 4, args.VariantCount, "variantCount 缺省 4")
}

func TestParseModelRefineArgsRejects(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"缺 sourceIDs", `{}`, "缺少 sourceIDs"},
		{"variantCount 过大", `{"sourceIDs":["a"],"variantCount":9}`, "variantCount 超出范围"},
		{"非法 JSON", `not-json`, "参数不是合法 JSON 对象"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, reject := parseModelRefineArgs(tc.raw, 0)
			require.Contains(t, reject, tc.want)
		})
	}
}

func TestParseModelRefineArgsBatchOverLimit(t *testing.T) {
	_, reject := parseModelRefineArgs(`{"sourceIDs":["s1","s2","s3"]}`, 2)
	require.Contains(t, reject, "最多 2 条")
}

// 确认卡 Summary 契约（#87 同款）：媒体类型/变体数/源素材数，不含 profile
// 信息；图生 3D 无 mode 维度（只有变换一态，#71）。
func TestModelRefineSummaryContract(t *testing.T) {
	args, reject := parseModelRefineArgs(`{"sourceIDs":["a","b","c"]}`, 0)
	require.Empty(t, reject)
	summary := modelRefineSummary(args)
	require.Contains(t, summary, "图片源素材")
	require.Contains(t, summary, "图生 3D")
	require.Contains(t, summary, "3 条")
	require.Contains(t, summary, "4 个变体")
	require.NotContains(t, summary, "profile")
}

// resolveModelProfiles 真实解析（#75）：generate 取第一个 comfyui 型 generate
// profile；未配置即「未就绪」拒绝（不静默）。3D 无 caption 腿，caption 位恒空。
func TestResolveModelProfiles(t *testing.T) {
	h := &Handler{conf: &config.CollectorManager{}}

	// 未配置任何 profile：拒绝且不出名字
	caption, generate, reject := h.resolveModelProfiles()
	require.Empty(t, generate)
	require.Empty(t, caption)
	require.Contains(t, reject, "未就绪")
	require.Contains(t, reject, "comfyui")

	// 只有生图型 OpenAI 兼容 profile（无 comfyui）：仍拒绝
	h.conf.SetGeneration(config.GenerationConfig{Profiles: []config.ProviderProfile{
		{Name: "image-gen", Type: "generate", Model: "wanx-v1"},
	}})
	_, _, reject = h.resolveModelProfiles()
	require.Contains(t, reject, "未就绪")

	// comfyui 型 profile 在列：返回第一个匹配（其他型不干扰选名）
	h.conf.SetGeneration(config.GenerationConfig{Profiles: []config.ProviderProfile{
		{Name: "image-gen", Type: "generate", Model: "wanx-v1"},
		{Name: "comfyui-3d", Type: "generate", Model: "hunyuan3d-2mini", Adapter: "comfyui"},
	}})
	caption, generate, reject = h.resolveModelProfiles()
	require.Empty(t, reject)
	require.Equal(t, "comfyui-3d", generate)
	require.Empty(t, caption, "3D 无 caption 腿（#75）")
}
