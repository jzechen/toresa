# toresa web（管理端 SPA）

toresa-shop 管理端前端：React + TypeScript + Vite（ADR-0005），包管理器统一 bun（`bun.lock` 为唯一依赖事实来源，`package.json` 声明 `engines.bun >= 1.4.4`）。

## 开发

```bash
bun install
bun run dev   # http://localhost:5173，直连 API http://localhost:9302（vite 无 proxy，CORS 由 manager 放行）
```

## 构建与门禁

```bash
bun run build          # tsc --noEmit && vite build，产物在 dist/
bun run check:locales  # 校验中英语言包键位一致（ADR-0009）
bun run lint           # eslint（react-hooks 规则等）
# 仓库根：纯 web 改动的逐票/合并前门禁（gofmt + 上述全套）
make check-web
# 仓库根：本地真机冒烟（需先起 manager 与 vite dev；只读，不保存设置）
make smoke-web         # 等价 web/scripts/smoke.py，详见 docs/development.md
```

## 状态管理

- **服务端状态**：TanStack Query（`src/queries/`，`queryClient` 默认 query `retry: false`、`refetchOnWindowFocus: false`、`staleTime: 0`、`refetchOnMount: 'always'`（挂载即后台刷新），mutation `retry: false`；轮询查询由 `refetchInterval` 按任务是否终态自动启停）。查询失败保留上次成功数据用 `keepLastData` 包装；导出打包轮询仍是命令式异步流程，由共享 `useExportJob` 用 mutation 包裹。
- **全局客户端状态**：Zustand（`src/state/`）——`auth`（管理端会话，localStorage 原 key）、`agent`（抽屉开关 + 勾选素材，跨标签页 `storage` 同步）、`preferences`（主题与上次改造参数，保持原有裸格式 localStorage 写入与读写时机）。
- **本地状态**：筛选草稿、分页、页签、表单缓冲、流式气泡等留在组件内；语言仍由 `lib/i18n.ts` 管理。
- **决策记录**：`docs/adr/0014-web-state-layering-tanstack-query-zustand.md`；前端实现陷阱见 `docs/development.md`「代码陷阱备忘」。

## i18n（ADR-0009）

- 用户可见文案一律出自 `src/locales/{zh,en}.json`（单 namespace），代码内不写用户文案。
- 默认中文，header 右上角「中/EN」切换，偏好存 localStorage（key `toresa.lang`）。
- 接口错误直接展示后端按 Accept-Language 返回的 `msg`（后端语言包见 `back/pkg/manager/utils/lang/`），前端不按 errcode 自译。

## 现状（票 #29）

- 登录页：POST `/v1/collector/manager/admin/auth/login`，token + expiresAt 存 localStorage。
- 管理端壳：侧栏（终审 / 密钥设置 / 退出），页面占位，由后续票接入。
- 401 拦截：统一 fetch 封装收到 401 时清除会话并回到登录页。

业务端（采集 / 素材库 / agent）由后续票在同一 SPA 扩展；业务端路由保持匿名。
