#!/usr/bin/env python3
"""前端本地冒烟脚本（Playwright Python，headless）。

前置条件：本地已起 manager（9302）与 vite dev（5173）：
    make dev
    cd web && bun run dev

用法（仓库根）：
    make smoke-web
    PYTHON=/path/to/python3 make smoke-web

环境变量：
    TORESA_WEB_URL        前端地址，默认 http://localhost:5173
    TORESA_ADMIN_USER     管理端账号（缺省从 back/cmd/manager/config.local.yaml 读取）
    TORESA_ADMIN_PASSWORD 管理端密码（同上）
    无账号配置时跳过管理区（/admin/*）只读检查。

覆盖：素材库（勾选/翻页清选/重查）、采集（空关键词校验）、已上架、全局流程日志、
溯源详情与页签、Agent 抽屉会话列表（只读）、登录→终审、设置与 API 目录（只读）。
约束：只做只读与页面交互，不保存设置（尤其不要 PUT agent settings，会覆盖密钥）、
不发送 agent 消息、不发起导出。
"""
import os
import re
import sys
import time
from pathlib import Path

from playwright.sync_api import sync_playwright

REPO_ROOT = Path(__file__).resolve().parents[2]
LOCAL_CONFIG = REPO_ROOT / "back" / "cmd" / "manager" / "config.local.yaml"


def read_admin_credentials() -> tuple[str, str] | None:
    user = os.environ.get("TORESA_ADMIN_USER")
    password = os.environ.get("TORESA_ADMIN_PASSWORD")
    if user and password:
        return user, password
    try:
        text = LOCAL_CONFIG.read_text(encoding="utf-8")
    except OSError:
        return None
    m = re.search(r"^admin:\s*$([\s\S]*?)(?=^\S)", text, re.M)
    section = m.group(1) if m else ""
    u = re.search(r'^\s*username:\s*"([^"]+)"', section, re.M)
    p = re.search(r'^\s*password:\s*"([^"]+)"', section, re.M)
    if u and p:
        return u.group(1), p.group(1)
    return None


def main() -> int:
    web_url = os.environ.get("TORESA_WEB_URL", "http://localhost:5173").rstrip("/")
    errors: list[str] = []
    http5xx: list[str] = []

    with sync_playwright() as pw:
        browser = pw.chromium.launch(headless=True)
        context = browser.new_context()
        page = context.new_page()
        page.on(
            "console",
            lambda m: errors.append(f"console.{m.type}: {m.text}") if m.type == "error" else None,
        )
        page.on("pageerror", lambda e: errors.append(f"pageerror: {e}"))
        page.on(
            "response",
            lambda r: http5xx.append(f"{r.status} {r.url}") if r.status >= 500 else None,
        )

        def visit(path: str, selector: str) -> None:
            page.goto(f"{web_url}{path}", wait_until="networkidle")
            page.wait_for_selector(selector, timeout=15000, state="attached")
            print("OK", path)

        def check_condition(ok: bool, message: str) -> None:
            if not ok:
                errors.append(message)

        try:
            visit("/", '[data-testid="source-table"]')
            rows = page.locator('[data-testid="source-table"] tbody tr')
            if rows.count() > 0 and "暂无" not in rows.first.inner_text():
                first_checkbox = rows.first.locator('input[type="checkbox"]')
                if first_checkbox.count():
                    first_checkbox.check()
                    selected_text = page.locator('[data-testid="selected-count"]').inner_text()
                    check_condition("1" in selected_text, f"素材库勾选计数异常: {selected_text}")
                next_btn = page.get_by_role("button", name="下一页")
                if next_btn.count() and next_btn.is_enabled():
                    next_btn.click()
                    page.wait_for_load_state("networkidle")
                    time.sleep(0.3)
                    selected_text = page.locator('[data-testid="selected-count"]').inner_text()
                    check_condition("0" in selected_text, f"素材库翻页后勾选未清空: {selected_text}")
                query_btn = page.get_by_role("button", name="查询")
                if query_btn.count():
                    query_btn.click()
                    page.wait_for_load_state("networkidle")
            print("OK library interactions")

            visit("/collect", "form")
            submit_btn = page.locator('button[type="submit"]')
            submit_btn.click()
            check_condition(page.locator('[role="alert"]').count() > 0, "采集页空关键词未展示校验提示")
            print("OK collect validation")

            visit("/lib/published", '[data-testid="published-grid"]')
            visit("/lib/events", '[data-testid="events-title"]')
            visit("/lib/trace", "text=溯源")

            # Agent 抽屉：只读会话列表，不发消息
            page.goto(f"{web_url}/", wait_until="networkidle")
            page.get_by_role("button", name="打开 AI 助手").click()
            page.wait_for_selector("aside", timeout=10000, state="attached")
            time.sleep(0.5)
            print("OK agent drawer")

            # 溯源详情：从素材库第一行进入，切换各页签
            page.goto(f"{web_url}/", wait_until="networkidle")
            page.wait_for_selector('[data-testid="source-table"] tbody tr', state="attached")
            rows = page.locator('[data-testid="source-table"] tbody tr')
            if rows.count() > 0 and "暂无" not in rows.first.inner_text():
                rows.first.locator("td").nth(2).locator("div").first.click()
                page.wait_for_load_state("networkidle")
                if "/lib/trace/" in page.url:
                    page.wait_for_selector(
                        '[data-testid="trace-timeline"], [data-testid="trace-source"]',
                        timeout=10000,
                        state="attached",
                    )
                    for tab in ("source", "caption", "variants", "log", "overview"):
                        loc = page.locator(f'[data-testid="trace-tab-{tab}"]')
                        if loc.count():
                            loc.click()
                            time.sleep(0.3)
                    print("OK trace detail tabs")

            # 管理区只读检查（登录后访问页面，不做任何保存操作）
            creds = read_admin_credentials()
            if creds:
                user, password = creds
                page.goto(f"{web_url}/login", wait_until="networkidle")
                page.fill("#login-username", user)
                page.fill("#login-password", password)
                page.click('button[type="submit"]')
                page.wait_for_url("**/admin/review", timeout=15000)
                page.wait_for_load_state("networkidle")
                print("OK login -> review")
                visit("/admin/settings", "text=密钥设置")
                visit("/admin/api", "h1")
            else:
                print("SKIP admin checks（未提供管理员凭据）")
        except Exception as exc:  # noqa: BLE001 - 冒烟脚本汇总失败原因
            errors.append(f"smoke failure: {exc}")
        finally:
            browser.close()

    print("--- console/page errors ---")
    for err in errors:
        print(err)
    print("--- 5xx responses ---")
    for item in http5xx:
        print(item)
    print(f"errors: {len(errors)}, 5xx: {len(http5xx)}")
    return 1 if errors or http5xx else 0


if __name__ == "__main__":
    sys.exit(main())
