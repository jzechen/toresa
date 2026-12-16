/**
 * 源素材全过程详情页（票 #34、#53，spec §7.4）：
 * 素材库列表点开源素材进入，单请求 GET /material/trace/:sourceID 渲染全过程：
 * 源素材信息 → 采集任务 → 各改造任务（含失败与重试）→ 全部变体（含被拒）
 * → 终审裁决状态。被拒变体保留记录但不可通过文件端点访问。
 * 变体区数据来自变体列表端点 GET /material/sources/:sourceID/variants（票 #53），
 * 按改造批次（taskID）分组，便于比较一次改造批的多个再生成结果。
 */
import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useParams } from 'react-router-dom'
import {
  AssetRsp,
  MaterialTraceRsp,
  assetFileURL,
  getMaterialTrace,
  getSourceMaterial,
  listVariants,
  sourceThumbnailURL,
} from '../../api/library'
import { SourceMediaPreview } from '@/components/media/SourceMediaPreview'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'

/** 各状态 → 语言包键（status.* 组）；未知状态原样展示后端枚举 */
const SOURCE_STATUS_KEYS: Record<string, string> = {
  collected: 'status.source.collected',
  refining: 'status.source.refining',
  pending_review: 'status.source.pending_review',
}

const COLLECT_STATUS_KEYS: Record<string, string> = {
  pending: 'status.collect.pending',
  running: 'status.collect.running',
  succeeded: 'status.collect.succeeded',
  failed: 'status.collect.failed',
}

const REFINE_STATUS_KEYS: Record<string, string> = {
  pending: 'status.refine.pending',
  running: 'status.refine.running',
  succeeded: 'status.refine.succeeded',
  failed: 'status.refine.failed',
}

const ASSET_STATUS_KEYS: Record<string, string> = {
  pending_review: 'status.asset.pending_review',
  published: 'status.asset.published',
  rejected: 'status.asset.rejected',
}

function fmtTime(iso: string): string {
  const t = Date.parse(iso)
  return Number.isNaN(t) ? '-' : new Date(t).toLocaleString()
}

/** 键值对（dl 两列网格）：标签列灰、内容列可断行 */
function KV({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <>
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="m-0 break-words">{children}</dd>
    </>
  )
}

