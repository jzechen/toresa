/**
 * 素材库端点（票 #33、#34）：
 *   GET  /material/sources                源素材分页列表（筛选/分页）
 *   GET  /material/sources/:sourceID/file 源素材文件（缩略图代理，<img> 直引）
 *   POST /material/refinements            批量触发改造（复用端点）
 *   GET  /material/refinements/:taskID    改造进度轮询（复用端点）
 *   GET  /material/trace/:sourceID        全过程详情聚合（票 #34）
 *   GET  /material/sources/:sourceID/variants  变体列表（票 #53）
 * DTO 与 back/pkg/manager/dto/define.go 保持一致。
 */
import { MATERIAL_BASE, getJSON, postJSON, request } from './client'
import { CollectTaskRsp } from './collect'

/** 源素材状态（mdb/items.go）：改造失败停留 refining 并带 refineError */
export type SourceStatus = 'collected' | 'refining' | 'pending_review'

export interface ListSourcesReq {
  taskID?: string
  status?: string
  keyword?: string
  mediaType?: string
  offset?: number
  limit?: number
  /** asc | desc（按采集时间，缺省 desc） */
  order?: string
}

/** 列表版 DTO：长文本（Caption/来源 URL）已裁剪，thumbnailURL 指向 file 端点 */
export interface SourceMaterialListRsp {
  sourceID: string
  mediaType: string
  taskID: string
  keyword: string
  title: string
  license: string
  creator: string
  status: string
  refineError?: string
  thumbnailURL: string
  collectedAt: string
}

export interface ListSourcesRsp {
  total: number
  sources: SourceMaterialListRsp[]
}

export interface TriggerRefinementReq {
  sourceIDs: string[]
  /** 素材类型：image/audio/video，缺省 image（#61）；model=3D 改造（#75）、video=视频改造（#74） */
  mediaType?: 'image' | 'audio' | 'video' | 'model'
  /** 改造方式：regeneration/transform，缺省 regeneration */
  mode?: 'regeneration' | 'transform'
  captionProfile: string
  generateProfile: string
  /** 4~8 */
  variantCount: number
}

export interface TriggerRefinementRsp {
  taskID: string
}

export interface RefinementRsp {
  taskID: string
  mediaType: 'image' | 'audio' | 'video' | 'model'
  mode: 'regeneration' | 'transform'
  status: string
  captionProfile: string
  generateProfile: string
  variantCount: number
  total: number
  doneCount: number
  succeededCount: number
  failedCount: number
  error?: string
  sourceIDs: string[]
}

/** 改造任务终态：succeeded / failed 之后进度不再变化 */
export function isRefineTerminal(status: string): boolean {
  return status === 'succeeded' || status === 'failed'
}

/** 改造失败的源素材（停留 refining 且带错误）可同参重发 */
export function isRefineFailed(source: SourceMaterialListRsp): boolean {
  return source.status === 'refining' && !!source.refineError
}

export function listSources(req: ListSourcesReq): Promise<ListSourcesRsp> {
  const q = new URLSearchParams()
  if (req.taskID) q.set('taskID', req.taskID)
  if (req.status) q.set('status', req.status)
  if (req.keyword) q.set('keyword', req.keyword)
  if (req.mediaType) q.set('mediaType', req.mediaType)
  if (req.offset) q.set('offset', String(req.offset))
  if (req.limit) q.set('limit', String(req.limit))
  if (req.order) q.set('order', req.order)
  return getJSON<ListSourcesRsp>(`${MATERIAL_BASE}/sources?${q.toString()}`)
}

/** 源素材缩略图地址（file 端点，<img src> 直引；列表/卡片小图用。
 * 图片源首次访问触发按需归档 #114） */
export function sourceThumbnailURL(sourceID: string): string {
  return `${MATERIAL_BASE}/sources/${encodeURIComponent(sourceID)}/file`
}

/** 源素材文件地址（file 端点，音频/视频播放与图片预览的 src 直引；语义上
 * 是取文件本体而非缩略图，与 sourceThumbnailURL 同端点不同用途） */
export function sourceFileURL(sourceID: string): string {
  return `${MATERIAL_BASE}/sources/${encodeURIComponent(sourceID)}/file`
}

/** 3D 源素材 zip 包内条目地址（#114）：path 缺省为根路径（服务端解析包内
 * 主 gltf），贴图等相对路径条目由 model-viewer 依该地址自行解析。 */
export function sourceZipEntryURL(sourceID: string, path = ''): string {
  return `${MATERIAL_BASE}/sources/${encodeURIComponent(sourceID)}/files/${path}`
}

export function triggerRefinement(req: TriggerRefinementReq): Promise<TriggerRefinementRsp> {
  return postJSON<TriggerRefinementRsp>(`${MATERIAL_BASE}/refinements`, req)
}

export function getRefinement(taskID: string): Promise<RefinementRsp> {
  return getJSON<RefinementRsp>(`${MATERIAL_BASE}/refinements/${encodeURIComponent(taskID)}`)
}

