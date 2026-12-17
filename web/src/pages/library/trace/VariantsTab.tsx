/** 溯源页改造产物页签：尝试选择、变体卡片与全模态预览弹窗。 */
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import type { AssetRsp, MaterialTraceRsp, SourceAttemptRsp } from '@/api/library'
import { assetFileURL, assetSnapshotURL } from '@/api/library'
import type { ExportItem } from '@/api/exports'
import { resolveAPIURL } from '@/api/client'
import { fmtTime } from '@/components/library/EventTimeline'
import { MediaPreview } from '@/components/library/MediaPreview'
import { Badge } from '@/components/ui/badge'
import { Card, CardContent } from '@/components/ui/card'
import { DialogTitle } from '@/components/ui/dialog'
import { ASSET_STATUS_KEYS, CHECK_CLS, SELECT_CLS, exportItemKey } from './shared'

/** 变体归属的尝试号：缺省/异常数据（attempt 缺失）视为 1（存量回填语义） */
export function assetAttempt(a: AssetRsp): number {
  return a.attempt > 0 ? a.attempt : 1
}

/** 可选尝试号列表（降序，最新在前）：以 trace.attempts 为主，缺尝试文档的
 * 存量源素材按变体上的 attempt 值兜底推出，保证选择器总有可选项 */
export function deriveAttemptOptions(attempts: SourceAttemptRsp[], variants: AssetRsp[]): number[] {
  const set = new Set<number>()
  for (const a of attempts) {
    if (a.attempt > 0) set.add(a.attempt)
  }
  for (const v of variants) {
    set.add(assetAttempt(v))
  }
  return [...set].sort((x, y) => y - x)
}

/** 尝试选择器：原生 select（本项目无 select 组件，先例：LibraryPage 的
 * 媒体类型/方式选择），最新尝试在前，缺省选中最新 */
export function AttemptSelect({
  attempts,
  variants,
  activeAttempt,
  onChange,
}: {
  attempts: SourceAttemptRsp[]
  variants: AssetRsp[]
  activeAttempt: number | null
  onChange: (attempt: number) => void
}) {
  const { t } = useTranslation()
  const options = deriveAttemptOptions(attempts, variants)
  const current = activeAttempt ?? options[0]
  if (options.length === 0) return null
  return (
    <label className="flex items-center gap-2 text-sm">
      <span className="text-muted-foreground">{t('trace.attemptSelector')}</span>
      <select
        className={SELECT_CLS}
        value={current}
        data-testid="trace-attempt-select"
        onChange={(e) => onChange(Number(e.target.value))}
      >
        {options.map((n) => (
          <option key={n} value={n}>
            {t('trace.attempt', { n })}
          </option>
        ))}
      </select>
    </label>
  )
}

/** 一次改造批产出的全部变体：同一改造任务（taskID）下的变体为一组 */
interface VariantBatch {
  taskID: string
  assets: AssetRsp[]
}

/** 按改造批次分组，保持变体列表端点的 variantNo 升序与批次首现顺序 */
function groupByBatch(assets: AssetRsp[]): VariantBatch[] {
  const batches: VariantBatch[] = []
  const byTask = new Map<string, VariantBatch>()
  for (const a of assets) {
    let batch = byTask.get(a.taskID)
    if (!batch) {
      batch = { taskID: a.taskID, assets: [] }
      byTask.set(a.taskID, batch)
      batches.push(batch)
    }
    batch.assets.push(a)
  }
  return batches
}

/** 当前尝试的变体（票 #115：尝试选择器缺省最新；含被拒与被取代，票 #113 起
 * 可见可预览）：按改造批次分组展示，每批标注该次改造的生成配置，便于比较
 * 同一批的多个再生成结果。历史尝试的变体状态如实标注（已被取代等）。
 * 票 #118 起变体卡片可勾选导出（勾选不触发预览） */
