/**
 * 采集任务端点（现有能力复用，无后端新增）：
 *   POST /material/collections        创建采集任务
 *   GET  /material/collections/:taskID 查询任务进度
 * DTO 与 back/pkg/manager/dto/define.go 保持一致。
 */
import { MATERIAL_BASE, getJSON, postJSON } from './client'

export type CollectMediaType = 'image' | 'audio' | 'video' | 'model'

export interface CreateCollectTaskReq {
  /** 检索关键词 */
  keyword: string
  /** 翻页上限，1~12（Openverse 单 query 最多可见约 12 页） */
  pages: number
  /** 许可范围（Openverse 许可代码；仅 openverse 任务生效） */
  licenses: string[]
  /** 素材类型：缺省 image；audio 走 Openverse 音频端点（#63）、video/model 走专用源（#73） */
  mediaType?: CollectMediaType
  /** 专用来源：video=nasa|archive|commons（缺省 nasa）、model=polyhaven（仅此一值） */
  source?: string
}

export interface CreateCollectTaskRsp {
  taskID: string
}

export interface CollectTaskRsp {
  taskID: string
  /** pending | running | succeeded | failed（mdb/items.go） */
  status: string
  /** image | audio | video | model（#63/#73 后返回） */
  mediaType?: string
  /** openverse | nasa | archive | commons | polyhaven */
  source?: string
  keyword: string
  pages: number
  donePages: number
  foundCount: number
  savedCount: number
  /** 历史任务/专用源任务可能缺省（licenses 仅 openverse 任务生效） */
  licenses?: string[]
  error?: string
}

export interface ListCollectTasksRsp {
  tasks: CollectTaskRsp[]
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

/** 近期采集任务（创建时间倒序，缺省 20 条）：采集页任务面板数据源，
 * 进行中与历史任务同列可见，含 agent 经工具创建的任务。 */
export function listCollectTasks(limit = 20): Promise<ListCollectTasksRsp> {
  const q = new URLSearchParams({ limit: String(limit) })
  return getJSON<ListCollectTasksRsp>(`${MATERIAL_BASE}/collections?${q.toString()}`)
}
