/**
 * 素材详情/谱系页（票 #113/#114/#115，spec material-lineage §3.2 / ADR-0013 §6）：
 * 素材库行点开源素材进入，数据源 GET /material/trace/:sourceID（变体列表端点
 * 并行拉取）。顶部阶段时间线：采集 → 特征描述 → 改造 → 初筛 → 终审 → 上架，
 * 各阶段状态与数量由 trace 数据推导；页签「概览 / 源素材 / 特征描述 / 改造产物 /
 * 流程日志」。变体全模态预览（图片/音频/视频/3D，3D 失败回退快照），已淘汰/
 * 已取代变体可见并明确标注——仍不进浏览网格与终审队列（由各自端点的状态过滤
 * 保证）。「源素材」页签预览为 #114 的 SourceMediaPreview（音视频源文件端点
 * 直出可拖动、3D 走 zip 条目端点加载 gltf，失败回退缩略图）。改造产物页签带
 * 尝试选择器（#115，缺省最新），特征描述页签按尝试展示历史 caption。
 * 「流程日志」页签为 #116 实现：事件时间线（at 升序）+ 阶段筛选；任务非终态
 * 时以 after 游标 3s 轮询增量（spec §5，不引入 SSE）。
 * 导出操作条（票 #118，spec material-lineage §4）：源素材/特征描述/变体卡片
 * 可勾选，底部操作条显示已选数量与「导出所选」，includeUpstream/includeLogs
 * 可关；已淘汰/已取代项勾选后导出需二次确认。打包轮询与下载复用 #36 流程。
 */
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useParams } from 'react-router-dom'
import {
  AssetRsp,
  MaterialEventRsp,
  MaterialTraceRsp,
  SourceAttemptRsp,
  assetFileURL,
  assetSnapshotURL,
  getMaterialTrace,
  getSourceMaterial,
  isCollectTerminal,
  isRefineTerminal,
  listMaterialEvents,
  listVariants,
  sourceThumbnailURL,
} from '../../api/library'
import { EXPORT_COUNT_LIMIT, ExportItem, createExport, pollExportUntilDone } from '../../api/exports'
import { resolveAPIURL } from '../../api/client'
import { MediaPreview } from '@/components/library/MediaPreview'
import { SourceMediaPreview } from '@/components/media/SourceMediaPreview'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Dialog, DialogContent, DialogTitle } from '@/components/ui/dialog'

/** 导出勾选框（先例：PublishedGridPage 的卡片勾选与列表勾选） */
const CHECK_CLS = 'size-4 cursor-pointer accent-[var(--primary)]'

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

const ATTEMPT_STATUS_KEYS: Record<string, string> = {
  pending: 'status.attempt.pending',
  running: 'status.attempt.running',
  succeeded: 'status.attempt.succeeded',
  failed: 'status.attempt.failed',
}

const ASSET_STATUS_KEYS: Record<string, string> = {
  pending_review: 'status.asset.pending_review',
  published: 'status.asset.published',
  rejected: 'status.asset.rejected',
  superseded: 'status.asset.superseded',
}

/** 页签（票 #113 起骨架；流程日志内容为 #116 实现） */
const TRACE_TABS = ['overview', 'source', 'caption', 'variants', 'log'] as const
type TraceTab = (typeof TRACE_TABS)[number]

/** 导出选择项的稳定键（勾选状态判等用）：caption 带尝试号 */
function exportItemKey(item: ExportItem): string {
  return item.kind === 'caption' && item.attempt
    ? `caption:${item.id}:${item.attempt}`
    : `${item.kind}:${item.id}`
}

/** 流程事件阶段全集（spec §5；采集/归档本票已产生，其余随 #117/#118） */
const EVENT_STAGES = ['collect', 'archive', 'caption', 'refine', 'screen', 'review', 'export'] as const

