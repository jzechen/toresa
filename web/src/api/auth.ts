/** 管理端登录 API（ADR-0006）：POST /admin/auth/login */
import { apiFetch } from "./client";

export interface LoginRsp {
  token: string;
  expiresAt: string; // RFC3339
}

export function adminLogin(username: string, password: string): Promise<LoginRsp> {
  return apiFetch<LoginRsp>("/admin/auth/login", {
    method: "POST",
    body: { username, password },
  });
}
