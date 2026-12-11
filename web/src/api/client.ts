/**
 * manager REST 统一客户端。
 *
 * 响应壳：成功 { code:0, msg:"Success", data, module }；
 * 失败为非 2xx + { code:<errcode>, msg, module }（middleware/errorHandler）。
 * 开发期跨域：manager CORS 放行 http://localhost:5173（config.yaml server.corsOrigins）；
 * 生产同源由 manager 托管（spec §7.6），此时 VITE_API_BASE 留空走相对路径。
 *
 * 管理端会话（ADR-0006）：登录后自动附带 `Authorization: Bearer <token>`；
 * 收到 401（未登录/会话过期）自动清除会话并广播事件，由 App 切回登录页。
 */
const API_BASE: string = import.meta.env.VITE_API_BASE ?? 'http://localhost:9302'

/** manager 根路径（管理端 auth/settings 端点挂其下） */
export const MANAGER_BASE = `${API_BASE}/v1/collector/manager`

export const MATERIAL_BASE = `${MANAGER_BASE}/material`

export class ApiError extends Error {
  readonly code: number
  readonly status: number

  constructor(code: number, msg: string, status: number) {
    super(msg)
    this.name = 'ApiError'
    this.code = code
    this.status = status
  }
}

interface Envelope<T> {
  code: number
  msg: string
  data?: T
}

/** 会话被 401 清除时广播，供 App 切回登录页。 */
export const SESSION_EXPIRED_EVENT = 'toresa:session-expired'

export async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const headers = new Headers(init?.headers)
  const token = getToken()
  if (token) {
    headers.set('Authorization', `Bearer ${token}`)
  }

  const resp = await fetch(path, { ...init, headers })
  if (resp.status === 401) {
    // 未登录/会话过期：清会话并广播（登录端点自身的 401 由调用方以 ApiError 呈现）
    clearSession()
    window.dispatchEvent(new Event(SESSION_EXPIRED_EVENT))
    throw new ApiError(401, '未登录或会话已过期', 401)
  }

  let body: Envelope<T> | null = null
  try {
    body = (await resp.json()) as Envelope<T>
  } catch {
    // 非 JSON 响应体（如网关错误页），落入下方统一报错
  }
  if (!resp.ok || !body || body.code !== 0) {
    throw new ApiError(body?.code ?? resp.status, body?.msg ?? `请求失败（HTTP ${resp.status}）`, resp.status)
  }
  return body.data as T
}

export function postJSON<T>(path: string, payload: unknown): Promise<T> {
  return request<T>(path, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  })
}

export function putJSON<T>(path: string, payload: unknown): Promise<T> {
  return request<T>(path, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  })
}

export function getJSON<T>(path: string): Promise<T> {
  return request<T>(path, { method: 'GET' })
}

/* ---- 管理端会话存取（localStorage，ADR-0006）---- */

const TOKEN_KEY = 'toresa.admin.token'
const EXPIRES_AT_KEY = 'toresa.admin.expiresAt'

export function saveSession(token: string, expiresAt: string): void {
  localStorage.setItem(TOKEN_KEY, token)
  localStorage.setItem(EXPIRES_AT_KEY, expiresAt)
}

export function clearSession(): void {
  localStorage.removeItem(TOKEN_KEY)
  localStorage.removeItem(EXPIRES_AT_KEY)
}

export function getToken(): string | null {
  return localStorage.getItem(TOKEN_KEY)
}

/** 会话是否已过期（前端粗判，后端 401 仍是最终裁决）。 */
export function sessionExpired(): boolean {
  const expiresAt = localStorage.getItem(EXPIRES_AT_KEY)
  if (!expiresAt) return true
  const t = Date.parse(expiresAt)
  return Number.isNaN(t) || t <= Date.now()
}
