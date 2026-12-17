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
 *
 * 本文件保留页面编排；数据 hook 与各页签/时间线/导出条子组件见 ./trace/。
 */
import { useCallback, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useParams } from 'react-router-dom'
import type { AssetRsp } from '@/api/library'
import type { ExportItem } from '@/api/exports'
import { EXPORT_COUNT_LIMIT } from '@/api/exports'
import { useExportJob } from '@/hooks/useExportJob'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Dialog, DialogContent, DialogTitle } from '@/components/ui/dialog'
import { StageTimeline } from './trace/StageTimeline'
import { TabContent, TabRow } from './trace/Tabs'
import { ExportBar } from './trace/ExportBar'
import { VariantDetail } from './trace/VariantsTab'
import { SourceCard } from './trace/OverviewTab'
import { exportItemKey } from './trace/shared'
import type { TraceTab } from './trace/types'
import { useTraceData } from './trace/useTraceData'

export default function SourceTracePage() {
  const { sourceID = '' } = useParams()
  const { t } = useTranslation()
  // 全过程聚合 / 变体列表（服务端状态，见 queries/library 与 trace/useTraceData）
  const { trace, fallback, variants, loading, error, reload } = useTraceData(sourceID)
  const [activeTab, setActiveTab] = useState<TraceTab>('overview')
  /** 当前查看的改造尝试号（票 #115）：null = 最新尝试（尝试选择器缺省） */
  const [activeAttempt, setActiveAttempt] = useState<number | null>(null)
  /** 弹窗预览中的变体（全模态，含已淘汰） */
  const [preview, setPreview] = useState<AssetRsp | null>(null)
  /** 导出操作条（票 #118）：勾选的阶段产物与打包开关（spec §4.1 缺省均开） */
  const [selected, setSelected] = useState<ExportItem[]>([])
  const [includeUpstream, setIncludeUpstream] = useState(true)
  const [includeLogs, setIncludeLogs] = useState(true)
  const {
    exporting,
    message: exportMsg,
    messageIsError: exportMsgIsError,
    runExport,
    clearMessage,
  } = useExportJob()
  /** 已淘汰/已取代项导出的二次确认弹窗（spec §4.1）；记录触发来源：
   * selection = 导出所选（按勾选判定），lineage = 一键完整谱系（按该源全部
   * 变体判定，#119） */
  const [confirmOpen, setConfirmOpen] = useState(false)
  const [confirmAction, setConfirmAction] = useState<'selection' | 'lineage'>('selection')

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
    await runExport(
      {
        items,
        includeUpstream,
        includeLogs,
        includeDownstream: opts?.includeDownstream,
      },
      {
        includeWarnings: true,
        onSuccess: () => {
          if (!opts) setSelected([])
        },
      },
    )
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
    clearMessage()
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
            <Button variant="outline" size="sm" onClick={reload}>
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
              <Button variant="outline" size="sm" onClick={reload}>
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
