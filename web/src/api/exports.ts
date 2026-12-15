/**
 * 批量导出端点（spec §7.4，票 #36）：
 *   POST /material/exports                  发起导出（异步打包，单包 ≤500 条且 ≤1 GiB）
 *   GET  /material/exports/:exportID        轮询打包状态（pending|packing|ready|failed）
 *   GET  /material/exports/:exportID/file   zip 流（素材文件 + metadata.json 清单）
 * 业务端匿名端点，无需登录态。DTO 与 back/pkg/manager/dto/define.go 保持一致。
 */
import { MATERIAL_BASE, getJSON, postJSON } from './client'
import i18n from '@/lib/i18n'

export type ExportStatus = 'pending' | 'packing' | 'ready' | 'failed'

export interface CreateExportRsp {
  exportID: string
}

export interface ExportRsp {
  exportID: string
  status: ExportStatus
  downloadURL: string
}

/** 单包条数上限（与后端绑定校验一致） */
export const EXPORT_COUNT_LIMIT = 500

export function createExport(assetIDs: string[]): Promise<CreateExportRsp> {
  return postJSON<CreateExportRsp>(`${MATERIAL_BASE}/exports`, { assetIDs })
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
