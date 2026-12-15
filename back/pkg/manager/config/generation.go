/**
 * @Time: 2026/12/11 15:00
 * @Author: jzechen
 * @File: generation.go
 * @Software: GoLand toresa
 */

package config

import "fmt"

// Provider Profile 类型（ADR-0002：OpenAI 兼容协议主干，非标协议走 Adapter）
const (
	ProviderTypeCaption      = "caption"       // 视觉理解：图像源素材特征描述
	ProviderTypeAudioCaption = "audio-caption" // 音频理解（云端 omni）：音频源素材特征描述（#80）
	ProviderTypeVideoCaption = "video-caption" // 视频理解（云端 vl）：视频源素材特征描述（#74）
	ProviderTypeGenerate     = "generate"      // 图片生成：变体产出（视频/3D 同类型走 Adapter）
	ProviderTypeScore        = "score"         // 美学评分：初筛自动淘汰低分变体
)

// ProviderProfile 生成配置（Provider Profile）：指向某个生成服务的连接配置
// （地址、密钥、模型），任务按 profile 名引用，可随时切换服务而不改代码。
type ProviderProfile struct {
	// Name profile 名，任务按此引用，需唯一
	Name string `yaml:"name"`
	// Type 服务类型：caption / audio-caption / generate / score
	Type string `yaml:"type"`
	// BaseURL OpenAI 兼容协议根地址
	BaseURL string `yaml:"baseURL"`
	// APIKey 服务密钥
	APIKey string `yaml:"apiKey"`
	// Model 模型名
	Model string `yaml:"model"`
	// Adapter 非标协议适配器名（ADR-0002）：为空表示 OpenAI 兼容协议主干；
	// 配置后由同名 Adapter 接入，其余连接参数仍从本 profile 读取
	Adapter string `yaml:"adapter"`
	// Workflow Adapter 附加配置（选填）：comfyui Adapter 的 workflow 模板
	// （ComfyUI API 格式 JSON，占位符 ${prompt}/${model}/${seed}/${width}/
	// ${height} 由 Adapter 注入，样例见 docs/integrations/comfyui-adapter.md）；
	// 其余 Adapter 忽略本字段
	Workflow string `yaml:"workflow"`
	// RefAudioDir 语音克隆参考音频的 manager 侧导出目录（选填，gpt-sovits
	// Adapter 用，#83）：容器内可写路径，须与 GPT-SoVITS 侧目录 bind mount
	// 同一宿主目录（api_v2 的 ref_audio_path 只接受服务端本地文件）。
	// 其余 Adapter 忽略本字段
	RefAudioDir string `yaml:"refAudioDir"`
	// RefAudioRemote 上述共享目录在 GPT-SoVITS 服务端可见的路径前缀（选填，
	// gpt-sovits Adapter 用；Windows 一键包通常为 D:/... 形式），ref_audio_path
	// = RefAudioRemote + /{source_id}.{ext}。其余 Adapter 忽略本字段
	RefAudioRemote string `yaml:"refAudioRemote"`
	// WaitTimeout comfyui Adapter 的产物等待上限，秒（选填，ADR-0010）：提交
	// workflow 后轮询 /history 的最长等待，需覆盖 ComfyUI 队列排队——域内多
	// 任务并发提交后，单张产物的等待含其他任务的执行耗时，视频 profile 配
	// 1800–3600（30–60 分钟）。0 表示缺省 600（10 分钟）。其余 Adapter 忽略
	// 本字段
	WaitTimeout int `yaml:"waitTimeout"`
}

// ScreeningConfig 初筛配置：变体进入待审队列前的自动评分与感知指纹去重。
// profile 未配置时初筛整体关闭（改造产物全部直接进入待审，保持既有行为）。
type ScreeningConfig struct {
	// Profile score 类 profile 名；为空表示不启用初筛
	Profile string `yaml:"profile"`
	// AestheticThreshold 美学阈值：评分低于该值的变体自动淘汰；
	// 0 表示不按分数淘汰（评分仍持久化，供终审对照）
	AestheticThreshold float64 `yaml:"aestheticThreshold"`
	// DedupDistance 感知指纹判重距离（汉明距离 ≤ 该值判为雷同并淘汰）；
	// 0 表示仅完全相同的指纹判重
	DedupDistance int `yaml:"dedupDistance"`
	// Audio 音频初筛配置（#84 三件套：规则 + 云端打分 + chromaprint 判重）；
	// Profile 未配置时音频初筛整体关闭（与图像链路行为一致）
	Audio AudioScreeningConfig `yaml:"audio"`
	// Video 视频初筛配置（#74：容器规则 + 云端 vl 打分；指纹层 v1 缺席）；
	// Profile 未配置时视频初筛整体关闭（与图像/音频链路行为一致）
	Video VideoScreeningConfig `yaml:"video"`
	// Model 3D 初筛配置（#75：规则 + 快照 vl 打分，无指纹）；Profile 未配置
	// 时 3D 初筛整体关闭（变体直接进入待审）
	Model ModelScreeningConfig `yaml:"model"`
}

