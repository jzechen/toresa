# 前端状态分层：服务端状态 TanStack Query + 全局客户端状态 Zustand

日期：2026-12-17。背景：前端此前无状态管理库，跨组件共享靠 `window` 自定义事件 + `localStorage` 传递（抽屉开关、勾选素材、登录态）；四个页面各自手写 `useEffect + setInterval` 轮询；`SourceTracePage.tsx` 达 1541 行 / 29 个 `useState`，`LibraryPage.tsx` 806 行 / 27 个 `useState`；导出「创建→轮询打包→下载」在素材库/已上架/溯源三处复制。经 grilling 会话 Q1–Q12 定稿（tickets #125–#134，PR #135），记录如下。

## 决定

### 1. 服务端状态：TanStack Query

- 全部 REST 查询/写操作经 `web/src/queries/` 按领域封装的 hooks（`library` / `collect` / `assets` / `review` / `settings` / `agent`）；`web/src/api/` 保持纯 fetch/DTO 不变。
- `queryClient` 默认：query `retry: false`、`refetchOnWindowFocus: false`、`staleTime: 0`、`refetchOnMount: 'always'`；mutation `retry: false`。与改造前的行为对齐：失败立即呈现错误与重试入口，窗口聚焦不额外重拉；命中缓存时允许先展示旧数据再后台刷新（stale-while-revalidate）。
- 轮询：由 `refetchInterval` 回调读取查询数据判断是否仍有非终态任务（采集任务、改造任务、溯源流程日志），全部终态即停；溯源日志轮询的终态判断依赖上游 trace 查询，因此 trace 在任务进行中同样定时刷新。
- 写操作后显式失效相关查询：触发改造/上传音频 → 源素材列表 + 改造任务列表；创建采集任务 → 采集任务列表；新建会话 → 会话列表；裁决 → 终审队列；保存设置 → 重新拉取并以服务端结果更新缓存与表单。
- 查询失败保留上次成功数据：`placeholderData` / `keepPreviousData` 只在 `pending` 生效，新 key 失败会丢失旧数据，统一用 `web/src/queries/keepLastData.ts` 包装，错误仍由 `query.error` 呈现。
- 导出「创建→轮询打包→下载 zip」保持命令式异步流程，由共享 `useExportJob` 用 mutation 包裹并保留各页面进度文案与下载副作用，不强塞进 Query。
- Agent SSE 流式回复不进 Query：气泡、停止生成、确认卡为组件本地状态；会话列表与历史消息仍走 Query。

### 2. 全局客户端状态：Zustand

- `state/auth.ts`：管理端 token/过期时间为登录态唯一事实源；`api/client.ts` 经 `getState()` 读取 token，401 调用 `logout()`；移除 `SESSION_EXPIRED_EVENT` 与 `loggedIn` props 透传。
- `state/agent.ts`：抽屉开关/首次挂载与勾选素材合并原 `agentDrawer` / `agentSelection` 两套自定义事件；保留 `toresa.agentSelection` key 与裸 JSON 格式、跨标签页 `storage` 同步。
- `state/preferences.ts`：主题（`toresa-theme` 裸字符串，保留系统偏好监听与 `.dark` 类）与上次改造参数（`toresa.refineParams` 裸 JSON，仅在触发改造成功后写入，页面挂载重读、卸载丢弃未保存草稿）。
- 语言偏好仍由 `lib/i18n.ts` / i18next 管理，不迁入 Zustand，避免启动初始化顺序问题。

### 3. 组件本地状态与路由

- 筛选输入草稿、分页 offset、页签、弹窗开关、表单缓冲、流式气泡留在组件内；本次不做 URL search params 同步（作为后续独立需求）。

### 4. 模块布局与拆分

- `web/src/queries/`（查询 hooks、keys、client、keepLastData）、`web/src/state/`（三个 store）、`web/src/hooks/useExportJob.ts`、`web/src/lib/errors.ts`（统一错误消息推导）。
- 溯源页拆分到 `web/src/pages/library/trace/`（数据 hook + 时间线/页签/导出条/流程日志等子组件）；素材库页拆出筛选卡、上传卡、改造面板、源素材表格同级文件。

## 考虑过的备选

- **只用 Zustand 管全部（含请求状态）**：需要手写缓存/失效/轮询去重，正是本次想消除的重复逻辑；不选。
- **Redux Toolkit + RTK Query / Jotai**：RTK 模板与样板更重，Jotai 对请求缓存/轮询无内建支持；团队偏好轻量无 Provider 嵌套的 Zustand 配 TanStack Query。
- **保持手写 `useEffect` 拉取 + 自定义事件**：跨路由隐式耦合、轮询重复、错误/失效无统一语义；不选。

## Consequences

- 新增依赖 `@tanstack/react-query`、`zustand`（`bun.lock` 已更新）。
- 缓存带来轻微体验变化：返回页面或切换查询 key 时可能先显示旧数据再后台刷新；失败时保留上次成功数据并展示错误。
- 轮询/失效语义分散在 query hooks 中，新增写接口需同步维护失效映射；`web/README.md` 状态管理节与 `docs/development.md` 代码陷阱备忘给出约束。
- 按 spec 决定不引入前端测试框架；验证依赖 `make test-web`（locales/eslint/tsc/build）与仓库内只读冒烟脚本 `web/scripts/smoke.py`（`make smoke-web`）。纯 `web/` 改动的合并前门禁为 `make check-web`。
- 明确不在范围：URL 承载筛选/分页/页签、跨标签页会话同步、前端单测框架、后端与 OpenAPI 改动。
