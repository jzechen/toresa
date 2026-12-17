/**
 * 管理端会话状态（ADR-0006）：token 与过期时间持久化在 localStorage
 * （固定 key，保持与原实现兼容），作为登录态的唯一事实源。
 * 任意 API 401 时由 api/client 调 logout() 清会话；App / AppShell 直接订阅。
 */
import { create } from 'zustand'

const TOKEN_KEY = 'toresa.admin.token'
const EXPIRES_AT_KEY = 'toresa.admin.expiresAt'

function readToken(): string | null {
  try {
    return localStorage.getItem(TOKEN_KEY)
  } catch {
    return null
  }
}

function readExpiresAt(): string | null {
  try {
    return localStorage.getItem(EXPIRES_AT_KEY)
  } catch {
    return null
  }
}

/** 会话是否已过期（前端粗判，后端 401 仍是最终裁决）。 */
export function sessionExpiredAt(expiresAt: string | null): boolean {
  if (!expiresAt) return true
  const t = Date.parse(expiresAt)
  return Number.isNaN(t) || t <= Date.now()
}

interface AuthState {
  token: string | null
  expiresAt: string | null
  login: (token: string, expiresAt: string) => void
  logout: () => void
}

export const useAuthStore = create<AuthState>((set) => ({
  token: readToken(),
  expiresAt: readExpiresAt(),
  login: (token, expiresAt) => {
    try {
      localStorage.setItem(TOKEN_KEY, token)
      localStorage.setItem(EXPIRES_AT_KEY, expiresAt)
    } catch {
      // localStorage 不可用时仅当前会话有效
    }
    set({ token, expiresAt })
  },
  logout: () => {
    try {
      localStorage.removeItem(TOKEN_KEY)
      localStorage.removeItem(EXPIRES_AT_KEY)
    } catch {
      // 忽略存储清理失败
    }
    set({ token: null, expiresAt: null })
  },
}))

/** 登录态选择器：有 token 且未过期。 */
export function selectLoggedIn(state: AuthState): boolean {
  return state.token !== null && !sessionExpiredAt(state.expiresAt)
}
