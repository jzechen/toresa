/**
 * 源素材全过程详情页（票 #34、#53，spec §7.4）：
 * 素材库列表点开源素材进入，单请求 GET /material/trace/:sourceID 渲染全过程：
 * 源素材信息 → 采集任务 → 各改造任务（含失败与重试）→ 全部变体（含被拒）
 * → 终审裁决状态。被拒变体保留记录但不可通过文件端点访问。
 * 变体区数据来自变体列表端点 GET /material/sources/:sourceID/variants（票 #53），
 * 按改造批次（taskID）分组，便于比较一次改造批的多个再生成结果。
 */
import { useCallback, useEffect, useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import {
  AssetRsp,
  MaterialTraceRsp,
  assetFileURL,
  getMaterialTrace,
  listVariants,
  sourceThumbnailURL,
} from '../../api/library'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'

const SOURCE_STATUS_LABELS: Record<string, string> = {
  collected: '已采集',
  refining: '改造中',
  pending_review: '待审',
}

const COLLECT_STATUS_LABELS: Record<string, string> = {
  pending: '排队中',
  running: '采集中',
  succeeded: '已完成',
  failed: '失败',
}

const REFINE_STATUS_LABELS: Record<string, string> = {
  pending: '排队中',
  running: '改造中',
  succeeded: '已完成',
  failed: '存在失败',
}

const ASSET_STATUS_LABELS: Record<string, string> = {
  pending_review: '待审',
  published: '已上架',
  rejected: '已淘汰',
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
  const [trace, setTrace] = useState<MaterialTraceRsp | null>(null)
  const [variants, setVariants] = useState<AssetRsp[]>([])
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')

  const load = useCallback(async () => {
    if (!sourceID) return
    setLoading(true)
    setError('')
    try {
      // 全过程聚合与变体列表并行拉取（票 #53：变体区数据源为变体列表端点）；
      // 变体列表失败仅降级为空列表，不阻断全过程渲染（trace 曾单独可用）
      const [tRes, vRes] = await Promise.allSettled([getMaterialTrace(sourceID), listVariants(sourceID)])
      if (tRes.status === 'rejected') {
        throw tRes.reason
      }
      setTrace(tRes.value)
      setVariants(vRes.status === 'fulfilled' ? vRes.value.assets : [])
      if (vRes.status === 'rejected') {
        console.warn('load variants failed, render trace only:', vRes.reason)
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : '加载全过程详情失败')
    } finally {
      setLoading(false)
    }
  }, [sourceID])

  useEffect(() => {
    void load()
  }, [load])

  return (
    <div className="mx-auto w-full max-w-5xl">
      <div className="mb-2">
        <Link to="/" className="text-sm text-muted-foreground hover:text-foreground hover:underline">
          ← 返回素材库
        </Link>
      </div>
      <h2 className="mb-4 text-xl font-semibold">素材全过程</h2>

      {loading && (
        <Card>
          <CardContent className="text-muted-foreground">加载中…</CardContent>
        </Card>
      )}
      {error && (
        <Card>
          <CardContent className="flex flex-col items-start gap-2">
            <p className="text-sm text-destructive" role="alert">
              {error}
            </p>
            <Button variant="outline" size="sm" onClick={() => void load()}>
              重试
            </Button>
          </CardContent>
        </Card>
      )}
      {!loading && !error && !trace && (
        <Card>
          <CardContent className="text-muted-foreground">
            {sourceID
              ? '未找到该源素材。'
              : '从素材库点开源素材，查看它的采集 → 改造 → 上架全过程。'}
          </CardContent>
        </Card>
      )}
      {trace && <TraceView trace={trace} variants={variants} />}
    </div>
  )
}

function TraceView({ trace, variants }: { trace: MaterialTraceRsp; variants: AssetRsp[] }) {
  const { collect, refinements } = trace
  return (
    <>
      <SourceCard trace={trace} />
      <CollectCard trace={trace} />
      <RefinementsCard refinements={refinements} />
      <VariantsCard batches={groupByBatch(variants)} refinements={refinements} />
      <p className="mt-3 text-xs text-muted-foreground">
        全过程共 {refinements.length} 个改造任务 · {variants.length} 个变体
        {collect ? ` · 采集任务 ${collect.taskID}` : ''}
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
  const s = trace.source
  const label = SOURCE_STATUS_LABELS[s.status] ?? s.status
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
            <h3 className="text-base font-semibold">{s.title || '（无标题）'}</h3>
            <Badge variant={s.status === 'pending_review' ? 'default' : 'outline'}>{label}</Badge>
          </div>
          <div className="text-xs text-muted-foreground">
            {s.mediaType} · 采集于 {fmtTime(s.collectedAt)}
          </div>
          <dl className="mt-2.5 grid grid-cols-[72px_1fr] gap-x-3 gap-y-1 text-[13px]">
            <KV label="作者">
              {s.creatorURL ? (
                <a href={s.creatorURL} target="_blank" rel="noreferrer" className="break-all text-primary hover:underline">
                  {s.creator}
                </a>
              ) : (
                s.creator || '—'
              )}
            </KV>
            <KV label="许可">
              {s.license}
              {s.licenseVersion ? ` ${s.licenseVersion}` : ''}
              {s.licenseURL && (
                <>
                  {' '}
                  <a href={s.licenseURL} target="_blank" rel="noreferrer" className="break-all text-primary hover:underline">
                    许可声明
                  </a>
                </>
              )}
            </KV>
            <KV label="署名">{s.attribution || '—'}</KV>
            <KV label="来源">
              <a
                href={s.foreignLandingURL || s.sourceURL}
                target="_blank"
                rel="noreferrer"
                className="break-all text-primary hover:underline"
              >
                {s.foreignLandingURL || s.sourceURL}
              </a>
            </KV>
            <KV label="Caption">{s.caption || <span className="text-muted-foreground">尚未生成</span>}</KV>
          </dl>
          {s.refineError && <p className="text-sm text-destructive">改造失败：{s.refineError}</p>}
        </div>
      </CardContent>
    </Card>
  )
}

/** 采集任务：来源链路第一环（collect 为 null 表示任务记录缺失） */
function CollectCard({ trace }: { trace: MaterialTraceRsp }) {
  const c = trace.collect
  if (!c) {
    return (
      <Card className="mb-4" data-testid="trace-collect">
        <CardContent>
          <h3 className="mb-2 text-base font-semibold">采集任务</h3>
          <div className="text-xs text-muted-foreground">采集任务记录缺失。</div>
        </CardContent>
      </Card>
    )
  }
  const label = COLLECT_STATUS_LABELS[c.status] ?? c.status
  return (
    <Card className="mb-4" data-testid="trace-collect">
      <CardContent>
        <h3 className="mb-2 text-base font-semibold">采集任务</h3>
        <dl className="grid grid-cols-[72px_1fr] gap-x-3 gap-y-1 text-[13px]">
          <KV label="任务">
            {c.taskID}{' '}
            <Badge
              variant={c.status === 'succeeded' ? 'default' : c.status === 'failed' ? 'destructive' : 'outline'}
            >
              {label}
            </Badge>
          </KV>
          <KV label="关键词">{c.keyword}</KV>
          <KV label="许可范围">{c.licenses.join(', ')}</KV>
          <KV label="进度">
            第 {c.donePages} / {c.pages} 页 · 命中 {c.foundCount} · 入库 {c.savedCount}
          </KV>
        </dl>
        {c.error && <p className="text-sm text-destructive">{c.error}</p>}
      </CardContent>
    </Card>
  )
}

/** 改造任务列表：涉及该源素材的全部任务（含失败与重试，按创建时间升序） */
function RefinementsCard({ refinements }: { refinements: MaterialTraceRsp['refinements'] }) {
  return (
    <Card className="mb-4" data-testid="trace-refinements">
      <CardContent>
        <h3 className="mb-2 text-base font-semibold">改造任务</h3>
        {refinements.length === 0 && <div className="text-xs text-muted-foreground">尚未改造。</div>}
        {refinements.map((r, i) => {
          const label = REFINE_STATUS_LABELS[r.status] ?? r.status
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
                  Caption: {r.captionProfile} · 生成: {r.generateProfile} · 变体数 {r.variantCount}
                </span>
              </div>
              <div className="flex items-center gap-3 text-xs">
                <span>
                  进度 {r.doneCount} / {r.total}
                </span>
                <span className="text-emerald-600 dark:text-emerald-400">成功 {r.succeededCount}</span>
                <span className={r.failedCount > 0 ? 'text-destructive' : 'text-muted-foreground'}>
                  失败 {r.failedCount}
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
  const total = batches.reduce((n, b) => n + b.assets.length, 0)
  return (
    <Card className="mb-4" data-testid="trace-assets">
      <CardContent>
        <h3 className="mb-2 text-base font-semibold">变体（{total}）</h3>
        {batches.length === 0 && <div className="text-xs text-muted-foreground">尚无变体。</div>}
        {batches.map((batch, i) => {
          // 批次可能找不到对应改造任务记录（历史数据），配置信息缺省不显示
          const refinement = refinements.find((r) => r.taskID === batch.taskID)
          return (
            <div
              key={batch.taskID}
              className={`py-2.5 ${i > 0 ? 'border-t' : ''} ${i === 0 ? 'pt-0' : ''}`}
            >
              <div className="mb-2 flex items-center gap-2">
                <b className="text-sm">批次 {batch.taskID}</b>
                <span className="text-xs text-muted-foreground">
                  {refinement
                    ? `Caption: ${refinement.captionProfile} · 生成: ${refinement.generateProfile} · 计划变体数 ${refinement.variantCount}`
                    : `产出 ${batch.assets.length} 个变体`}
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
  const label = ASSET_STATUS_LABELS[asset.status] ?? asset.status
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
          alt={`变体 ${asset.variantNo}`}
          loading="lazy"
        />
      ) : (
        <div
          className="flex h-[120px] w-full items-center justify-center rounded bg-muted text-xs text-muted-foreground"
          title="已淘汰变体不提供文件访问"
        >
          不可见
        </div>
      )}
      <div className="flex items-center gap-2">
        <Badge
          variant={asset.status === 'published' ? 'default' : asset.status === 'rejected' ? 'destructive' : 'outline'}
        >
          {label}
        </Badge>
        <span className="text-xs text-muted-foreground">#{asset.variantNo}</span>
        {asset.score > 0 && <span className="text-xs text-muted-foreground">美学分 {asset.score.toFixed(2)}</span>}
      </div>
      {asset.rejectReason && <div className="text-xs text-destructive">淘汰原因：{asset.rejectReason}</div>}
      <div className="truncate text-xs text-muted-foreground">
        {asset.profile} · {asset.model} · seed {asset.seed}
      </div>
      <div className="line-clamp-2 text-xs text-muted-foreground" title={asset.prompt}>
        {asset.prompt}
      </div>
      <div className="truncate text-xs text-muted-foreground">
        任务 {asset.taskID} · {fmtTime(asset.createdAt)}
      </div>
    </div>
  )
}
