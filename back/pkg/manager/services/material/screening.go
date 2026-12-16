/**
 * @Time: 2026/12/11 21:40
 * @Author: jzechen
 * @File: screening.go
 * @Software: GoLand toresa
 */

package material

import (
	"context"
	"fmt"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/generation"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/jzechen/toresa/pkg/manager/screening"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/options"
	"k8s.io/klog/v2"
)

// screeningPolicy 初筛策略：变体进入待审队列前的自动评分与感知指纹判重。
// 未配置 score 类 profile 时为 nil，初筛整体关闭（改造产物直接进入待审）。
type screeningPolicy struct {
	scorer        generation.Scorer
	threshold     float64 // 美学阈值，低于即淘汰；0 表示不按分数淘汰
	dedupDistance int     // 感知指纹判重距离，≤ 该值判为雷同
}

// buildScreeningPolicy 从生成配置构造初筛策略。
// profile 未配置返回 nil（初筛关闭）；profile 类型不匹配视为配置错误。
// 读快照：settings 热更新（ADR-0006）会在运行中整段替换配置。
func (h *Handler) buildScreeningPolicy() (*screeningPolicy, error) {
	gen := h.conf.GenerationSnapshot()
	s := gen.Screening
	if s.Profile == "" {
		return nil, nil
	}
	profile, err := gen.Profile(s.Profile, config.ProviderTypeScore)
	if err != nil {
		return nil, err
	}
	policy := &screeningPolicy{
		threshold:     s.AestheticThreshold,
		dedupDistance: s.DedupDistance,
	}
	if profile.Adapter != "" {
		// ADR-0002：非标协议评分服务（本地 aesthetic predictor 等）走 Adapter，
		// 地址/密钥/模型仍从同一套 profile 配置读取
		policy.scorer = generation.NewScoreAdapter(*profile)
	} else {
		policy.scorer = generation.NewClient(*profile)
	}
	return policy, nil
}

// audioScreeningPolicy 音频初筛策略（#84 三件套：本地规则 + 云端 omni 打分 +
// chromaprint 指纹判重），与图像 screeningPolicy 同构分层。
// 未配置 score 类 profile 时为 nil，音频初筛整体关闭（变体直接进入待审）。
type audioScreeningPolicy struct {
	scorer          generation.Scorer
	scoreThreshold  float64 // 打分阈值，低于即淘汰；0 表示不按分数淘汰
	minDurationMs   int     // 时长下限，低于即淘汰；0 表示不设下限
	maxDurationMs   int     // 时长上限，超出即淘汰；0 表示不设上限
	maxSilenceRatio float64 // 静音样本占比上限，超出即淘汰；0 表示不检测
	maxClipRatio    float64 // 削波样本占比上限，超出即淘汰；0 表示不检测
	dedupDistance   int     // chromaprint 指纹判重距离
}

// buildAudioScreeningPolicy 从生成配置构造音频初筛策略（#84）。
// profile 未配置返回 nil（音频初筛整体关闭，链路不中断，行为与图像一致）；
// 音频评分要求云端 omni 形态（OpenAI 兼容 input_audio，#80 同款），非标
// Adapter（本地 aesthetic predictor 等图像专用服务）视为配置错误。
func (h *Handler) buildAudioScreeningPolicy() (*audioScreeningPolicy, error) {
	gen := h.conf.GenerationSnapshot()
	a := gen.Screening.Audio
	if a.Profile == "" {
		return nil, nil
	}
	profile, err := gen.Profile(a.Profile, config.ProviderTypeScore)
	if err != nil {
		return nil, err
	}
	if profile.Adapter != "" {
		return nil, fmt.Errorf("audio score profile %q must use the OpenAI-compatible audio form, got adapter %q", a.Profile, profile.Adapter)
	}
	return &audioScreeningPolicy{
		scorer:          generation.NewClient(*profile),
		scoreThreshold:  a.ScoreThreshold,
		minDurationMs:   a.MinDurationMs,
		maxDurationMs:   a.MaxDurationMs,
		maxSilenceRatio: a.MaxSilenceRatio,
		maxClipRatio:    a.MaxClipRatio,
		dedupDistance:   a.DedupDistance,
	}, nil
}

