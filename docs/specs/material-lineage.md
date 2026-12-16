# 素材谱系：阶段预览、按谱系导出与流程日志（实现规格）

> 状态：定稿（grilling 2026-12-16，Q1–Q12 全同意）。
> 决议来源：ADR-0013；词表见 `GLOSSARY.md`（阶段产物 / 谱系 / 改造尝试 / 已被取代 / 流程日志）。
> 本文只保留契约与验收口径；决策理由见 ADR-0013。

## 1. 范围与定位

业务端素材库支持：

- **预览**：源素材、特征描述、改造变体（含淘汰/已取代）、初筛与终审结果，覆盖图片/音频/视频/3D 全模态。
- **导出**：任意阶段的产物按来源谱系打包，附 `manifest.json` 与每源 `logs.jsonl`。
- **流程日志**：按素材谱系聚合的只增事件流，任务进行中可实时刷新。

明确不在范围：

- 格式转码（「转换」按词表即**变换（Transform）**，不是 wav→mp3 / glb→obj）。
- 生成服务原始请求/响应、变换中间帧、参考音频落库。
- 恢复单文件下载入口（导出仍是唯一带走通道）。
- 日志自动清理、3D 源素材转 glb、日志 SSE 推送。

## 2. 领域模型

### 2.1 改造尝试（Attempt）

同一源素材的每次改造是一次尝试，只增不覆盖：

- 变体唯一键：`(source_id, variant_no)` → **`(source_id, attempt, variant_no)`**。
- 对象键：attempt 1 沿用 `assets/{sourceID}/v{n}.{ext}`；attempt ≥2 用 `assets/{sourceID}/a{attempt}/v{n}.{ext}`。
- 创建新尝试时，该源素材此前 `pending_review` 的变体统一标为 `superseded`；`published` / `rejected` 保持原状态。
- 特征描述按尝试留存在 `source_attempt`；`source_material.caption` 继续保存最新值。
- 界面默认展示最新尝试，可切换历次；历史产物可预览、可导出。

### 2.2 集合变更

**新增 `source_attempt`**

```
{
  _id, source_id, attempt, task_id,
  media_type, mode,                      // regeneration | transform
  caption_profile, generate_profile, model,
  caption,                               // 本次尝试的特征描述/转写
  status,                                // pending | running | succeeded | failed
  error, started_at, finished_at
}
```

索引：`(source_id, attempt)` 唯一；`(task_id)`。

**`asset` 增字段**

- `attempt`（int，存量回填 1）
- `reviewed_by`、`reviewed_at`、`review_note`（终审审计）
- 状态枚举增加 `superseded`。

索引迁移：删除 `(source_id, variant_no)` 唯一索引，新建 `(source_id, attempt, variant_no)` 唯一索引；存量回填 `attempt = 1`。

**新增 `material_events`**

```
{
  _id, source_id?, task_id?, asset_id?, attempt?,
  stage,        // collect | archive | caption | refine | screen | review | export
  event,        // 稳定事件码，见 §5
  level,        // info | warn | error
  at, detail    // detail 为小对象，禁止密钥/原始堆栈
}
```

索引：`(source_id, at)`、`(task_id, at)`、`(asset_id, at)`；无 TTL。

**`source_material` 增字段**

- `archived_at`、`archive_error`：图片源按需归档状态。

**`exports` 扩展**

- 请求侧 `items`（见 §4.3）；保留 `asset_ids` 兼容。
- 增加 `include_upstream`、`include_downstream`、`include_logs`。
- 存储展开后的清单摘要与 warnings，供状态查询回读。

## 3. 预览契约

### 3.1 端点变更

| 端点 | 变更 |
|---|---|
| `GET /material/sources/{sourceID}/file` | 图片源无本地文件时**按需抓取并归档**进 MinIO（`sources/{sourceID}.{ext}`），失败回退代理；支持 `Range` |
| `GET /material/sources/{sourceID}/files/*path` | **新增**：按相对路径直出 3D 源素材 zip 内条目（gltf/贴图），供 model-viewer 加载 |
| `GET /material/assets/{assetID}/file` | 状态限制放开：`pending_review` / `published` / `rejected` / `superseded` 均可预览；支持 `Range` |
| `GET /material/assets/{assetID}/snapshot` | **新增**：返回 3D 变体快照（`snapshot_key`），无则 404 |
| `GET /material/trace/{sourceID}` | 响应增加 `attempts: SourceAttemptRsp[]`；`assets` 增 `attempt`、`snapshotURL`、`fileURL`；保留原字段 |

