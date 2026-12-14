/**
 * 统一 AppShell（票 #50，spec §6 变体 A「经典双栏」）：
 * 左侧分区侧栏（业务区：素材库/采集/已上架/溯源；管理区：终审/设置）+ 主内容区，
 * AI 助手为右抽屉、任意页面可唤起（壳层只负责唤起/关闭，抽屉内部见 AgentDrawer）。
 *
 * 门控分工：管理区路由的 JWT 登录门控在 App.tsx 路由层（ADR-0006），
 * 本组件只根据 loggedIn 决定侧栏「退出登录」的显隐。
 * 侧栏沿用旧版手写样式（.sidebar 系列，styles.css 旧页面段），
 * 页面逐张迁移（T4a/T4b）时再整体换肤。
 */
import { useState } from 'react'
import { NavLink, Outlet, useNavigate } from 'react-router-dom'
import AgentDrawer from '@/pages/agent/AgentDrawer'
import { ThemeToggle } from '@/components/theme-toggle'
import { clearSession } from '@/api/client'

interface AppShellProps {
  loggedIn: boolean
  onLoggedOut: () => void
}

/** 侧栏分区条目：to 为路由路径，label 为展示名。 */
const BUSINESS_NAV = [
  { to: '/', label: '素材库', end: true },
  { to: '/collect', label: '采集' },
  { to: '/lib/published', label: '已上架' },
  { to: '/lib/trace', label: '溯源' },
]

const ADMIN_NAV = [
  { to: '/admin/review', label: '终审' },
  { to: '/admin/settings', label: '设置' },
]

export function AppShell({ loggedIn, onLoggedOut }: AppShellProps) {
  const [agentOpen, setAgentOpen] = useState(false)
  const navigate = useNavigate()

  function handleLogout() {
    clearSession()
    onLoggedOut()
    navigate('/login', { replace: true })
  }

  return (
    <div className="shell">
      <aside className="sidebar">
        <div className="brand">Toresa</div>
        <div className="zone">业务区</div>
        <nav>
          {BUSINESS_NAV.map((item) => (
            <NavLink
              key={item.to}
              to={item.to}
              end={item.end}
              className={({ isActive }) => (isActive ? 'on' : undefined)}
            >
              {item.label}
            </NavLink>
          ))}
        </nav>
        <div className="zone">管理区</div>
        <nav>
          {ADMIN_NAV.map((item) => (
            <NavLink
              key={item.to}
              to={item.to}
              className={({ isActive }) => (isActive ? 'on' : undefined)}
            >
              {item.label}
            </NavLink>
          ))}
        </nav>
        <div className="spacer" />
        <div className="foot">
          <ThemeToggle />
          {loggedIn && (
            <button className="nav-item logout" onClick={handleLogout}>
              退出登录
            </button>
          )}
        </div>
      </aside>
      <main className="main">
        <Outlet />
      </main>

      {/* AI 助手右抽屉：全局可唤起（spec §3 story 10） */}
      {agentOpen ? (
        <AgentDrawer onClose={() => setAgentOpen(false)} />
      ) : (
        <button
          className="agent-fab"
          onClick={() => setAgentOpen(true)}
          aria-label="打开 AI 助手"
        >
          AI 助手
        </button>
      )}
    </div>
  )
}