export function VariantsCard({
  variants,
  attempts,
  activeAttempt,
  onAttemptChange,
  refinements,
  onPreview,
  selected,
  onToggle,
}: {
  variants: AssetRsp[]
  attempts: SourceAttemptRsp[]
  activeAttempt: number | null
  onAttemptChange: (attempt: number | null) => void
  refinements: MaterialTraceRsp['refinements']
  onPreview: (asset: AssetRsp) => void
  selected: ExportItem[]
  onToggle: (item: ExportItem) => void
}) {
  const { t } = useTranslation()
  const options = deriveAttemptOptions(attempts, variants)
  const current = activeAttempt ?? options[0]
  const shown = variants.filter((a) => assetAttempt(a) === current)
  const shownBatches = groupByBatch(shown)
  const variantChecked = (assetID: string) =>
    selected.some((it) => exportItemKey(it) === `variant:${assetID}`)
  return (
    <Card className="mb-4" data-testid="trace-assets">
      <CardContent>
        <div className="mb-2 flex flex-wrap items-center gap-3">
          <h3 className="text-base font-semibold">{t('trace.variants', { count: shown.length })}</h3>
          <span className="flex-1" />
          <AttemptSelect attempts={attempts} variants={variants} activeAttempt={activeAttempt} onChange={onAttemptChange} />
        </div>
        {current != null && current !== (attempts[0]?.attempt ?? options[0]) && (
          <p className="mb-2 text-xs text-muted-foreground">{t('trace.attemptHistoryHint')}</p>
        )}
        {shownBatches.length === 0 && <div className="text-xs text-muted-foreground">{t('trace.noVariants')}</div>}
        {shownBatches.map((batch, i) => {
          // 批次可能找不到对应改造任务记录（历史数据），配置信息缺省不显示
          const refinement = refinements.find((r) => r.taskID === batch.taskID)
          return (
            <div
              key={batch.taskID}
              className={`py-2.5 ${i > 0 ? 'border-t' : ''} ${i === 0 ? 'pt-0' : ''}`}
            >
              <div className="mb-2 flex items-center gap-2">
                <b className="text-sm">{t('trace.batch', { id: batch.taskID })}</b>
                <span className="text-xs text-muted-foreground">
                  {refinement
                    ? t('trace.batchMeta', {
                        caption: refinement.captionProfile,
                        generate: refinement.generateProfile,
                        variants: refinement.variantCount,
                      })
                    : t('trace.batchOutput', { count: batch.assets.length })}
                </span>
              </div>
              <div className="grid grid-cols-[repeat(auto-fill,minmax(200px,1fr))] gap-3">
                {batch.assets.map((a) => (
                  <div key={a.assetID} className="relative">
                    {/* 勾选导出（票 #118）：覆盖在卡片左上角，点击不触发预览 */}
                    <input
                      type="checkbox"
                      className={`absolute top-2 left-2 z-2 ${CHECK_CLS}`}
                      data-testid="trace-export-variant"
                      aria-label={t('trace.exportSelectVariant', { no: a.variantNo })}
                      checked={variantChecked(a.assetID)}
                      onChange={() => onToggle({ kind: 'variant', id: a.assetID })}
                    />
                    <AssetCard asset={a} onPreview={onPreview} />
                  </div>
                ))}
              </div>
            </div>
          )
        })}
      </CardContent>
    </Card>
  )
}

/** 变体文件/快照的可直连地址：优先后端下发的 URL（路由层补全），兜底本端构造。
 * 快照地址仅在 3D 变体加载失败时被请求（非 3D 传了也不会被请求） */
function variantFileURL(asset: AssetRsp): string {
  return resolveAPIURL(asset.fileURL || assetFileURL(asset.assetID))
}

function variantSnapshotURL(asset: AssetRsp): string {
  return resolveAPIURL(asset.snapshotURL || assetSnapshotURL(asset.assetID))
}

/** 变体卡片：缩略图（按媒体类型）+ 状态/分数/参数/prompt；点击进全模态预览弹窗。
 * 已淘汰变体同样展示（destructive 徽标 + 淘汰原因），不再隐藏 */
function AssetCard({ asset, onPreview }: { asset: AssetRsp; onPreview: (asset: AssetRsp) => void }) {
  const { t } = useTranslation()
  return (
    <button
      type="button"
      className="flex cursor-pointer flex-col gap-1 rounded-md border p-2 text-left transition-colors hover:border-primary"
      data-testid="trace-asset"
      onClick={() => onPreview(asset)}
      title={t('trace.previewHint')}
    >
      <VariantThumb asset={asset} />
      <div className="flex items-center gap-2">
        <AssetStatusBadge status={asset.status} />
        <span className="text-xs text-muted-foreground">#{asset.variantNo}</span>
        {asset.score > 0 && (
          <span className="text-xs text-muted-foreground">{t('trace.score', { score: asset.score.toFixed(2) })}</span>
        )}
      </div>
      {asset.rejectReason && (
        <div className="text-xs text-destructive">{t('trace.rejectReason', { reason: asset.rejectReason })}</div>
      )}
      {asset.reviewedBy && (
        <div className="text-xs text-muted-foreground">
          {t('trace.reviewedBy', {
            reviewer: asset.reviewedBy,
            time: asset.reviewedAt ? fmtTime(asset.reviewedAt) : '',
          })}
          {asset.reviewNote && <div className="truncate">{t('trace.reviewNote', { note: asset.reviewNote })}</div>}
        </div>
      )}
      <div className="truncate text-xs text-muted-foreground">
        {asset.profile} · {asset.model} · seed {asset.seed}
      </div>
      <div className="line-clamp-2 text-xs text-muted-foreground" title={asset.prompt}>
        {asset.prompt}
      </div>
      <div className="truncate text-xs text-muted-foreground">
        {t('trace.taskTime', { id: asset.taskID, time: fmtTime(asset.createdAt) })}
      </div>
    </button>
  )
}

/** 卡片缩略图：image 直出；video 取首帧（静音不加载全片）；audio/未产快照的
 * model 用占位块（完整播放器在弹窗内） */
