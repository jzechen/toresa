/**
 * 统一 fetch 封装：
 * - 自动附带 `Authorization: Bearer <token>`（登录后）
 * - 统一解析后端响应壳 { code, msg, data }
 * - 401（未登录/会话过期）自动清除会话并跳回登录页
 */

const API_BASE = "/v1/collector/manager";

export class ApiError extends Error {
  code: number;
  status: number;

  constructor(code: number, msg: string, status: number) {
    super(msg);
    this.code = code;
    this.status = status;
  }
}

/** 会话被 401 清除时广播，供 App 切回登录页。 */
export const SESSION_EXPIRED_EVENT = "toresa:session-expired";

export interface Envelope<T> {
  code: number;
  msg: string;
  data: T;
}

export async function apiFetch<T>(
  path: string,
  options: { method?: string; body?: unknown } = {},
): Promise<T> {
  const headers: Record<string, string> = {
    "Content-Type": "application/json",
  };
  const token = getToken();
  if (token) {
    headers["Authorization"] = `Bearer ${token}`;
  }

  const rsp = await fetch(`${API_BASE}${path}`, {
    method: options.method ?? "GET",
    headers,
    body: options.body === undefined ? undefined : JSON.stringify(options.body),
  });

  if (rsp.status === 401) {
    clearSession();
    window.dispatchEvent(new Event(SESSION_EXPIRED_EVENT));
    throw new ApiError(401, "未登录或会话已过期", 401);
  }
  if (!rsp.ok) {
    // 非 401 的错误：尝试取统一响应壳的 msg，退化为状态码
    let msg = `请求失败（HTTP ${rsp.status}）`;
    try {
      const envelope = (await rsp.json()) as Envelope<unknown>;
      if (envelope?.msg) msg = envelope.msg;
    } catch {
      // 保留默认消息
    }
    throw new ApiError(rsp.status, msg, rsp.status);
  }

  const envelope = (await rsp.json()) as Envelope<T>;
  if (envelope.code !== 0) {
    throw new ApiError(envelope.code, envelope.msg, rsp.status);
  }
  return envelope.data;
}

/* ---- 会话存取（localStorage）---- */

const TOKEN_KEY = "toresa.admin.token";
const EXPIRES_AT_KEY = "toresa.admin.expiresAt";

export function saveSession(token: string, expiresAt: string): void {
  localStorage.setItem(TOKEN_KEY, token);
  localStorage.setItem(EXPIRES_AT_KEY, expiresAt);
}

export function clearSession(): void {
  localStorage.removeItem(TOKEN_KEY);
  localStorage.removeItem(EXPIRES_AT_KEY);
}

export function getToken(): string | null {
  return localStorage.getItem(TOKEN_KEY);
}

/** 会话是否已过期（前端粗判，后端 401 仍是最终裁决）。 */
export function sessionExpired(): boolean {
  const expiresAt = localStorage.getItem(EXPIRES_AT_KEY);
  if (!expiresAt) return true;
  const t = Date.parse(expiresAt);
  return Number.isNaN(t) || t <= Date.now();
}