export default function SourceTracePage() {
  const { sourceID = '' } = useParams()
  const { t } = useTranslation()
  const [trace, setTrace] = useState<MaterialTraceRsp | null>(null)
  /** 全过程聚合失败时的降级数据：仅单条源素材详情（GET /sources/:sourceID） */
  const [fallback, setFallback] = useState<MaterialTraceRsp | null>(null)
  const [variants, setVariants] = useState<AssetRsp[]>([])
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')

  const load = useCallback(async () => {
    if (!sourceID) return
    setLoading(true)
    setError('')
    setFallback(null)
    try {
      // 全过程聚合与变体列表并行拉取（票 #53：变体区数据源为变体列表端点）；
      // 变体列表失败仅降级为空列表，不阻断全过程渲染（trace 曾单独可用）
      const [tRes, vRes] = await Promise.allSettled([getMaterialTrace(sourceID), listVariants(sourceID)])
      if (tRes.status === 'rejected') {
        // 聚合失败降级：单条详情可用时仅渲染源素材卡，不整体报错
        try {
          const s = await getSourceMaterial(sourceID)
          setFallback({ source: s, collect: null, refinements: [], assets: [] })
        } catch {
          throw tRes.reason
        }
        return
      }
      let value = tRes.value
      if (value.source == null) {
        // 聚合成功但 source 缺失：补拉单条详情兜底（同时避免 SourceCard 空引用）
        try {
          value = { ...value, source: await getSourceMaterial(sourceID) }
        } catch {
          // 详情也缺失：保持原样，由调用方按错误/空态呈现
        }
      }
      setTrace(value)
      setVariants(vRes.status === 'fulfilled' ? vRes.value.assets : [])
      if (vRes.status === 'rejected') {
        console.warn('load variants failed, render trace only:', vRes.reason)
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : t('trace.errLoad'))
    } finally {
      setLoading(false)
    }
  }, [sourceID, t])

  useEffect(() => {
    void load()
  }, [load])

  return (
    <div className="mx-auto w-full max-w-5xl">
      <div className="mb-2">
        <Link to="/" className="text-sm text-muted-foreground hover:text-foreground hover:underline">
          {t('trace.back')}
        </Link>
      </div>
      <h2 className="mb-4 text-xl font-semibold">{t('trace.title')}</h2>

      {loading && (
        <Card>
          <CardContent className="text-muted-foreground">{t('common.loading')}</CardContent>
        </Card>
      )}
      {error && (
        <Card>
          <CardContent className="flex flex-col items-start gap-2">
            <p className="text-sm text-destructive" role="alert">
              {error}
            </p>
            <Button variant="outline" size="sm" onClick={() => void load()}>
              {t('common.retry')}
            </Button>
          </CardContent>
        </Card>
      )}
      {!loading && !error && !trace && !fallback && (
        <Card>
          <CardContent className="text-muted-foreground">
            {sourceID ? t('trace.notFound') : t('trace.intro')}
          </CardContent>
        </Card>
      )}
      {trace && <TraceView trace={trace} variants={variants} />}
      {!trace && fallback && (
        <>
          <SourceCard trace={fallback} />
          <Card>
            <CardContent className="flex items-center gap-3">
              <p className="text-sm text-muted-foreground">{t('trace.detailFallback')}</p>
              <span className="flex-1" />
              <Button variant="outline" size="sm" onClick={() => void load()}>
                {t('common.retry')}
              </Button>
            </CardContent>
          </Card>
        </>
      )}
    </div>
  )
}

