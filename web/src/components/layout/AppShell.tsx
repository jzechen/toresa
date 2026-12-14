/**
 * 统一 AppShell（票 #50，spec §6 变体 A「经典双栏」）：
 * 左侧分区侧栏（业务区：素材库/采集/已上架/溯源；管理区：终审/设置）+ 主内容区，
 * AI 助手为右抽屉、任意页面可唤起（壳层只负责唤起/关闭，抽屉内部见 AgentDrawer）。
 *
 * 门控分工：管理区路由的 JWT 登录门控在 App.tsx 路由层（ADR-0006），
 * 本组件只根据 loggedIn 决定侧栏「退出登录」的显隐。
 */
import { useState } from 'react'
import { NavLink, Outlet, useNavigate } from 'react-router-dom'
import AgentDrawer from '@/pages/agent/AgentDrawer'
import { ThemeToggle } from '@/components/theme-toggle'
import { Button } from '@/components/ui/button'
import { clearSession } from '@/api/client'
import { cn } from '@/lib/utils'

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
    <div className="flex h-screen bg-background text-foreground">
      <aside className="flex w-[200px] shrink-0 flex-col gap-0.5 border-r bg-card px-2.5 py-3.5">
        <div className="px-2.5 pb-1.5 font-bold">Toresa</div>
        <div className="mt-2 mb-1 px-1.5 text-[11px] tracking-wider text-muted-foreground">业务区</div>
        <nav className="flex flex-col gap-0.5">
          {BUSINESS_NAV.map((item) => (
            <NavLink
              key={item.to}
              to={item.to}
              end={item.end}
              className={({ isActive }) => navLinkCls(isActive)}
            >
              {item.label}
            </NavLink>
          ))}
        </nav>
        <div className="mt-2 mb-1 px-1.5 text-[11px] tracking-wider text-muted-foreground">管理区</div>
        <nav className="flex flex-col gap-0.5">
          {ADMIN_NAV.map((item) => (
            <NavLink
              key={item.to}
              to={item.to}
              className={({ isActive }) => navLinkCls(isActive)}
            >
              {item.label}
            </NavLink>
          ))}
        </nav>
        <div className="flex-1" />
        <div className="flex flex-wrap items-center gap-1.5 p-1.5">
          <ThemeToggle />
          {loggedIn && (
            <Button
              variant="ghost"
              size="sm"
              className="text-muted-foreground"
              onClick={handleLogout}
            >
              退出登录
            </Button>
          )}
        </div>
      </aside>
      <main className="flex-1 overflow-auto px-6 py-5">
        <Outlet />
      </main>

      {/* AI 助手右抽屉：全局可唤起（spec §3 story 10） */}
      {agentOpen ? (
        <AgentDrawer onClose={() => setAgentOpen(false)} />
      ) : (
        <Button
          className="fixed right-5 bottom-5 z-20 shadow-lg"
          onClick={() => setAgentOpen(true)}
          aria-label="打开 AI 助手"
        >
          AI 助手
        </Button>
      )}
    </div>
  )
}

/** 侧栏链接统一观感：hover 提亮，激活态品牌色 + 加粗 */
function navLinkCls(isActive: boolean) {
  return cn(
    'block rounded-md px-2.5 py-1.5 hover:bg-accent',
    isActive && 'bg-accent font-semibold text-primary',
  )
}