// modelScreeningPolicy 3D 初筛策略（#75：本地规则 + 快照 vl 打分，无指纹
// 判重），与图像/音频策略同构分层。打分把工作流快照 PNG 按图像形态喂
// score 类 profile（复用图像评分形状，无需 input_audio 式扩展）；快照缺失
// 时跳过打分（工作流未产出快照不阻断链路，变体直接待审）。
// 未配置 score 类 profile 时为 nil，3D 初筛整体关闭。
type modelScreeningPolicy struct {
	scorer         generation.Scorer
	scoreThreshold float64 // 快照打分阈值，低于即淘汰；0 表示不按分数淘汰
	minTriangles   int     // 面数下限，低于即淘汰；0 表示不设下限
	maxTriangles   int     // 面数上限，超出即淘汰；0 表示不设上限
	maxFileMB      int     // 模型文件大小上限（MB），超出即淘汰；0 表示不设上限
}

// buildModelScreeningPolicy 从生成配置构造 3D 初筛策略（#75）。
// profile 未配置返回 nil（3D 初筛整体关闭，链路不中断）；快照打分要求云端
// OpenAI 兼容形态（image data/URL），非标 Adapter 视为配置错误（与音频
// 打分同一口径，#84 先例）。
func (h *Handler) buildModelScreeningPolicy() (*modelScreeningPolicy, error) {
	gen := h.conf.GenerationSnapshot()
	m := gen.Screening.Model
	if m.Profile == "" {
		return nil, nil
	}
	profile, err := gen.Profile(m.Profile, config.ProviderTypeScore)
	if err != nil {
		return nil, err
	}
	if profile.Adapter != "" {
		return nil, fmt.Errorf("model score profile %q must use the OpenAI-compatible image form, got adapter %q", m.Profile, profile.Adapter)
	}
	return &modelScreeningPolicy{
		scorer:         generation.NewClient(*profile),
		scoreThreshold: m.ScoreThreshold,
		minTriangles:   m.MinTriangles,
		maxTriangles:   m.MaxTriangles,
		maxFileMB:      m.MaxFileMB,
	}, nil
}

// videoScreeningPolicy 视频初筛策略（#74：容器规则 + 云端 vl 打分；指纹层
// v1 缺席——纯 Go 抽帧不可行且部署禁 ffmpeg CLI，Asset.Vfp 恒 0、判重跳过，
// 取舍记录见票-resolution），与图像/音频策略同构分层。
// 未配置 score 类 profile 时为 nil，视频初筛整体关闭（变体直接进入待审）。
type videoScreeningPolicy struct {
	scorer         generation.Scorer
	scoreThreshold float64 // 打分阈值，低于即淘汰；0 表示不按分数淘汰
	minDurationMs  int     // 时长下限，低于即淘汰；0 表示不设下限
	maxDurationMs  int     // 时长上限，超出即淘汰；0 表示不设上限
	maxWidth       int     // 分辨率上限（宽），超出即淘汰；0 表示不检查
	maxHeight      int     // 分辨率上限（高），超出即淘汰；0 表示不检查
}

