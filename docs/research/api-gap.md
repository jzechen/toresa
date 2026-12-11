# manager API 与双端需求的契约差距分析

> 票 #10（wayfinder research，地图 #7）。分析基线：`origin/main` @ 4847c0d。
> 结论先行：**现有 12 条路由中 4 条可原样复用、5 条需扩展、3 条随审核页下线**；
> 双端还需 **9 个全新端点**（管理端 3、业务端 4、横切 2 类中间件）。

## 1. 现状盘点

现有路由（`pkg/manager/server/engine/gin/router.go`，全部挂在
`/v1/collector/manager` 前缀下）：

| # | 方法 | 路径 | 功能 | 处理 |
|---|------|------|------|------|
| 1 | POST | `/sina/login` | 新浪爬虫账号登录（旧域，与双端无关） | `login` |
| 2 | POST | `/material/collections` | 创建采集任务 | `createCollectTask` |
| 3 | GET | `/material/collections/:taskID` | 采集任务进度 | `getCollectTask` |
| 4 | POST | `/material/refinements` | 触发改造（Caption → 再生成） | `triggerRefinement` |
| 5 | GET | `/material/refinements/:taskID` | 改造任务进度 | `getRefinement` |
| 6 | GET | `/material/sources/:sourceID` | 单条源素材详情 | `getSourceMaterial` |
| 7 | GET | `/material/sources/:sourceID/variants` | 某源素材的全部变体 | `listVariants` |
| 8 | GET | `/material/review` | 审核页（Go template HTML，内网无登录） | `reviewPage` |
| 9 | POST | `/material/assets/:assetID/decision` | 终审裁决 publish/reject | `decideAsset` |
| 10 | GET | `/material/assets` | 已上架素材浏览 | `browseAssets` |
| 11 | GET | `/material/assets/:assetID/file` | 素材文件本体（预览） | `getAssetFile` |
| 12 | GET | `/material/assets/:assetID/download` | 单文件下载（含署名响应头） | `downloadAsset` |

中间件（`middleware/middleware.go`）：`Recovery → RateLimiter → ErrorHandler`。
**无 CORS、无鉴权、无路由级分组过滤**——所有端点当前匿名可达。

响应封装（`response/response.go`）：`{code, msg, data, module}`，
错误经 `ctx.Error + ErrorHandler` 映射 errcode（400/404/409/500）。

数据模型（`pkg/manager/mdb/items.go`）：source_material / collect_task /
refine_task / asset 四个集合，**没有 settings、admin 账号、会话类集合**。

## 2. 差距总表

图例：✅ 原样复用 · 🔧 需扩展 · 🆕 全新 · ⛔ 建议下线

| 双端功能 | 现有资产 | 判定 | 缺口 |
|---|---|---|---|
| 管理端·登录/JWT | 无（sina/login 是旧爬虫域） | 🆕 | auth 端点 + JWT 中间件 |
| 管理端·密钥/Profile 读写 | 无（profiles 只在 yaml，`pkg/manager/config/generation.go`） | 🆕 | settings 读写端点 + Mongo settings 集合（ADR-0006） |
| 管理端·终审（网格+裁决） | decision 端点可复用；队列数据只有 HTML 渲染 | 🔧 | JSON 版待审队列端点 |
| 业务端·采集创建/进度 | collections 两端点 | ✅ | 无（可选：任务列表） |
| 业务端·改造触发/进度 | refinements 两端点 | ✅ | 无（重试=同参重发 POST） |
| 业务端·源素材选择（触发改造的入参来源） | 只有单条详情，**无列表** | 🆕 | 源素材分页列表 |
| 业务端·assets 网格 | browseAssets 已有 offset/limit/total | 🔧 | 排序、搜索（keyword/license/mediaType 过滤） |
| 业务端·详情+全过程状态 | source 详情 + variants 两条端点 | 🔧/🆕 | 全过程聚合（源素材→采集→改造→变体→审核） |
| 业务端·批量导出 | 单文件 download 保留不动（#7 out of scope） | 🆕 | 批量打包导出 |
| 业务端·agent 对话 | 无 | 🆕 | 会话+消息端点（DashScope 调研未回，先立契约） |
| 横切·CORS | 无 | 🆕 | CORS 中间件（开发期 vite dev 跨域） |
| 横切·鉴权分组 | 无 | 🆕 | admin 组 JWT 中间件，业务端路由保持匿名 |
| 横切·错误码/响应 | `{code,msg,data,module}` | 🔧 | 401/403 映射；统一 code 语义供前端解包 |
| `/review` HTML 审核页 | template + 路由 | ⛔ | 迁 shop 后下线（见 §5） |

