import { useEffect, useState } from 'react'
import { Navigate, Route, Routes } from 'react-router-dom'
import CollectPage from './pages/collect/CollectPage'
import LibraryPage from './pages/library/LibraryPage'
import PublishedGridPage from './pages/library/PublishedGridPage'
import SourceTracePage from './pages/library/SourceTracePage'
import AgentPage from './pages/agent/AgentPage'
import { AdminShell } from './pages/AdminShell'
import { LoginPage } from './pages/LoginPage'
import { SESSION_EXPIRED_EVENT, getToken, sessionExpired } from './api/client'

/**
 * toresa-shop SPA（ADR-0005 web 先行；spec §6 变体 A「经典双栏」）。
 * - 业务端 zone（采集 / 素材库 / agent）：匿名可达（spec §3）。
 * - 管理端 zone（终审 / 密钥设置）：登录门控（ADR-0006），
 *   未登录 / 会话过期 / 任意 API 401 → 回登录页。
 * 本票（#29）落登录门控与管理端壳页面占位。
 */
export default function App() {
  const [loggedIn, setLoggedIn] = useState(
    () => getToken() !== null && !sessionExpired(),
  )

  // 任意 API 返回 401（会话过期）时切回登录页
  useEffect(() => {
    const onExpired = () => setLoggedIn(false)
    window.addEventListener(SESSION_EXPIRED_EVENT, onExpired)
    return () => window.removeEventListener(SESSION_EXPIRED_EVENT, onExpired)
  }, [])

  return (
    <Routes>
      <Route
        path="/login"
        element={
          loggedIn ? (
            <Navigate to="/admin" replace />
          ) : (
            <LoginPage onLoggedIn={() => setLoggedIn(true)} />
          )
        }
      />
      <Route
        path="/admin"
        element={
          loggedIn ? (
            <AdminShell onLoggedOut={() => setLoggedIn(false)} />
          ) : (
            <Navigate to="/login" replace />
          )
        }
      />
      {/* 业务端：匿名可达 */}
      <Route path="/collect" element={<CollectPage />} />
      <Route path="/lib" element={<LibraryPage />} />
      <Route path="/lib/published" element={<PublishedGridPage />} />
      <Route path="/lib/trace/:sourceID" element={<SourceTracePage />} />
      <Route path="/agent" element={<AgentPage />} />
      <Route path="*" element={<Navigate to="/collect" replace />} />
    </Routes>
  )
}
