/**
 * 管理端壳（票 #12 变体 A「经典双栏」的管理端部分）：
 * 侧栏（终审 / 密钥设置 / 退出）+ 主内容区。
 * 终审页已接入 review-queue（票 #31）；密钥设置由后续票接入。
 */
import { useState } from "react";
import ReviewQueuePage from "./admin/ReviewQueuePage";

type AdminPage = "review" | "settings";

interface AdminShellProps {
  onLoggedOut: () => void;
}

export function AdminShell({ onLoggedOut }: AdminShellProps) {
  const [page, setPage] = useState<AdminPage>("review");

  function handleLogout() {
    onLoggedOut();
  }

  return (
    <div className="admin-shell">
      <aside className="admin-sidebar">
        <div className="admin-brand">Toresa 管理端</div>
        <nav>
          <button
            className={page === "review" ? "nav-item active" : "nav-item"}
            onClick={() => setPage("review")}
          >
            终审
          </button>
          <button
            className={page === "settings" ? "nav-item active" : "nav-item"}
            onClick={() => setPage("settings")}
          >
            密钥设置
          </button>
        </nav>
        <button className="nav-item logout" onClick={handleLogout}>
          退出登录
        </button>
      </aside>
      <main className="admin-main">
        {page === "review" ? <ReviewQueuePage /> : <SettingsPagePlaceholder />}
      </main>
    </div>
  );
}

/** 密钥设置占位：接入 GET/PUT /admin/settings/generation（后续票）。 */
function SettingsPagePlaceholder() {
  return (
    <section className="admin-page">
      <h2>密钥设置</h2>
      <p className="placeholder">待接入：generation profiles 列表与 screening 参数（Mongo settings，热生效）。</p>
    </section>
  );
}