/** 事件级别全集（#117 验收：级别筛选；缺省全部，再次点击同项取消） */
const EVENT_LEVELS = ['info', 'warn', 'error'] as const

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
  const [activeTab, setActiveTab] = useState<TraceTab>('overview')
  /** 当前查看的改造尝试号（票 #115）：null = 最新尝试（尝试选择器缺省） */
  const [activeAttempt, setActiveAttempt] = useState<number | null>(null)
  /** 弹窗预览中的变体（全模态，含已淘汰） */
  const [preview, setPreview] = useState<AssetRsp | null>(null)
  /** 导出操作条（票 #118）：勾选的阶段产物与打包开关（spec §4.1 缺省均开） */
  const [selected, setSelected] = useState<ExportItem[]>([])
  const [includeUpstream, setIncludeUpstream] = useState(true)
  const [includeLogs, setIncludeLogs] = useState(true)
  const [exporting, setExporting] = useState(false)
  const [exportMsg, setExportMsg] = useState('')
  const [exportMsgIsError, setExportMsgIsError] = useState(false)
  /** 已淘汰/已取代项导出的二次确认弹窗（spec §4.1）；记录触发来源：
   * selection = 导出所选（按勾选判定），lineage = 一键完整谱系（按该源全部
   * 变体判定，#119） */
  const [confirmOpen, setConfirmOpen] = useState(false)
  const [confirmAction, setConfirmAction] = useState<'selection' | 'lineage'>('selection')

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
          setFallback({ source: s, collect: null, refinements: [], attempts: [], assets: [] })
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
      // 新尝试开始后选择器跟随最新；已选历史尝试在重载后仍指向所选号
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

  /* ---------------------------------------------------------------- */
  /* 导出操作条（票 #118）                                              */
  /* ---------------------------------------------------------------- */

  const toggleExportItem = useCallback((item: ExportItem) => {
    setSelected((prev) => {
      const key = exportItemKey(item)
      return prev.some((x) => exportItemKey(x) === key)
        ? prev.filter((x) => exportItemKey(x) !== key)
        : [...prev, item]
    })
  }, [])

  /** 已勾选的未上架变体数（已淘汰/已取代）：导出前需二次确认（spec §4.1） */
  const nonPublicCount = variants.filter(
    (a) =>
      (a.status === 'rejected' || a.status === 'superseded') &&
      selected.some((it) => it.kind === 'variant' && it.id === a.assetID),
  ).length

  /** 该源全部变体中的未上架数（已淘汰/已取代）：完整谱系导出的二次确认口径
   * （#119：完整谱系天然含全部尝试，含未上架项） */
  const lineageNonPublicCount = variants.filter(
    (a) => a.status === 'rejected' || a.status === 'superseded',
  ).length

  /** 发起导出 → 轮询打包状态 → 就绪后触发 zip 下载（复用 #36 流程）。
   * opts 缺省导出「所选」；完整谱系（#119）传显式 items 与 includeDownstream，
   * 不动勾选。打包警告（归档失败等）随状态响应展示给用户 */
  const startExport = async (opts?: { items?: ExportItem[]; includeDownstream?: boolean }) => {
    if (exporting) return
    const items = opts?.items ?? selected
    if (items.length === 0) return
    setExporting(true)
    setExportMsg(t('published.exportCreating'))
    setExportMsgIsError(false)
    try {
      const { exportID } = await createExport({
        items,
        includeUpstream,
        includeLogs,
        includeDownstream: opts?.includeDownstream,
      })
      setExportMsg(t('published.exportPacking'))
      const done = await pollExportUntilDone(exportID)
      if (done.status === 'failed') {
        setExportMsgIsError(true)
        setExportMsg(t('published.exportFailed'))
        return
      }
      // 就绪：借助隐藏 <a> 触发浏览器下载 zip（同 PublishedGridPage）
      const link = document.createElement('a')
      link.href = resolveAPIURL(done.downloadURL)
      link.download = `toresa-export-${exportID}.zip`
      document.body.appendChild(link)
      link.click()
      link.remove()
      if (done.warnings?.length) {
        setExportMsg(t('published.exportReadyWithWarnings', { warnings: done.warnings.join('；') }))
      } else {
        setExportMsg(t('published.exportReady'))
      }
      if (!opts) setSelected([])
    } catch (err) {
      setExportMsgIsError(true)
      setExportMsg(err instanceof Error ? err.message : t('published.exportError'))
    } finally {
      setExporting(false)
    }
  }

  const onExportClick = () => {
    if (exporting || selected.length === 0) return
    if (nonPublicCount > 0) {
      setConfirmAction('selection')
      setConfirmOpen(true)
      return
    }
    void startExport()
  }

  /** 一键完整谱系（#119）：以该源为唯一选择项发起 includeDownstream 导出；
   * 谱系含未上架变体时二次确认（spec §4.1 同一约束） */
  const onExportLineage = () => {
    if (exporting || !trace?.source) return
    if (lineageNonPublicCount > 0) {
      setConfirmAction('lineage')
      setConfirmOpen(true)
      return
    }
    void startExport({ items: [{ kind: 'source', id: sourceID }], includeDownstream: true })
  }

  const clearExportSelection = () => {
    setSelected([])
    setExportMsg('')
  }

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
      {trace && (
        <>
          <StageTimeline trace={trace} />
          <TabRow active={activeTab} onChange={setActiveTab} />
          <TabContent
            trace={trace}
            variants={variants}
            sourceID={sourceID}
            tab={activeTab}
            onPreview={setPreview}
            activeAttempt={activeAttempt}
            onAttemptChange={setActiveAttempt}
            selected={selected}
            onToggleExportItem={toggleExportItem}
            onExportLineage={onExportLineage}
          />
          {/* 导出操作条（票 #118）：已选数量 + 打包开关 + 导出所选 */}
          <ExportBar
            count={selected.length}
            overLimit={selected.length > EXPORT_COUNT_LIMIT}
            exporting={exporting}
            message={exportMsg}
            messageIsError={exportMsgIsError}
            includeUpstream={includeUpstream}
            includeLogs={includeLogs}
            onToggleUpstream={setIncludeUpstream}
            onToggleLogs={setIncludeLogs}
            onExport={onExportClick}
            onClear={clearExportSelection}
          />
        </>
      )}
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

      {/* 变体全模态预览弹窗（票 #113）：radix Dialog，Esc/遮罩关闭 */}
      <Dialog open={preview != null} onOpenChange={(o) => { if (!o) setPreview(null) }}>
        <DialogContent aria-describedby={undefined}>
          {preview && <VariantDetail asset={preview} />}
        </DialogContent>
      </Dialog>

      {/* 未上架项导出二次确认（票 #118，spec §4.1：rejected/superseded 显式确认；
          #119 完整谱系按该源全部变体口径确认） */}
      <Dialog open={confirmOpen} onOpenChange={setConfirmOpen}>
        <DialogContent aria-describedby={undefined} className="max-w-md">
          <DialogTitle className="text-sm">{t('trace.exportConfirmTitle')}</DialogTitle>
          <CardContent className="flex flex-col gap-3">
            <p className="text-sm text-muted-foreground">
              {confirmAction === 'lineage'
                ? t('trace.exportConfirmLineage', { count: lineageNonPublicCount })
                : t('trace.exportConfirmNonPublic', { count: nonPublicCount })}
            </p>
            <div className="flex justify-end gap-2">
              <Button variant="outline" size="sm" onClick={() => setConfirmOpen(false)}>
                {t('common.cancel')}
              </Button>
              <Button
                size="sm"
                onClick={() => {
                  setConfirmOpen(false)
                  if (confirmAction === 'lineage') {
                    void startExport({ items: [{ kind: 'source', id: sourceID }], includeDownstream: true })
                  } else {
                    void startExport()
                  }
                }}
              >
                {t('trace.exportConfirmGo')}
              </Button>
            </div>
          </CardContent>
        </DialogContent>
      </Dialog>
    </div>
  )
}

