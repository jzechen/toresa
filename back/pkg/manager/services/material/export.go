/**
 * @Time: 2026/12/14 11:00
 * @Author: jzechen
 * @File: export.go
 * @Software: GoLand toresa
 */

package material

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/jzechen/toresa/pkg/manager/storage"
	"github.com/jzechen/toresa/pkg/manager/utils/errcode"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"k8s.io/klog/v2"
)

// 按谱系导出（票 #118/#119，spec material-lineage §4 / ADR-0013 §5）：POST
// /material/exports 接受 items 契约（source/caption/variant/snapshot/log）勾选
// 谱系阶段产物，旧 assetIDs 契约折算为 variant 项合并；includeUpstream（默认
// 开）补全选中项的源文件与对应尝试 caption；includeDownstream（#119，默认关）
// 对选中 source 带入该源全部尝试的变体/快照/caption/日志；includeLogs（默认
// 开）随包每源一份 logs/<sourceID>.jsonl 谱系日志。任意状态可导出，manifest
// 如实标注；图片源未归档时导出期触发按需归档，失败仅 warning 不阻断（警告
// 同步进状态响应与 manifest）。创建后异步打包（素材文件在 MinIO，同步打包会
// 撞请求超时），状态经 GetExport 轮询，zip 经 GetExportFile 下载。终审审计
// 字段（reviewedBy/at/note）随 #120 落库透出。

// exportCountLimit 单包选择项上限（spec §4.1），与 CreateExportReq 绑定校验一致
// （绑定层逐字段校验，服务层校验 items+assetIDs 合并总数）。
const exportCountLimit = 500

// exportSizeLimit 单包内容字节上限 1 GiB。（var 仅为测试收口留口子，生产恒为 1 GiB）
var exportSizeLimit = int64(1) << 30

// CreateExport 发起批量导出：归一化选择项、补全上游/完整谱系、请求期体积
// 校验后创建导出包并异步打包。上限在请求期完成校验，超限直接 400 不静默截断：
//   - 条数：items 与 assetIDs 合并去重后 >500 直接 400；includeDownstream 展开
//     后的打包条目（#119）同样受 500 上限约束；
//   - 体积：对变体/快照与已归档源素材对象 Head 真实大小求和（实际打包的是
//     生成产物，尺寸与源图元数据无关，按源图宽高估算可被「源小变大」绕过）；
//     未归档图片源对象与流程日志（#119）尚不可知，不计入——打包期按实际
//     字节二次校验。
func (h *Handler) CreateExport(ctx context.Context, req *dto.CreateExportReq) (*dto.CreateExportRsp, error) {
	if h.store == nil {
		return nil, errcode.ServerErr
	}

	// 归一化去重：旧 assetIDs 折算为 variant 项，与显式 items 合并
	items := normalizeExportItems(req)
	if len(items) == 0 {
		return nil, errcode.InvalidArgument // items 与 assetIDs 皆空
	}
	if len(items) > exportCountLimit {
		klog.InfoS("export count limit exceeded", "items", len(items))
		return nil, errcode.InvalidArgument
	}
	includeUpstream := req.IncludeUpstream == nil || *req.IncludeUpstream
	includeLogs := req.IncludeLogs == nil || *req.IncludeLogs
	includeDownstream := req.IncludeDownstream != nil && *req.IncludeDownstream

	// 解析选择项并补全上游/完整谱系：不存在的对象 404（与旧契约同语义）
	plan, err := h.resolveExportPlan(ctx, items, includeUpstream, includeDownstream)
	if err != nil {
		return nil, err
	}
	// 完整谱系展开后的打包条目计入条数上限（spec §4.1 选择项 ≤500，#119：
	// 补全后的条目计入，超限 400 不静默截断）；仅 downstream 展开复核——
	// upstream 补全沿用票 #118 语义（只校验选择项）。
	if includeDownstream {
		if n := planEntryCount(plan); n > exportCountLimit {
			klog.InfoS("export count limit exceeded after downstream expansion", "entries", n)
			return nil, errcode.InvalidArgument
		}
	}

	// 体积校验：逐对象 Head 真实大小求和（条数 ≤500，Head 开销可接受）
	if err := h.checkExportSize(ctx, plan); err != nil {
		return nil, err
	}

	now := time.Now()
	exp := mdb.Export{
		Id_:               primitive.NewObjectID().Hex(),
		AssetIDs:          variantIDsOf(items),
		Items:             items,
		IncludeUpstream:   includeUpstream,
		IncludeDownstream: includeDownstream,
		IncludeLogs:       includeLogs,
		Status:            mdb.ExportPending,
		CreatedAt:         now,
		UpdatedAt:         now,
	}
	if _, err := h.expo.InsertOne(ctx, exp); err != nil {
		return nil, fmt.Errorf("insert export failed with %w", err)
	}

	// 流程事件（spec §5 export 阶段，票 #118）：按涉及源各落一条 created，
	// 详情页时间线可见（旁路，落库失败只记日志）
	h.emitExportPerSource(ctx, plan.sourceIDs(), mdb.EventExportCreated, mdb.EventLevelInfo, nil)

	// 异步打包：进度通过 GetExport 轮询
	go h.runExport(exp)

	klog.V(2).InfoS("export created", "exportID", exp.Id_, "items", len(items))
	return &dto.CreateExportRsp{ExportID: exp.Id_}, nil
}

// normalizeExportItems 请求归一化：assetIDs 旧契约（票 #36）等价于一组 variant
// 项，与显式 items 合并后按 (kind, id, attempt) 去重保序（CODING_STANDARDS
// 规则 5：重复勾选只打包一次）。
func normalizeExportItems(req *dto.CreateExportReq) []mdb.ExportItem {
	items := make([]mdb.ExportItem, 0, len(req.Items)+len(req.AssetIDs))
	for _, it := range req.Items {
		items = append(items, mdb.ExportItem{Kind: it.Kind, ID: it.ID, Attempt: it.Attempt})
	}
	for _, id := range req.AssetIDs {
		items = append(items, mdb.ExportItem{Kind: mdb.ExportKindVariant, ID: id})
	}
	seen := make(map[mdb.ExportItem]bool, len(items))
	out := items[:0]
	for _, it := range items {
		if !seen[it] {
			seen[it] = true
			out = append(out, it)
		}
	}
	return out
}

// variantIDsOf 归一化选择项中的 variant 项 id（保序；落库 asset_ids 兼容字段，
// 旧查询按该字段找导出记录不破坏）。
func variantIDsOf(items []mdb.ExportItem) []string {
	ids := make([]string, 0, len(items))
	for _, it := range items {
		if it.Kind == mdb.ExportKindVariant {
			ids = append(ids, it.ID)
		}
	}
	return ids
}

