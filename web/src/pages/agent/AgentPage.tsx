/**
 * agent 占位页。定稿形态为右抽屉（spec §6 变体 A），
 * 会话/确认卡由 agent 票实现；此处仅保留导航占位。
 */
export default function AgentPage() {
  return (
    <div className="page">
      <h2>AI agent</h2>
      <div className="card placeholder-card">
        <p>AI agent 以右抽屉常驻，建设中。</p>
        <p className="dim">上线后可对话式创建采集任务、触发改造、检索素材。</p>
      </div>
    </div>
  )
}