/* ---- 近期改造任务列表（素材库改造任务面板数据源）---- */

export interface ListRefinementsRsp {
  refinements: RefinementRsp[]
}

/** 近期改造任务（创建时间倒序，缺省 20 条）：进行中与历史任务同列可见，
 * 含 agent 触发的任务——此前仅触发方持有 taskID 才能看到进度。 */
export function listRefinements(limit = 20): Promise<ListRefinementsRsp> {
  const q = new URLSearchParams({ limit: String(limit) })
  return getJSON<ListRefinementsRsp>(`${MATERIAL_BASE}/refinements?${q.toString()}`)
}

/* ---- 全过程详情聚合（票 #34，spec §7.4）---- */

/** 源素材详情版 DTO（含 Caption 与署名义务字段，区别于列表版） */
export interface SourceMaterialRsp {
  sourceID: string
  mediaType: string
  title: string
  sourceURL: string
  foreignLandingURL: string
  license: string
  licenseVersion: string
  licenseURL: string
  creator: string
  creatorURL: string
  attribution: string
  caption?: string
  status: SourceStatus
  refineError?: string
  /** 来源缩略图（外链；3D 源预览失败回退用，#114） */
  thumbnailURL?: string
  /** 图片源按需归档完成时间（#114），未归档缺省 */
  archivedAt?: string
  /** 最近一次按需归档失败原因（#114），失败时提示「仅外链」 */
  archiveError?: string
  collectedAt: string
}

/** 变体详情：生成参数可追溯（ADR-0003），不含感知指纹字段。
 * fileURL/snapshotURL 由路由层补全（票 #113）：文件与 3D 快照端点地址，
 * 供全模态预览直引；snapshotURL 仅 3D 变体有对应对象（其余 404，作回退用）。
 * attempt 为所属改造尝试（票 #115，存量数据为 1）；superseded 状态的旧尝试
 * 变体不进待审/浏览，可切换预览。 */
export interface AssetRsp {
  assetID: string
  sourceID: string
  taskID: string
  variantNo: number
  attempt: number
  mediaType?: string
  status: 'pending_review' | 'published' | 'rejected' | 'superseded'
  storageKey: string
  profile: string
  model: string
  prompt: string
  seed: number
  score: number
  rejectReason?: string
  /** 终审审计（票 #120，spec §6）：待审与存量无审计素材缺省 */
  reviewedBy?: string
  reviewedAt?: string
  reviewNote?: string
  fileURL?: string
  snapshotURL?: string
  createdAt: string
}

/** 改造尝试（票 #115，spec §2.1）：同一源素材每次改造的尝试记录，
 * caption 按尝试留存；trace 按开始时间倒序给出（最新在前）。 */
export interface SourceAttemptRsp {
  sourceID: string
  attempt: number
  taskID: string
  mediaType: string
  mode: 'regeneration' | 'transform'
  captionProfile: string
  generateProfile: string
  model: string
  caption?: string
  status: 'pending' | 'running' | 'succeeded' | 'failed'
  error?: string
  startedAt: string
  finishedAt: string
}

/** 全过程详情：源素材 → 采集任务（可 null）→ 改造任务 → 改造尝试（最新在前）
 * → 全部变体（含被拒/被取代） */
export interface MaterialTraceRsp {
  source: SourceMaterialRsp
  collect: CollectTaskRsp | null
  refinements: RefinementRsp[]
  attempts: SourceAttemptRsp[]
  assets: AssetRsp[]
}

/** 全过程详情：单请求返回该源素材的完整链路（采集→改造→变体→裁决） */
export function getMaterialTrace(sourceID: string): Promise<MaterialTraceRsp> {
  return getJSON<MaterialTraceRsp>(`${MATERIAL_BASE}/trace/${encodeURIComponent(sourceID)}`)
}

/* ---- 流程日志（票 #116，spec material-lineage §5）---- */

/** 流程事件详情摘要：写入侧脱敏后的白名单字段（与后端 dto.MaterialEventDetail 同构） */
export interface MaterialEventDetail {
  keyword?: string
  pages?: number
  page?: number
  found?: number
  saved?: number
  mediaType?: string
  source?: string
  bytes?: number
  durationMs?: number
  /** 改造方式（regeneration|transform）/profile/模型名（#117） */
  mode?: string
  profile?: string
  model?: string
  /** 变体序号、随机种子（#117） */
  variantNo?: number
  seed?: number
  /** 初筛分数、本地规则命中短标识、淘汰原因（#117） */
  score?: number
  rule?: string
  rejectReason?: string
  /** 终审决策（publish|reject，#117）与审计摘要（审核人/理由，#120） */
  decision?: string
  reviewer?: string
  note?: string
  reason?: string
  error?: string
}

/** 流程事件条目：事件码为稳定标识（spec §5），文案由语言包渲染 */
export interface MaterialEventRsp {
  id: string
  sourceID?: string
  taskID?: string
  assetID?: string
  attempt?: number
  stage: 'collect' | 'archive' | 'caption' | 'refine' | 'screen' | 'review' | 'export'
  event: string
  level: 'info' | 'warn' | 'error'
  at: string
  detail: MaterialEventDetail
}

