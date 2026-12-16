/**
 * @Time: 2026/12/16 17:00
 * @Author: jzechen
 * @File: events.go
 * @Software: GoLand toresa
 */

package mdb

import "time"

// 流程事件阶段（spec material-lineage §5）：一事件一阶段，按谱系聚合时
// 以 stage 过滤；事件码带 stage 前缀（如 collect.task.started）。
const (
	EventStageCollect = "collect" // 采集
	EventStageArchive = "archive" // 源文件归档
	EventStageCaption = "caption" // 特征描述（#117）
	EventStageRefine  = "refine"  // 改造（#117）
	EventStageScreen  = "screen"  // 初筛（#117）
	EventStageReview  = "review"  // 终审（#117/#120）
	EventStageExport  = "export"  // 导出（#118）
)

// 流程事件码（spec §5 稳定标识，文案由语言包渲染；#116 落 collect/archive
// 两组，#117 落 caption/refine/screen/review 四组，export 随 #118 补齐）。
const (
	EventCollectTaskStarted = "collect.task.started" // 采集任务开始
	EventCollectPageDone    = "collect.page.done"    // 采集翻页完成
	EventCollectItemSaved   = "collect.item.saved"   // 条目入库
	EventCollectItemSkipped = "collect.item.skipped" // 条目跳过（重复/许可不符/下载失败）
	EventCollectTaskFailed  = "collect.task.failed"  // 采集任务失败

	EventArchiveSourceStarted   = "archive.source.started"   // 源文件归档开始
	EventArchiveSourceSucceeded = "archive.source.succeeded" // 源文件归档成功
	EventArchiveSourceFailed    = "archive.source.failed"    // 源文件归档失败

	EventCaptionStarted   = "caption.started"   // 特征描述开始（#117）
	EventCaptionSucceeded = "caption.succeeded" // 特征描述完成（#117）
	EventCaptionFailed    = "caption.failed"    // 特征描述失败（#117）

	EventRefineTaskStarted      = "refine.task.started"      // 改造任务开始（#117）
	EventRefineAttemptStarted   = "refine.attempt.started"   // 改造尝试开始（#117）
	EventRefineVariantFailed    = "refine.variant.failed"    // 变体生成失败（#117）
	EventRefineVariantGenerated = "refine.variant.generated" // 变体生成入库（#117）
	EventRefineAttemptFailed    = "refine.attempt.failed"    // 改造尝试失败（#117）
	EventRefineTaskFinished     = "refine.task.finished"     // 改造任务结束（成功/失败同码，级别区分）（#117）

	EventScreenVariantResult = "screen.variant.result" // 变体初筛结果（#117）

	EventReviewDecision = "review.decision" // 终审裁决（#117；审核人/理由随 #120）

	EventExportCreated = "export.created" // 导出包创建（#118）
	EventExportReady   = "export.ready"   // 导出包就绪可下载（#118）
	EventExportFailed  = "export.failed"  // 导出打包失败（#118）
)

// 流程事件级别。
const (
	EventLevelInfo  = "info"  // 正常进度
	EventLevelWarn  = "warn"  // 单条降级（未影响任务结果）
	EventLevelError = "error" // 失败
)

