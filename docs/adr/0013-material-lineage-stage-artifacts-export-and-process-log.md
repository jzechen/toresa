# 素材谱系：阶段产物、尝试留史、流程日志与按谱系导出

日期：2026-12-16。背景：业务端素材库要支持「预览/导出不同阶段的材料」并「看全流程日志」。现状与目标的差距：溯源页只聚合当前状态，没有时间线；图片源素材不落本地文件，只有外链；特征描述是单字段、每次改造覆盖；重试按 `(source_id, variant_no)` 覆盖旧变体与对象；初筛结果只留分数/淘汰原因，终审只改状态、无审核人与时间；导出只接受已上架 `assetID`，manifest 缺阶段信息；前后端都没有日志集合、端点或视图；3D 源素材是 gltf+贴图 zip，没有可直接预览的单文件。经 grilling 会话（Q1–Q12）逐项定稿，记录如下。

## 决定

### 1. 阶段产物

可预览的阶段产物限定为**已持久化的对象**：

- 源素材原始文件（按需归档后）；
- 特征描述（caption，语音为转写文本）；
- 全部变体：`pending_review` / `rejected` / `published`，含 3D 变体快照；
- 初筛结果（分数、规则命中、淘汰原因）；
- 终审记录（新增审核人、裁决时间、裁决理由）。

生成服务的原始请求/响应、变换中间帧与参考音频**不落库、不成为阶段产物**；它们的模型、参数、耗时与错误摘要进入流程日志。

淘汰变体的 `file` 端点对预览开放（不再 404），但仍不进入浏览网格与终审队列；下载/导出只经显式选择。

### 2. 改造尝试留史

同一源素材的每次改造视为一次**改造尝试（Attempt）**，只增不覆盖：

- 变体唯一键由 `(source_id, variant_no)` 升为 `(source_id, attempt, variant_no)`；对象键为 `assets/{sourceID}/a{attempt}/v{n}.{ext}`，仍由这些维度确定（对 ADR-0004「确定性 key、重试不产生孤儿对象」的局部修订：维度加入 attempt，旧对象不再被覆盖而是作为历史保留）。
- 既有数据全部视为 `attempt = 1`，保留现有 `storage_key`；新尝试从 2 起。
- 特征描述按尝试留存在新的 `source_attempt` 文档中；`source_material.caption` 继续保存最新值，供列表与再次改造复用。
- 旧尝试中未上架的变体标记为 `superseded`，不进入待审队列与浏览；已上架/已淘汰的变体保持原状态。
- 界面默认展示最新尝试，可切换到历次尝试；历史产物可预览、可导出。
- 接受 MinIO 占用随重试增长的代价。

### 3. 流程日志

- 新增只增集合 `material_events`，事件带 `sourceID` / `taskID` / `assetID` / `attempt` / `stage` / `event` / `level` / `at` / `detail`，按谱系聚合。
- 覆盖：采集翻页/命中/失败、特征描述请求、改造提交与每个变体的生成/失败、初筛规则与分数、终审裁决、导出、源文件归档。
- 实时刷新沿用现有轮询（任务非终态时 3s），不新增 SSE。
- 日志随素材长期保留，不设自动清理；可导出 JSONL。
- 业务端展示脱敏日志（不含密钥、原始堆栈）；管理端经 JWT 可见全量。

**2026-12-16 澄清：detail 脱敏在写入侧白名单完成，业务端与管理端端点返回同形载荷。** 上文末条沿用 spec 草案「业务端脱敏 / 管理端全量」的两级可见性表述；实施裁决采用更优形态——`mdb.EventDetail` 结构体即字段白名单，事件只能携带声明字段落库（emitter 强制 Sanitize），密钥/请求头/原始堆栈根本进不了库，读取端零脱敏逻辑；`GET /material/events` 对业务端与管理端返回同形载荷（管理端 JWT 的差异只体现在可执行的管理操作，不在日志字段）。spec §5 的表述已按此更新。

### 4. 预览

- 图片/音频/视频/3D 全部站内预览；3D 变体用 `@google/model-viewer`（已有依赖）。
- 3D 源素材新增「zip 条目」端点，按相对路径直出 gltf/贴图，model-viewer 直接加载；zip 缺失时回退到来源缩略图。不做 glb 转换。
- 图片源素材在首次预览/导出时按需抓取并缓存进 MinIO；抓取失败时清单标注「仅外链」，不阻断整包。
- 预览端点补 Range 支持，保证音频/视频可拖动（现状为整文件 `ctx.Data`）。

### 5. 导出

- 请求从 `{assetIDs}` 扩展为 `{items:[{kind, id, attempt?}], includeUpstream?, includeLogs?}`，`kind` 覆盖 `source` / `caption` / `variant` / `snapshot`；保留 `assetIDs` 兼容旧调用。
- 任意状态均可导出；未上架项必须显式选择并二次确认，manifest 标注状态。
- 默认按来源分组，`includeUpstream` 默认开；`includeLogs` 默认开。
- zip 结构：`sources/<sourceID>/original.*`、`captions/<sourceID>.txt`、`variants/<sourceID>/a<attempt>/v<n>.*`、`snapshots/...`、`logs/<sourceID>.jsonl`、根 `manifest.json`；manifest 记录 stage、status、parent、mode、license、author、生成参数、时间戳与归档状态。
- 上限沿用单包 ≤500 项且 ≤1 GiB（含原文件与日志），超限明确报错、不静默截断。

### 6. 入口

- 现有溯源页升级为「素材详情/谱系」：阶段时间线（采集→特征描述→改造→初筛→终审→上架）+ 阶段页签 + 全模态预览 + 尝试切换 + 导出操作条 + 流程日志。
- 素材库列表行点击进入详情；上架素材详情可跳回谱系；终审队列保持独立裁决入口。

### 7. 权限

业务端匿名可见中间产物与脱敏日志；管理端 JWT 可见全量。预览与导出不再以「已上架」为前置条件，状态只影响默认选择与标注。

## Consequences

- 新集合：`source_attempt`、`material_events`；`asset` 增加 `attempt` 与终审审计字段；`source_material` 增加源文件归档字段。
- 索引迁移：asset 唯一索引改为 `(source_id, attempt, variant_no)`，存量文档回填 `attempt = 1`。
- `docs/openapi.json` 全量更新并通过 CI 新鲜度校验。
- 存储增长来自三处：尝试留史、图片源归档、事件日志；均为有意的可追溯性成本。
- 明确不在范围：格式转码（「转换」按词表即变换）、provider 原始报文留存、恢复单文件下载、日志自动清理、3D 源素材转 glb。