- zip 条目端点必须做路径规范化，拒绝 `..` 与绝对路径；仅对 `media_type=model` 且 `storage_key` 以 `.zip` 结尾的源素材开放。
- `Range` 响应：`206` + `Content-Range`；无法解析时回退整文件 `200`。
- 3D 源素材 zip 缺失或损坏：前端回退到来源缩略图，不视为错误页。

### 3.2 前端

`/lib/trace/:sourceID` 升级为「素材详情 / 谱系」：

- 顶部阶段时间线：采集 → 特征描述 → 改造 → 初筛 → 终审 → 上架，带各阶段状态与数量。
- 页签：概览 / 源素材 / 特征描述 / 改造产物 / 流程日志。
- 源素材页：全模态播放器；3D 用 zip 条目端点加载；无 zip 时显示缩略图。
- 改造产物页：尝试选择器（默认最新）；变体卡片显示状态、mode、分数、参数、prompt；淘汰/已取代明确标注；3D 优先 model-viewer，失败回退快照。
- 上架详情弹窗增加「查看谱系」链接；素材库列表行点击进入详情。

## 4. 导出契约

### 4.1 请求

```
POST /material/exports
{
  "items": [
    { "kind": "source",   "id": "<sourceID>" },
    { "kind": "caption",  "id": "<sourceID>", "attempt": 2 },
    { "kind": "variant",  "id": "<assetID>",  "attempt": 2 },
    { "kind": "snapshot", "id": "<assetID>" },
    { "kind": "log",      "id": "<sourceID>" }
  ],
  "assetIDs": ["..."],        // 旧契约，兼容；与 items 合并
  "includeUpstream": true,    // 默认 true：补全祖先（源文件、对应尝试 caption、该源日志）
  "includeDownstream": false, // true 且选中 source 时：包含该源全部尝试、变体、快照、caption、日志
  "includeLogs": true         // 默认 true
}
```

- 任意状态可导出；`rejected` / `superseded` 必须在 UI 显式勾选并二次确认，manifest 标注状态。
- 上限：选择项 ≤500、实际打包字节 ≤1 GiB（含原文件与日志）；超限 400，不静默截断。
- 图片源未归档时在导出阶段触发按需归档；抓取失败仅生成 warning，其余项照常打包。

### 4.2 包结构

```
manifest.json
sources/<sourceID>/original.<ext>
captions/<sourceID>/a<attempt>.txt
variants/<sourceID>/a<attempt>/v<n>.<ext>
snapshots/<sourceID>/a<attempt>/v<n>.png
logs/<sourceID>.jsonl
```

### 4.3 `manifest.json`

```jsonc
{
  "exportedAt": "RFC3339",
  "includeUpstream": true,
  "includeDownstream": false,
  "items": [
    {
      "file": "variants/src/v...",
      "kind": "variant",              // source | caption | variant | snapshot
      "id": "<assetID>",
      "stage": "refine",              // source | caption | refine | screen | review
      "status": "published",          // 源/变体/快照条目：collected | pending_review | published | rejected | superseded
                                      // caption 条目：所属尝试状态 succeeded | failed（spec §2.1 的 attempt.status 口径；存量无尝试文档时回退源素材状态）
      "sourceID": "...",
      "attempt": 2,
      "variantNo": 1,
      "mode": "regeneration",         // regeneration | transform
      "profile": "...", "model": "...", "prompt": "...", "seed": 123,
      "score": 7.2, "rejectReason": "",
      "reviewedBy": "admin", "reviewedAt": "RFC3339", "reviewNote": "",
      "license": "...", "licenseVersion": "...", "licenseURL": "...",
      "creator": "...", "attribution": "...", "sourceURL": "...", "landingURL": "...",
      "archived": true, "externalOnly": false,
      "createdAt": "RFC3339"
    }
  ],
  "logs": [{ "file": "logs/<sourceID>.jsonl", "sourceID": "..." }],
  "warnings": ["source <id>: external only (fetch failed)"]
}
```

## 5. 流程日志

事件码（稳定标识，文案由语言包渲染）：