## 3. 可原样复用（✅）

- **POST /material/collections**、**GET /material/collections/:taskID**：
  请求/响应（`CreateCollectTaskReq`/`CollectTaskRsp`：status、donePages、
  foundCount、savedCount、error）已覆盖业务端"创建采集 + 进度轮询"。
- **POST /material/refinements**、**GET /material/refinements/:taskID**：
  `TriggerRefinementReq`（sourceIDs 批量 + captionProfile/generateProfile +
  variantCount 4~8）、`RefinementRsp`（total/done/succeeded/failed）已覆盖。
  改造失败的源素材"可重试"语义即同参重发本端点，无需独立 retry 端点。
- **POST /material/assets/:assetID/decision**：终审裁决双端共用，
  JSON/表单双编码兼容，原样保留。
- **GET /material/assets/:assetID/file**：shop 的 `<img src>` 直接引用
  （审核网格与上架网格共用），原样保留。
- **GET /material/assets/:assetID/download**：单文件下载是业务端明示 out of
  scope，端点保留不动即可，不进入双端契约。

## 4. 需扩展的现有端点（🔧）

### 4.1 browseAssets：加排序与搜索

当前 `BrowseAssetsReq` 只有 `limit`（≤200）/`offset`。网格需要：

```
GET /v1/collector/manager/material/assets
  ?offset=0&limit=50
  &keyword=山景            # 对 asset.prompt / source.title 模糊匹配（新增）
  &mediaType=image         # image（音频/视频预留）
  &license=by,cc0          # 多值逗号分隔（新增）
  &sortBy=createdAt|score  # 默认 createdAt（新增）
  &order=asc|desc          # 默认 desc（新增）

200 { code:0, msg, data: { total: int64, assets: PublishedAssetRsp[] } }
```

实现落点：`BrowseAssetsReq` 加 5 个 form 字段，`services/material/review.go`
的 `BrowseAssets` 组合 filter（正则/`$in`）与动态 sort；`created_at` 已有排序
先例（`review.go:133`），需为 keyword/license 补索引。

### 4.2 终审队列 JSON 化

`reviewPage` 现在只产出 HTML。终审页迁 shop 后需要一个 JSON 队列端点，
service 层 `ListReviewQueue` 已就绪，只差路由 + DTO 暴露：

```
GET /v1/collector/manager/material/review-queue?limit=100
200 { code:0, msg, data: { total: int32, items: ReviewItemRsp[] } }
```

`ReviewItemRsp` 已含源素材对照（caption、署名、参数、score），够用。
终审属管理端：挂 admin JWT 组。

### 4.3 详情 + 全过程状态

"全过程状态"= 源素材 → 所属采集任务 → 改造任务 → 各变体 → 审核裁决，
一条链看全。现有 3 条端点（sources/:sourceID、variants、refinements/:taskID）
信息齐但分散，前端要串 3 次请求且拿不到"该 source 属于哪个 refine_task 列表"
（asset 上有 taskID，source 上没有）。

两个选项，**推荐 A**：

- **A（🆕 聚合端点）**：
  ```
  GET /v1/collector/manager/material/trace/:sourceID
  200 { code:0, msg, data: {
    source:  SourceMaterialRsp,
    collect: CollectTaskRsp | null,     // 由 source.task_id 反查
    refinements: RefinementRsp[],       // 涉及该 source 的改造任务
    assets: AssetRsp[],                 // 全部变体（含 rejected，含 phash 除外）
  } }
  ```
- B（🔧 前端组合）：不加端点，shop 前端串现有 3 条请求。缺点：变体 →
  改造任务的回链要 N+1 次；改造任务进度里 `SourceIDs` 全量返回，无按 source
  过滤能力。

