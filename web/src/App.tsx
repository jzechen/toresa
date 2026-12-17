/**
 * toresa-shop SPA 路由（票 #50，ADR-0005；spec §6 变体 A「经典双栏」+ BrowserRouter）。
 * - 统一 AppShell：全部页面挂在壳内，左侧分区侧栏导航（业务区/管理区）。
 * - 业务区匿名可达：/ 素材库、/collect 采集、/lib/published 已上架、/lib/trace 溯源。
 *   溯源常规入口是素材库点开源素材（/lib/trace/:sourceID），侧栏 /lib/trace 落引导页。
 * - 管理区（终审 /admin/review、设置 /admin/settings）：JWT 登录门控（ADR-0006），
 *   未登录 / 会话过期 / 任意 API 401 → 回登录页。
 * - 不再「未匹配路由兜底到采集页」：未知路径显式 404（票 #50）。
 */
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, Navigate, Route, Routes } from 'react-router-dom'
import CollectPage from './pages/collect/CollectPage'
import LibraryPage from './pages/library/LibraryPage'
import PublishedGridPage from './pages/library/PublishedGridPage'
import SourceTracePage from './pages/library/SourceTracePage'
import ReviewQueuePage from './pages/admin/ReviewQueuePage'
import { EventsPage } from './pages/library/EventsPage'
import SettingsPage from './pages/settings/SettingsPage'
import ApiCataloguePage from './pages/admin/ApiCataloguePage'
import { AppShell } from './components/layout/AppShell'
import { LoginPage } from './pages/LoginPage'
import { Card, CardContent } from '@/components/ui/card'
import { SESSION_EXPIRED_EVENT, getToken, sessionExpired } from './api/client'

/** 管理区门控（ADR-0006）：未登录访问 → 回登录页，登录后回跳由登录页落入管理区。
 *  定义在模块层：组件若在 App 渲染期内创建，每次渲染都会得到新组件类型导致整树重挂载。 */
function RequireLogin({ loggedIn, children }: { loggedIn: boolean; children: React.ReactNode }) {
  return loggedIn ? <>{children}</> : <Navigate to="/login" replace />
}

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
            <Navigate to="/admin/review" replace />
          ) : (
            <LoginPage onLoggedIn={() => setLoggedIn(true)} />
          )
        }
      />
      <Route
        element={<AppShell loggedIn={loggedIn} onLoggedOut={() => setLoggedIn(false)} />}
      >
        {/* 业务区：匿名可达 */}
        <Route index element={<LibraryPage />} />
        <Route path="collect" element={<CollectPage />} />
        <Route path="lib/published" element={<PublishedGridPage />} />
        <Route path="lib/events" element={<EventsPage />} />
        <Route path="lib/trace/:sourceID?" element={<SourceTracePage />} />
        {/* 旧路径兼容：素材库已上移到 / */}
        <Route path="lib" element={<Navigate to="/" replace />} />
        {/* 管理区：JWT 登录门控 */}
        <Route
          path="admin/review"
          element={
            <RequireLogin loggedIn={loggedIn}>
              <ReviewQueuePage />
            </RequireLogin>
          }
        />
        <Route
          path="admin/settings"
          element={
            <RequireLogin loggedIn={loggedIn}>
              <SettingsPage />
            </RequireLogin>
          }
        />
        <Route
          path="admin/api"
          element={
            <RequireLogin loggedIn={loggedIn}>
              <ApiCataloguePage />
            </RequireLogin>
          }
        />
        <Route path="admin" element={<Navigate to="/admin/review" replace />} />
        {/* 未匹配路由不再兜底到采集页（票 #50） */}
        <Route path="*" element={<NotFound />} />
      </Route>
    </Routes>
  )
}

/** 404：显式告知未匹配，侧栏仍可导航（替代旧的兜底跳转）。 */
function NotFound() {
  const { t } = useTranslation()
  return (
    <div>
      <h2 className="text-xl font-semibold">{t('notFound.title')}</h2>
      <Card className="mt-4">
        <CardContent>
          <p className="text-sm text-muted-foreground">
            {t('notFound.desc')}
            <Link to="/" className="text-primary hover:underline">
              {t('notFound.backToLibrary')}
            </Link>
          </p>
        </CardContent>
      </Card>
    </div>
  )
}