| stage | event |
|---|---|
| collect | `collect.task.started` `collect.page.done` `collect.item.saved` `collect.item.skipped` `collect.task.failed` |
| archive | `archive.source.started` `archive.source.succeeded` `archive.source.failed` |
| caption | `caption.started` `caption.succeeded` `caption.failed` |
| refine | `refine.task.started` `refine.attempt.started` `refine.variant.generated` `refine.variant.failed` `refine.attempt.failed` `refine.task.finished` |
| screen | `screen.variant.result` |
| review | `review.decision` |
| export | `export.created` `export.ready` `export.failed` |

- `detail` 只允许：模型、profile、耗时、参数摘要、分数、规则命中、淘汰原因、错误消息；**禁止** API key、请求头、原始堆栈。
- 查询：`GET /material/events?sourceID=&taskID=&assetID=&stage=&after=<RFC3339>&offset=&limit=`，按 `at` 升序，`limit ≤200`。
- 前端任务非终态时 3s 轮询增量（`after` = 最后一条事件时间）。
- 日志随素材长期保留；`includeLogs` 时导出 JSONL，一行一事件。
- `detail` 白名单在写入侧保证脱敏（`mdb.EventDetail` 类型即边界：事件只能携带声明字段落库，密钥/请求头/原始堆栈进不了库），查询端点对业务端与管理端返回同形载荷（ADR-0013 §3 澄清）。

## 6. 终审审计

`POST /material/assets/{assetID}/decision`：

- 请求增加可选 `note`。
- 从 JWT 取审核人写入 `reviewed_by`，记录 `reviewed_at`。
- 写入 `review.decision` 事件（决策、审核人、note 摘要）。

## 7. 验收口径

1. **阶段预览**：图片/音频/视频/3D 四类源素材与变体均可在详情页预览；3D 源素材经 zip 条目加载，缺包回退缩略图；淘汰与已取代变体可见且有标注，但不进浏览网格/终审队列。
2. **Range**：音频/视频可拖动，服务端返回 206 与 `Content-Range`。
3. **尝试留史**：同一源素材连续改造两次，两次变体与 caption 均保留、可切换预览；旧待审变体为 `superseded`；存量数据按 attempt 1 正常读取。
4. **流程日志**：一次采集→改造→初筛→终审产生按时间有序的事件；详情页 3s 内出现新事件；JSONL 可导出。
5. **导出**：跨两个来源勾选 source/caption/variant 导出，zip 目录、manifest 字段与 logs 完整；淘汰变体可导出且状态如实标注；`includeDownstream` 一键导出整条谱系；图片源按需归档，失败时 warning 且不阻断；超限明确 400。
6. **审计**：终审后 `reviewed_by/at/note` 出现在文档、事件与 manifest。
7. **兼容**：旧 `{assetIDs}` 导出请求仍成功；`/trace` 原字段不破坏；`docs/openapi.json` 与实现同步并通过 CI 新鲜度校验。
8. **脱敏**：事件与业务端日志不含密钥、请求头、原始堆栈。
9. **门禁**：受影响 Go 包定向测试；`web` 的 `tsc` 与 `check:locales` 通过。

## 8. 实施拆分

顺序即依赖：

| # | 票 | 内容 | 依赖 |
|---|---|---|---|
| 1 | 数据基础 | `source_attempt`、`asset.attempt` 与索引迁移、`superseded`、终审审计字段、图片源按需归档 | — |
| 2 | 流程日志 | `material_events`、各环节埋点、`GET /material/events`、脱敏、trace 扩展 | 1 |
| 3 | 阶段预览 | rejected 预览开放、`Range`、zip 条目端点、snapshot 端点、素材详情页改版 | 1 |
| 4 | 按谱系导出 | `items` 契约、manifest/logs、upstream/downstream、导出操作条 | 1, 2 |

## 9. 风险与已知未验证项

- 存量 asset 唯一索引重建需要停机或在线迁移脚本；迁移必须在测试库演练。
- zip 条目服务依赖 Polyhaven bundle 内相对路径稳定；若上游改结构，回退缩略图。
- 图片按需归档受来源站可用性与体积上限影响；`sources` 抓取需沿用现有 20 MiB 上限并记录失败事件。
- 尝试留史 + 图片归档 + 事件日志会增加 MinIO/Mongo 占用，属有意的可追溯性成本。
