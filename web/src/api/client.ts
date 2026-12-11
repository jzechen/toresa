/**
 * manager REST 统一客户端。
 *
 * 响应壳：成功 { code:0, msg:"Success", data, module }；
 * 失败为非 2xx + { code:<errcode>, msg, module }（middleware/errorHandler）。
 * 开发期跨域：manager CORS 放行 http://localhost:5173（config.yaml server.corsOrigins）；
 * 生产同源由 manager 托管（spec §7.6），此时 VITE_API_BASE 留空走相对路径。
 */
const API_BASE: string = import.meta.env.VITE_API_BASE ?? 'http://localhost:9302'

export const MATERIAL_BASE = `${API_BASE}/v1/collector/manager/material`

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

export async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const resp = await fetch(path, init)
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

export function getJSON<T>(path: string): Promise<T> {
  return request<T>(path, { method: 'GET' })
}
