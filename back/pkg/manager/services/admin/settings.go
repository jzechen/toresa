/**
 * @Time: 2026/12/12 00:30
 * @Author: jzechen
 * @File: settings.go
 * @Software: GoLand toresa
 */

package admin

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/jzechen/toresa/pkg/manager/utils/errcode"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"k8s.io/klog/v2"
)

// settings 集合中各配置节文档的固定 `_id`（一配置节一文档，ADR-0006）
const (
	settingsGenerationID = "generation"
	settingsAgentID      = "agent"
)

// applyStoredSettings 启动期把库内配置节叠加到运行中配置（ADR-0006）：
// settings 文档覆盖 yaml 同名字段，无文档的节保持 yaml 引导值（yaml 退为兜底）。
// 任一节读取失败即快速失败（klog.Fatalf，与 bootstrapAdmin 同一策略）。
func (h *Handler) applyStoredSettings() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var genDoc mdb.GenerationSettingsDoc
	err := h.settings.FindOne(ctx, bson.D{{Key: "_id", Value: settingsGenerationID}}).Decode(&genDoc)
	switch {
	case errors.Is(err, mongo.ErrNoDocuments):
		// 无文档：yaml 兜底，不叠加
	case err != nil:
		klog.Fatalf("load generation settings failed with %v", err)
	default:
		h.conf.SetGeneration(generationConfigFromSettings(&dto.GenerationSettings{
			Profiles:  genDoc.Profiles,
			Screening: genDoc.Screening,
		}))
		klog.V(2).InfoS("generation settings loaded from db", "profiles", len(genDoc.Profiles))
	}

	var agentDoc mdb.AgentSettingsDoc
	err = h.settings.FindOne(ctx, bson.D{{Key: "_id", Value: settingsAgentID}}).Decode(&agentDoc)
	switch {
	case errors.Is(err, mongo.ErrNoDocuments):
	case err != nil:
		klog.Fatalf("load agent settings failed with %v", err)
	default:
		h.conf.SetAgent(config.AgentConfig{
			Primary: config.AgentEndpoint{
				BaseURL: agentDoc.Primary.BaseURL, APIKey: agentDoc.Primary.APIKey, Model: agentDoc.Primary.Model,
			},
			Fallback: config.AgentEndpoint{
				BaseURL: agentDoc.Fallback.BaseURL, APIKey: agentDoc.Fallback.APIKey, Model: agentDoc.Fallback.Model,
			},
			MaxToolRounds:    agentDoc.MaxToolRounds,
			MaxRefineSources: agentDoc.MaxRefineSources,
		})
		klog.V(2).InfoS("agent settings loaded from db", "primaryModel", agentDoc.Primary.Model)
	}
}

// GetGenerationSettings 查看生成配置：settings 文档存在时以其为准（覆盖 yaml），
// 无文档时 yaml 为初始兜底。密钥只回掩码（*** + 末 4 位），不回明文。
func (h *Handler) GetGenerationSettings(ctx context.Context, req *dto.NullRsp) (*dto.GenerationSettings, error) {
	var doc mdb.GenerationSettingsDoc
	err := h.settings.FindOne(ctx, bson.D{{Key: "_id", Value: settingsGenerationID}}).Decode(&doc)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return h.generationSettingsFromConf(), nil
	}
	if err != nil {
		return nil, fmt.Errorf("find generation settings failed with %w", err)
	}

	rsp := &dto.GenerationSettings{Profiles: doc.Profiles, Screening: doc.Screening}
	maskGenerationSettings(rsp)
	return rsp, nil
}

// generationSettingsFromConf 把运行中配置转为 API 形状（密钥掩码）。
func (h *Handler) generationSettingsFromConf() *dto.GenerationSettings {
	gen := h.conf.GenerationSnapshot()
	rsp := &dto.GenerationSettings{
		Screening: dto.ScreeningSetting{
			Profile:            gen.Screening.Profile,
			AestheticThreshold: gen.Screening.AestheticThreshold,
			DedupDistance:      gen.Screening.DedupDistance,
			Audio:              audioScreeningSetting(gen.Screening.Audio),
			Model:              modelScreeningSetting(gen.Screening.Model),
			Video:              videoScreeningSetting(gen.Screening.Video),
		},
	}
	for _, p := range gen.Profiles {
		rsp.Profiles = append(rsp.Profiles, providerProfileSetting(p))
	}
	maskGenerationSettings(rsp)
	return rsp
}