### 4.4 响应/错误码横切扩展

- ErrorHandler 需补 `401 Unauthorized`（未登录/过期）、`403`（权限）映射，
  现有 errcode 只有 400/404/409/500 家族。
- RateLimiter 被限流时 `ctx.Abort()` 无响应体，SPA 下应返回 429 JSON。

## 5. 全新端点（🆕）契约草案

### 5.1 管理端：登录/JWT（ADR-0006）

```
POST /v1/collector/manager/admin/auth/login
{ "username": "admin", "password": "..." }
200 { code:0, data: { "token": "<JWT>", "expiresAt": "RFC3339" } }
401 { code:401, msg:"invalid credentials" }
```

- 账号来源：settings 集合 `admin` 文档（首启无账号时从 yaml/env 引导初始化，
  密码 bcrypt）。
- JWT：HS256，`Authorization: Bearer` 校验；新增 `AuthMiddleware` 挂到
  `/admin/**` 组与终审路由，业务端路由（collections/refinements/sources/
  assets 浏览与导出/agent）保持匿名（ADR-0006：业务端暂无鉴权）。
- 现有 `/sina/login` 是旧爬虫域的账号，与管理端登录无关，不复用。

### 5.2 管理端：密钥与 Profile 读写（ADR-0006，settings 存 Mongo 热生效）

```
GET /v1/collector/manager/admin/settings/generation
200 { code:0, data: {
  "profiles": [ { "name":"wanx-generate", "type":"generate",
                  "baseURL":"...", "apiKeyMasked":"sk-***last4",
                  "model":"...", "adapter":"" } ],
  "screening": { "profile":"aesthetic", "aestheticThreshold":5.0,
                 "dedupDistance":8 }
} }

PUT /v1/collector/manager/admin/settings/generation
（请求体同 data 结构；apiKey 传 "" 表示保留旧值、传新值则覆盖）
200 { code:0, data: { "applied": true } }
```

- 存储：`settings` 集合，单文档 `{_id:"generation", ...}`，覆盖 yaml 同名字段；
  写入后通知运行中的 generation 层重载（热生效），yaml 仍是初始兜底。
- apiKey 不回明文（掩码返回），防 GET 泄漏。
- 结构直接复用 `config.ProviderProfile` / `config.ScreeningConfig` 的 JSON tag
  形状，避免两套定义。
- 可选同构端点 `settings/openverse`（clientID/Secret、限速、许可范围），
  同一机制顺手覆盖，优先级低于 generation。

### 5.3 业务端：源素材列表（触发改造的选材入口）

目前没有列表端点，`POST /refinements` 的 `sourceIDs` 无处可取：

```
GET /v1/collector/manager/material/sources
  ?taskID=&status=collected|refining|pending_review&keyword=&mediaType=
  &offset=0&limit=50&order=desc
200 { code:0, data: { total: int64, sources: SourceMaterialRsp[] } }
```

`SourceMaterialRsp` 可裁剪列表版字段（去 foreignLandingURL 等长文本，
加 `thumbnailURL` 指向 file 端点）。

### 5.4 业务端：批量导出

#7 中打包格式/大小上限未钉死（Not yet specified），契约先立骨架、细节留给
UI 原型后的 spec 票：

```
POST /v1/collector/manager/material/exports
{ "assetIDs": ["...", "..."] }        # max 500
200 { code:0, data: { "exportID": "..." } }   # 异步打包
GET /v1/collector/manager/material/exports/:exportID
200 { code:0, data: { "status":"pending|packing|ready|failed",
                      "downloadURL":"/material/exports/<id>/file" } }
GET /v1/collector/manager/material/exports/:exportID/file
  → zip 流（内含素材文件 + metadata.json 清单：署名/license/生成参数）
```

异步建模原因：素材文件在 MinIO（ADR-0004），同步打包大批次会撞
`requestTimeout: 60s`。大小上限（如单包 ≤500 条 / ≤1 GiB）待 UI 原型定形。

### 5.5 业务端：agent 对话

DashScope tool-calling 调研未回（#7 Not yet specified：触发上限、生成前确认、
会话历史存储均未钉），以下为**最小占位契约**，spec 阶段可能调整：