// normExportAttempt 尝试号规整：缺失/非法值视为 1（票 #115 存量回填语义，
// 与前端 assetAttempt 一致）。
func normExportAttempt(attempt int32) int32 {
	if attempt < 1 {
		return 1
	}
	return attempt
}

// captionKey caption 寻址：(源素材, 尝试)。尝试 0 表示「缺省」，解析期落定。
type captionKey struct {
	sourceID string
	attempt  int32
}

// exportPlan 解析后的导出计划：选择项 + includeUpstream/includeDownstream 补全
// 的全部随包产物，各类去重保序——zip 与 manifest 均按此顺序产出。
type exportPlan struct {
	sources     []mdb.SourceMaterial             // 涉及的源素材（选中 source 项 + 上游）
	variants    []mdb.Asset                      // 选中的变体（variants/）
	snapshots   []mdb.Asset                      // 选中的 3D 快照所属变体（snapshots/）
	captionKeys []captionKey                     // 随包 caption（选中 + 上游），保序
	captions    map[captionKey]string            // caption 文本（尝试文档或存量回退）
	attempts    map[captionKey]mdb.SourceAttempt // caption 键上的尝试文档（状态/参数）
	tasks       map[string]mdb.RefineTask        // 变体所属改造任务（mode 兜底）
	// logOnlySources 显式 log 选择项锚定的源素材（#119）：只为取谱系日志（含
	// 采集任务锚点），不带入源文件与上游补全——与 sources 分列
	logOnlySources []mdb.SourceMaterial
}

// planEntryCount 打包条目数（zip 内容条目，与 manifest items 同口径）：源文件、
// caption、变体与快照。includeDownstream 展开后的总数受 500 上限约束（spec
// §4.1，#119：补全后的条目计入，超限 400 不静默截断）。
func planEntryCount(plan *exportPlan) int {
	return len(plan.sources) + len(plan.captionKeys) + len(plan.variants) + len(plan.snapshots)
}

// resolveExportPlan 解析选择项并补全上游/完整谱系（spec §4.1）：variant/snapshot
// 选中时按 includeUpstream 补全其源文件与对应尝试 caption；caption 选中时补全
// 其源文件；source 选中按 includeDownstream（#119）展开该源全部尝试的变体/
// 快照/caption（与 upstream 正交）。选择项引用不存在的对象返回 NotFound。
func (h *Handler) resolveExportPlan(ctx context.Context, items []mdb.ExportItem, includeUpstream, includeDownstream bool) (*exportPlan, error) {
	plan := &exportPlan{
		captions: map[captionKey]string{},
		attempts: map[captionKey]mdb.SourceAttempt{},
		tasks:    map[string]mdb.RefineTask{},
	}
	seenSource := map[string]bool{}
	var sourceOrder []string // 涉及的源素材 id（首现顺序，zip/manifest 顺序确定性）
	seenVariant := map[string]bool{}
	seenSnapshot := map[string]bool{}
	seenCaption := map[captionKey]bool{}
	addSource := func(id string) {
		if !seenSource[id] {
			seenSource[id] = true
			sourceOrder = append(sourceOrder, id)
		}
	}
	addCaption := func(sourceID string, attempt int32) {
		key := captionKey{sourceID: sourceID, attempt: attempt}
		if attempt > 0 && !seenCaption[key] {
			seenCaption[key] = true
			plan.captionKeys = append(plan.captionKeys, key)
		}
	}

	// variant/snapshot 项按素材文档寻址（批量一次取齐）
	var assetIDs []string
	for _, it := range items {
		if it.Kind == mdb.ExportKindVariant || it.Kind == mdb.ExportKindSnapshot {
			assetIDs = append(assetIDs, it.ID)
		}
	}
	assets, err := h.findAssets(ctx, dedupeStrings(assetIDs))
	if err != nil {
		return nil, err
	}

	// includeDownstream（#119）：选中 source 项展开该源全部尝试的产物——
	// 变体/快照任意状态（含 superseded 与 rejected），caption 全部尝试；
	// 与 includeUpstream 正交（展开不依赖该开关）
	downAssets := map[string][]mdb.Asset{}
	downAttempts := map[string][]int32{}
	if includeDownstream {
		var selected []string
		for _, it := range items {
			if it.Kind == mdb.ExportKindSource {
				selected = append(selected, it.ID)
			}
		}
		if downAssets, downAttempts, err = h.loadSourceLineage(ctx, dedupeStrings(selected)); err != nil {
			return nil, err
		}
	}

	// 源素材 id 集合与 caption 集合（选中项 + 上游/下游补全）
	for _, it := range items {
		switch it.Kind {
		case mdb.ExportKindSource:
			addSource(it.ID)
			if includeDownstream {
				// 该源全部尝试的变体与快照（状态如实标注）
				for _, a := range downAssets[it.ID] {
					if !seenVariant[a.Id_] {
						seenVariant[a.Id_] = true
						plan.variants = append(plan.variants, a)
					}
					if a.SnapshotKey != "" && !seenSnapshot[a.Id_] {
						seenSnapshot[a.Id_] = true
						plan.snapshots = append(plan.snapshots, a)
					}
				}
				// 全部尝试的 caption；无尝试文档的存量源素材按 1（回退
				// source_material.caption，与详情页 CaptionCard 同语义）
				attemptNos := downAttempts[it.ID]
				if len(attemptNos) == 0 {
					attemptNos = []int32{1}
				}
				for _, n := range attemptNos {
					addCaption(it.ID, n)
				}
			}
		case mdb.ExportKindCaption:
			addSource(it.ID)
			// attempt 缺省（0）→ 解析期取该源最新尝试
			addCaption(it.ID, it.Attempt)
		case mdb.ExportKindVariant:
			a, ok := assets[it.ID]
			if !ok {
				return nil, errcode.NotFound
			}
			if !seenVariant[a.Id_] {
				seenVariant[a.Id_] = true
				plan.variants = append(plan.variants, a)
			}
			if includeUpstream {
				addSource(a.SourceID)
				addCaption(a.SourceID, normExportAttempt(a.Attempt))
			}
		case mdb.ExportKindSnapshot:
			a, ok := assets[it.ID]
			if !ok || a.SnapshotKey == "" {
				return nil, errcode.NotFound // 无快照的变体无可打包产物
			}
			if !seenSnapshot[a.Id_] {
				seenSnapshot[a.Id_] = true
				plan.snapshots = append(plan.snapshots, a)
			}
			if includeUpstream {
				addSource(a.SourceID)
				addCaption(a.SourceID, normExportAttempt(a.Attempt))
			}
		case mdb.ExportKindLog:
			// 显式日志项只锚定日志（#119）：不带入源文件与上游补全；
			// 源素材文档在下方批量取（缺失同 404）
		}
	}

	// 批量取源素材；缺失（数据不一致）与素材不存在同语义 404。
	// plan.sources 按选择项首现顺序（addSource 保序），zip 与 manifest 顺序确定
	sources, err := h.loadSourcesByIDs(ctx, seenSource)
	if err != nil {
		return nil, err
	}
	for _, id := range sourceOrder {
		sm, ok := sources[id]
		if !ok {
			return nil, errcode.NotFound
		}
		plan.sources = append(plan.sources, sm)
	}

	// log 选择项锚定的源素材（保序去重；缺失 404 与其他类别同语义）
	var logOnlyOrder []string
	seenLogOnly := map[string]bool{}
	for _, it := range items {
		if it.Kind == mdb.ExportKindLog && !seenLogOnly[it.ID] {
			seenLogOnly[it.ID] = true
			logOnlyOrder = append(logOnlyOrder, it.ID)
		}
	}
	if len(logOnlyOrder) > 0 {
		logDocs, err := h.loadSourcesByIDs(ctx, seenLogOnly)
		if err != nil {
			return nil, err
		}
		for _, id := range logOnlyOrder {
			sm, ok := logDocs[id]
			if !ok {
				return nil, errcode.NotFound
			}
			plan.logOnlySources = append(plan.logOnlySources, sm)
		}
	}

	// caption 文本解析（尝试文档 + 存量回退），并收集尝试文档与任务文档
	if err := h.resolveExportCaptions(ctx, plan, sources); err != nil {
		return nil, err
	}
	if err := h.resolveExportTasks(ctx, plan); err != nil {
		return nil, err
	}
	return plan, nil
}