// buildVideoScreeningPolicy 从生成配置构造视频初筛策略（#74）。
// profile 未配置返回 nil（视频初筛整体关闭，链路不中断，行为与图像/音频
// 一致）；视频评分要求云端 vl 形态（OpenAI 兼容 video_url，#74 同款），
// 非标 Adapter（本地 aesthetic predictor 等图像专用服务）视为配置错误。
func (h *Handler) buildVideoScreeningPolicy() (*videoScreeningPolicy, error) {
	gen := h.conf.GenerationSnapshot()
	v := gen.Screening.Video
	if v.Profile == "" {
		return nil, nil
	}
	profile, err := gen.Profile(v.Profile, config.ProviderTypeScore)
	if err != nil {
		return nil, err
	}
	if profile.Adapter != "" {
		return nil, fmt.Errorf("video score profile %q must use the OpenAI-compatible video form, got adapter %q", v.Profile, profile.Adapter)
	}
	return &videoScreeningPolicy{
		scorer:         generation.NewClient(*profile),
		scoreThreshold: v.ScoreThreshold,
		minDurationMs:  v.MinDurationMs,
		maxDurationMs:  v.MaxDurationMs,
		maxWidth:       v.MaxWidth,
		maxHeight:      v.MaxHeight,
	}, nil
}

// screenModelVariant 对 3D 变体执行初筛（#75，与 audio screenVariant 同构
// 分层）：本地规则（glb 可解析/面数/文件大小）→ 快照 vl 打分；无指纹判重
// （#71 明示 3D 感知指纹等真机数据后议）。
// data 为 glb 字节，snapshot 为工作流快照图字节（可为空）。
// 规则层在打分之前短路：被规则淘汰的变体不再消耗云端评分调用，分数落 0；
// glb 不可解析是硬缺陷（无云端兜底），直接淘汰（复用 score_below_threshold）。
// 快照缺失时跳过打分（不淘汰，链路不中断）；打分调用失败返回 error。
// rule 为命中的本地规则短标识（#117 流程事件；打分层淘汰为空串）。
func (h *Handler) screenModelVariant(ctx context.Context, policy *modelScreeningPolicy, data, snapshot []byte) (status string, score float64, rule, rejectReason string, err error) {
	// 规则层
	if policy.maxFileMB > 0 && int64(policy.maxFileMB)<<20 < int64(len(data)) {
		klog.InfoS("model variant rejected by local rules", "rule", "fileSize", "bytes", len(data), "maxMB", policy.maxFileMB)
		return mdb.AssetRejected, 0, "file_size", mdb.AssetRejectLowScore, nil
	}
	info, parseErr := screening.ParseGLB(data)
	if parseErr != nil {
		klog.InfoS("model variant rejected: glb unparseable", "reason", parseErr)
		return mdb.AssetRejected, 0, "glb_parse", mdb.AssetRejectLowScore, nil
	}
	switch {
	case policy.minTriangles > 0 && info.Triangles < policy.minTriangles:
		klog.InfoS("model variant rejected by local rules", "rule", "minTriangles", "triangles", info.Triangles, "min", policy.minTriangles)
		return mdb.AssetRejected, 0, "min_triangles", mdb.AssetRejectLowScore, nil
	case policy.maxTriangles > 0 && info.Triangles > policy.maxTriangles:
		klog.InfoS("model variant rejected by local rules", "rule", "maxTriangles", "triangles", info.Triangles, "max", policy.maxTriangles)
		return mdb.AssetRejected, 0, "max_triangles", mdb.AssetRejectLowScore, nil
	}

	// 快照 vl 打分（快照 PNG 按 image data 喂 score 类 profile）；无快照可
	// 打分时跳过（分数 0，供终审对照），不淘汰
	if len(snapshot) == 0 {
		klog.V(4).InfoS("skip model scoring: workflow produced no snapshot")
		return mdb.AssetPendingReview, 0, "", "", nil
	}
	rsp, scoreErr := policy.scorer.Score(ctx, &generation.ScoreRequest{ImageData: snapshot})
	if scoreErr != nil {
		return "", 0, "", "", fmt.Errorf("model snapshot scoring failed with %w", scoreErr)
	}
	score = rsp.Score
	if policy.scoreThreshold > 0 && score < policy.scoreThreshold {
		return mdb.AssetRejected, score, "", mdb.AssetRejectLowScore, nil
	}
	return mdb.AssetPendingReview, score, "", "", nil
}

