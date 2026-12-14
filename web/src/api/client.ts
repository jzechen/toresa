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
 *
 * 纯前端产生的错误文案走 i18n（error.*）；后端下发的 msg 原样透传（ADR-0009）。
 */
import i18n from '@/lib/i18n'
// VITE_API_BASE 未设置时：dev 兜底 localhost（vite 无 proxy，直连 manager）；
// 生产构建兜底空串（相对路径），保住「留空走同源相对路径」的契约——
// 若兜底 localhost 会把生产同源构建指向浏览器本机。
const API_BASE: string = import.meta.env.VITE_API_BASE ?? (import.meta.env.DEV ? 'http://localhost:9302' : '')

/** manager 根路径（管理端 auth/settings 端点挂其下） */
export const MANAGER_BASE = `${API_BASE}/v1/collector/manager`

export const MATERIAL_BASE = `${MANAGER_BASE}/material`

/** 把后端下发的相对 API 路径（如 downloadURL，形如 /v1/...）解析为可直连的
 * 绝对地址：与 assetFileURL 的既有做法一致（同前缀拼 API_BASE）。
 * dev 下 vite 无 proxy，相对 href 会解析到 5173 源导致 404，且跨域时
 * <a download> 的下载语义失效；生产同源时 API_BASE 为空串，保持相对路径。 */
export function resolveAPIURL(path: string): string {
  if (/^https?:\/\//i.test(path)) return path
  return `${API_BASE}${path}`
}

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
  // 后端按 Accept-Language 翻译接口文案（ADR-0009）：随当前 UI 语言透传
  headers.set('Accept-Language', i18n.language)

  const resp = await fetch(path, { ...init, headers })
  if (resp.status === 401) {
    // 未登录/会话过期：清会话并广播（登录端点自身的 401 由调用方以 ApiError 呈现）
    clearSession()
    window.dispatchEvent(new Event(SESSION_EXPIRED_EVENT))
    throw new ApiError(401, i18n.t('error.unauthorized'), 401)
  }

  let body: Envelope<T> | null = null
  try {
    body = (await resp.json()) as Envelope<T>
  } catch {
    // 非 JSON 响应体（如网关错误页），落入下方统一报错
  }
  if (!resp.ok || !body || body.code !== 0) {
    throw new ApiError(
      body?.code ?? resp.status,
      body?.msg ?? i18n.t('error.requestFailed', { status: resp.status }),
      resp.status,
    )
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