function VariantThumb({ asset }: { asset: AssetRsp }) {
  const { t } = useTranslation()
  const mediaType = asset.mediaType || 'image'
  const thumbCls = 'block h-[120px] w-full rounded bg-muted object-cover'
  if (mediaType === 'audio') {
    return (
      <div className="flex h-[120px] w-full items-center justify-center rounded bg-muted text-xs text-muted-foreground">
        {t('trace.audioThumb')}
      </div>
    )
  }
  if (mediaType === 'video') {
    return <video className={thumbCls} src={variantFileURL(asset)} muted preload="metadata" />
  }
  if (mediaType === 'model') {
    return <ModelThumb asset={asset} />
  }
  return <ImageThumb asset={asset} thumbCls={thumbCls} />
}

/** 3D 卡片缩略图：快照优先，缺失/加载失败降级占位（交互式预览在弹窗内） */
function ModelThumb({ asset }: { asset: AssetRsp }) {
  const { t } = useTranslation()
  const [failed, setFailed] = useState(false)
  const snapshot = variantSnapshotURL(asset)
  if (snapshot && !failed) {
    return (
      <img
        className="block h-[120px] w-full rounded bg-muted object-cover"
        src={snapshot}
        alt={t('trace.variantAlt', { no: asset.variantNo })}
        loading="lazy"
        onError={() => setFailed(true)}
      />
    )
  }
  return (
    <div className="flex h-[120px] w-full items-center justify-center rounded bg-muted text-xs text-muted-foreground">
      {t('trace.modelThumb')}
    </div>
  )
}

/** 图片卡片缩略图：对象缺失/加载失败时降级占位，不留破图 */
function ImageThumb({ asset, thumbCls }: { asset: AssetRsp; thumbCls: string }) {
  const { t } = useTranslation()
  const [failed, setFailed] = useState(false)
  if (failed) {
    return (
      <div className="flex h-[120px] w-full items-center justify-center rounded bg-muted text-xs text-muted-foreground">
        {t('preview.unavailable')}
      </div>
    )
  }
  return (
    <img
      className={thumbCls}
      src={variantFileURL(asset)}
      alt={t('trace.variantAlt', { no: asset.variantNo })}
      loading="lazy"
      onError={() => setFailed(true)}
    />
  )
}

/** 变体状态徽标：published 默认、rejected 红淘汰、superseded 次要灰、
 * pending_review 描边 */
function AssetStatusBadge({ status }: { status: string }) {
  const { t } = useTranslation()
  const key = ASSET_STATUS_KEYS[status]
  const variant = status === 'published' ? 'default' : status === 'rejected' ? 'destructive' : status === 'superseded' ? 'secondary' : 'outline'
  return (
    <Badge variant={variant}>
      {key ? t(key) : status}
    </Badge>
  )
}

/** 变体详情弹窗：全模态播放器（3D 可旋转，失败回退快照）+ 生成参数与初筛结果 */
export function VariantDetail({ asset }: { asset: AssetRsp }) {
  const { t } = useTranslation()
  return (
    <CardContent className="flex flex-col gap-3">
      <div className="flex items-center gap-2">
        <DialogTitle className="text-sm">{t('trace.variantNo', { no: asset.variantNo })}</DialogTitle>
        <AssetStatusBadge status={asset.status} />
        <Badge variant="outline">{asset.mediaType || 'image'}</Badge>
      </div>
      <MediaPreview
        mediaType={asset.mediaType || 'image'}
        fileURL={variantFileURL(asset)}
        snapshotURL={variantSnapshotURL(asset)}
        alt={t('trace.variantAlt', { no: asset.variantNo })}
      />
      {asset.rejectReason && (
        <p className="text-sm text-destructive">{t('trace.rejectReason', { reason: asset.rejectReason })}</p>
      )}
      <dl className="text-sm">
        {asset.prompt && (
          <>
            <dt className="mt-2 mb-0.5 text-xs text-muted-foreground">{t('published.promptLabel')}</dt>
            <dd className="m-0">{asset.prompt}</dd>
          </>
        )}
        <dt className="mt-2 mb-0.5 text-xs text-muted-foreground">{t('common.genParams')}</dt>
        <dd className="m-0 flex flex-wrap gap-1">
          <Badge variant="secondary">{asset.profile}</Badge> <Badge variant="secondary">{asset.model}</Badge>{' '}
          <Badge variant="secondary">seed {asset.seed}</Badge>
          {asset.score > 0 && <Badge variant="secondary">★ {asset.score.toFixed(1)}</Badge>}
        </dd>
        <dt className="mt-2 mb-0.5 text-xs text-muted-foreground">{t('published.publishedAt')}</dt>
        <dd className="m-0">{t('trace.taskTime', { id: asset.taskID, time: fmtTime(asset.createdAt) })}</dd>
        {asset.reviewedBy && (
          <>
            <dt className="mt-2 mb-0.5 text-xs text-muted-foreground">{t('trace.audit')}</dt>
            <dd className="m-0">
              {t('trace.reviewedBy', {
                reviewer: asset.reviewedBy,
                time: asset.reviewedAt ? fmtTime(asset.reviewedAt) : '',
              })}
              {asset.reviewNote && (
                <span className="block break-words text-muted-foreground">
                  {t('trace.reviewNote', { note: asset.reviewNote })}
                </span>
              )}
            </dd>
          </>
        )}
      </dl>
    </CardContent>
  )
}
