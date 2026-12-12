import { NavLink, Navigate, Route, Routes } from 'react-router-dom'
import CollectPage from './pages/collect/CollectPage'
import LibraryPage from './pages/library/LibraryPage'
import PublishedGridPage from './pages/library/PublishedGridPage'
import AgentPage from './pages/agent/AgentPage'

/**
 * toresa-shop 业务端壳（ADR-0005 web 先行；spec §6 变体 A「经典双栏」）。
 * 本票只落业务端 zone（采集 / 素材库 / agent 占位）；
 * 管理端 zone（终审 / 密钥设置 / 登录）由管理端壳票（#29）落。
 */
export default function App() {
  return (
    <div className="shell">
      <aside className="sidebar">
        <div className="brand">toresa-shop</div>
        <div className="zone">业务端</div>
        <nav>
          <NavLink to="/collect" className={({ isActive }) => (isActive ? 'on' : '')}>
            采集工作台
          </NavLink>
          <NavLink to="/lib" className={({ isActive }) => (isActive ? 'on' : '')}>
            素材库
          </NavLink>
          <NavLink to="/agent" className={({ isActive }) => (isActive ? 'on' : '')}>
            AI agent
          </NavLink>
        </nav>
        <div className="spacer" />
        <div className="foot">开放许可素材 · AI 再创造</div>
      </aside>
      <main className="main">
        <Routes>
          <Route path="/" element={<Navigate to="/collect" replace />} />
          <Route path="/collect" element={<CollectPage />} />
          <Route path="/lib" element={<LibraryPage />} />
          <Route path="/lib/published" element={<PublishedGridPage />} />
          <Route path="/agent" element={<AgentPage />} />
          <Route path="*" element={<Navigate to="/collect" replace />} />
        </Routes>
      </main>
    </div>
  )
}