// ModelScreeningConfig 3D 初筛配置（#75）。规则层（glb 可解析/面数/文件
// 大小）在打分层之前短路；打分层把工作流快照 PNG 按图像形态喂 score 类
// profile（复用图像评分形状）。淘汰原因复用既有枚举（规则/低分记
// score_below_threshold）；3D 无感知指纹，不做判重（#71 明示待真机数据后议）。
type ModelScreeningConfig struct {
	// Profile score 类 profile 名（云端 vl 模型）；为空表示 3D 初筛整体关闭
	Profile string `yaml:"profile"`
	// ScoreThreshold 快照打分阈值：评分低于该值的变体自动淘汰；
	// 0 表示不按分数淘汰（评分仍持久化，供终审对照）
	ScoreThreshold float64 `yaml:"scoreThreshold"`
	// MinTriangles 面数下限，低于即淘汰；0 表示不设下限
	MinTriangles int `yaml:"minTriangles"`
	// MaxTriangles 面数上限，超出即淘汰；0 表示不设上限
	MaxTriangles int `yaml:"maxTriangles"`
	// MaxFileMB 模型文件大小上限（MB），超出即淘汰；0 表示不设上限
	MaxFileMB int `yaml:"maxFileMB"`
}

// AudioScreeningConfig 音频初筛配置（#84）。规则层与打分层的淘汰原因统一
// 记 score_below_threshold，判重记 duplicate（复用图像初筛的既有枚举）。
type AudioScreeningConfig struct {
	// Profile score 类 profile 名（云端 omni 模型，与 audio caption 同款
	// 模型形态）；为空表示音频初筛整体关闭
	Profile string `yaml:"profile"`
	// ScoreThreshold 打分阈值：评分低于该值的变体自动淘汰；
	// 0 表示不按分数淘汰（评分仍持久化，供终审对照）
	ScoreThreshold float64 `yaml:"scoreThreshold"`
	// MinDurationMs 时长下限（毫秒），低于即淘汰；0 表示不设下限
	MinDurationMs int `yaml:"minDurationMs"`
	// MaxDurationMs 时长上限（毫秒），超出即淘汰；0 表示不设上限。
	// 上限同时为云端 omni 的 base64 载荷兜底（input_audio 有 10MB 编码上限）
	MaxDurationMs int `yaml:"maxDurationMs"`
	// MaxSilenceRatio 静音样本占比上限，超出即淘汰；0 表示不做静音检测
	MaxSilenceRatio float64 `yaml:"maxSilenceRatio"`
	// MaxClipRatio 削波样本占比上限，超出即淘汰；0 表示不做削波检测
	MaxClipRatio float64 `yaml:"maxClipRatio"`
	// DedupDistance chromaprint 指纹判重距离（汉明距离 ≤ 该值判为雷同
	// 并淘汰）；0 表示仅完全相同的指纹判重
	DedupDistance int `yaml:"dedupDistance"`
}

// VideoScreeningConfig 视频初筛配置（#74）。规则层与打分层的淘汰原因统一
// 记 score_below_threshold；指纹层 v1 缺席（纯 Go 抽帧不可行，见票-resolution），
// 无判重配置项。
type VideoScreeningConfig struct {
	// Profile score 类 profile 名（云端 vl 模型，与 video caption 同款
	// 模型形态）；为空表示视频初筛整体关闭
	Profile string `yaml:"profile"`
	// ScoreThreshold 打分阈值：评分低于该值的变体自动淘汰；
	// 0 表示不按分数淘汰（评分仍持久化，供终审对照）
	ScoreThreshold float64 `yaml:"scoreThreshold"`
	// MinDurationMs 时长下限（毫秒），低于即淘汰；0 表示不设下限
	MinDurationMs int `yaml:"minDurationMs"`
	// MaxDurationMs 时长上限（毫秒），超出即淘汰；0 表示不设上限。
	// 上限同时为云端 vl 的 base64 载荷兜底参照（载荷上限见
	// generation.MaxCaptionVideoRaw）
	MaxDurationMs int `yaml:"maxDurationMs"`
	// MaxWidth 分辨率上限（宽，像素），超出即淘汰；0 表示不检查
	MaxWidth int `yaml:"maxWidth"`
	// MaxHeight 分辨率上限（高，像素），超出即淘汰；0 表示不检查
	MaxHeight int `yaml:"maxHeight"`
}

// GenerationConfig 生成配置段：多个 Provider Profile 的集合与初筛配置。
type GenerationConfig struct {
	Profiles  []ProviderProfile `yaml:"profiles"`
	Screening ScreeningConfig   `yaml:"screening"`
}

// Profile 按 profile 名与期望类型查找配置；名字不存在或类型不匹配均为配置错误。
func (g *GenerationConfig) Profile(name, typ string) (*ProviderProfile, error) {
	for i := range g.Profiles {
		p := &g.Profiles[i]
		if p.Name == name {
			if p.Type != typ {
				return nil, fmt.Errorf("provider profile %q is type %q, want %q", name, p.Type, typ)
			}
			return p, nil
		}
	}
	return nil, fmt.Errorf("provider profile %q (type %s) not configured", name, typ)
}