// loadSourceLineage 一批源素材的全部尝试产物（#119 includeDownstream 展开）：
// 变体按 (attempt, variant_no) 升序、任意状态（含 superseded 与 rejected）；
// 尝试号取尝试文档（caption 键），无文档的源素材缺失键由调用方按 1 兜底。
func (h *Handler) loadSourceLineage(ctx context.Context, sourceIDs []string) (map[string][]mdb.Asset, map[string][]int32, error) {
	assets := map[string][]mdb.Asset{}
	attempts := map[string][]int32{}
	if len(sourceIDs) == 0 {
		return assets, attempts, nil
	}
	cur, err := h.asset.Find(ctx, bson.D{{Key: "source_id", Value: bson.D{{Key: "$in", Value: sourceIDs}}}},
		options.Find().SetSort(bson.D{{Key: "attempt", Value: 1}, {Key: "variant_no", Value: 1}}))
	if err != nil {
		return nil, nil, fmt.Errorf("find lineage assets failed with %w", err)
	}
	var docs []mdb.Asset
	if err := cur.All(ctx, &docs); err != nil {
		return nil, nil, fmt.Errorf("decode lineage assets failed with %w", err)
	}
	for _, a := range docs {
		assets[a.SourceID] = append(assets[a.SourceID], a)
	}

	cur, err = h.attempt.Find(ctx, bson.D{{Key: "source_id", Value: bson.D{{Key: "$in", Value: sourceIDs}}}},
		options.Find().SetSort(bson.D{{Key: "attempt", Value: 1}}))
	if err != nil {
		return nil, nil, fmt.Errorf("find lineage attempts failed with %w", err)
	}
	var attDocs []mdb.SourceAttempt
	if err := cur.All(ctx, &attDocs); err != nil {
		return nil, nil, fmt.Errorf("decode lineage attempts failed with %w", err)
	}
	for _, a := range attDocs {
		attempts[a.SourceID] = append(attempts[a.SourceID], a.Attempt)
	}
	return assets, attempts, nil
}

// resolveExportCaptions 解析随包 caption 文本（spec §4.1 上游补全）：尝试文档
// caption 优先；无尝试文档的存量数据在 attempt=1 时回退 source_material.caption
// （与详情页 CaptionCard 回退语义一致）。文本为空（尝试未产出/不存在）的项
// 跳过——manifest 只列实际打包的文件。
func (h *Handler) resolveExportCaptions(ctx context.Context, plan *exportPlan, sources map[string]mdb.SourceMaterial) error {
	if len(plan.captionKeys) == 0 {
		return nil
	}
	ids := make([]string, 0, len(plan.captionKeys))
	for _, key := range plan.captionKeys {
		ids = append(ids, key.sourceID)
	}
	cur, err := h.attempt.Find(ctx, bson.D{{Key: "source_id", Value: bson.D{{Key: "$in", Value: ids}}}})
	if err != nil {
		return fmt.Errorf("find source attempts failed with %w", err)
	}
	var docs []mdb.SourceAttempt
	if err := cur.All(ctx, &docs); err != nil {
		return fmt.Errorf("decode source attempts failed with %w", err)
	}
	bySource := make(map[string][]mdb.SourceAttempt, len(docs))
	for _, a := range docs {
		bySource[a.SourceID] = append(bySource[a.SourceID], a)
	}

	resolved := make([]captionKey, 0, len(plan.captionKeys))
	for _, key := range plan.captionKeys {
		attempt := key.attempt
		docsOfSource := bySource[key.sourceID]
		if attempt < 1 {
			// caption 项未指明尝试：取该源最新尝试；无尝试文档（存量）按 1
			attempt = 1
			for _, a := range docsOfSource {
				if a.Attempt > attempt {
					attempt = a.Attempt
				}
			}
		}
		key.attempt = attempt

		text, doc, ok := captionForAttempt(key, docsOfSource, sources[key.sourceID])
		if !ok {
			continue // 该尝试无 caption（失败尝试/不存在的尝试号）：不打包该文件
		}
		if _, dup := plan.captions[key]; dup {
			continue
		}
		plan.captions[key] = text
		if doc != nil {
			plan.attempts[key] = *doc
		}
		resolved = append(resolved, key)
	}
	plan.captionKeys = resolved
	return nil
}

// captionForAttempt 取 (源素材, 尝试) 的 caption 文本：尝试文档 caption 优先；
// 无尝试文档（存量数据）且 attempt=1 时回退 source_material.caption。
// 返回文本与尝试文档（存量回退时为 nil），ok=false 表示该尝试无 caption。
func captionForAttempt(key captionKey, docs []mdb.SourceAttempt, sm mdb.SourceMaterial) (string, *mdb.SourceAttempt, bool) {
	for i := range docs {
		if docs[i].Attempt != key.attempt {
			continue
		}
		if docs[i].Caption == "" {
			return "", &docs[i], false // 尝试存在但 caption 未产出（失败/进行中）
		}
		return docs[i].Caption, &docs[i], true
	}
	if key.attempt == 1 && sm.Caption != "" {
		return sm.Caption, nil, true // 存量回退：改造留史改造前的历史 caption
	}
	return "", nil, false
}