/* ---------------------------------------------------------------- */
/* 阶段时间线（票 #113：状态与数量由 trace 数据推导）                  */
/* ---------------------------------------------------------------- */

type StageState = 'done' | 'running' | 'failed' | 'pending' | 'missing'

/** 阶段圆点配色：完成绿、进行中琥珀呼吸、失败红、未开始/缺失灰 */
const STAGE_DOT_CLS: Record<StageState, string> = {
  done: 'bg-emerald-500',
  running: 'bg-amber-500 animate-pulse',
  failed: 'bg-destructive',
  pending: 'bg-muted-foreground/30',
  missing: 'bg-muted-foreground/20',
}

interface Stage {
  key: 'collect' | 'caption' | 'refine' | 'screen' | 'review' | 'published'
  state: StageState
  /** 阶段数量：采集入库数 / 特征描述 1 / 变体数 / 初筛淘汰数 / 已裁决数 / 上架数 */
  count: number
}

/** 由聚合数据推导各阶段状态（纯函数：初筛在变体入库前完成，终审只看变体状态分布） */
function deriveStages(trace: MaterialTraceRsp): Stage[] {
  const { source, collect, refinements, assets } = trace
  const published = assets.filter((a) => a.status === 'published').length
  const rejected = assets.filter((a) => a.status === 'rejected').length
  const pendingReview = assets.filter((a) => a.status === 'pending_review').length
  const screenedOut = assets.filter((a) => !!a.rejectReason).length
  // refinements 按创建时间升序（trace 端点约定），最近一次代表当前改造状态
  const latest = refinements.length > 0 ? refinements[refinements.length - 1] : null

  const collectState: StageState = !collect
    ? 'missing'
    : collect.status === 'succeeded'
      ? 'done'
      : collect.status === 'failed'
        ? 'failed'
        : 'running'

  const captionState: StageState = source.caption
    ? 'done'
    : source.status === 'refining' || latest?.status === 'running'
      ? 'running'
      : 'pending'

  const refineState: StageState = !latest
    ? 'pending'
    : latest.status === 'succeeded'
      ? 'done'
      : latest.status === 'failed'
        ? 'failed'
        : 'running'

  // 初筛在入库前完成：有变体即已筛（数量=初筛淘汰数）
  const screenState: StageState = assets.length > 0 ? 'done' : 'pending'

  const reviewState: StageState =
    published + rejected === 0 ? 'pending' : pendingReview === 0 ? 'done' : 'running'

  const publishedState: StageState = published > 0 ? 'done' : 'pending'

  return [
    { key: 'collect', state: collectState, count: collect?.savedCount ?? 0 },
    { key: 'caption', state: captionState, count: source.caption ? 1 : 0 },
    { key: 'refine', state: refineState, count: assets.length },
    { key: 'screen', state: screenState, count: screenedOut },
    { key: 'review', state: reviewState, count: published + rejected },
    { key: 'published', state: publishedState, count: published },
  ]
}

