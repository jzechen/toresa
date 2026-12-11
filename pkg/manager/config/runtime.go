/**
 * @Time: 2026/12/12 00:30
 * @Author: jzechen
 * @File: runtime.go
 * @Software: GoLand toresa
 */

package config

// 运行时可热更新配置段的读写口（ADR-0006）：settings 集合是运行时配置的
// 生效源，管理端保存后整段替换内存配置；yaml 只作首次引导与兜底。
// 各域 Handler 持有同一 *CollectorManager 指针，读侧取快照、写侧整段替换，
// 共用一把锁避免热更新与运行中任务读到半新半旧的段。

// GenerationSnapshot 返回 Generation 段的快照拷贝。
// 生成客户端均为任务期现场构造（generation 包无长驻缓存），任务开始时取一次
// 快照即可保证整批素材用到同一份配置。
func (c *CollectorManager) GenerationSnapshot() GenerationConfig {
	c.runtimeMu.RLock()
	defer c.runtimeMu.RUnlock()
	return c.Generation
}

// SetGeneration 整段替换 Generation 配置（settings 热生效写入点，ADR-0006）。
func (c *CollectorManager) SetGeneration(g GenerationConfig) {
	c.runtimeMu.Lock()
	defer c.runtimeMu.Unlock()
	c.Generation = g
}

// AgentSnapshot 返回 Agent 段的快照拷贝（agent 域请求期取一次，T10 消费）。
func (c *CollectorManager) AgentSnapshot() AgentConfig {
	c.runtimeMu.RLock()
	defer c.runtimeMu.RUnlock()
	return c.Agent
}

// SetAgent 整段替换 Agent 配置（settings 热生效写入点，ADR-0006）。
func (c *CollectorManager) SetAgent(a AgentConfig) {
	c.runtimeMu.Lock()
	defer c.runtimeMu.Unlock()
	c.Agent = a
}