// resolveExportTasks 批量取变体所属改造任务：attempt 文档缺失的存量变体从任务
// 取 mode（manifest 生成方式字段，spec §4.3）。
func (h *Handler) resolveExportTasks(ctx context.Context, plan *exportPlan) error {
	var taskIDs []string
	for _, a := range plan.variants {
		taskIDs = append(taskIDs, a.TaskID)
	}
	for _, a := range plan.snapshots {
		taskIDs = append(taskIDs, a.TaskID)
	}
	taskIDs = dedupeStrings(taskIDs)
	if len(taskIDs) == 0 {
		return nil
	}
	cur, err := h.refine.Find(ctx, bson.D{{Key: "_id", Value: bson.D{{Key: "$in", Value: taskIDs}}}})
	if err != nil {
		return fmt.Errorf("find refine tasks failed with %w", err)
	}
	var tasks []mdb.RefineTask
	if err := cur.All(ctx, &tasks); err != nil {
		return fmt.Errorf("decode refine tasks failed with %w", err)
	}
	for _, t := range tasks {
		plan.tasks[t.Id_] = t
	}
	return nil
}

// checkExportSize 请求期对随包对象 Head 真实大小求和，超过 exportSizeLimit
// 拒绝（400）。实际打包的是生成变体与源原文件，尺寸与源图元数据无关——按
// 源图宽高估算可被「源小变大」绕过（500 张 1024×1024 变体配 100×100 源图
// ≈ 估算 20MB → 放行 → 内存里打包 >1GiB）；条数 ≤500，Head 开销可接受。
// 未归档图片源对象尚不存在，不计入（打包期归档后按实际字节二次校验）；
// 对象缺失（数据不一致）按 404 处理，与素材不存在同语义，不创建导出包。
func (h *Handler) checkExportSize(ctx context.Context, plan *exportPlan) error {
	var total int64
	for _, a := range plan.variants {
		size, err := h.store.Stat(ctx, a.StorageKey)
		if err != nil {
			if storage.IsNoSuchKey(err) {
				return errcode.NotFound
			}
			return fmt.Errorf("stat asset %s object %s: %w", a.Id_, a.StorageKey, err)
		}
		total += size
	}
	for _, a := range plan.snapshots {
		size, err := h.store.Stat(ctx, a.SnapshotKey)
		if err != nil {
			if storage.IsNoSuchKey(err) {
				return errcode.NotFound
			}
			return fmt.Errorf("stat asset %s snapshot %s: %w", a.Id_, a.SnapshotKey, err)
		}
		total += size
	}
	for _, sm := range plan.sources {
		if sm.StorageKey == "" {
			continue // 未归档：打包期按需归档后再计
		}
		size, err := h.store.Stat(ctx, sm.StorageKey)
		if err != nil {
			if storage.IsNoSuchKey(err) {
				return errcode.NotFound
			}
			return fmt.Errorf("stat source %s object %s: %w", sm.Id_, sm.StorageKey, err)
		}
		total += size
	}
	if total > exportSizeLimit {
		klog.InfoS("export size limit exceeded", "sources", len(plan.sources), "variants", len(plan.variants), "bytes", total)
		return errcode.InvalidArgument
	}
	return nil
}

// findAssets 按 ID 批量取素材，返回 id → 素材（不筛状态：任意状态可导出，票 #118）。
func (h *Handler) findAssets(ctx context.Context, assetIDs []string) (map[string]mdb.Asset, error) {
	if len(assetIDs) == 0 {
		return map[string]mdb.Asset{}, nil
	}
	cur, err := h.asset.Find(ctx, bson.D{
		{Key: "_id", Value: bson.D{{Key: "$in", Value: assetIDs}}},
	})
	if err != nil {
		return nil, fmt.Errorf("find assets failed with %w", err)
	}
	var found []mdb.Asset
	if err := cur.All(ctx, &found); err != nil {
		return nil, fmt.Errorf("decode assets failed with %w", err)
	}
	byID := make(map[string]mdb.Asset, len(found))
	for _, a := range found {
		byID[a.Id_] = a
	}
	return byID, nil
}

// loadSourcesByIDs 按 ID 批量取源素材，返回 id → 源素材。
func (h *Handler) loadSourcesByIDs(ctx context.Context, ids map[string]bool) (map[string]mdb.SourceMaterial, error) {
	sources := make(map[string]mdb.SourceMaterial, len(ids))
	if len(ids) == 0 {
		return sources, nil
	}
	list := make([]string, 0, len(ids))
	for id := range ids {
		list = append(list, id)
	}
	cur, err := h.source.Find(ctx, bson.D{{Key: "_id", Value: bson.D{{Key: "$in", Value: list}}}})
	if err != nil {
		return nil, fmt.Errorf("find source materials failed with %w", err)
	}
	var sms []mdb.SourceMaterial
	if err := cur.All(ctx, &sms); err != nil {
		return nil, fmt.Errorf("decode source materials failed with %w", err)
	}
	for _, sm := range sms {
		sources[sm.Id_] = sm
	}
	return sources, nil
}

// runExport 执行打包：逐类取阶段产物写入 zip（sources/captions/variants/
// snapshots/logs + manifest.json，spec §4.2），图片源未归档时先按需归档（失败
// 仅 warning，其余项照常打包）；产物入 MinIO（key 只由 exportID 决定，重试复写
// 同一对象，CODING_STANDARDS 规则 5），状态 pending → packing → ready；
// 任一步失败置 failed 并记录原因。
func (h *Handler) runExport(exp mdb.Export) {
	ctx := context.Background() // 不随创建请求结束而取消

	// 旧契约记录（票 #118 前落库、只有 asset_ids）按缺省语义补全开关
	if len(exp.Items) == 0 && len(exp.AssetIDs) > 0 {
		exp.IncludeUpstream = true
		exp.IncludeLogs = true
		for _, id := range exp.AssetIDs {
			exp.Items = append(exp.Items, mdb.ExportItem{Kind: mdb.ExportKindVariant, ID: id})
		}
	}

	if err := h.updateExportStatus(exp.Id_, mdb.ExportPacking, ""); err != nil {
		klog.ErrorS(err, "mark export packing failed", "exportID", exp.Id_)
		return
	}

	buf := &bytes.Buffer{}
	res, err := h.packExportZip(ctx, exp, buf)
	if err != nil {
		h.failExport(exp.Id_, res.sourceIDs, err)
		return
	}

	// 产物入 MinIO；key 确定性生成（exports/<exportID>.zip）
	key := fmt.Sprintf("exports/%s.zip", exp.Id_)
	if err := h.store.Put(ctx, key, buf.Bytes(), "application/zip"); err != nil {
		h.failExport(exp.Id_, res.sourceIDs, fmt.Errorf("put export object: %w", err))
		return
	}

	if err := h.completeExport(exp.Id_, key, int64(buf.Len()), res.warnings, res.summary); err != nil {
		klog.ErrorS(err, "mark export ready failed", "exportID", exp.Id_)
		return
	}
	// 流程事件（spec §5，票 #118）：打包就绪，按涉及源各落一条
	h.emitExportPerSource(ctx, res.sourceIDs, mdb.EventExportReady, mdb.EventLevelInfo, nil)
	klog.V(2).InfoS("export ready", "exportID", exp.Id_, "items", len(exp.Items), "bytes", buf.Len(), "warnings", len(res.warnings))
}