// screenVariant 对变体执行初筛：美学评分 + 感知指纹判重。
// 返回变体应处的状态、分数、感知指纹、命中的本地规则与淘汰原因（图像策略
// 无本地规则层，rule 恒空串——阈值与判重命中由 rejectReason 区分）。
// 评分调用失败返回 error（改造失败，源素材停留"改造中"可重试）。
func (h *Handler) screenVariant(ctx context.Context, policy *screeningPolicy, data []byte) (status string, score float64, phash int64, rule, rejectReason string, err error) {
	// 感知指纹：无论后续判重结果如何都随变体持久化（回溯淘汰原因）
	bits, hashErr := screening.PerceptualHash(data)
	if hashErr != nil {
		// 图片解码失败不影响评分与入库，只是没有指纹可判重
		klog.V(4).InfoS("skip perceptual fingerprint", "reason", hashErr)
	} else {
		phash = int64(bits) // 位型保存在 int64 中（uint64 可能超出 int64 表示范围）
	}

	// 评分在进入待审前自动完成并持久化；阈值 0 表示不按分数淘汰
	rsp, scoreErr := policy.scorer.Score(ctx, &generation.ScoreRequest{ImageData: data})
	if scoreErr != nil {
		return "", 0, phash, "", "", fmt.Errorf("aesthetic scoring failed with %w", scoreErr)
	}
	score = rsp.Score
	if policy.threshold > 0 && score < policy.threshold {
		return mdb.AssetRejected, score, phash, "", mdb.AssetRejectLowScore, nil
	}

	if hashErr == nil {
		duplicated, dupErr := h.findDuplicateFingerprint(ctx, bits, policy.dedupDistance)
		if dupErr != nil {
			return "", score, phash, "", "", fmt.Errorf("fingerprint dedup check failed with %w", dupErr)
		}
		if duplicated {
			return mdb.AssetRejected, score, phash, "", mdb.AssetRejectDuplicate, nil
		}
	}

	return mdb.AssetPendingReview, score, phash, "", "", nil
}

// findDuplicateFingerprint 感知指纹判重：与所有未淘汰变体的指纹比较，
// 汉明距离 ≤ distance 即判为雷同。淘汰记录不作为判重基准——低分雷同
// 不应连坐挡住后来同样图案的高分变体。指纹为 0 的记录不作为判重基准：
// 图片解码失败的变体没有指纹（入库时落 0），近纯色图的指纹也可能退化
// 为 0，把 0 当基准会让这类变体被误判为雷同。
func (h *Handler) findDuplicateFingerprint(ctx context.Context, phash uint64, distance int) (bool, error) {
	// 已取代（superseded，票 #115）与已淘汰（rejected）记录都不作为判重基准：
	// 前者已让位于新尝试（不上架），不连坐挡住新尝试的同等产物；后者不再变卦。
	filter := bson.D{
		{Key: "phash", Value: bson.D{{Key: "$ne", Value: 0}}},
		{Key: "status", Value: bson.D{{Key: "$nin", Value: bson.A{mdb.AssetRejected, mdb.AssetSuperseded}}}},
	}
	cur, err := h.asset.Find(ctx, filter,
		options.Find().SetProjection(bson.D{{Key: "phash", Value: 1}}))
	if err != nil {
		return false, fmt.Errorf("find existing fingerprints failed with %w", err)
	}
	defer cur.Close(ctx)

	for cur.Next(ctx) {
		var row struct {
			Phash int64 `bson:"phash"`
		}
		if err := cur.Decode(&row); err != nil {
			return false, fmt.Errorf("decode fingerprint failed with %w", err)
		}
		if screening.HammingDistance(phash, uint64(row.Phash)) <= distance {
			return true, nil
		}
	}
	return false, cur.Err()
}

