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

// 流程事件码（spec §5 稳定标识，文案由语言包渲染；本票 #116 只落
// collect/archive 两组，其余随 #117/#118 补齐）。
const (
	EventCollectTaskStarted = "collect.task.started" // 采集任务开始
	EventCollectPageDone    = "collect.page.done"    // 采集翻页完成
	EventCollectItemSaved   = "collect.item.saved"   // 条目入库
	EventCollectItemSkipped = "collect.item.skipped" // 条目跳过（重复/许可不符/下载失败）
	EventCollectTaskFailed  = "collect.task.failed"  // 采集任务失败

	EventArchiveSourceStarted   = "archive.source.started"   // 源文件归档开始
	EventArchiveSourceSucceeded = "archive.source.succeeded" // 源文件归档成功
	EventArchiveSourceFailed    = "archive.source.failed"    // 源文件归档失败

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
	// 错误消息（emit 时截断，禁止原始堆栈）
	Error string `bson:"error,omitempty"`
}

// maxDetailErrorRunes 错误消息入库长度上限：错误消息允许入库，原始堆栈不允许
// （spec §5）；err.Error() 链路可能很长，截断保底，保证 detail 保持小对象。
const maxDetailErrorRunes = 512

// Sanitize 就地强制 detail 的入库约束：截断超长错误消息（按 rune 计，
// 避免切出半字符）。事件写入方（emitter）在落库前调用。
func (d *EventDetail) Sanitize() {
	if len(d.Error) <= maxDetailErrorRunes {
		return
	}
	r := []rune(d.Error)
	if len(r) > maxDetailErrorRunes {
		r = r[:maxDetailErrorRunes]
	}
	d.Error = string(r)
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