// providerProfileSetting config.ProviderProfile → API 形状。
// APIKey 先原样带入，由 maskGenerationSettings 统一掩码后清空。
func providerProfileSetting(p config.ProviderProfile) dto.ProviderProfileSetting {
	return dto.ProviderProfileSetting{
		Name:           p.Name,
		Type:           p.Type,
		BaseURL:        p.BaseURL,
		APIKey:         p.APIKey,
		Model:          p.Model,
		Adapter:        p.Adapter,
		Workflow:       p.Workflow,
		RefAudioDir:    p.RefAudioDir,
		RefAudioRemote: p.RefAudioRemote,
		WaitTimeout:    p.WaitTimeout,
	}
}

// maskGenerationSettings 抹去明文密钥：apiKey 清空（omitempty 不出现在响应），
// 掩码写入 apiKeyMasked。
func maskGenerationSettings(s *dto.GenerationSettings) {
	for i := range s.Profiles {
		s.Profiles[i].APIKeyMasked = maskAPIKey(s.Profiles[i].APIKey)
		s.Profiles[i].APIKey = ""
	}
}

// maskAPIKey 密钥掩码：保留末 4 位（spec §7.3）；过短（≤4 位）整体打码。
func maskAPIKey(key string) string {
	if key == "" {
		return ""
	}
	if len(key) <= 4 {
		return "***"
	}
	return "***" + key[len(key)-4:]
}

// PutGenerationSettings 保存生成配置并热生效（spec §7.3）：apiKey 传 "" 表示
// 保留旧值（库内现值或 yaml 引导值），传新值覆盖；写入 settings 集合成功后
// 整段替换运行中配置，下一次任务即用新值（生成客户端均为任务期现场构造）。
func (h *Handler) PutGenerationSettings(ctx context.Context, req *dto.GenerationSettings) (*dto.ApplySettingsRsp, error) {
	if err := validateGenerationSettings(req); err != nil {
		return nil, err
	}

	// 空 apiKey 以当前生效值补齐（掩码回显/留空编辑都不改动旧密钥）
	old := h.conf.GenerationSnapshot()
	for i := range req.Profiles {
		p := &req.Profiles[i]
		if p.APIKey != "" {
			continue
		}
		if op, err := old.Profile(p.Name, p.Type); err == nil {
			p.APIKey = op.APIKey
		}
	}

	// 落库：以库内为准（ADR-0006），重启后不再回落 yaml 引导值
	doc := mdb.GenerationSettingsDoc{
		Id_:       settingsGenerationID,
		Profiles:  req.Profiles,
		Screening: req.Screening,
		UpdatedAt: time.Now(),
	}
	if _, err := h.settings.ReplaceOne(ctx, bson.D{{Key: "_id", Value: settingsGenerationID}}, doc,
		options.Replace().SetUpsert(true)); err != nil {
		return nil, fmt.Errorf("save generation settings failed with %w", err)
	}

	// 热生效：整段替换运行中配置（读写共用 runtimeMu，见 config/runtime.go）
	h.conf.SetGeneration(generationConfigFromSettings(req))
	klog.V(2).InfoS("generation settings applied", "profiles", len(req.Profiles))
	return &dto.ApplySettingsRsp{Applied: true}, nil
}

// validateGenerationSettings 保存前的形状校验：profile 名非空且唯一、类型合法、
// 初筛引用的必须是 score 类 profile。违规一律 InvalidArgument（HTTP 400）。
func validateGenerationSettings(req *dto.GenerationSettings) error {
	profileTypes := map[string]bool{
		config.ProviderTypeCaption:      true,
		config.ProviderTypeAudioCaption: true,
		config.ProviderTypeVideoCaption: true,
		config.ProviderTypeGenerate:     true,
		config.ProviderTypeScore:        true,
	}
	seen := map[string]bool{}
	for _, p := range req.Profiles {
		if p.Name == "" || !profileTypes[p.Type] || seen[p.Name] {
			return errcode.InvalidArgument
		}
		seen[p.Name] = true
	}
	if req.Screening.Profile != "" {
		if p := findProfileSetting(req.Profiles, req.Screening.Profile); p == nil || p.Type != config.ProviderTypeScore {
			return errcode.InvalidArgument
		}
	}
	if req.Screening.Audio.Profile != "" {
		if p := findProfileSetting(req.Profiles, req.Screening.Audio.Profile); p == nil || p.Type != config.ProviderTypeScore {
			return errcode.InvalidArgument
		}
	}
	if req.Screening.Model.Profile != "" {
		if p := findProfileSetting(req.Profiles, req.Screening.Model.Profile); p == nil || p.Type != config.ProviderTypeScore {
			return errcode.InvalidArgument
		}
	}
	if req.Screening.Video.Profile != "" {
		if p := findProfileSetting(req.Profiles, req.Screening.Video.Profile); p == nil || p.Type != config.ProviderTypeScore {
			return errcode.InvalidArgument
		}
	}
	return nil
}