// screenAudioVariant 对音频变体执行初筛（#84 三件套，与图像 screenVariant
// 同构分层）：本地规则 → 云端 omni 打分 → chromaprint 判重。
// sourceFP 为源素材的音频指纹（源素材不可解码时为 0，跳过源对照判重）。
// 返回变体应处的状态、分数、音频指纹与淘汰原因；评分调用失败返回 error
// （改造失败，源素材停留"改造中"可重试）。
//
// 规则层在打分与指纹之前短路：被规则淘汰的变体不再消耗云端评分调用与
// CPU 指纹计算，故其分数与指纹落 0（0 同时是两者"无值"的哨兵语义）。
// 规则淘汰复用 score_below_threshold 原因（具体规则记入运行日志）。
// 载荷上限守卫也在规则层：超过云端 omni input_audio base64 载荷上限的变体
// 打分必然在客户端报错（→ 整任务失败、源素材卡改造中且重试永败），按初筛
// 淘汰处理（语义=评分不可承载，非生成失败），不发起 omni 调用。
func (h *Handler) screenAudioVariant(ctx context.Context, policy *audioScreeningPolicy, data []byte, format string, sourceFP uint64) (status string, score float64, afp int64, rule, rejectReason string, err error) {
	if generation.AudioPayloadTooLarge(data) {
		klog.InfoS("audio variant rejected: payload exceeds scoring limit",
			"bytes", len(data), "rawLimit", generation.MaxCaptionAudioRaw)
		return mdb.AssetRejected, 0, 0, "payload_limit", mdb.AssetRejectLowScore, nil
	}

	wav, decodeErr := screening.DecodeWav(data)
	if decodeErr != nil {
		// 非 WAV 变体（mp3/ogg 等）无法本地解码：规则层与指纹层跳过
		//（与图片解码失败的处理一致，不淘汰），字节直接交云端打分
		klog.V(4).InfoS("skip audio rules and fingerprint", "reason", decodeErr)
	} else {
		stats := wav.Stats()
		if hit := audioRuleViolation(policy, stats); hit != "" {
			klog.InfoS("audio variant rejected by local rules", "durationMs", stats.DurationMs,
				"silenceRatio", stats.SilenceRatio, "clipRatio", stats.ClipRatio)
			return mdb.AssetRejected, 0, 0, hit, mdb.AssetRejectLowScore, nil
		}
		// chromaprint 指纹：无论后续判重结果如何都随变体持久化（回溯淘汰原因）
		fp, fpErr := screening.AudioFingerprint(wav)
		if fpErr != nil {
			// 指纹失败不影响评分与入库，只是没有指纹可判重
			klog.V(4).InfoS("skip audio fingerprint", "reason", fpErr)
		} else {
			afp = int64(fp) // 位型保存在 int64 中（uint64 可能超出 int64 表示范围）
		}
	}

	// 云端 omni 打分在进入待审前自动完成并持久化；阈值 0 表示不按分数淘汰
	rsp, scoreErr := policy.scorer.Score(ctx, &generation.ScoreRequest{
		AudioData:   data,
		AudioFormat: format,
	})
	if scoreErr != nil {
		return "", 0, afp, "", "", fmt.Errorf("audio scoring failed with %w", scoreErr)
	}
	score = rsp.Score
	if policy.scoreThreshold > 0 && score < policy.scoreThreshold {
		return mdb.AssetRejected, score, afp, "", mdb.AssetRejectLowScore, nil
	}

	if afp != 0 {
		duplicated, dupErr := h.findDuplicateAudioFingerprint(ctx, uint64(afp), sourceFP, policy.dedupDistance)
		if dupErr != nil {
			return "", score, afp, "", "", fmt.Errorf("audio fingerprint dedup check failed with %w", dupErr)
		}
		if duplicated {
			return mdb.AssetRejected, score, afp, "", mdb.AssetRejectDuplicate, nil
		}
	}

	return mdb.AssetPendingReview, score, afp, "", "", nil
}

