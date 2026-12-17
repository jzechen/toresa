/**
 * @Time: 2026/12/11 10:00
 * @Author: jzechen
 * @File: collections.go
 * @Software: GoLand toresa
 */

package mdb

// MongoDB 集合名集中定义，避免散落各处的裸字符串。
const (
	// SourceMaterialCollection 源素材集合
	SourceMaterialCollection = "source_material"
	// CollectTaskCollection 采集任务集合
	CollectTaskCollection = "collect_task"
	// RefineTaskCollection 改造任务集合
	RefineTaskCollection = "refine_task"
	// AssetCollection 素材（变体）集合
	AssetCollection = "asset"
	// SourceAttemptCollection 改造尝试集合（spec material-lineage §2.2，票 #115）：
	// 同一源素材每次改造的尝试记录（caption/参数/状态按尝试留存），只增不覆盖
	SourceAttemptCollection = "source_attempt"
	// SettingsCollection 运行时配置集合（ADR-0006）：一配置节一文档，
	// `_id` 为节名（"admin" / "generation" / "agent" / "openverse"）
	SettingsCollection = "settings"
	// AgentChatCollection agent 会话集合（spec §8）：单会话单文档内嵌消息
	AgentChatCollection = "agent_chats"
	// AgentConfirmCollection agent 确认卡集合（spec #99）：待确认写工具调用
	// 与暂停时对话快照；过期满 10 分钟（TTL 索引兜底清理）
	AgentConfirmCollection = "agent_confirms"
	// AgentSessionCollection ADK runner 会话事件集合（spec #99 / 票 #106）：
	// agent conversation 主链路经 ADK runner，本轮对话的 ADK 事件流落此处
	//（agent/adk.MongoSessionService 适配）。裁决（票 #108）：会话权威历史
	// 长期由 agent_chats 承载（对外契约锁定，spec #99 Q17 优先于存储形态），
	// 本集合只是单轮 ADK 事件流的运行时层——挂起轮保留至卡处理完（确认
	// 续跑锚点在其中），其余单轮执行完即清理，TTL 24h 兜底。
	AgentSessionCollection = "agent_adk_sessions"
	// ExportCollection 导出包集合（spec §7.4，票 #36）：异步打包任务的状态记录，
	// zip 产物在 MinIO（ADR-0004），这里只存元数据
	ExportCollection = "exports"
	// MaterialEventCollection 流程事件集合（spec material-lineage §2.2/§5，票 #116）：
	// 素材谱系各环节的只增事件日志，随素材长期保留（无 TTL），随包导出（#119）
	MaterialEventCollection = "material_events"
)