// GetAgentSettings 查看 agent 配置（spec §8）：settings 文档覆盖 yaml，
// 主备密钥只回掩码。
func (h *Handler) GetAgentSettings(ctx context.Context, req *dto.NullRsp) (*dto.AgentSettings, error) {
	var doc mdb.AgentSettingsDoc
	err := h.settings.FindOne(ctx, bson.D{{Key: "_id", Value: settingsAgentID}}).Decode(&doc)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return h.agentSettingsFromConf(), nil
	}
	if err != nil {
		return nil, fmt.Errorf("find agent settings failed with %w", err)
	}

	rsp := &dto.AgentSettings{
		Primary:          doc.Primary,
		Fallback:         doc.Fallback,
		MaxToolRounds:    doc.MaxToolRounds,
		MaxRefineSources: doc.MaxRefineSources,
	}
	maskAgentSettings(rsp)
	return rsp, nil
}

// agentSettingsFromConf 把运行中 agent 配置转为 API 形状（密钥掩码）。
func (h *Handler) agentSettingsFromConf() *dto.AgentSettings {
	ag := h.conf.AgentSnapshot()
	rsp := &dto.AgentSettings{
		Primary:          agentEndpointSetting(ag.Primary),
		Fallback:         agentEndpointSetting(ag.Fallback),
		MaxToolRounds:    ag.MaxToolRounds,
		MaxRefineSources: ag.MaxRefineSources,
	}
	maskAgentSettings(rsp)
	return rsp
}

// agentEndpointSetting config.AgentEndpoint → API 形状（掩码前原样带密钥）。
func agentEndpointSetting(e config.AgentEndpoint) dto.AgentEndpointSetting {
	return dto.AgentEndpointSetting{BaseURL: e.BaseURL, APIKey: e.APIKey, Model: e.Model}
}

// maskAgentSettings 抹去主备明文密钥。
func maskAgentSettings(s *dto.AgentSettings) {
	s.Primary.APIKeyMasked = maskAPIKey(s.Primary.APIKey)
	s.Primary.APIKey = ""
	s.Fallback.APIKeyMasked = maskAPIKey(s.Fallback.APIKey)
	s.Fallback.APIKey = ""
}

// PutAgentSettings 保存 agent 配置并热生效：apiKey 传 "" 表示保留旧值；
// 护栏上限传 ≤0 保留现值（0 没有业务语义，不存在"关闭护栏"）。
func (h *Handler) PutAgentSettings(ctx context.Context, req *dto.AgentSettings) (*dto.ApplySettingsRsp, error) {
	old := h.conf.AgentSnapshot()

	if req.Primary.APIKey == "" {
		req.Primary.APIKey = old.Primary.APIKey
	}
	if req.Fallback.APIKey == "" {
		req.Fallback.APIKey = old.Fallback.APIKey
	}
	if req.MaxToolRounds <= 0 {
		req.MaxToolRounds = old.MaxToolRounds
	}
	if req.MaxRefineSources <= 0 {
		req.MaxRefineSources = old.MaxRefineSources
	}

	// 落库：以库内为准（ADR-0006），重启后不再回落 yaml 引导值
	doc := mdb.AgentSettingsDoc{
		Id_:              settingsAgentID,
		Primary:          req.Primary,
		Fallback:         req.Fallback,
		MaxToolRounds:    req.MaxToolRounds,
		MaxRefineSources: req.MaxRefineSources,
		UpdatedAt:        time.Now(),
	}
	if _, err := h.settings.ReplaceOne(ctx, bson.D{{Key: "_id", Value: settingsAgentID}}, doc,
		options.Replace().SetUpsert(true)); err != nil {
		return nil, fmt.Errorf("save agent settings failed with %w", err)
	}

	// 热生效：整段替换运行中配置（T10 agent 域按快照读取）
	h.conf.SetAgent(config.AgentConfig{
		Primary: config.AgentEndpoint{
			BaseURL: req.Primary.BaseURL, APIKey: req.Primary.APIKey, Model: req.Primary.Model,
		},
		Fallback: config.AgentEndpoint{
			BaseURL: req.Fallback.BaseURL, APIKey: req.Fallback.APIKey, Model: req.Fallback.Model,
		},
		MaxToolRounds:    req.MaxToolRounds,
		MaxRefineSources: req.MaxRefineSources,
	})
	klog.V(2).InfoS("agent settings applied", "primaryModel", req.Primary.Model, "fallbackModel", req.Fallback.Model)
	return &dto.ApplySettingsRsp{Applied: true}, nil
}

// findProfileSetting 按 profile 名查找（未找到返回 nil）。
func findProfileSetting(profiles []dto.ProviderProfileSetting, name string) *dto.ProviderProfileSetting {
	for i := range profiles {
		if profiles[i].Name == name {
			return &profiles[i]
		}
	}
	return nil
}

