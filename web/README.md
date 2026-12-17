# toresa web（管理端 SPA）

toresa-shop 管理端前端：React + TypeScript + Vite（ADR-0005），包管理器统一 bun（`bun.lock` 为唯一依赖事实来源，`package.json` 声明 `engines.bun >= 1.4.4`）。

## 开发

```bash
bun install
bun run dev   # http://localhost:5173，API 经 vite 代理到 http://localhost:9302
```

## 构建

```bash
bun run build          # tsc --noEmit && vite build，产物在 dist/
bun run check:locales  # 校验中英语言包键位一致（ADR-0009）
```

## 状态管理

- **服务端状态**：TanStack Query（`src/queries/`，`queryClient` 默认 query `retry: false`、`refetchOnWindowFocus: false`、`staleTime: 0`、`refetchOnMount: 'always'`（挂载即后台刷新），mutation `retry: false`；轮询查询由 `refetchInterval` 按任务是否终态自动启停）。
- **全局客户端状态**：Zustand（`src/state/`）——`auth`（管理端会话，localStorage 原 key）、`agent`（抽屉开关 + 勾选素材，跨标签页 `storage` 同步）、`preferences`（主题与上次改造参数，保持原有裸格式 localStorage 写入）。
- **本地状态**：筛选草稿、分页、页签、表单缓冲、流式气泡等留在组件内；语言仍由 `lib/i18n.ts` 管理。

## i18n（ADR-0009）

- 用户可见文案一律出自 `src/locales/{zh,en}.json`（单 namespace），代码内不写用户文案。
- 默认中文，header 右上角「中/EN」切换，偏好存 localStorage（key `toresa.lang`）。
- 接口错误直接展示后端按 Accept-Language 返回的 `msg`（后端语言包见 `back/pkg/manager/utils/lang/`），前端不按 errcode 自译。

## 现状（票 #29）

- 登录页：POST `/v1/collector/manager/admin/auth/login`，token + expiresAt 存 localStorage。
- 管理端壳：侧栏（终审 / 密钥设置 / 退出），页面占位，由后续票接入。
- 401 拦截：统一 fetch 封装收到 401 时清除会话并回到登录页。

业务端（采集 / 素材库 / agent）由后续票在同一 SPA 扩展；业务端路由保持匿名。