// packResult 打包产物摘要：涉及源素材 id（export 事件锚定）、打包警告与
// 展开后的清单摘要（spec §2.2，落库供状态查询回读）。
type packResult struct {
	sourceIDs []string
	warnings  []string
	summary   *mdb.ExportSummary
}

// packExportZip 把解析后的全部阶段产物与 manifest.json 清单打包进 zip（按
// 计划顺序）。返回涉及源 id、打包警告（图片源归档失败等）与按 manifest 实际
// 打包条目计数的展开摘要；内容字节累计超过 exportSizeLimit 报错（不静默截断，
// 整包置 failed）。解析失败返回零值摘要（此时无从计数），解析成功后的失败
// 仍返回涉及源供事件锚定。
func (h *Handler) packExportZip(ctx context.Context, exp mdb.Export, buf *bytes.Buffer) (packResult, error) {
	// 打包期重新解析：创建后数据可能变化（素材被删等），以最新文档为准；
	// 解析失败（如素材被删）按缺对象失败处理（此时无从锚定源，事件为空）
	plan, err := h.resolveExportPlan(ctx, exp.Items, exp.IncludeUpstream, exp.IncludeDownstream)
	if err != nil {
		return packResult{}, fmt.Errorf("resolve export items: %w", err)
	}
	// 解析成功后的失败也返回涉及源：export.failed 事件按源锚定
	sourceIDs := plan.sourceIDs()

	zw := zip.NewWriter(buf)
	total := int64(0)
	var warnings []string
	add := func(name string, data []byte) error {
		if total+int64(len(data)) > exportSizeLimit {
			return fmt.Errorf("export content exceeds %d bytes limit", exportSizeLimit)
		}
		w, err := zw.Create(name)
		if err != nil {
			return fmt.Errorf("create zip entry %s: %w", name, err)
		}
		if _, err := w.Write(data); err != nil {
			return fmt.Errorf("write zip entry %s: %w", name, err)
		}
		total += int64(len(data))
		return nil
	}

	manifestItems := make([]exportManifestItem, 0,
		len(plan.sources)+len(plan.captionKeys)+len(plan.variants)+len(plan.snapshots))

	// 源素材原文件：未归档图片源触发按需归档，失败记 warning 跳过（spec §4.1）
	for i := range plan.sources {
		sm := plan.sources[i]
		if warn := h.ensureSourceFile(ctx, &sm); warn != "" {
			warnings = append(warnings, warn)
			continue
		}
		data, err := h.store.Get(ctx, sm.StorageKey)
		if err != nil {
			return packResult{sourceIDs: sourceIDs}, fmt.Errorf("get source %s object %s: %w", sm.Id_, sm.StorageKey, err)
		}
		name := "sources/" + sm.Id_ + "/original" + fileExtension(sm.StorageKey)
		if err := add(name, data); err != nil {
			return packResult{sourceIDs: sourceIDs}, err
		}
		manifestItems = append(manifestItems, manifestSourceItem(&sm, name))
	}

	// caption 文本（对应尝试）
	for _, key := range plan.captionKeys {
		name := fmt.Sprintf("captions/%s/a%d.txt", key.sourceID, key.attempt)
		if err := add(name, []byte(plan.captions[key])); err != nil {
			return packResult{sourceIDs: sourceIDs}, err
		}
		sm := plan.lookupSource(key.sourceID)
		manifestItems = append(manifestItems, manifestCaptionItem(key, plan, &sm, name))
	}

	// 变体（spec §4.2：variants/<sourceID>/a<attempt>/v<n>.<ext>）
	for i := range plan.variants {
		a := plan.variants[i]
		data, err := h.store.Get(ctx, a.StorageKey)
		if err != nil {
			return packResult{sourceIDs: sourceIDs}, fmt.Errorf("get asset %s object %s: %w", a.Id_, a.StorageKey, err)
		}
		name := fmt.Sprintf("variants/%s/a%d/v%d%s", a.SourceID, normExportAttempt(a.Attempt), a.VariantNo, fileExtension(a.StorageKey))
		if err := add(name, data); err != nil {
			return packResult{sourceIDs: sourceIDs}, err
		}
		sm := plan.lookupSource(a.SourceID)
		manifestItems = append(manifestItems, manifestVariantItem(&a, plan, &sm, name))
	}

	// 3D 快照（spec §4.2：snapshots/<sourceID>/a<attempt>/v<n>.png）
	for i := range plan.snapshots {
		a := plan.snapshots[i]
		data, err := h.store.Get(ctx, a.SnapshotKey)
		if err != nil {
			return packResult{sourceIDs: sourceIDs}, fmt.Errorf("get asset %s snapshot %s: %w", a.Id_, a.SnapshotKey, err)
		}
		name := fmt.Sprintf("snapshots/%s/a%d/v%d.png", a.SourceID, normExportAttempt(a.Attempt), a.VariantNo)
		if err := add(name, data); err != nil {
			return packResult{sourceIDs: sourceIDs}, err
		}
		sm := plan.lookupSource(a.SourceID)
		manifestItems = append(manifestItems, manifestSnapshotItem(&a, plan, &sm, name))
	}

	// 流程日志（spec §4.2 logs/<sourceID>.jsonl，#119）：includeLogs 开时随包
	// 全部涉及源；显式 log 选择项的源无条件随包（显式勾选优先于全局开关）。
	// 一行一事件（(at,_id) 升序），字节计入 1 GiB 上限。
	logTargets := plan.logTargets(exp.IncludeLogs)
	manifestLogs := make([]exportManifestLog, 0, len(logTargets))
	for _, sm := range logTargets {
		events, err := h.sourceLogEvents(ctx, sm)
		if err != nil {
			return packResult{sourceIDs: sourceIDs}, err
		}
		data, err := marshalEventJSONL(events)
		if err != nil {
			return packResult{sourceIDs: sourceIDs}, err
		}
		name := "logs/" + sm.Id_ + ".jsonl"
		if err := add(name, data); err != nil {
			return packResult{sourceIDs: sourceIDs}, err
		}
		manifestLogs = append(manifestLogs, exportManifestLog{File: name, SourceID: sm.Id_})
	}

	// manifest.json 清单（spec §4.3）：谱系（stage/status/attempt/variantNo）、
	// 生成参数、署名与许可证、归档状态与警告、日志文件清单。logs 节与包内日志
	// 文件一致（#119：manifest 只列实际随包的文件，无日志则无该节）
	logsSection := manifestLogs
	if len(manifestLogs) == 0 {
		logsSection = nil
	}
	manifest := exportManifest{
		ExportedAt:        time.Now().UTC(),
		IncludeUpstream:   exp.IncludeUpstream,
		IncludeDownstream: exp.IncludeDownstream,
		Items:             manifestItems,
		Logs:              logsSection,
		Warnings:          warnings,
	}
	meta, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return packResult{sourceIDs: sourceIDs}, fmt.Errorf("marshal export manifest: %w", err)
	}
	if err := add("manifest.json", meta); err != nil {
		return packResult{}, err
	}
	if err := zw.Close(); err != nil {
		return packResult{sourceIDs: sourceIDs}, fmt.Errorf("close zip: %w", err)
	}
	return packResult{sourceIDs: sourceIDs, warnings: warnings, summary: exportSummaryOf(manifestItems, manifestLogs)}, nil
}

