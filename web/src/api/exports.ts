/**
 * 批量导出端点（票 #36 引入；票 #118 扩展为按谱系选择，spec material-lineage §4）：
 *   POST /material/exports                  发起导出（items 契约，旧 assetIDs 兼容；异步打包，单包 ≤500 项且 ≤1 GiB）
 *   GET  /material/exports/:exportID        轮询打包状态（pending|packing|ready|failed）
 *   GET  /material/exports/:exportID/file   zip 流（按谱系组织的阶段产物 + manifest.json 清单）
 * 业务端匿名端点，无需登录态。DTO 与 back/pkg/manager/dto/define.go 保持一致。
 */
import { MATERIAL_BASE, getJSON, postJSON } from './client'
import i18n from '@/lib/i18n'

export type ExportStatus = 'pending' | 'packing' | 'ready' | 'failed'

/** 导出选择项类别（spec material-lineage §4.1）：谱系阶段产物 */
export type ExportItemKind = 'source' | 'caption' | 'variant' | 'snapshot'

/** 导出选择项：caption 的 attempt 指第几次尝试（缺省最新）；
 * variant/snapshot 的 attempt 随素材文档，请求可不带 */
export interface ExportItem {
  kind: ExportItemKind
  id: string
  attempt?: number
}

export interface CreateExportReq {
  /** 按谱系勾选的阶段产物（票 #118） */
  items?: ExportItem[]
  /** 旧契约（票 #36）：等价于一组 variant 项，后端归一合并 */
  assetIDs?: string[]
  /** 补全选中项的上游（源文件与对应尝试 caption），缺省 true */
  includeUpstream?: boolean
  /** 完整谱系（票 #119）：选中 source 时带入该源全部尝试的变体/快照/caption/日志，缺省 false */
  includeDownstream?: boolean
  /** 随包附流程日志（每源一份 JSONL），缺省 true */
  includeLogs?: boolean
}

export interface CreateExportRsp {
  exportID: string
}

export interface ExportRsp {
  exportID: string
  status: ExportStatus
  downloadURL: string
  /** 打包警告（图片源归档失败等，票 #119：与 manifest.warnings 同步），无警告缺省 */
  warnings?: string[]
}

/** 单包选择项上限（与后端绑定校验一致） */
export const EXPORT_COUNT_LIMIT = 500

export function createExport(req: CreateExportReq): Promise<CreateExportRsp> {
  return postJSON<CreateExportRsp>(`${MATERIAL_BASE}/exports`, req)
}

export function getExport(exportID: string): Promise<ExportRsp> {
  return getJSON<ExportRsp>(`${MATERIAL_BASE}/exports/${encodeURIComponent(exportID)}`)
}

/** 轮询直到终态（ready/failed），间隔 intervalMs，超过 timeoutMs 抛错。 */
export async function pollExportUntilDone(
  exportID: string,
  opts?: { intervalMs?: number; timeoutMs?: number },
): Promise<ExportRsp> {
  const intervalMs = opts?.intervalMs ?? 1000
  const timeoutMs = opts?.timeoutMs ?? 5 * 60 * 1000
  const deadline = Date.now() + timeoutMs
  for (;;) {
    const rsp = await getExport(exportID)
    if (rsp.status === 'ready' || rsp.status === 'failed') return rsp
    if (Date.now() > deadline) throw new Error(i18n.t('error.exportTimeout'))
    await new Promise((resolve) => setTimeout(resolve, intervalMs))
  }
}
