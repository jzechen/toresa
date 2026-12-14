/**
 * agent 页（票 #37）：右抽屉挂载点。定稿形态为业务端右抽屉常驻
 * （spec §6 变体 A），素材勾选联动（「发给 agent」）由 T11 接入。
 */
import AgentDrawer from './AgentDrawer'

export default function AgentPage() {
  return (
    <div className="page agent-page">
      <h2>AI agent</h2>
      <div className="card">
        <p className="dim">右抽屉已开启。素材库勾选联动（「发给 agent」）将在后续版本接入。</p>
      </div>
      <AgentDrawer />
    </div>
  )
}