export interface ListMaterialEventsReq {
  /** 按源素材过滤；省略（连同 taskIDs/assetID）= 全局事件流（审计日志页） */
  sourceID?: string
  /** 按任务 ID 过滤（可多个，服务端多锚点 OR——采集任务与历次改造任务一起取全） */
  taskIDs?: string[]
  assetID?: string
  /** 按阶段过滤，缺省全部 */
  stage?: string
  /** 按级别过滤（info/warn/error），缺省全部（#117） */
  level?: string
  /** 排序：asc（缺省，游标轮询语义）/ desc（全局页最新在前） */
  order?: 'asc' | 'desc'
  /** 增量游标（RFC3339）：只返回 at > after 的事件 */
  after?: string
  offset?: number
  /** 1~200，缺省 100 */
  limit?: number
}

export interface ListMaterialEventsRsp {
  events: MaterialEventRsp[]
}

/** 流程事件查询：缺省按 at 升序（order=desc 最新在前）；after 游标供任务进行中 3s 轮询增量 */
export function listMaterialEvents(req: ListMaterialEventsReq): Promise<ListMaterialEventsRsp> {
  const q = new URLSearchParams()
  if (req.sourceID) q.set('sourceID', req.sourceID)
  for (const id of req.taskIDs ?? []) q.append('taskID', id)
  if (req.assetID) q.set('assetID', req.assetID)
  if (req.stage) q.set('stage', req.stage)
  if (req.level) q.set('level', req.level)
  if (req.order) q.set('order', req.order)
  if (req.after) q.set('after', req.after)
  if (req.offset) q.set('offset', String(req.offset))
  if (req.limit) q.set('limit', String(req.limit))
  return getJSON<ListMaterialEventsRsp>(`${MATERIAL_BASE}/events?${q.toString()}`)
}

/** 采集任务终态（succeeded/failed 之后进度不再变化，停止日志轮询） */
export function isCollectTerminal(status: string): boolean {
  return status === 'succeeded' || status === 'failed'
}

/* ---- 变体列表（票 #53，spec 用户故事 7）---- */

/** 变体列表响应：某源素材产出的全部变体（含被拒），按 variantNo 升序 */
export interface ListVariantsRsp {
  assets: AssetRsp[]
}

/** 变体列表：GET /material/sources/:sourceID/variants（含完整生成参数，ADR-0003） */
export function listVariants(sourceID: string): Promise<ListVariantsRsp> {
  return getJSON<ListVariantsRsp>(`${MATERIAL_BASE}/sources/${encodeURIComponent(sourceID)}/variants`)
}

/** 变体文件地址（同源代理端点，<img>/<audio>/<video> 直引；票 #113 起已淘汰
 * 变体也开放预览，仅下载端点维持上架门槛） */
export function assetFileURL(assetID: string): string {
  return `${MATERIAL_BASE}/assets/${encodeURIComponent(assetID)}/file`
}

/** 3D 变体快照地址（票 #113）：model-viewer 加载失败时的回退预览帧；
 * 未产快照的变体该端点 404，调用方自行降级 */
export function assetSnapshotURL(assetID: string): string {
  return `${MATERIAL_BASE}/assets/${encodeURIComponent(assetID)}/snapshot`
}

/* ---- 自有素材上传（#79，TTS 源语音唯一入口）---- */

export interface UploadAudioSourceRsp {
  sourceID: string
  mediaType: string
  /** 自有素材固定 own */
  license: string
  /** 来源记上传人（管理端 JWT 账号） */
  creator: string
  storageKey: string
  /** 超过 caption/评分载荷能力的提示（不拒绝上传；该音频改造任务会因载荷超限失败） */
  warning?: string
}

/** 上传自有音频源素材（multipart，管理端 JWT 门禁）：落 MinIO，挂虚拟来源
 * 「自有素材」，与采集素材同列可查、可取流试听、可被改造任务选中。
 * 未登录时 client 统一抛 401 并清除 auth store 会话。 */
export function uploadAudioSource(file: File, title?: string): Promise<UploadAudioSourceRsp> {
  const form = new FormData()
  form.append('file', file)
  if (title && title.trim()) form.append('title', title.trim())
  // 不手动设 Content-Type：交给浏览器生成 multipart boundary
  return request<UploadAudioSourceRsp>(`${MATERIAL_BASE}/sources/upload`, {
    method: 'POST',
    body: form,
  })
}

/* ---- 单条源素材详情 ---- */

/** 单条源素材详情：GET /material/sources/:sourceID（含 Caption 与署名义务字段）。
 * 全过程聚合（/trace）不可用或 source 缺失时的轻量兜底。 */
export function getSourceMaterial(sourceID: string): Promise<SourceMaterialRsp> {
  return getJSON<SourceMaterialRsp>(`${MATERIAL_BASE}/sources/${encodeURIComponent(sourceID)}`)
}