function TraceView({ trace, variants }: { trace: MaterialTraceRsp; variants: AssetRsp[] }) {
  const { t } = useTranslation()
  const { collect, refinements } = trace
  return (
    <>
      <SourceCard trace={trace} />
      {/* 源素材全模态预览（#114）：独立区块，素材详情页签化后可整体迁入「源素材」页签 */}
      <Card className="mb-4" data-testid="trace-source-preview">
        <CardContent>
          <h3 className="mb-2 text-base font-semibold">{t('trace.sourcePreview')}</h3>
          <SourceMediaPreview source={trace.source} />
        </CardContent>
      </Card>
      <CollectCard trace={trace} />
      <RefinementsCard refinements={refinements} />
      <VariantsCard batches={groupByBatch(variants)} refinements={refinements} />
      <p className="mt-3 text-xs text-muted-foreground">
        {t('trace.summary', { refinements: refinements.length, variants: variants.length })}
        {collect ? t('trace.summaryCollect', { id: collect.taskID }) : ''}
      </p>
    </>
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

/** 源素材信息：缩略图、署名义务（license/attribution）、Caption 与状态 */
function SourceCard({ trace }: { trace: MaterialTraceRsp }) {
  const { t } = useTranslation()
  const s = trace.source
  const statusKey = SOURCE_STATUS_KEYS[s.status]
  const label = statusKey ? t(statusKey) : s.status
  return (
    <Card className="mb-4" data-testid="trace-source">
      <CardContent className="flex gap-4">
        <div className="flex shrink-0">
          <img
            className="h-30 w-40 rounded-md bg-muted object-cover"
            src={sourceThumbnailURL(s.sourceID)}
            alt={s.title}
          />
        </div>
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-2">
            <h3 className="text-base font-semibold">{s.title || t('common.untitled')}</h3>
            <Badge variant={s.status === 'pending_review' ? 'default' : 'outline'}>{label}</Badge>
          </div>
          <div className="text-xs text-muted-foreground">
            {s.mediaType} · {t('trace.collectedAt', { time: fmtTime(s.collectedAt) })}
          </div>
          <dl className="mt-2.5 grid grid-cols-[72px_1fr] gap-x-3 gap-y-1 text-[13px]">
            <KV label={t('trace.labelCreator')}>
              {s.creatorURL ? (
                <a href={s.creatorURL} target="_blank" rel="noreferrer" className="break-all text-primary hover:underline">
                  {s.creator}
                </a>
              ) : (
                s.creator || '—'
              )}
            </KV>
            <KV label={t('common.license')}>
              {s.license}
              {s.licenseVersion ? ` ${s.licenseVersion}` : ''}
              {s.licenseURL && (
                <>
                  {' '}
                  <a href={s.licenseURL} target="_blank" rel="noreferrer" className="break-all text-primary hover:underline">
                    {t('trace.licenseStatement')}
                  </a>
                </>
              )}
            </KV>
            <KV label={t('common.attribution')}>{s.attribution || '—'}</KV>
            <KV label={t('common.source')}>
              <a
                href={s.foreignLandingURL || s.sourceURL}
                target="_blank"
                rel="noreferrer"
                className="break-all text-primary hover:underline"
              >
                {s.foreignLandingURL || s.sourceURL}
              </a>
            </KV>
            <KV label="Caption">{s.caption || <span className="text-muted-foreground">{t('trace.captionPending')}</span>}</KV>
          </dl>
          {s.refineError && <p className="text-sm text-destructive">{t('trace.refineError', { msg: s.refineError })}</p>}
        </div>
      </CardContent>
    </Card>
  )
}

/** 采集任务：来源链路第一环（collect 为 null 表示任务记录缺失） */
function CollectCard({ trace }: { trace: MaterialTraceRsp }) {
  const { t } = useTranslation()
  const c = trace.collect
  if (!c) {
    return (
      <Card className="mb-4" data-testid="trace-collect">
        <CardContent>
          <h3 className="mb-2 text-base font-semibold">{t('trace.collectTask')}</h3>
          <div className="text-xs text-muted-foreground">{t('trace.collectMissing')}</div>
        </CardContent>
      </Card>
    )
  }
  const statusKey = COLLECT_STATUS_KEYS[c.status]
  const label = statusKey ? t(statusKey) : c.status
  return (
    <Card className="mb-4" data-testid="trace-collect">
      <CardContent>
        <h3 className="mb-2 text-base font-semibold">{t('trace.collectTask')}</h3>
        <dl className="grid grid-cols-[72px_1fr] gap-x-3 gap-y-1 text-[13px]">
          <KV label={t('trace.labelTask')}>
            {c.taskID}{' '}
            <Badge
              variant={c.status === 'succeeded' ? 'default' : c.status === 'failed' ? 'destructive' : 'outline'}
            >
              {label}
            </Badge>
          </KV>
          <KV label={t('common.keyword')}>{c.keyword}</KV>
          <KV label={t('collect.licenses')}>
            {c.licenses && c.licenses.length > 0 ? c.licenses.join(', ') : '—'}
          </KV>
          <KV label={t('common.progress')}>
            {t('trace.collectProgress', {
              done: c.donePages,
              pages: c.pages,
              found: c.foundCount,
              saved: c.savedCount,
            })}
          </KV>
        </dl>
        {c.error && <p className="text-sm text-destructive">{c.error}</p>}
      </CardContent>
    </Card>
  )
}

/** 改造任务列表：涉及该源素材的全部任务（含失败与重试，按创建时间升序） */
function RefinementsCard({ refinements }: { refinements: MaterialTraceRsp['refinements'] }) {
  const { t } = useTranslation()
  return (
    <Card className="mb-4" data-testid="trace-refinements">
      <CardContent>
        <h3 className="mb-2 text-base font-semibold">{t('trace.refineHeading')}</h3>
        {refinements.length === 0 && <div className="text-xs text-muted-foreground">{t('trace.noRefinements')}</div>}
        {refinements.map((r, i) => {
          const statusKey = REFINE_STATUS_KEYS[r.status]
          const label = statusKey ? t(statusKey) : r.status
          return (
            <div
              key={r.taskID}
              className={`flex flex-col gap-1 py-2.5 ${i > 0 ? 'border-t' : ''} ${i === 0 ? 'pt-0' : ''}`}
            >
              <div className="flex items-center gap-2">
                <b>{r.taskID}</b>
                <Badge
                  variant={r.status === 'succeeded' ? 'default' : r.status === 'failed' ? 'destructive' : 'outline'}
                >
                  {label}
                </Badge>
                <span className="flex-1" />
                <span className="text-xs text-muted-foreground">
                  {t('library.refineMeta', {
                    caption: r.captionProfile,
                    generate: r.generateProfile,
                    variants: r.variantCount,
                  })}
                </span>
              </div>
              <div className="flex items-center gap-3 text-xs">
                <span>{t('common.progressCount', { done: r.doneCount, total: r.total })}</span>
                <span className="text-emerald-600 dark:text-emerald-400">
                  {t('common.succeededCount', { n: r.succeededCount })}
                </span>
                <span className={r.failedCount > 0 ? 'text-destructive' : 'text-muted-foreground'}>
                  {t('common.failedCount', { n: r.failedCount })}
                </span>
              </div>
              {r.error && <div className="text-xs text-destructive">{r.error}</div>}
            </div>
          )
        })}
      </CardContent>
    </Card>
  )
}

/** 全部变体（含被拒，来自变体列表端点，票 #53）：按改造批次分组展示，
 * 每批标注该次改造的生成配置，便于比较同一批的多个再生成结果 */
function VariantsCard({
  batches,
  refinements,
}: {
  batches: VariantBatch[]
  refinements: MaterialTraceRsp['refinements']
}) {
  const { t } = useTranslation()
  const total = batches.reduce((n, b) => n + b.assets.length, 0)
  return (
    <Card className="mb-4" data-testid="trace-assets">
      <CardContent>
        <h3 className="mb-2 text-base font-semibold">{t('trace.variants', { count: total })}</h3>
        {batches.length === 0 && <div className="text-xs text-muted-foreground">{t('trace.noVariants')}</div>}
        {batches.map((batch, i) => {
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
                  <AssetCard key={a.assetID} asset={a} />
                ))}
              </div>
            </div>
          )
        })}
      </CardContent>
    </Card>
  )
}

