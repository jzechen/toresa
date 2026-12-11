/**
 * 素材库端点（票 #33）：
 *   GET  /material/sources                源素材分页列表（筛选/分页）
 *   GET  /material/sources/:sourceID/file 源素材文件（缩略图代理，<img> 直引）
 *   POST /material/refinements            批量触发改造（复用端点）
 *   GET  /material/refinements/:taskID    改造进度轮询（复用端点）
 * DTO 与 pkg/manager/dto/define.go 保持一致。
 */
import { MATERIAL_BASE, getJSON, postJSON } from './client'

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

/** 源素材缩略图地址（同源代理端点，<img src> 直引） */
export function sourceThumbnailURL(sourceID: string): string {
  return `${MATERIAL_BASE}/sources/${encodeURIComponent(sourceID)}/file`
}

export function triggerRefinement(req: TriggerRefinementReq): Promise<TriggerRefinementRsp> {
  return postJSON<TriggerRefinementRsp>(`${MATERIAL_BASE}/refinements`, req)
}

export function getRefinement(taskID: string): Promise<RefinementRsp> {
  return getJSON<RefinementRsp>(`${MATERIAL_BASE}/refinements/${encodeURIComponent(taskID)}`)
}