// exportSummaryOf 展开后的清单摘要（spec §2.2，票 #119）：按 manifest 实际
// 打包条目按 kind 计数（源文件未取得的缺席条目不计——与包内 manifest 同口径），
// 日志节单独计。轻量记录，完整清单以包内 manifest.json 为准。
func exportSummaryOf(items []exportManifestItem, logs []exportManifestLog) *mdb.ExportSummary {
	s := &mdb.ExportSummary{}
	for _, it := range items {
		switch it.Kind {
		case mdb.ExportKindSource:
			s.SourceCount++
		case mdb.ExportKindCaption:
			s.CaptionCount++
		case mdb.ExportKindVariant:
			s.VariantCount++
		case mdb.ExportKindSnapshot:
			s.SnapshotCount++
		}
	}
	s.LogCount = int32(len(logs))
	return s
}

// lookupSource 计划内的源素材（不存在返回零值——上游解析保证在场，防御缺省）。
func (p *exportPlan) lookupSource(sourceID string) mdb.SourceMaterial {
	for _, sm := range p.sources {
		if sm.Id_ == sourceID {
			return sm
		}
	}
	return mdb.SourceMaterial{}
}

// sourceIDs 计划涉及的源素材 id（去重保序）。
func (p *exportPlan) sourceIDs() []string {
	ids := make([]string, 0, len(p.sources))
	for _, sm := range p.sources {
		ids = append(ids, sm.Id_)
	}
	return ids
}

// logTargets 随包流程日志的目标源（#119，保序去重）：includeLogs 开 → 计划内
// 全部涉及源各一份；显式 log 选择项的源无条件纳入（显式勾选优先于全局开关）。
func (p *exportPlan) logTargets(includeLogs bool) []mdb.SourceMaterial {
	seen := map[string]bool{}
	out := make([]mdb.SourceMaterial, 0, len(p.sources)+len(p.logOnlySources))
	add := func(sm mdb.SourceMaterial) {
		if sm.Id_ == "" || seen[sm.Id_] {
			return
		}
		seen[sm.Id_] = true
		out = append(out, sm)
	}
	if includeLogs {
		for _, sm := range p.sources {
			add(sm)
		}
	}
	for _, sm := range p.logOnlySources {
		add(sm)
	}
	return out
}

