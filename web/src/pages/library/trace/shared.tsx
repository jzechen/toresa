/** 溯源页共享常量与小组件（勾选键、状态文案键、键值对行）。 */
import type { ExportItem } from '@/api/exports'

export const SELECT_CLS =
  'h-9 rounded-md border border-input bg-transparent px-2 text-sm outline-none focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50'

/** 导出勾选框（先例：PublishedGridPage 的卡片勾选与列表勾选） */
export const CHECK_CLS = 'size-4 cursor-pointer accent-[var(--primary)]'

/** 各状态 → 语言包键（status.* 组）；未知状态原样展示后端枚举 */
export const SOURCE_STATUS_KEYS: Record<string, string> = {
  collected: 'status.source.collected',
  refining: 'status.source.refining',
  pending_review: 'status.source.pending_review',
}

export const COLLECT_STATUS_KEYS: Record<string, string> = {
  pending: 'status.collect.pending',
  running: 'status.collect.running',
  succeeded: 'status.collect.succeeded',
  failed: 'status.collect.failed',
}

export const REFINE_STATUS_KEYS: Record<string, string> = {
  pending: 'status.refine.pending',
  running: 'status.refine.running',
  succeeded: 'status.refine.succeeded',
  failed: 'status.refine.failed',
}

export const ATTEMPT_STATUS_KEYS: Record<string, string> = {
  pending: 'status.attempt.pending',
  running: 'status.attempt.running',
  succeeded: 'status.attempt.succeeded',
  failed: 'status.attempt.failed',
}

export const ASSET_STATUS_KEYS: Record<string, string> = {
  pending_review: 'status.asset.pending_review',
  published: 'status.asset.published',
  rejected: 'status.asset.rejected',
  superseded: 'status.asset.superseded',
}

/** 导出选择项的稳定键（勾选状态判等用）：caption 带尝试号 */
export function exportItemKey(item: ExportItem): string {
  return item.kind === 'caption' && item.attempt
    ? `caption:${item.id}:${item.attempt}`
    : `${item.kind}:${item.id}`
}

/** 键值对（dl 两列网格）：标签列灰、内容列可断行 */
export function KV({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <>
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="m-0 break-words">{children}</dd>
    </>
  )
}