// audioScreeningSetting config.AudioScreeningConfig → API 形状。
func audioScreeningSetting(a config.AudioScreeningConfig) dto.AudioScreeningSetting {
	return dto.AudioScreeningSetting{
		Profile:         a.Profile,
		ScoreThreshold:  a.ScoreThreshold,
		MinDurationMs:   a.MinDurationMs,
		MaxDurationMs:   a.MaxDurationMs,
		MaxSilenceRatio: a.MaxSilenceRatio,
		MaxClipRatio:    a.MaxClipRatio,
		DedupDistance:   a.DedupDistance,
	}
}

// videoScreeningSetting config.VideoScreeningConfig → API 形状（#74）。
func videoScreeningSetting(v config.VideoScreeningConfig) dto.VideoScreeningSetting {
	return dto.VideoScreeningSetting{
		Profile:        v.Profile,
		ScoreThreshold: v.ScoreThreshold,
		MinDurationMs:  v.MinDurationMs,
		MaxDurationMs:  v.MaxDurationMs,
		MaxWidth:       v.MaxWidth,
		MaxHeight:      v.MaxHeight,
	}
}

// generationConfigFromSettings API 形状 → config 层语义（写入运行中配置）。
func generationConfigFromSettings(s *dto.GenerationSettings) config.GenerationConfig {
	gen := config.GenerationConfig{
		Screening: config.ScreeningConfig{
			Profile:            s.Screening.Profile,
			AestheticThreshold: s.Screening.AestheticThreshold,
			DedupDistance:      s.Screening.DedupDistance,
			Audio:              audioScreeningConfig(s.Screening.Audio),
			Model:              modelScreeningConfig(s.Screening.Model),
			Video:              videoScreeningConfig(s.Screening.Video),
		},
	}
	for _, p := range s.Profiles {
		gen.Profiles = append(gen.Profiles, config.ProviderProfile{
			Name:           p.Name,
			Type:           p.Type,
			BaseURL:        p.BaseURL,
			APIKey:         p.APIKey,
			Model:          p.Model,
			Adapter:        p.Adapter,
			Workflow:       p.Workflow,
			RefAudioDir:    p.RefAudioDir,
			RefAudioRemote: p.RefAudioRemote,
			WaitTimeout:    p.WaitTimeout,
		})
	}
	return gen
}

// audioScreeningConfig API 形状 → config.AudioScreeningConfig（与
// audioScreeningSetting 互为反向映射，字段一一对应）。
func audioScreeningConfig(a dto.AudioScreeningSetting) config.AudioScreeningConfig {
	return config.AudioScreeningConfig{
		Profile:         a.Profile,
		ScoreThreshold:  a.ScoreThreshold,
		MinDurationMs:   a.MinDurationMs,
		MaxDurationMs:   a.MaxDurationMs,
		MaxSilenceRatio: a.MaxSilenceRatio,
		MaxClipRatio:    a.MaxClipRatio,
		DedupDistance:   a.DedupDistance,
	}
}

// modelScreeningSetting config.ModelScreeningConfig → API 形状（#75）。
func modelScreeningSetting(m config.ModelScreeningConfig) dto.ModelScreeningSetting {
	return dto.ModelScreeningSetting{
		Profile:        m.Profile,
		ScoreThreshold: m.ScoreThreshold,
		MinTriangles:   m.MinTriangles,
		MaxTriangles:   m.MaxTriangles,
		MaxFileMB:      m.MaxFileMB,
	}
}

// modelScreeningConfig API 形状 → config.ModelScreeningConfig（与
// modelScreeningSetting 互为反向映射，字段一一对应）。
func modelScreeningConfig(m dto.ModelScreeningSetting) config.ModelScreeningConfig {
	return config.ModelScreeningConfig{
		Profile:        m.Profile,
		ScoreThreshold: m.ScoreThreshold,
		MinTriangles:   m.MinTriangles,
		MaxTriangles:   m.MaxTriangles,
		MaxFileMB:      m.MaxFileMB,
	}
}

// videoScreeningConfig API 形状 → config.VideoScreeningConfig（与
// videoScreeningSetting 互为反向映射，字段一一对应）。
func videoScreeningConfig(v dto.VideoScreeningSetting) config.VideoScreeningConfig {
	return config.VideoScreeningConfig{
		Profile:        v.Profile,
		ScoreThreshold: v.ScoreThreshold,
		MinDurationMs:  v.MinDurationMs,
		MaxDurationMs:  v.MaxDurationMs,
		MaxWidth:       v.MaxWidth,
		MaxHeight:      v.MaxHeight,
	}
}