// audioRuleViolation 本地规则检测（#84 三件套第一层）：时长范围、静音占比、
// 削波占比，阈值 0 的规则不启用。命中返回规则短标识（#117 流程事件；
// 淘汰原因由调用方归一为 score_below_threshold），未命中返回空串。
func audioRuleViolation(policy *audioScreeningPolicy, stats screening.AudioStats) string {
	switch {
	case policy.minDurationMs > 0 && stats.DurationMs < policy.minDurationMs:
		klog.InfoS("audio rule hit: duration below minimum", "durationMs", stats.DurationMs, "min", policy.minDurationMs)
		return "min_duration"
	case policy.maxDurationMs > 0 && stats.DurationMs > policy.maxDurationMs:
		klog.InfoS("audio rule hit: duration above maximum", "durationMs", stats.DurationMs, "max", policy.maxDurationMs)
		return "max_duration"
	case policy.maxSilenceRatio > 0 && stats.SilenceRatio > policy.maxSilenceRatio:
		klog.InfoS("audio rule hit: silence ratio above maximum", "silenceRatio", stats.SilenceRatio, "max", policy.maxSilenceRatio)
		return "silence_ratio"
	case policy.maxClipRatio > 0 && stats.ClipRatio > policy.maxClipRatio:
		klog.InfoS("audio rule hit: clip ratio above maximum", "clipRatio", stats.ClipRatio, "max", policy.maxClipRatio)
		return "clip_ratio"
	}
	return ""
}

// findDuplicateAudioFingerprint chromaprint 指纹判重（#84）：先与源素材指纹
// 对照（变体间判重由下方集合查询天然覆盖——同批先入库的变体也在查询范围内），
// 再与所有未淘汰音频变体的指纹比较，汉明距离 ≤ distance 即判为雷同。
// 与图像判重同构：淘汰记录不作为判重基准（低分雷同不连坐挡住后来者），
// 指纹为 0 的记录不作为判重基准（不可解码的变体没有指纹）。
func (h *Handler) findDuplicateAudioFingerprint(ctx context.Context, afp, sourceFP uint64, distance int) (bool, error) {
	if sourceFP != 0 && screening.HammingDistance(afp, sourceFP) <= distance {
		return true, nil
	}
	// 已取代（superseded，票 #115）与已淘汰（rejected）记录都不作为判重基准
	//（同 findDuplicateFingerprint）
	filter := bson.D{
		{Key: "afp", Value: bson.D{{Key: "$ne", Value: 0}}},
		{Key: "status", Value: bson.D{{Key: "$nin", Value: bson.A{mdb.AssetRejected, mdb.AssetSuperseded}}}},
	}
	cur, err := h.asset.Find(ctx, filter,
		options.Find().SetProjection(bson.D{{Key: "afp", Value: 1}}))
	if err != nil {
		return false, fmt.Errorf("find existing audio fingerprints failed with %w", err)
	}
	defer cur.Close(ctx)

	for cur.Next(ctx) {
		var row struct {
			Afp int64 `bson:"afp"`
		}
		if err := cur.Decode(&row); err != nil {
			return false, fmt.Errorf("decode audio fingerprint failed with %w", err)
		}
		if screening.HammingDistance(afp, uint64(row.Afp)) <= distance {
			return true, nil
		}
	}
	return false, cur.Err()
}

