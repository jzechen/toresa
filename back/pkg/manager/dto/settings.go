/**
 * @Time: 2026/12/12 00:30
 * @Author: jzechen
 * @File: settings.go
 * @Software: GoLand toresa
 */

package dto

// settings 集合的配置节 DTO（ADR-0006，spec §4）：GET/PUT /admin/settings/* 的
// 契约形状，同时是 settings 集合的存储形状——json tag 服务 API 序列化，
// bson tag 服务落库（与 json 同名；mdb 连接开启 UseJSONStructTags，本就以
// json tag 兜底，显式写出以满足模型约定）。config 层同名结构只有 yaml tag，
// 语义复用但序列化另立（spec §4：避免两套定义）。

// ProviderProfileSetting 生成服务 Profile：config.ProviderProfile 的语义 +
// 密钥掩码字段。GET 只回 apiKeyMasked（*** + 末 4 位）；PUT 用 apiKey 传新值，
// 传 "" 表示保留旧值；apiKeyMasked 仅出现在响应中，写入时忽略。
type ProviderProfileSetting struct {
	Name         string `json:"name" bson:"name" example:"gen-default"`
	Type         string `json:"type" bson:"type" example:"image-generation"`
	BaseURL      string `json:"baseURL" bson:"baseURL" example:"https://api.example.com/v1"`
	APIKey       string `json:"apiKey,omitempty" bson:"apiKey,omitempty" example:""`
	APIKeyMasked string `json:"apiKeyMasked,omitempty" bson:"-" example:"***abcd"`
	Model        string `json:"model" bson:"model" example:"flux-schnell"`
	Adapter      string `json:"adapter" bson:"adapter" example:"siliconflow"`
	// Workflow Adapter 附加配置（选填）：comfyui Adapter 的 workflow 模板 JSON
	Workflow string `json:"workflow,omitempty" bson:"workflow,omitempty" example:"{\"3\": {\"class_type\": \"KSampler\"}}"`
	// RefAudioDir 语音克隆参考音频的 manager 侧导出目录（gpt-sovits Adapter，
	// 与 GPT-SoVITS 侧 bind mount 同一宿主目录）
	RefAudioDir string `json:"refAudioDir,omitempty" bson:"refAudioDir,omitempty"`
	// RefAudioRemote 共享目录在 GPT-SoVITS 服务端可见的路径前缀（gpt-sovits Adapter）
	RefAudioRemote string `json:"refAudioRemote,omitempty" bson:"refAudioRemote,omitempty"`
	// WaitTimeout comfyui Adapter 的产物等待上限，秒（选填，ADR-0010）：覆盖
	// ComfyUI 队列等待（视频 profile 配 1800–3600）；0 表示缺省 600（10 分钟）
	WaitTimeout int `json:"waitTimeout,omitempty" bson:"waitTimeout,omitempty"`
}

// ScreeningSetting 初筛参数：config.ScreeningConfig 的 settings/API 形状。
type ScreeningSetting struct {
	// Profile score 类 profile 名；空表示初筛关闭
	Profile string `json:"profile" bson:"profile"`
	// AestheticThreshold 美学阈值，0 表示不按分淘汰
	AestheticThreshold float64 `json:"aestheticThreshold" bson:"aestheticThreshold"`
	// DedupDistance 感知指纹判重距离
	DedupDistance int `json:"dedupDistance" bson:"dedupDistance"`
	// Audio 音频初筛参数（#84）；Video 视频初筛参数（#74）；Model 3D 初筛
	// 参数（#75）。三者同样受整段替换语义约束——必须与 config.ScreeningConfig
	// 字段一一对应，否则 yaml 配好的段会被一次 PUT（或重启叠加）静默清零
	Audio AudioScreeningSetting `json:"audio" bson:"audio"`
	// Video 视频初筛参数（#74）；Profile 空表示视频初筛整体关闭。
	Video VideoScreeningSetting `json:"video" bson:"video"`
	// Model 3D 初筛参数（#75）；Profile 空表示 3D 初筛整体关闭
	Model ModelScreeningSetting `json:"model" bson:"model"`
}

// ModelScreeningSetting 3D 初筛参数：config.ModelScreeningConfig 的
// settings/API 形状（字段与 config 层一一对应，零值语义同 config 层）。
type ModelScreeningSetting struct {
	// Profile score 类 profile 名（云端 vl 模型）；空表示 3D 初筛整体关闭
	Profile string `json:"profile" bson:"profile"`
	// ScoreThreshold 快照打分阈值，0 表示不按分数淘汰
	ScoreThreshold float64 `json:"scoreThreshold" bson:"scoreThreshold"`
	// MinTriangles 面数下限，0 表示不设下限
	MinTriangles int `json:"minTriangles" bson:"minTriangles"`
	// MaxTriangles 面数上限，0 表示不设上限
	MaxTriangles int `json:"maxTriangles" bson:"maxTriangles"`
	// MaxFileMB 模型文件大小上限（MB），0 表示不设上限
	MaxFileMB int `json:"maxFileMB" bson:"maxFileMB"`
}