// EventDetail 流程事件 detail 的落库形态（spec §5：detail 只允许模型、
// profile、耗时、参数摘要、分数、规则命中、淘汰原因、错误消息，禁止
// API key、请求头与原始堆栈）。**字段白名单即脱敏边界**——写入侧保证：
// 事件只能携带本结构声明的字段，读取端无需再脱敏。新增事件类别时在此
// 扩字段，禁止改用 map 让调用方自带任意键。
type EventDetail struct {
	// 采集参数/进度摘要
	Keyword   string `bson:"keyword,omitempty"`
	Pages     int32  `bson:"pages,omitempty"`
	Page      int32  `bson:"page,omitempty"`
	Found     int32  `bson:"found,omitempty"`
	Saved     int32  `bson:"saved,omitempty"`
	MediaType string `bson:"media_type,omitempty"`
	Source    string `bson:"source,omitempty"`
	// 归档规模与耗时
	Bytes      int64 `bson:"bytes,omitempty"`
	DurationMs int64 `bson:"duration_ms,omitempty"`
	// 跳过/淘汰原因（短标识，如 duplicate）；失败降级时 Error 带消息
	Reason string `bson:"reason,omitempty"`
	// 改造/初筛/终审参数与结果摘要（#117，spec §5 白名单：模型、profile、
	// 参数摘要、分数、规则命中、淘汰原因）
	Mode         string  `bson:"mode,omitempty"`          // 改造方式（regeneration|transform）
	Profile      string  `bson:"profile,omitempty"`       // caption/generate/score profile 名
	Model        string  `bson:"model,omitempty"`         // 生成/评分模型名
	VariantNo    int32   `bson:"variant_no,omitempty"`    // 变体序号（1 起）
	Seed         int64   `bson:"seed,omitempty"`          // 变体随机种子
	Score        float64 `bson:"score,omitempty"`         // 初筛分数（规则层淘汰为 0）
	Rule         string  `bson:"rule,omitempty"`          // 初筛本地规则命中（短标识，如 min_duration）
	RejectReason string  `bson:"reject_reason,omitempty"` // 初筛淘汰原因（AssetReject* 枚举）
	Decision     string  `bson:"decision,omitempty"`      // 终审决策（publish|reject）
	// 终审审计摘要（票 #120，spec §6：事件含决策、审核人、note 摘要）；
	// Reviewer 为管理端 JWT username，Note 入库前截断（Sanitize）
	Reviewer string `bson:"reviewer,omitempty"`
	Note     string `bson:"note,omitempty"`
	// 错误消息（emit 时截断，禁止原始堆栈）
	Error string `bson:"error,omitempty"`
}

// maxDetailErrorRunes 错误消息入库长度上限：错误消息允许入库，原始堆栈不允许
// （spec §5）；err.Error() 链路可能很长，截断保底，保证 detail 保持小对象。
const maxDetailErrorRunes = 512

// maxDetailNoteRunes 终审理由入库摘要上限（票 #120，spec §6：事件带 note 摘要）：
// 理由全量落在 asset.review_note（≤500），事件里只留摘要，超长截断。
const maxDetailNoteRunes = 200

// Sanitize 就地强制 detail 的入库约束：截断超长错误消息与终审理由（按 rune
// 计，避免切出半字符）。事件写入方（emitter）在落库前调用。
func (d *EventDetail) Sanitize() {
	d.Error = truncateRunes(d.Error, maxDetailErrorRunes)
	d.Note = truncateRunes(d.Note, maxDetailNoteRunes)
}

// truncateRunes 按 rune 截断到上限（避免切出半字符）。
func truncateRunes(s string, limit int) string {
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return string(r[:limit])
}

// MaterialEvent 流程事件（spec material-lineage §2.2/§5，票 #116）：素材谱系
// 各环节的只增事件，按 source/task/asset 谱系维度聚合查询；随素材长期保留
// （无 TTL），可导出 JSONL（#119）。detail 为白名单小对象（EventDetail），
// 写入侧已脱敏——密钥/请求头/原始堆栈进不了库。
// 索引：(source_id, at)、(task_id, at)、(asset_id, at)。
type MaterialEvent struct {
	Id_      string      `bson:"_id,omitempty"` // ObjectID hex（emit 时生成，兼作同毫秒排序 tiebreaker）
	SourceID string      `bson:"source_id,omitempty"`
	TaskID   string      `bson:"task_id,omitempty"`
	AssetID  string      `bson:"asset_id,omitempty"`
	Attempt  int32       `bson:"attempt,omitempty"` // 改造尝试序号（#117 起携带，采集/归档事件为 0）
	Stage    string      `bson:"stage"`
	Event    string      `bson:"event"`
	Level    string      `bson:"level"`
	At       time.Time   `bson:"at"`
	Detail   EventDetail `bson:"detail"`
}
