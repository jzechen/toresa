# toresa-shop 双端实现规格（MVP）

> 状态：定稿（wayfinder 地图 [#7](https://github.com/jzechen/toresa/issues/7) 全票关闭后合并）。
> 日期：2026-12-11。
> 决议来源：ADR-0005（技术栈）、ADR-0006（鉴权/配置存储）、ADR-0007（模型服务）、
> 票 #10（API 契约差距分析）、票 #12（UI 原型，变体 A）、票 #13（AI agent 设计）。
> 本 spec 只保留契约与验收口径；决策理由见对应 ADR 与票决议评论。

## 1. 范围与定位

- **管理端**：密钥/Provider Profile 配置、终审裁决（登录后使用）。
- **业务端**：采集 → 改造 → assets 查看（全过程）→ 批量导出 → AI agent 对话（匿名可用）。
- 非商用（ADR-0001）；业务端**不含**单文件下载（manager 现有 download 端点保留、不进契约）。
- 采集范围不变：仅 Openverse CC 许可来源。

## 2. 技术栈与工程形态（ADR-0005）

- React + TypeScript + Vite SPA，落 `web/`（新目录，仓库根）。
- **web 先行**；Tauri 2.0 后置套壳（纯 web 部署无需 Rust 工具链，运行时探测，无需分支）。
- 后端沿用 manager（Go/gin）REST，不另起服务；生产部署 manager 静态托管 shop 构建产物或 nginx 同源反代。
- 否决项备忘：Flutter（Dart/web 网格体验弱）、独立后端（单用户阶段不值）。

## 3. 鉴权与安全（ADR-0006）

- **管理端**：单管理员账号密码登录，账号存 MongoDB `settings` 集合 `admin` 文档；
  首启无账号时从 yaml/env 引导初始化，密码 bcrypt。
- JWT：HS256，`Authorization: Bearer`；`expiresAt` 随登录返回。
- **业务端**：暂无鉴权（内网/自用）。升级为账号体系是未来加法。
- 路由分组：`/admin/**`、`/material/review-queue`、`/material/assets/:id/decision` 挂 JWT；
  业务端路由（collections / refinements / sources / trace / assets 浏览与 file / exports / agent）保持匿名。
- `/sina/login` 是旧爬虫域账号，与管理端登录无关，不复用。

## 4. 配置存储：MongoDB settings 集合（ADR-0006）

- 单集合 `settings`，一配置节一文档：`{_id: "generation" | "admin" | "agent" | "openverse", ...}`。
- 覆盖 `config.yaml` 同名字段并**热生效**（写入后通知运行中组件重载）；yaml 退为初始值与兜底。
- apiKey 不回明文：GET 返回掩码（`sk-***last4`）；PUT 传 `""` 表示保留旧值。
- 结构复用 `config.ProviderProfile` / `config.ScreeningConfig` 的 JSON tag 形状，避免两套定义。

## 5. 模型服务（ADR-0007）

| 用途 | 服务/模型 | 接入 |
|---|---|---|
| caption / score | 百炼 `qwen3-vl-plus` | OpenAI 兼容端点直连 |
| generate | 百炼 `z-image-turbo` | **`dashscope-image` Adapter**（ADR-0002 机制，接原生 messages 协议；未实现前 generate 任务报错属预期） |
| agent 主控 | 自建 GLM 兼容端点（baseURL+model+apiKey 可配） | OpenAI 兼容 tools |
| agent 后备 | `qwen-plus`（可配 qwen-flash） | DashScope 兼容端点 |

- agent 主备**请求级自动切换**：主端点失败（连接拒绝/超时/5xx/429）时本轮改走后备重试一次，再失败才报错。
- apiKey 入 `config.local.yaml`（git 隔离），ADR-0006 落地后迁 settings 热生效。
- 待确认（实施票内处理）：z-image-turbo/wan2.7 单价控制台核对；GLM 端点 tools 与 tools+stream 实测。

## 6. UI 结构（票 #12 原型变体 A「经典双栏」）

原型存档：分支 [`prototype/shop-ui`](https://github.com/jzechen/toresa/tree/prototype/shop-ui)
（`web/prototype/shop-ui-prototype.html`，**丢弃用**，仅作视觉参照）。

- **整体**：侧栏分区导航 + 主内容区。
- **管理端**：登录页 → 侧栏（终审 / 密钥设置）。
  - 终审 = 独立队列页：大图 + Caption + 参数对照卡（延续现 `/review` 形态），publish/reject。
  - 密钥/Profile 配置页：generation profiles 列表（编辑 baseURL/model/apiKey/adapter）+ screening 参数。
- **业务端**：侧栏（采集 / 素材库 / agent / 设置）。
  - 采集：创建任务 + 进度轮询。
  - 素材库：源素材列表（选材触发改造）；详情页含全过程 trace（源素材→采集→改造→变体→裁决）。
  - 上架网格（browse assets）：网格 + 筛选/排序；**导出 = 网格勾选 + 底部操作条**。
  - agent = **右抽屉**：会话列表、消息流、确认卡；素材库中勾选素材可带入对话上下文。

## 7. API 契约（最终版）

基线：票 #10 `docs/research/api-gap.md`（分支 `research/api-gap`），经票 #13 修订 agent 节。
前缀 `/v1/collector/manager`；响应统一 `{code, msg, data, module}`。

### 7.1 端点总账

| 组 | 端点 | 鉴权 | 状态 |
|---|---|---|---|
| admin | POST `/admin/auth/login` | 匿名 | 🆕 |
| admin | GET/PUT `/admin/settings/generation` | JWT | 🆕 |
| material | POST/GET `/material/collections`（2 条） | 匿名 | ✅ 复用 |
| material | POST/GET `/material/refinements`（2 条） | 匿名 | ✅ 复用 |
| material | GET `/material/sources` | 匿名 | 🆕 |
| material | GET `/material/sources/:sourceID`、`/variants` | 匿名 | ✅ 复用 |
| material | GET `/material/trace/:sourceID` | 匿名 | 🆕 |
| material | GET `/material/review-queue` | JWT | 🔧 |
| material | POST `/material/assets/:assetID/decision` | JWT | ✅ 复用（迁入 admin 组） |
| material | GET `/material/assets` | 匿名 | 🔧 +排序/搜索 |
| material | GET `/material/assets/:assetID/file` | 匿名 | ✅ 复用（`<img src>` 直引） |
| material | GET `/material/assets/:assetID/download` | 匿名 | ✅ 保留（out of scope，不进契约） |
| material | POST `/material/exports`、GET `/material/exports/:exportID`、`.../file` | 匿名 | 🆕 |
| agent | POST `/agent/chats`、GET `/agent/chats` | 匿名 | 🆕 |
| agent | POST/GET `/agent/chats/:chatID/messages`（POST 为 SSE） | 匿名 | 🆕 |
| agent | POST `/agent/chats/:chatID/confirms`（SSE） | 匿名 | 🆕 |
| legacy | POST `/sina/login` | 匿名 | 保留原域 |
| legacy | GET `/material/review`（HTML） | — | ⛔ shop 上线后下线（§9） |

### 7.2 复用与扩展端点

- **collections / refinements / source 详情 / variants / decision / asset file**：原样复用，
  请求/响应形状见票 #10 §3。改造失败的源素材「重试」= 同参重发 POST `/refinements`，无独立 retry 端点。
- **GET `/material/assets`** 扩展查询参数：
  `offset`、`limit`（≤200）之外新增 `keyword`（prompt/title 模糊）、`mediaType`、
  `license`（多值逗号分隔）、`sortBy=createdAt|score`（默认 createdAt）、`order=asc|desc`（默认 desc）。
  实现落点：`BrowseAssetsReq` +5 个 form 字段，`services/material/review.go` 组合 filter 与动态 sort；
  keyword/license 需补索引。

### 7.3 全新端点（管理端）

```
POST /admin/auth/login
{ "username": "admin", "password": "..." }
→ 200 { code:0, data:{ "token":"<JWT>", "expiresAt":"RFC3339" } }
→ 401 { code:401, msg:"invalid credentials" }

GET /admin/settings/generation
→ 200 { code:0, data:{
    "profiles":[ { "name":"...", "type":"generate", "baseURL":"...",
                   "apiKeyMasked":"sk-***last4", "model":"...", "adapter":"" } ],
    "screening": { "profile":"aesthetic", "aestheticThreshold":5.0, "dedupDistance":8 } } }

PUT /admin/settings/generation        # 请求体同 data；apiKey 传 "" 保留旧值
→ 200 { code:0, data:{ "applied": true } }   # 写 settings 后热重载

GET /material/review-queue?limit=100
→ 200 { code:0, data:{ "total": int32, "items": ReviewItemRsp[] } }
```

可选同构端点 `settings/openverse`（同机制，优先级低于 generation，非本 MVP 必须）。

### 7.4 全新端点（业务端）

```
GET /material/sources?taskID=&status=collected|refining|pending_review
    &keyword=&mediaType=&offset=0&limit=50&order=desc
→ 200 { code:0, data:{ total, sources: SourceMaterialRsp[] } }
# 列表版 DTO 裁剪长文本字段，加 thumbnailURL（指向 file 端点）

GET /material/trace/:sourceID
→ 200 { code:0, data:{
    "source": SourceMaterialRsp,
    "collect": CollectTaskRsp | null,     # 由 source.task_id 反查
    "refinements": RefinementRsp[],       # 涉及该 source 的改造任务
    "assets": AssetRsp[] } }              # 全部变体（含 rejected；不含 phash）

POST /material/exports
{ "assetIDs": ["..."] }                   # 定稿上限：单包 ≤500 条 且 ≤1 GiB
→ 200 { code:0, data:{ "exportID":"..." } }        # 异步打包（文件在 MinIO，同步会撞 60s 超时）
GET /material/exports/:exportID
→ 200 { code:0, data:{ "status":"pending|packing|ready|failed",
                       "downloadURL":"/material/exports/<id>/file" } }
GET /material/exports/:exportID/file
→ zip 流（素材文件 + metadata.json：署名 / license / 生成参数）
```

### 7.5 agent 端点（票 #13 定稿，取代 api-gap §5.5）

```
POST /agent/chats
→ 200 { code:0, data:{ chatID } }

GET /agent/chats?offset=&limit=
→ 200 { code:0, data:{ total, chats:[{chatID, summary, updatedAt}] } }

POST /agent/chats/:chatID/messages
{ "content": "...",
  "selection": { "sources":[{"id","title","prompt"}],
                 "assets":[{"id","title","prompt"}] } }   # selection 可省
→ SSE 流：
  event: delta           data:{ "text": "..." }              # 增量文本，可能一次性整轮
  event: pending_confirm data:{ "confirmID", "tool", "args", "summary" }
  event: done            data:{ "actions":[...], "messageID" }
  event: error           data:{ "code", "msg" }

POST /agent/chats/:chatID/confirms
{ "confirmID": "...", "action": "confirm" | "cancel" }
→ SSE 流（同上）：确认→执行写工具→结果回灌→续跑收尾说明

GET /agent/chats/:chatID/messages
→ 200 { code:0, data:{ messages:[{role, content, createdAt}] } }
```

### 7.6 横切

- **CORS**：开发期允许 `http://localhost:5173`（vite dev），`Access-Control-Allow-Headers: Authorization, Content-Type`，
  预检 OPTIONS 204。生产同源托管，仅 `server.corsOrigins` 非空时启用。落点 `middleware/filter.go`（现空 TODO）。
- **错误码**：ErrorHandler 补 `401`（未登录/过期）、`403`；RateLimiter 限流返回 429 JSON（现为无响应体 Abort）。

## 8. agent 设计（票 #13 决议）

- **工具集 5 个**（管理端能力——终审/settings/review-queue——不进工具集，ADR-0001 边界）：

| 工具 | 映射端点 | 类型 |
|---|---|---|
| `create_collect_task` | POST /material/collections | 写 |
| `trigger_refinement` | POST /material/refinements | 写 |
| `list_sources` | GET /material/sources | 读 |
| `browse_assets` | GET /material/assets | 读 |
| `get_material_detail` | GET /sources/:id + /variants 聚合 | 读 |

- **确认卡**：写工具一律确认、读工具直接执行。agent 触发写工具时不执行，返回 `pending_confirm`
  帧；用户确认后 POST `/confirms`，后端执行并把工具结果回灌 loop 续跑。`confirmID` 有效期 **10 分钟**；
  拒绝走同一端点 `action:"cancel"`。
- **护栏（单轮）**：tool-call 循环 ≤ **8 轮**（超限强制收尾并告知）；单轮 ≤ 1 个采集任务 + 1 批改造，
  改造批 `sourceIDs` ≤ **20**。
- **会话存储**：Mongo `agent_chats`，单会话单文档内嵌消息 `{chatID, messages[], createdAt, updatedAt}`；
  发送模型上下文取最近 **100 条**滚动窗口，库内保留全量。业务端匿名，会话不挂身份。
- **流式**：契约定 SSE；实施前真实 API 实测 tools+stream（DashScope 文档自相矛盾、GLM 端点未验证）。
  不通则后端降级为整轮完成后单个 `delta` 帧——前端两种都兼容（用 fetch 流式读取解析 SSE，
  **不能用 EventSource**，因为 messages/confirms 是 POST）。
- **勾选素材**：`selection` 序列化为临时 system 消息注入本轮请求，**不持久化**；细节由 agent 调
  `get_material_detail` 自取。
- **系统提示词硬边界**（中文）：① 只能通过工具感知状态，不编造进度/内容；② 超出工具能力
  （管理端配置、终审、单文件下载）明确拒答不变通；③ 触发写操作前先复述参数。
- **配置**：`settings/agent` 节——主/备端点与模型名、apiKey（掩码）、轮次上限、触发上限；
  管理端配置页覆盖，yaml 为初始兜底。

## 9. `/review` HTML 审核页下线

1. 过渡期保留（shop 未上线前是唯一终审入口）。
2. shop 终审页验收后下线：删 `reviewPage` 路由与模板、`reviewTemplateFS`、`SetHTMLTemplate`；
   service 层 `ListReviewQueue` 与渲染本就解耦，不动。
3. `POST /assets/:id/decision` 与 `GET /assets/:id/file` 与 HTML 页解耦，继续服役。

## 10. 实施票拆分

顺序即依赖（ → 表示 blocked by）：

| # | 票 | 依赖 |
|---|---|---|
| 1 | CORS 中间件与 401/403/429 错误码 | — |
| 2 | admin 账号初始化、login 与 JWT 中间件 | 1 |
| 3 | settings 集合热生效 + generation settings + review-queue 端点 | 1, 2 |
| 4 | `dashscope-image` Adapter（z-image-turbo 生图） | — |
| 5 | sources 列表 + assets 排序搜索 + trace 聚合 | 1 |
| 6 | 批量导出（异步 zip + metadata） | 1 |
| 7 | agent 会话骨架（agent_chats、messages 端点、SSE、主备 loop） | 3（settings/agent） |
| 8 | agent 工具集、确认卡与护栏 | 5, 7 |
| 9 | web 脚手架 + 管理端 UI（登录/密钥配置/终审页） | 2, 3 |
| 10 | 业务端 UI（采集/素材库/详情/导出） | 5, 6 |
| 11 | agent 前端（右抽屉、SSE、确认卡） | 7, 8 |

9/10/11 之间无依赖，可并行；每票验收后打 `ready-for-agent` 即可开工。
