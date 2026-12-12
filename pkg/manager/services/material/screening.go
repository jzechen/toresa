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

// screenVariant 对变体执行初筛：美学评分 + 感知指纹判重。
// 返回变体应处的状态、分数、感知指纹与淘汰原因。
// 评分调用失败返回 error（改造失败，源素材停留"改造中"可重试）。
func (h *Handler) screenVariant(ctx context.Context, policy *screeningPolicy, data []byte) (status string, score float64, phash int64, rejectReason string, err error) {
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
		return "", 0, phash, "", fmt.Errorf("aesthetic scoring failed with %w", scoreErr)
	}
	score = rsp.Score
	if policy.threshold > 0 && score < policy.threshold {
		return mdb.AssetRejected, score, phash, mdb.AssetRejectLowScore, nil
	}

	if hashErr == nil {
		duplicated, dupErr := h.findDuplicateFingerprint(ctx, bits, policy.dedupDistance)
		if dupErr != nil {
			return "", score, phash, "", fmt.Errorf("fingerprint dedup check failed with %w", dupErr)
		}
		if duplicated {
			return mdb.AssetRejected, score, phash, mdb.AssetRejectDuplicate, nil
		}
	}

	return mdb.AssetPendingReview, score, phash, "", nil
}

// findDuplicateFingerprint 感知指纹判重：与所有未淘汰变体的指纹比较，
// 汉明距离 ≤ distance 即判为雷同。淘汰记录不作为判重基准——低分雷同
// 不应连坐挡住后来同样图案的高分变体。指纹为 0 的记录不作为判重基准：
// 图片解码失败的变体没有指纹（入库时落 0），近纯色图的指纹也可能退化
// 为 0，把 0 当基准会让这类变体被误判为雷同。
func (h *Handler) findDuplicateFingerprint(ctx context.Context, phash uint64, distance int) (bool, error) {
	filter := bson.D{
		{Key: "phash", Value: bson.D{{Key: "$ne", Value: 0}}},
		{Key: "status", Value: bson.D{{Key: "$ne", Value: mdb.AssetRejected}}},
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