```
POST /v1/collector/manager/agent/chats
200 { code:0, data: { "chatID":"..." } }

POST /v1/collector/manager/agent/chats/:chatID/messages
{ "content": "把昨天采集的日落照片再生成 6 个变体" }
→ SSE 流式响应（event: delta|done|error），终帧附本轮 agent 动作摘要
  （如 { "actions":[{"type":"trigger_refinement","taskID":"..."}] }）

GET /v1/collector/manager/agent/chats/:chatID/messages
200 { code:0, data: { "messages":[ {"role":"user|assistant|tool",
                                    "content":"...", "createdAt":"..."} ] } }
```

- 会话历史建议存 Mongo `agent_chat` 集合（与 settings 同批入库）。
- "生成前确认机制"落点：agent 返回 `pending_confirm` 动作、前端二次 POST
  确认后真正执行——待调研结论修订本节。

### 5.6 横切：CORS

新增 `CORSMiddleware`（`middleware/filter.go` 现在是空 TODO，正好落点）：

- 开发期：允许 `http://localhost:5173`（vite dev），`Access-Control-Allow-
  Headers: Authorization, Content-Type`，预检 OPTIONS 直接 204。
- 生产：shop 构建产物由 manager 静态托管或 nginx 同源反代，CORS 仅在
  `server.corsOrigins` 配置非空时启用。

## 6. `/review` HTML 审核页去留建议

终审页从 Go template（`pkg/manager/server/engine/gin/review.go` +
`templates/review.html`）迁移到 shop 后：

1. **过渡期保留**：shop 未上线前 `/review` 仍是唯一终审入口，先不动。
2. **迁移完成后下线**：删除 `reviewPage` 路由与模板（review.go 里模板
   逻辑、`reviewItemView`/`reviewPageData` 均随之删除），`reviewTemplateFS`
   与 `SetHTMLTemplate`（gin.go:30）一并清理；shop 从此消费 §4.2 的
   `review-queue` JSON 端点。
3. **保留不动**：`POST /assets/:assetID/decision` 与
   `GET /assets/:assetID/file` 是双端共用能力，与 HTML 页解耦，继续服役。
4. service 层 `ListReviewQueue` 本就与渲染解耦，无需改动。

理由：双套终审 UI 会产生裁决口径漂移（同一队列两处操作），且模板渲染路径
不享受 JWT 保护；保留只增加维护面，无兜底价值——真要应急，shop 是纯静态
构建，随时可再部署。

## 7. 端点总账（迁移后目标形态）

| 组 | 端点 | 鉴权 | 状态 |
|---|---|---|---|
| admin | POST /admin/auth/login | 匿名 | 🆕 §5.1 |
| admin | GET/PUT /admin/settings/generation | JWT | 🆕 §5.2 |
| material | POST/GET collections（2） | 匿名 | ✅ 复用 |
| material | POST/GET refinements（2） | 匿名 | ✅ 复用 |
| material | GET /sources（列表） | 匿名 | 🆕 §5.3 |
| material | GET /sources/:sourceID、/variants（2） | 匿名 | ✅ 复用 |
| material | GET /trace/:sourceID | 匿名 | 🆕 §4.3-A |
| material | GET /review-queue | JWT | 🔧 §4.2 |
| material | POST /assets/:assetID/decision | JWT | ✅ 复用 |
| material | GET /assets（+排序/搜索） | 匿名 | 🔧 §4.1 |
| material | GET /assets/:assetID/file | 匿名 | ✅ 复用 |
| material | GET /assets/:assetID/download | 匿名 | ✅ 保留（out of scope 不进契约） |
| material | POST/GET /exports、GET /exports/:id/file（3） | 匿名 | 🆕 §5.4 |
| agent | POST /agent/chats、POST/GET /chats/:id/messages（3） | 匿名 | 🆕 §5.5 |
| legacy | POST /sina/login、GET /review | 匿名 | sina 保留原域；/review 迁移后 ⛔ 下线 |

实施顺序建议：CORS + JWT 中间件 → review-queue + settings（管理端闭环）→
sources 列表 + assets 扩展 + trace（业务端浏览闭环）→ exports → agent。