// screenVideoVariant 对视频变体执行初筛（#74，与图像/音频 screenVariant
// 同构分层）：本地容器规则 → 云端 vl 打分（打分先于判重的次序语义与音频
// 一致；指纹层 v1 缺席——纯 Go 抽帧不可行且部署禁 ffmpeg CLI，取舍记录见
// 票-resolution，Asset.Vfp 恒 0、判重跳过）。
// 返回变体应处的状态、分数、视频指纹（恒 0）与淘汰原因；评分调用失败返回
// error（改造失败，源素材停留"改造中"可重试）。
//
// 规则层在打分之前短路：被规则淘汰的变体不再消耗云端评分调用，故其分数与
// 指纹落 0（0 同时是两者的"无值"哨兵语义）。规则淘汰复用
// score_below_threshold 原因（具体规则记入运行日志）。载荷上限守卫也在
// 规则层：超过云端 vl base64 载荷上限的变体打分必然在客户端报错（→ 整任务
// 失败、源素材卡改造中且重试永败），按初筛淘汰处理（语义=评分不可承载，
// 非生成失败），不发起 vl 调用。
func (h *Handler) screenVideoVariant(ctx context.Context, policy *videoScreeningPolicy, data []byte, format string) (status string, score float64, vfp int64, rule, rejectReason string, err error) {
	if generation.VideoPayloadTooLarge(data) {
		klog.InfoS("video variant rejected: payload exceeds scoring limit",
			"bytes", len(data), "rawLimit", generation.MaxCaptionVideoRaw)
		return mdb.AssetRejected, 0, 0, "payload_limit", mdb.AssetRejectLowScore, nil
	}

	stats, decodeErr := screening.DecodeVideoMeta(data)
	if decodeErr != nil {
		// 容器解析失败 = 不可解码（生成链路产物必然是合法 mp4/webm，坏了的
		// 产物按规则淘汰——与音频 mp3 非解码容器跳过规则的语义不同：视频
		// v1 只有 mp4/webm 两种可解析容器）
		klog.InfoS("video variant rejected: container not decodable", "reason", decodeErr)
		return mdb.AssetRejected, 0, 0, "container", mdb.AssetRejectLowScore, nil
	}
	if hit := videoRuleViolation(policy, stats); hit != "" {
		klog.InfoS("video variant rejected by local rules", "durationMs", stats.DurationMs,
			"width", stats.Width, "height", stats.Height)
		return mdb.AssetRejected, 0, 0, hit, mdb.AssetRejectLowScore, nil
	}

	// 云端 vl 打分在进入待审前自动完成并持久化；阈值 0 表示不按分数淘汰
	rsp, scoreErr := policy.scorer.Score(ctx, &generation.ScoreRequest{
		VideoData:   data,
		VideoFormat: format,
	})
	if scoreErr != nil {
		return "", 0, 0, "", "", fmt.Errorf("video scoring failed with %w", scoreErr)
	}
	score = rsp.Score
	if policy.scoreThreshold > 0 && score < policy.scoreThreshold {
		return mdb.AssetRejected, score, 0, "", mdb.AssetRejectLowScore, nil
	}

	// 指纹判重 v1 缺席（Vfp 恒 0）：抽帧指纹等真机数据后再议（#71 雾条）
	return mdb.AssetPendingReview, score, 0, "", "", nil
}

// videoRuleViolation 本地规则检测（#74 三件套第一层，容器级）：时长范围与
// 分辨率上限，阈值 0 的规则不启用；容器取不到的字段（0 值）跳过对应规则
// （与音频不可解码跳过规则同构）。命中返回规则短标识（#117 流程事件；
// 淘汰原因由调用方归一为 score_below_threshold），未命中返回空串。
func videoRuleViolation(policy *videoScreeningPolicy, stats *screening.VideoStats) string {
	switch {
	case policy.minDurationMs > 0 && stats.DurationMs > 0 && stats.DurationMs < policy.minDurationMs:
		klog.InfoS("video rule hit: duration below minimum", "durationMs", stats.DurationMs, "min", policy.minDurationMs)
		return "min_duration"
	case policy.maxDurationMs > 0 && stats.DurationMs > policy.maxDurationMs:
		klog.InfoS("video rule hit: duration above maximum", "durationMs", stats.DurationMs, "max", policy.maxDurationMs)
		return "max_duration"
	case policy.maxWidth > 0 && stats.Width > policy.maxWidth:
		klog.InfoS("video rule hit: width above maximum", "width", stats.Width, "max", policy.maxWidth)
		return "max_width"
	case policy.maxHeight > 0 && stats.Height > policy.maxHeight:
		klog.InfoS("video rule hit: height above maximum", "height", stats.Height, "max", policy.maxHeight)
		return "max_height"
	}
	return ""
}
