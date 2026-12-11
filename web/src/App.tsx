/**
 * 管理端 SPA 入口：登录门控。
 * - 未登录（无 token / 已过期 / 收到 401）→ 登录页
 * - 已登录 → 管理端壳
 * 业务端（采集 / 素材库 / agent）由后续票在同壳内扩展，业务端路由保持匿名。
 */
import { useEffect, useState } from "react";
import { AdminShell } from "./pages/AdminShell";
import { LoginPage } from "./pages/LoginPage";
import { SESSION_EXPIRED_EVENT, getToken, sessionExpired } from "./api/client";

export default function App() {
  const [loggedIn, setLoggedIn] = useState(
    () => getToken() !== null && !sessionExpired(),
  );

  // 任意 API 返回 401（会话过期）时切回登录页
  useEffect(() => {
    const onExpired = () => setLoggedIn(false);
    window.addEventListener(SESSION_EXPIRED_EVENT, onExpired);
    return () => window.removeEventListener(SESSION_EXPIRED_EVENT, onExpired);
  }, []);

  function handleLogout() {
    setLoggedIn(false);
  }

  if (!loggedIn) {
    return <LoginPage onLoggedIn={() => setLoggedIn(true)} />;
  }
  return <AdminShell onLoggedOut={handleLogout} />;
}