function StageTimeline({ trace }: { trace: MaterialTraceRsp }) {
  const { t } = useTranslation()
  const stages = deriveStages(trace)
  return (
    <Card className="mb-4" data-testid="trace-timeline">
      <CardContent className="flex flex-wrap items-center gap-x-1 gap-y-2">
        {stages.map((stage, i) => (
          <div key={stage.key} className="flex items-center">
            {i > 0 && (
              <span aria-hidden className="mx-1.5 text-muted-foreground/50">
                →
              </span>
            )}
            <span
              className="flex items-center gap-1.5"
              title={t(`trace.stageState.${stage.state}`)}
              data-testid={`trace-stage-${stage.key}`}
              data-state={stage.state}
            >
              <span className={`inline-block size-2 shrink-0 rounded-full ${STAGE_DOT_CLS[stage.state]}`} />
              <span className="text-sm whitespace-nowrap">{t(`trace.stage.${stage.key}`)}</span>
              {stage.count > 0 && <span className="text-xs text-muted-foreground">{stage.count}</span>}
            </span>
          </div>
        ))}
      </CardContent>
    </Card>
  )
}

/* ---------------------------------------------------------------- */
/* 页签                                                              */
/* ---------------------------------------------------------------- */

function TabRow({ active, onChange }: { active: TraceTab; onChange: (tab: TraceTab) => void }) {
  const { t } = useTranslation()
  return (
    <div className="mb-3 flex flex-wrap gap-1 border-b" role="tablist">
      {TRACE_TABS.map((tab) => (
        <button
          key={tab}
          type="button"
          role="tab"
          aria-selected={tab === active}
          data-testid={`trace-tab-${tab}`}
          onClick={() => onChange(tab)}
          className={`-mb-px cursor-pointer rounded-t-md border-b-2 px-3 py-2 text-sm transition-colors ${
            tab === active
              ? 'border-primary font-medium text-foreground'
              : 'border-transparent text-muted-foreground hover:text-foreground'
          }`}
        >
          {t(`trace.tab.${tab}`)}
        </button>
      ))}
    </div>
  )
}

function TabContent({
  trace,
  variants,
  sourceID,
  tab,
  onPreview,
  activeAttempt,
  onAttemptChange,
  selected,
  onToggleExportItem,
  onExportLineage,
}: {
  trace: MaterialTraceRsp
  variants: AssetRsp[]
  sourceID: string
  tab: TraceTab
  onPreview: (asset: AssetRsp) => void
  activeAttempt: number | null
  onAttemptChange: (attempt: number | null) => void
  /** 导出操作条（票 #118）：勾选状态与切换回调 */
  selected: ExportItem[]
  onToggleExportItem: (item: ExportItem) => void
  /** 一键完整谱系（#119）：源素材卡片动作 */
  onExportLineage: () => void
}) {
  const { t } = useTranslation()
  const { collect, refinements } = trace
  switch (tab) {
    case 'source':
      return <SourceMediaCard trace={trace} selected={selected} onToggle={onToggleExportItem} onExportLineage={onExportLineage} />
    case 'caption':
      return <CaptionCard trace={trace} attempts={trace.attempts ?? []} selected={selected} onToggle={onToggleExportItem} />
    case 'variants':
      return (
        <VariantsCard
          variants={variants}
          attempts={trace.attempts ?? []}
          activeAttempt={activeAttempt}
          onAttemptChange={onAttemptChange}
          refinements={refinements}
          onPreview={onPreview}
          selected={selected}
          onToggle={onToggleExportItem}
        />
      )
    case 'log':
      return <ProcessLogTab sourceID={sourceID} trace={trace} />
    default:
      return (
        <>
          <SourceCard trace={trace} />
          <CollectCard trace={trace} />
          <RefinementsCard refinements={refinements} />
          <p className="mt-3 text-xs text-muted-foreground">
            {t('trace.summary', { refinements: refinements.length, variants: variants.length })}
            {collect ? t('trace.summaryCollect', { id: collect.taskID }) : ''}
          </p>
        </>
      )
  }
}

/* ---------------------------------------------------------------- */
/* 导出操作条（票 #118，spec §4.1/§4.3）                              */
/* ---------------------------------------------------------------- */

/** 底部导出操作条：已选数量、「导出所选」按钮与打包开关（includeUpstream/
 * includeLogs，spec §4.1 缺省均开）；超限提示（上限 500，后端同样校验）；
 * 打包过程消息复用 #36 的 published.* 文案 */