function AssetCard({ asset }: { asset: AssetRsp }) {
  const { t } = useTranslation()
  const statusKey = ASSET_STATUS_KEYS[asset.status]
  const label = statusKey ? t(statusKey) : asset.status
  const previewable = asset.status !== 'rejected'
  return (
    <div
      className="flex flex-col gap-1 rounded-md border p-2"
      data-testid="trace-asset"
    >
      {previewable ? (
        <img
          className="block h-[120px] w-full rounded bg-muted object-cover"
          src={assetFileURL(asset.assetID)}
          alt={t('trace.variantAlt', { no: asset.variantNo })}
          loading="lazy"
        />
      ) : (
        <div
          className="flex h-[120px] w-full items-center justify-center rounded bg-muted text-xs text-muted-foreground"
          title={t('trace.hiddenTitle')}
        >
          {t('trace.hidden')}
        </div>
      )}
      <div className="flex items-center gap-2">
        <Badge
          variant={asset.status === 'published' ? 'default' : asset.status === 'rejected' ? 'destructive' : 'outline'}
        >
          {label}
        </Badge>
        <span className="text-xs text-muted-foreground">#{asset.variantNo}</span>
        {asset.score > 0 && (
          <span className="text-xs text-muted-foreground">{t('trace.score', { score: asset.score.toFixed(2) })}</span>
        )}
      </div>
      {asset.rejectReason && (
        <div className="text-xs text-destructive">{t('trace.rejectReason', { reason: asset.rejectReason })}</div>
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
    </div>
  )
}