// sourceLogEvents 单个源素材的谱系事件全集（logs/<sourceID>.jsonl 内容，spec
// §5）：锚点为 source_id 及其采集任务与历次改造任务——与 #117 事件查询同构的
// 多锚点 OR（任务级事件只落 task_id，条目级事件落 source_id；变体/初筛/终审
// 级事件恒带 source_id，无需再按 asset 锚定）。按 (at, _id) 升序返回全量，
// 不受查询端点 200 条上限约束（日志随素材长期保留，导出是全量带走）。
func (h *Handler) sourceLogEvents(ctx context.Context, sm mdb.SourceMaterial) ([]mdb.MaterialEvent, error) {
	taskIDs := make([]string, 0, 2)
	if sm.TaskID != "" {
		taskIDs = append(taskIDs, sm.TaskID)
	}
	// 历次改造任务（source_ids 数组多键索引，与详情页 RefinementsCard 同查询），
	// 只取 _id
	cur, err := h.refine.Find(ctx, bson.D{{Key: "source_ids", Value: sm.Id_}},
		options.Find().SetProjection(bson.D{{Key: "_id", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find lineage refine tasks failed with %w", err)
	}
	var tasks []mdb.RefineTask
	if err := cur.All(ctx, &tasks); err != nil {
		return nil, fmt.Errorf("decode lineage refine tasks failed with %w", err)
	}
	for _, t := range tasks {
		taskIDs = append(taskIDs, t.Id_)
	}

	anchors := bson.A{bson.D{{Key: "source_id", Value: sm.Id_}}}
	for _, id := range taskIDs {
		if id != "" {
			anchors = append(anchors, bson.D{{Key: "task_id", Value: id}})
		}
	}
	opts := options.Find().SetSort(bson.D{{Key: "at", Value: 1}, {Key: "_id", Value: 1}})
	cur, err = h.events.Find(ctx, bson.D{{Key: "$or", Value: anchors}}, opts)
	if err != nil {
		return nil, fmt.Errorf("find lineage events failed with %w", err)
	}
	var events []mdb.MaterialEvent
	if err := cur.All(ctx, &events); err != nil {
		return nil, fmt.Errorf("decode lineage events failed with %w", err)
	}
	return events, nil
}

// marshalEventJSONL 事件序列 → JSONL（一行一事件，spec §5）：行结构与
// GET /material/events 条目同形（detail 白名单由 EventDetail 类型保证，
// 序列化不引入白名单之外的键）。
func marshalEventJSONL(events []mdb.MaterialEvent) ([]byte, error) {
	buf := &bytes.Buffer{}
	enc := json.NewEncoder(buf)
	for i := range events {
		if err := enc.Encode(materialEventToRsp(&events[i])); err != nil {
			return nil, fmt.Errorf("encode material event %s: %w", events[i].Id_, err)
		}
	}
	return buf.Bytes(), nil
}

// ensureSourceFile 确保源素材有本地文件可打包（spec §4.1）：未归档图片源触发
// 按需归档；不可得（归档失败/非图片源无本地文件）返回 warning 文案，调用方
// 跳过该文件——单源失败不阻断整包。
func (h *Handler) ensureSourceFile(ctx context.Context, sm *mdb.SourceMaterial) string {
	if sm.StorageKey != "" {
		return "" // 已归档（幂等：直接取对象流）
	}
	if sm.MediaType == mdb.MediaTypeImage {
		if err := h.archiveSourceImage(ctx, sm); err != nil {
			klog.InfoS("export skips unarchived source", "sourceID", sm.Id_, "err", err)
			return fmt.Sprintf("source %s: external only (fetch failed)", sm.Id_)
		}
		return ""
	}
	return fmt.Sprintf("source %s: source file missing", sm.Id_)
}

// exportManifest 导出包 manifest.json 顶层结构（spec material-lineage §4.3）。
type exportManifest struct {
	ExportedAt        time.Time            `json:"exportedAt"`
	IncludeUpstream   bool                 `json:"includeUpstream"`
	IncludeDownstream bool                 `json:"includeDownstream"` // #119：完整谱系开关如实记录
	Items             []exportManifestItem `json:"items"`
	Logs              []exportManifestLog  `json:"logs,omitempty"` // #119：随包日志清单（includeLogs 关且无显式 log 项时无该节）
	Warnings          []string             `json:"warnings"`
}

// exportManifestLog 流程日志清单条目（#119）：包内 JSONL 文件与所属源素材。
type exportManifestLog struct {
	File     string `json:"file"`
	SourceID string `json:"sourceID"`
}

// exportManifestItem 导出清单条目（spec §4.3）：包内文件 + 该产物的谱系位置、
// 状态（如实标注，任意状态可导出）、署名与许可证（ADR-0001）、生成参数
// （ADR-0003）、终审审计（reviewedBy/at/note，#120）与归档状态。
type exportManifestItem struct {
	File           string    `json:"file"` // 包内文件路径
	Kind           string    `json:"kind"` // source | caption | variant | snapshot
	ID             string    `json:"id"`   // 源素材 ID 或素材 ID
	Stage          string    `json:"stage"`
	Status         string    `json:"status"`
	SourceID       string    `json:"sourceID"`
	Attempt        int32     `json:"attempt,omitempty"`
	VariantNo      int32     `json:"variantNo,omitempty"`
	Mode           string    `json:"mode,omitempty"`
	Profile        string    `json:"profile,omitempty"`
	Model          string    `json:"model,omitempty"`
	Prompt         string    `json:"prompt,omitempty"`
	Seed           int64     `json:"seed,omitempty"`
	Score          float64   `json:"score,omitempty"`
	RejectReason   string    `json:"rejectReason,omitempty"`
	ReviewedBy     string    `json:"reviewedBy,omitempty"` // 终审审计（#120，无审计缺省）
	ReviewedAt     string    `json:"reviewedAt,omitempty"` // RFC3339，终审审计（#120）
	ReviewNote     string    `json:"reviewNote,omitempty"` // 可空裁决理由（#120）
	License        string    `json:"license"`
	LicenseVersion string    `json:"licenseVersion"`
	LicenseURL     string    `json:"licenseURL"`
	Creator        string    `json:"creator"`
	Attribution    string    `json:"attribution"`
	SourceURL      string    `json:"sourceURL"`
	LandingURL     string    `json:"landingURL"`
	Archived       bool      `json:"archived"`
	ExternalOnly   bool      `json:"externalOnly"`
	CreatedAt      time.Time `json:"createdAt"`
}

// sourceManifestItemKind stage 取值映射（spec §4.3）：源素材/caption/改造产物。
const (
	manifestStageSource  = "source"
	manifestStageCaption = "caption"
	manifestStageRefine  = "refine"
)

// manifestSourceItem source 条目：原文件 + 署名/许可证 + 归档状态。
func manifestSourceItem(sm *mdb.SourceMaterial, file string) exportManifestItem {
	return exportManifestItem{
		File:           file,
		Kind:           mdb.ExportKindSource,
		ID:             sm.Id_,
		Stage:          manifestStageSource,
		Status:         sm.Status,
		SourceID:       sm.Id_,
		License:        sm.License,
		LicenseVersion: sm.LicenseVersion,
		LicenseURL:     sm.LicenseURL,
		Creator:        sm.Creator,
		Attribution:    sm.Attribution,
		SourceURL:      sm.SourceURL,
		LandingURL:     sm.ForeignLandingURL,
		Archived:       true, // 只列实际打包的文件（归档失败进 warnings，不列条目）
		ExternalOnly:   false,
		CreatedAt:      sm.CollectedAt,
	}
}

// manifestCaptionItem caption 条目：所属尝试的状态如实标注（尝试文档在包时，
// 状态口径为 attempt.status：succeeded | failed——spec §4.3 caption 条目注释，
// 超出 asset 状态枚举属有意口径）；存量回退（无尝试文档）沿用源素材状态。
func manifestCaptionItem(key captionKey, plan *exportPlan, sm *mdb.SourceMaterial, file string) exportManifestItem {
	item := exportManifestItem{
		File:           file,
		Kind:           mdb.ExportKindCaption,
		ID:             key.sourceID,
		Stage:          manifestStageCaption,
		SourceID:       key.sourceID,
		Attempt:        key.attempt,
		License:        sm.License, // caption 由源素材派生，署名义务随源（ADR-0001）
		LicenseVersion: sm.LicenseVersion,
		LicenseURL:     sm.LicenseURL,
		Creator:        sm.Creator,
		Attribution:    sm.Attribution,
		SourceURL:      sm.SourceURL,
		LandingURL:     sm.ForeignLandingURL,
		Archived:       true,
	}
	if att, ok := plan.attempts[key]; ok {
		item.Status = att.Status
		item.Mode = att.Mode
		item.CreatedAt = att.StartedAt
	} else {
		item.Status = sm.Status
		item.CreatedAt = sm.CollectedAt
	}
	return item
}

// manifestVariantItem variant 条目：谱系位置 + 生成参数（ADR-0003）+ 淘汰原因。
// mode 优先取尝试文档（留史），存量变体回退改造任务。
func manifestVariantItem(a *mdb.Asset, plan *exportPlan, sm *mdb.SourceMaterial, file string) exportManifestItem {
	return variantManifestFields(a, plan, sm, mdb.ExportKindVariant, file)
}

// manifestSnapshotItem 快照条目：随变体的 3D 预览帧，谱系归属同变体
// （stage 仍为 refine——快照由生成工作流顺带产出）。
func manifestSnapshotItem(a *mdb.Asset, plan *exportPlan, sm *mdb.SourceMaterial, file string) exportManifestItem {
	return variantManifestFields(a, plan, sm, mdb.ExportKindSnapshot, file)
}

// variantManifestFields variant/snapshot 条目公共字段（谱系、生成参数、署名、
// 终审审计——票 #120，spec §4.3：无审计的存量素材审计字段为空值缺省）。
func variantManifestFields(a *mdb.Asset, plan *exportPlan, sm *mdb.SourceMaterial, kind, file string) exportManifestItem {
	attempt := normExportAttempt(a.Attempt)
	mode := ""
	if att, ok := plan.attempts[captionKey{sourceID: a.SourceID, attempt: attempt}]; ok {
		mode = att.Mode
	} else if task, ok := plan.tasks[a.TaskID]; ok {
		mode = task.Mode
	}
	reviewedAt := ""
	if !a.ReviewedAt.IsZero() {
		reviewedAt = a.ReviewedAt.Format(time.RFC3339)
	}
	return exportManifestItem{
		File:           file,
		Kind:           kind,
		ID:             a.Id_,
		Stage:          manifestStageRefine,
		Status:         a.Status,
		SourceID:       a.SourceID,
		Attempt:        attempt,
		VariantNo:      a.VariantNo,
		Mode:           mode,
		Profile:        a.Profile,
		Model:          a.Model,
		Prompt:         a.Prompt,
		Seed:           a.Seed,
		Score:          a.Score,
		RejectReason:   a.RejectReason,
		ReviewedBy:     a.ReviewedBy,
		ReviewedAt:     reviewedAt,
		ReviewNote:     a.ReviewNote,
		License:        sm.License,
		LicenseVersion: sm.LicenseVersion,
		LicenseURL:     sm.LicenseURL,
		Creator:        sm.Creator,
		Attribution:    sm.Attribution,
		SourceURL:      sm.SourceURL,
		LandingURL:     sm.ForeignLandingURL,
		Archived:       true,
		ExternalOnly:   false,
		CreatedAt:      a.CreatedAt,
	}
}

// GetExport 查询导出包状态（pending|packing|ready|failed）。Warnings 为打包
// 警告（图片源归档失败等，票 #119：与 manifest.warnings 同步，其余项照常打包）；
// Summary 为展开后的清单摘要（spec §2.2，ready 后按 manifest 实际打包条目
// 按 kind 计数回读）。
func (h *Handler) GetExport(ctx context.Context, req *dto.GetExportReq) (*dto.ExportRsp, error) {
	exp, err := h.getExport(ctx, req.ExportID)
	if err != nil {
		return nil, err
	}
	return &dto.ExportRsp{ExportID: exp.Id_, Status: exp.Status, Warnings: exp.Warnings, Summary: exportSummaryToRsp(exp.Summary)}, nil
}

// exportSummaryToRsp 落库摘要 → 响应 DTO（未打包完成时为 nil，响应字段缺省）。
func exportSummaryToRsp(s *mdb.ExportSummary) *dto.ExportSummaryRsp {
	if s == nil {
		return nil
	}
	return &dto.ExportSummaryRsp{
		SourceCount:   s.SourceCount,
		CaptionCount:  s.CaptionCount,
		VariantCount:  s.VariantCount,
		SnapshotCount: s.SnapshotCount,
		LogCount:      s.LogCount,
	}
}

// getExport 按 ID 取导出包，不存在返回 NotFound。
func (h *Handler) getExport(ctx context.Context, exportID string) (*mdb.Export, error) {
	var exp mdb.Export
	err := h.expo.FindOne(ctx, bson.D{{Key: "_id", Value: exportID}}).Decode(&exp)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, errcode.NotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find export failed with %w", err)
	}
	return &exp, nil
}

// GetExportFile 读取导出包 zip（阶段产物 + manifest.json 清单）。
// 仅打包完成（ready）的导出包可下载。
func (h *Handler) GetExportFile(ctx context.Context, req *dto.GetExportReq) (*dto.ExportFileRsp, error) {
	if h.store == nil {
		return nil, errcode.ServerErr
	}
	exp, err := h.getExport(ctx, req.ExportID)
	if err != nil {
		return nil, err
	}
	if exp.Status != mdb.ExportReady {
		return nil, errcode.NotFound
	}
	data, err := h.store.Get(ctx, exp.ObjectKey)
	if err != nil {
		if storage.IsNoSuchKey(err) {
			return nil, errcode.NotFound
		}
		return nil, fmt.Errorf("get export object %s failed with %w", exp.ObjectKey, err)
	}
	return &dto.ExportFileRsp{
		Data:        data,
		ContentType: "application/zip",
		FileName:    "toresa-export-" + exp.Id_ + ".zip",
	}, nil
}

// updateExportStatus 更新导出包状态与错误信息。
func (h *Handler) updateExportStatus(exportID, status, errMsg string) error {
	_, err := h.expo.UpdateByID(context.Background(), exportID, bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "status", Value: status},
			{Key: "error", Value: errMsg},
			{Key: "updated_at", Value: time.Now()},
		}},
	})
	return err
}