// AudioScreeningSetting 音频初筛参数：config.AudioScreeningConfig 的
// settings/API 形状（字段与 config 层一一对应，零值语义同 config 层）。
type AudioScreeningSetting struct {
	// Profile score 类 profile 名（云端 omni）；空表示音频初筛整体关闭
	Profile string `json:"profile" bson:"profile"`
	// ScoreThreshold 打分阈值，0 表示不按分数淘汰
	ScoreThreshold float64 `json:"scoreThreshold" bson:"scoreThreshold"`
	// MinDurationMs 时长下限（毫秒），0 表示不设下限
	MinDurationMs int `json:"minDurationMs" bson:"minDurationMs"`
	// MaxDurationMs 时长上限（毫秒），0 表示不设上限
	MaxDurationMs int `json:"maxDurationMs" bson:"maxDurationMs"`
	// MaxSilenceRatio 静音样本占比上限，0 表示不检测
	MaxSilenceRatio float64 `json:"maxSilenceRatio" bson:"maxSilenceRatio"`
	// MaxClipRatio 削波样本占比上限，0 表示不检测
	MaxClipRatio float64 `json:"maxClipRatio" bson:"maxClipRatio"`
	// DedupDistance chromaprint 指纹判重距离
	DedupDistance int `json:"dedupDistance" bson:"dedupDistance"`
}

// VideoScreeningSetting 视频初筛参数：config.VideoScreeningConfig 的
// settings/API 形状（字段与 config 层一一对应，零值语义同 config 层）。
type VideoScreeningSetting struct {
	// Profile score 类 profile 名（云端 vl）；空表示视频初筛整体关闭
	Profile string `json:"profile" bson:"profile"`
	// ScoreThreshold 打分阈值，0 表示不按分数淘汰
	ScoreThreshold float64 `json:"scoreThreshold" bson:"scoreThreshold"`
	// MinDurationMs 时长下限（毫秒），0 表示不设下限
	MinDurationMs int `json:"minDurationMs" bson:"minDurationMs"`
	// MaxDurationMs 时长上限（毫秒），0 表示不设上限
	MaxDurationMs int `json:"maxDurationMs" bson:"maxDurationMs"`
	// MaxWidth 分辨率上限（宽，像素），0 表示不检查
	MaxWidth int `json:"maxWidth" bson:"maxWidth"`
	// MaxHeight 分辨率上限（高，像素），0 表示不检查
	MaxHeight int `json:"maxHeight" bson:"maxHeight"`
}

// GenerationSettings generation 配置节（settings 集合 `_id: "generation"`）。
type GenerationSettings struct {
	Profiles  []ProviderProfileSetting `json:"profiles" bson:"profiles"`
	Screening ScreeningSetting         `json:"screening" bson:"screening"`
}

// AgentEndpointSetting agent 模型端点：config.AgentEndpoint 的语义 +
// 密钥掩码字段（语义同 ProviderProfileSetting）。
type AgentEndpointSetting struct {
	BaseURL      string `json:"baseURL" bson:"baseURL" example:"https://api.example.com/v1"`
	APIKey       string `json:"apiKey,omitempty" bson:"apiKey,omitempty" example:""`
	APIKeyMasked string `json:"apiKeyMasked,omitempty" bson:"-" example:"***abcd"`
	Model        string `json:"model" bson:"model" example:"qwen-max"`
}

// AgentSettings agent 配置节（settings 集合 `_id: "agent"`，spec §8）：
// 主备端点与护栏上限，为 agent 票（T10）提供运行时配置来源。
type AgentSettings struct {
	Primary  AgentEndpointSetting `json:"primary" bson:"primary"`
	Fallback AgentEndpointSetting `json:"fallback" bson:"fallback"`
	// MaxToolRounds 单次请求 tool-call 循环上限；PUT 传 ≤0 保留现值
	MaxToolRounds int `json:"maxToolRounds" bson:"maxToolRounds"`
	// MaxRefineSources 单轮触发改造批的 sourceIDs 上限；PUT 传 ≤0 保留现值
	MaxRefineSources int `json:"maxRefineSources" bson:"maxRefineSources"`
}

// ApplySettingsRsp 配置保存的返回：写入 settings 并热生效。
type ApplySettingsRsp struct {
	Applied bool `json:"applied"`
}
