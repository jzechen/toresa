/** 管理端登录 API（ADR-0006）：POST /admin/auth/login */
import { MANAGER_BASE, postJSON } from './client'

export interface LoginRsp {
  /** HS256 JWT，后续请求以 `Authorization: Bearer` 携带 */
  token: string
  /** 过期时间（RFC3339） */
  expiresAt: string
}

export function adminLogin(username: string, password: string): Promise<LoginRsp> {
  return postJSON<LoginRsp>(`${MANAGER_BASE}/admin/auth/login`, { username, password })
}