// completeExport 打包完成：记录产物 key、字节数、警告与展开后的清单摘要
// （spec §2.2，供状态查询回读），置为 ready。
func (h *Handler) completeExport(exportID, objectKey string, size int64, warnings []string, summary *mdb.ExportSummary) error {
	set := bson.D{
		{Key: "status", Value: mdb.ExportReady},
		{Key: "object_key", Value: objectKey},
		{Key: "size_bytes", Value: size},
		{Key: "error", Value: ""},
		{Key: "updated_at", Value: time.Now()},
	}
	if len(warnings) > 0 {
		set = append(set, bson.E{Key: "warnings", Value: warnings})
	}
	if summary != nil {
		set = append(set, bson.E{Key: "summary", Value: summary})
	}
	_, err := h.expo.UpdateByID(context.Background(), exportID, bson.D{{Key: "$set", Value: set}})
	return err
}

// failExport 打包失败：置为 failed 并记录原因（可重新发起导出）；按已知涉及
// 源各落一条 export.failed 事件（spec §5，票 #118；解析期即失败的导出无从
// 锚定源，不落事件，仅 klog）。
func (h *Handler) failExport(exportID string, sourceIDs []string, cause error) {
	klog.ErrorS(cause, "export packing failed", "exportID", exportID)
	if err := h.updateExportStatus(exportID, mdb.ExportFailed, cause.Error()); err != nil {
		klog.ErrorS(err, "mark export failed failed", "exportID", exportID)
	}
	h.emitExportPerSource(context.Background(), sourceIDs, mdb.EventExportFailed, mdb.EventLevelError,
		&mdb.EventDetail{Error: cause.Error()})
}

// dedupeStrings 去重保序。
func dedupeStrings(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, v := range in {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}