function ExportBar({
  count,
  overLimit,
  exporting,
  message,
  messageIsError,
  includeUpstream,
  includeLogs,
  onToggleUpstream,
  onToggleLogs,
  onExport,
  onClear,
}: {
  count: number
  overLimit: boolean
  exporting: boolean
  message: string
  messageIsError: boolean
  includeUpstream: boolean
  includeLogs: boolean
  onToggleUpstream: (v: boolean) => void
  onToggleLogs: (v: boolean) => void
  onExport: () => void
  onClear: () => void
}) {
  const { t } = useTranslation()
  return (
    <div className="sticky bottom-2 z-10 mt-4" data-testid="trace-export-bar">
      <Card>
        <CardContent className="flex flex-wrap items-center gap-x-4 gap-y-2 py-3">
          <span className="text-sm font-medium" data-testid="trace-export-count">
            {t('trace.exportSelectedCount', { count })}
          </span>
          {overLimit && (
            <span className="text-xs text-destructive">{t('published.overLimit', { limit: EXPORT_COUNT_LIMIT })}</span>
          )}
          <span className="flex-1" />
          <label className="flex cursor-pointer items-center gap-1.5 text-sm text-muted-foreground">
            <input
              type="checkbox"
              className={CHECK_CLS}
              checked={includeUpstream}
              onChange={(e) => onToggleUpstream(e.target.checked)}
            />
            {t('trace.exportIncludeUpstream')}
          </label>
          <label className="flex cursor-pointer items-center gap-1.5 text-sm text-muted-foreground">
            <input
              type="checkbox"
              className={CHECK_CLS}
              checked={includeLogs}
              onChange={(e) => onToggleLogs(e.target.checked)}
            />
            {t('trace.exportIncludeLogs')}
          </label>
          <Button
            size="sm"
            disabled={exporting || count === 0 || overLimit}
            onClick={onExport}
            data-testid="trace-export-button"
          >
            {t('trace.exportSelected')}
          </Button>
          {count > 0 && (
            <Button variant="ghost" size="sm" onClick={onClear}>
              {t('published.clearSelection')}
            </Button>
          )}
          {message && (
            <span
              className={`w-full text-xs ${messageIsError ? 'text-destructive' : 'text-muted-foreground'}`}
              role="status"
            >
              {message}
            </span>
          )}
        </CardContent>
      </Card>
    </div>
  )
}

