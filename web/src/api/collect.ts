/**
 * 采集任务端点（现有能力复用，无后端新增）：
 *   POST /material/collections        创建采集任务
 *   GET  /material/collections/:taskID 查询任务进度
 * DTO 与 back/pkg/manager/dto/define.go 保持一致。
 */
import { MATERIAL_BASE, getJSON, postJSON } from './client'

export interface CreateCollectTaskReq {
  /** 检索关键词 */
  keyword: string
  /** 翻页上限，1~12（Openverse 单 query 最多可见约 12 页） */
  pages: number
  /** 许可范围（Openverse 许可代码） */
  licenses: string[]
}

export interface CreateCollectTaskRsp {
  taskID: string
}

export interface CollectTaskRsp {
  taskID: string
  /** pending | running | succeeded | failed（mdb/items.go） */
  status: string
  keyword: string
  pages: number
  donePages: number
  foundCount: number
  savedCount: number
  licenses: string[]
  error?: string
}

/** 任务终态：succeeded / failed 之后进度不再变化 */
export function isTerminal(status: string): boolean {
  return status === 'succeeded' || status === 'failed'
}

export function createCollectTask(req: CreateCollectTaskReq): Promise<CreateCollectTaskRsp> {
  return postJSON<CreateCollectTaskRsp>(`${MATERIAL_BASE}/collections`, req)
}

export function getCollectTask(taskID: string): Promise<CollectTaskRsp> {
  return getJSON<CollectTaskRsp>(`${MATERIAL_BASE}/collections/${encodeURIComponent(taskID)}`)
}
