/**
 * 已上架素材端点（spec §7.2：GET /material/assets + 排序/搜索扩展）：
 *   GET  /material/assets                  浏览已上架（keyword/mediaType/license/sortBy/order/offset/limit）
 *   GET  /material/assets/:assetID/file    素材文件本体（网格缩略图与详情大图 <img> 直引）
 * DTO 与 back/pkg/manager/dto/define.go 保持一致。
 */
import { MATERIAL_BASE, getJSON } from './client'

export interface BrowseAssetsReq {
  /** 关键词：prompt（变体）/ title（源素材）模糊、大小写不敏感 */
  keyword?: string
  /** 媒体类型：image（音频/视频预留） */
  mediaType?: string
  /** 许可范围，多值逗号分隔（Openverse 许可代码） */
  license?: string
  /** 排序键：createdAt（默认）| score */
  sortBy?: 'createdAt' | 'score'
  /** 排序方向：asc | desc（默认 desc） */
  order?: 'asc' | 'desc'
  offset?: number
  /** 1~200 */
  limit?: number
}

export interface PublishedAsset {
  assetID: string
  sourceID: string
  mediaType: string
  variantNo: number
  status: string
  /** 生成参数（详情页展示） */
  profile: string
  model: string
  prompt: string
  seed: number
  /** 初筛美学分（未启用初筛时为 0） */
  score?: number
  downloadURL: string
  fileURL: string
  /** 3D 快照端点地址（票 #113，路由层补全）：model-viewer 加载失败时回退；
   * 非 3D 变体请求该端点 404 */
  snapshotURL?: string
  createdAt: string
  /** Caption 来自源素材（改造阶段生成，ADR-0003） */
  caption: string
  /** 许可证与署名（署名义务，ADR-0001） */
  license: string
  licenseVersion: string
  licenseURL: string
  creator: string
  creatorURL: string
  attribution: string
  sourceURL: string
  foreignLandingURL: string
}

export interface BrowseAssetsRsp {
  total: number
  assets: PublishedAsset[]
}

export function browseAssets(req: BrowseAssetsReq): Promise<BrowseAssetsRsp> {
  const q = new URLSearchParams()
  if (req.keyword) q.set('keyword', req.keyword)
  if (req.mediaType) q.set('mediaType', req.mediaType)
  if (req.license) q.set('license', req.license)
  if (req.sortBy) q.set('sortBy', req.sortBy)
  if (req.order) q.set('order', req.order)
  if (req.offset) q.set('offset', String(req.offset))
  if (req.limit) q.set('limit', String(req.limit))
  const qs = q.toString()
  return getJSON<BrowseAssetsRsp>(`${MATERIAL_BASE}/assets${qs ? `?${qs}` : ''}`)
}

/** 素材文件端点 URL（<img src> 直引） */
export function assetFileURL(assetID: string): string {
  return `${MATERIAL_BASE}/assets/${encodeURIComponent(assetID)}/file`
}