/* ---------------------------------------------------------------- */
/* 改造尝试（票 #115，spec §3.2）                                     */
/* ---------------------------------------------------------------- */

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
function AttemptSelect({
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

const SELECT_CLS =
  'h-9 rounded-md border border-input bg-transparent px-2 text-sm outline-none focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50'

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

/* ---------------------------------------------------------------- */
/* 流程日志页签（票 #116，spec material-lineage §5）                   */
/* ---------------------------------------------------------------- */

/** 单页拉取条数（端点上限）与初始加载的向后翻页上限：大任务（如 12 页采集）
 * 事件可超单页，按 offset 顺序取满近期事件，1000 条封顶 */
const EVENTS_PAGE_LIMIT = 200
const EVENTS_MAX_PAGES = 5
/** 任务非终态时的增量轮询间隔（spec §5：沿用现有 3s 轮询，不引入 SSE） */
const LOG_POLL_MS = 3000

/** 流程日志页签：事件时间线（at 升序）+ 阶段筛选 + 增量轮询。
 * 查询锚点 = sourceID + 采集任务 ID + 历次改造任务 ID（多锚点 OR，#117）：
 * 任务级事件（collect.task.*、refine.task.*）只带 task_id，条目级事件带
 * source_id，一次拉全该源的谱系事件；阶段筛选走服务端参数（切换时重置
 * 游标重拉）；轮询只在采集/改造任务非终态时进行，以最后一条事件的 at 为
 * after 游标追加。 */
function ProcessLogTab({ sourceID, trace }: { sourceID: string; trace: MaterialTraceRsp }) {
  const { t } = useTranslation()
  const [events, setEvents] = useState<MaterialEventRsp[]>([])
  const [stage, setStage] = useState('')
  const [level, setLevel] = useState('')
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState(false)

  /** 采集任务或任一改造任务进行中（终态后停止轮询） */
  const taskActive =
    (trace.collect != null && !isCollectTerminal(trace.collect.status)) ||
    trace.refinements.some((r) => !isRefineTerminal(r.status))

  /** 谱系锚点：源 + 其采集任务 + 历次改造任务（task 级事件按 task_id 命中）；
   * useMemo 稳定身份，避免数组字面量每渲染新建导致 effect 重拉 */
  const taskIDs = useMemo(
    () => [
      ...(trace.collect?.taskID ? [trace.collect.taskID] : []),
      ...trace.refinements.map((r) => r.taskID),
    ],
    [trace],
  )

  /** 最后一条事件时间（增量游标）：ref 供轮询 tick 读取，避免重建定时器；
   *  赋值放 effect——渲染期写 ref 违反 react-hooks/refs */
  const cursorRef = useRef('')
  useEffect(() => {
    cursorRef.current = events.length > 0 ? events[events.length - 1].at : ''
  }, [events])

  // 初始加载与阶段切换：向后翻页取满近期事件
  useEffect(() => {
    if (!sourceID) return
    let cancelled = false
    setLoading(true)
    setError(false)
    void (async () => {
      try {
        let all: MaterialEventRsp[] = []
        let offset = 0
        for (let i = 0; i < EVENTS_MAX_PAGES; i++) {
          const rsp = await listMaterialEvents({
            sourceID,
            taskIDs,
            stage: stage || undefined,
            level: level || undefined,
            offset,
            limit: EVENTS_PAGE_LIMIT,
          })
          all = all.concat(rsp.events)
          if (rsp.events.length < EVENTS_PAGE_LIMIT) break
          offset += rsp.events.length
        }
        if (!cancelled) setEvents(all)
      } catch {
        if (!cancelled) setError(true)
      } finally {
        if (!cancelled) setLoading(false)
      }
    })()
    return () => {
      cancelled = true
    }
  }, [sourceID, taskIDs, stage, level])

  // 任务非终态：3s 轮询增量（after=最后一条事件时间）
  useEffect(() => {
    if (!taskActive || !sourceID) return
    const timer = setInterval(() => {
      void (async () => {
        try {
          const rsp = await listMaterialEvents({
            sourceID,
            taskIDs,
            stage: stage || undefined,
            level: level || undefined,
            after: cursorRef.current || undefined,
            limit: EVENTS_PAGE_LIMIT,
          })
          if (rsp.events.length > 0) setEvents((prev) => prev.concat(rsp.events))
        } catch {
          // 轮询失败静默：下一轮重试，不打断时间线
        }
      })()
    }, LOG_POLL_MS)
    return () => clearInterval(timer)
  }, [taskActive, sourceID, taskIDs, stage, level])

  return (
    <Card className="mb-4" data-testid="trace-log">
      <CardContent>
        <div className="mb-3 flex flex-wrap items-center gap-1.5" role="group" aria-label={t('trace.log.filter')}>
          <StageChip stage="all" active={stage === ''} onClick={() => setStage('')} label={t('trace.log.filterAll')} />
          {EVENT_STAGES.map((s) => (
            <StageChip key={s} stage={s} active={stage === s} onClick={() => setStage(s)} label={t(`trace.stage.${s}`)} />
          ))}
        </div>
        {/* 级别筛选（#117 验收：按阶段与级别筛选）：复用同一 chip 行样式，
            服务端 level 参数过滤（与阶段 AND） */}
        <div className="mb-3 flex flex-wrap items-center gap-1.5" role="group" aria-label={t('trace.log.levelFilter')}>
          {EVENT_LEVELS.map((l) => (
            <StageChip
              key={l}
              stage={`level-${l}`}
              active={level === l}
              onClick={() => setLevel(level === l ? '' : l)}
              label={t(`trace.log.level.${l}`)}
            />
          ))}
        </div>
        {loading && <div className="py-6 text-center text-sm text-muted-foreground">{t('common.loading')}</div>}
        {!loading && error && (
          <div className="py-6 text-center text-sm text-destructive" role="alert">
            {t('trace.log.loadFailed')}
          </div>
        )}
        {!loading && !error && events.length === 0 && (
          <div className="py-6 text-center text-sm text-muted-foreground">{t('trace.log.empty')}</div>
        )}
        {!loading && !error && events.length > 0 && (
          <ol className="flex flex-col" data-testid="trace-log-list">
            {events.map((evt) => (
              <EventRow key={evt.id} evt={evt} />
            ))}
          </ol>
        )}
      </CardContent>
    </Card>
  )
}

/** 阶段筛选 chip：全部 / 各阶段（选中高亮）；testid 用阶段键，不随语言变化 */
function StageChip({
  stage,
  active,
  onClick,
  label,
}: {
  stage: string
  active: boolean
  onClick: () => void
  label: string
}) {
  return (
    <button
      type="button"
      aria-pressed={active}
      data-testid={`trace-log-stage-${stage}`}
      onClick={onClick}
      className={`cursor-pointer rounded-full border px-2.5 py-0.5 text-xs transition-colors ${
        active
          ? 'border-primary bg-primary/10 font-medium text-foreground'
          : 'border-transparent bg-muted text-muted-foreground hover:text-foreground'
      }`}
    >
      {label}
    </button>
  )
}

/** 事件级别配色：error 红、warn 琥珀、info 灰 */
function levelTextCls(level: string): string {
  if (level === 'error') return 'text-destructive'
  if (level === 'warn') return 'text-amber-600 dark:text-amber-400'
  return 'text-muted-foreground'
}

/** 单条事件行：时间 · 阶段 · 事件（语言包渲染，未知码回退原值） · 级别；
 * 次行摘要：错误消息（destructive）/ 跳过原因 / 初筛结果（分数·规则·淘汰
 * 原因，#117）/ 未知事件的 k=v 全量。 */
function EventRow({ evt }: { evt: MaterialEventRsp }) {
  const { t, i18n } = useTranslation()
  const key = `trace.log.event.${evt.event}`
  const known = i18n.exists(key)
  // 事件文案由语言包渲染（spec §5）；detail 白名单字段 + attempt 作为插值
  // 参数（decision 经语言包转译后注入，与 #116 时间线同构）
  const decision = evt.detail.decision
    ? t(`trace.log.decision.${evt.detail.decision}`, { defaultValue: evt.detail.decision })
    : ''
  const label = known ? t(key, { ...evt.detail, attempt: evt.attempt, decision, defaultValue: evt.event }) : evt.event
  const reason = evt.detail.reason
    ? t(`trace.log.reason.${evt.detail.reason}`, { defaultValue: evt.detail.reason })
    : ''

  let summary = ''
  if (evt.detail.error) {
    summary = evt.detail.error
  } else if (reason) {
    summary = reason
  } else if (evt.detail.score != null || evt.detail.rule || evt.detail.rejectReason) {
    // 初筛结果（#117）：得分（0=未打分哨兵不显示）· 规则命中 · 淘汰原因
    const parts: string[] = []
    if (evt.detail.score != null) parts.push(t('trace.log.score', { score: evt.detail.score }))
    if (evt.detail.rule) parts.push(t(`trace.log.rule.${evt.detail.rule}`, { defaultValue: evt.detail.rule }))
    if (evt.detail.rejectReason) {
      parts.push(t(`trace.log.reason.${evt.detail.rejectReason}`, { defaultValue: evt.detail.rejectReason }))
    }
    summary = parts.join(' · ')
  } else if (evt.detail.reviewer || evt.detail.note) {
    // 终审审计摘要（票 #120，spec §6：事件带审核人与 note 摘要）；决策值已
    // 在事件文案中转译
    const parts: string[] = []
    if (evt.detail.reviewer) parts.push(t('trace.log.reviewer', { reviewer: evt.detail.reviewer }))
    if (evt.detail.note) parts.push(t('trace.log.note', { note: evt.detail.note }))
    summary = parts.join(' · ')
  } else if (!known) {
    // 未知事件码（后续票新增）：detail 原样 k=v 兜底，保证日志不缺信息
    summary = Object.entries(evt.detail)
      .filter(([, v]) => v !== '' && v != null)
      .map(([k, v]) => `${k}: ${v}`)
      .join(' · ')
  }

  return (
    <li
      className="flex flex-col gap-0.5 border-b py-2 last:border-b-0"
      data-testid="trace-log-event"
      data-event={evt.event}
      data-level={evt.level}
    >
      <div className="flex items-center gap-2.5">
        <span className="w-36 shrink-0 text-xs tabular-nums text-muted-foreground">{fmtTime(evt.at)}</span>
        <Badge variant="outline" className="w-16 justify-center shrink-0">
          {t(`trace.stage.${evt.stage}`, { defaultValue: evt.stage })}
        </Badge>
        <span className="min-w-0 flex-1 text-sm">{label}</span>
        <span className={`shrink-0 text-xs ${levelTextCls(evt.level)}`}>{t(`trace.log.level.${evt.level}`)}</span>
      </div>
      {summary && <div className={`pl-[10.5rem] text-xs break-words ${evt.detail.error ? 'text-destructive' : 'text-muted-foreground'}`}>{summary}</div>}
    </li>
  )
}

/* ---------------------------------------------------------------- */
/* 概览页签                                                          */
/* ---------------------------------------------------------------- */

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

/* ---------------------------------------------------------------- */
/* 源素材页签：全模态播放器                                           */
/* ---------------------------------------------------------------- */

/** 源素材页签（票 #113 页签骨架 + #114 全模态预览）：预览由 SourceMediaPreview
 * 提供——image/audio/video 走源文件端点直出（Range 可拖动），3D 源素材经
 * zip 条目端点加载 gltf，zip 缺失/损坏时回退来源缩略图；归档失败在预览下方
 * 提示「仅外链」。卡片保留署名义务与来源链接。票 #118 起可勾选导出源素材；
 * #119 增加「导出完整谱系」一键动作（includeDownstream，全部尝试随包） */
function SourceMediaCard({
  trace,
  selected,
  onToggle,
  onExportLineage,
}: {
  trace: MaterialTraceRsp
  selected: ExportItem[]
  onToggle: (item: ExportItem) => void
  onExportLineage: () => void
}) {
  const { t } = useTranslation()
  const s = trace.source
  const checked = selected.some((it) => exportItemKey(it) === `source:${s.sourceID}`)
  return (
    <Card className="mb-4" data-testid="trace-source-media">
      <CardContent className="flex flex-col gap-3">
        <div className="flex items-center gap-2">
          <h3 className="text-base font-semibold">{s.title || t('common.untitled')}</h3>
          <Badge variant="outline">{s.mediaType}</Badge>
          <span className="flex-1" />
          <Button
            variant="outline"
            size="sm"
            data-testid="trace-export-lineage"
            onClick={onExportLineage}
          >
            {t('trace.exportFullLineage')}
          </Button>
          <label className="flex cursor-pointer items-center gap-1.5 text-sm text-muted-foreground">
            <input
              type="checkbox"
              className={CHECK_CLS}
              data-testid="trace-export-source"
              aria-label={t('trace.exportSelectSource')}
              checked={checked}
              onChange={() => onToggle({ kind: 'source', id: s.sourceID })}
            />
            {t('trace.exportSelectSource')}
          </label>
        </div>
        <SourceMediaPreview source={s} />
        <dl className="grid grid-cols-[72px_1fr] gap-x-3 gap-y-1 text-[13px]">
          <KV label={t('common.license')}>
            {s.license}
            {s.licenseVersion ? ` ${s.licenseVersion}` : ''}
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
        </dl>
      </CardContent>
    </Card>
  )
}

/* ---------------------------------------------------------------- */
/* 特征描述页签                                                      */
/* ---------------------------------------------------------------- */

/** 特征描述（Caption，ADR-0003）：语音源为转写文本。票 #115 起按尝试展示
 * 历史 caption（最新在前）；无尝试文档的存量源素材回退 source.caption */
function CaptionCard({
  trace,
  attempts,
  selected,
  onToggle,
}: {
  trace: MaterialTraceRsp
  attempts: SourceAttemptRsp[]
  selected: ExportItem[]
  onToggle: (item: ExportItem) => void
}) {
  const { t } = useTranslation()
  const s = trace.source
  /** 该尝试 caption 是否已勾选（存量分支不带尝试号，后端按最新尝试解析） */
  const captionChecked = (attempt?: number) =>
    selected.some((it) => exportItemKey(it) === exportItemKey({ kind: 'caption', id: s.sourceID, attempt }))
  if (attempts.length === 0) {
    // 存量数据（无尝试文档）：沿用单 caption 展示
    return (
      <Card className="mb-4" data-testid="trace-caption">
        <CardContent className="flex flex-col gap-3">
          <div className="flex items-center gap-2">
            <h3 className="text-base font-semibold">{t('trace.tab.caption')}</h3>
            <span className="flex-1" />
            {s.caption && (
              <label className="flex cursor-pointer items-center gap-1.5 text-sm text-muted-foreground">
                <input
                  type="checkbox"
                  className={CHECK_CLS}
                  data-testid="trace-export-caption"
                  aria-label={t('trace.exportSelectCaption')}
                  checked={captionChecked(undefined)}
                  onChange={() => onToggle({ kind: 'caption', id: s.sourceID })}
                />
                {t('trace.exportSelectCaption')}
              </label>
            )}
          </div>
          {s.caption ? (
            <p className="text-sm break-words whitespace-pre-wrap">{s.caption}</p>
          ) : (
            <p className="text-sm text-muted-foreground">{t('trace.captionPending')}</p>
          )}
          {s.refineError && <p className="text-sm text-destructive">{t('trace.refineError', { msg: s.refineError })}</p>}
        </CardContent>
      </Card>
    )
  }
  return (
    <Card className="mb-4" data-testid="trace-caption">
      <CardContent className="flex flex-col gap-3">
        <h3 className="text-base font-semibold">{t('trace.tab.caption')}</h3>
        {attempts.map((a, i) => {
          const statusKey = ATTEMPT_STATUS_KEYS[a.status]
          const label = statusKey ? t(statusKey) : a.status
          return (
            <div key={a.attempt} className={i > 0 ? 'border-t pt-3' : ''} data-testid="trace-caption-attempt">
              <div className="mb-1.5 flex flex-wrap items-center gap-2">
                <b className="text-sm">{t('trace.attempt', { n: a.attempt })}</b>
                <Badge
                  variant={a.status === 'succeeded' ? 'default' : a.status === 'failed' ? 'destructive' : 'outline'}
                >
                  {label}
                </Badge>
                <Badge variant="outline">{a.mode}</Badge>
                <span className="flex-1" />
                <span className="text-xs text-muted-foreground">{a.captionProfile || a.generateProfile}</span>
                {a.caption && (
                  <label className="flex cursor-pointer items-center gap-1.5 text-sm text-muted-foreground">
                    <input
                      type="checkbox"
                      className={CHECK_CLS}
                      data-testid="trace-export-caption"
                      aria-label={t('trace.exportSelectCaption')}
                      checked={captionChecked(a.attempt)}
                      onChange={() => onToggle({ kind: 'caption', id: s.sourceID, attempt: a.attempt })}
                    />
                    {t('trace.exportSelectCaption')}
                  </label>
                )}
              </div>
              {a.caption ? (
                <p className="text-sm break-words whitespace-pre-wrap">{a.caption}</p>
              ) : (
                <p className="text-sm text-muted-foreground">
                  {a.status === 'failed' ? t('trace.attemptNoCaption') : t('trace.captionPending')}
                </p>
              )}
              {a.error && <p className="text-sm text-destructive">{t('trace.refineError', { msg: a.error })}</p>}
            </div>
          )
        })}
        <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
          <span>{t('trace.captionProfiles')}</span>
          {[...new Set(attempts.map((a) => a.captionProfile).filter(Boolean))].map((p) => (
            <Badge key={p} variant="secondary">
              {p}
            </Badge>
          ))}
        </div>
        {s.refineError && <p className="text-sm text-destructive">{t('trace.refineError', { msg: s.refineError })}</p>}
      </CardContent>
    </Card>
  )
}

/* ---------------------------------------------------------------- */
/* 改造产物页签：变体卡片 + 全模态预览弹窗                            */
/* ---------------------------------------------------------------- */

/** 当前尝试的变体（票 #115：尝试选择器缺省最新；含被拒与被取代，票 #113 起
 * 可见可预览）：按改造批次分组展示，每批标注该次改造的生成配置，便于比较
 * 同一批的多个再生成结果。历史尝试的变体状态如实标注（已被取代等）。
 * 票 #118 起变体卡片可勾选导出（勾选不触发预览） */
function VariantsCard({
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
function VariantDetail({ asset }: { asset: AssetRsp }) {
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
