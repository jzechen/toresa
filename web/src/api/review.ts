/**
 * 终审队列与裁决端点（spec §7.3）：
 *   GET  /material/review-queue?limit=100   待审队列（管理端，挂 JWT）
 *   POST /material/assets/:assetID/decision publish/reject 一键裁决（管理端，挂 JWT）；
 *   note 为可空裁决理由（票 #120，spec material-lineage §6）
 * DTO 与 back/pkg/manager/dto/define.go 的 ReviewItemRsp / ReviewQueueRsp 保持一致。
 */
import { MATERIAL_BASE, getJSON, postJSON } from './client'

/** 待审素材卡片：素材与其源素材、Caption、生成参数对照 */
export interface ReviewItem {
  assetID: string
  sourceID: string
  variantNo: number
  mediaType: string
  status: string
  /** 生成参数对照 */
  profile: string
  model: string
  prompt: string
  seed: number
  /** 初筛评分（可选：初筛票提供时才有值） */
  score?: number
  createdAt: string
  /** 源素材对照（署名义务信息一并展示） */
  caption: string
  sourceTitle: string
  sourceURL: string
  sourceCreator: string
  sourceLicense: string
  attribution: string
  foreignLandingURL: string
}

export interface ReviewQueue {
  total: number
  items: ReviewItem[]
}

export type ReviewDecision = 'publish' | 'reject'

/** 变体大图（文件端点，匿名可访问，可直接作为 <img src>） */
export function assetFileURL(assetID: string): string {
  return `${MATERIAL_BASE}/assets/${encodeURIComponent(assetID)}/file`
}

export function listReviewQueue(limit = 100): Promise<ReviewQueue> {
  return getJSON<ReviewQueue>(`${MATERIAL_BASE}/review-queue?limit=${limit}`)
}

export function decideAsset(assetID: string, decision: ReviewDecision, note?: string): Promise<unknown> {
  // note 为可空裁决理由（票 #120，spec material-lineage §6）：不传 = 无理由，
  // 服务端照常记录审核人与时间
  const body = note ? { decision, note } : { decision }
  return postJSON(`${MATERIAL_BASE}/assets/${encodeURIComponent(assetID)}/decision`, body)
}
