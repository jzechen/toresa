/** 溯源页页签切换与内容分发。 */
import { useTranslation } from 'react-i18next'
import type { AssetRsp, MaterialTraceRsp } from '@/api/library'
import type { ExportItem } from '@/api/exports'
import type { TraceTab } from './types'
import { TRACE_TABS } from './types'
import { SourceCard } from './OverviewTab'
import { CollectCard } from './OverviewTab'
import { RefinementsCard } from './OverviewTab'
import { SourceMediaCard } from './SourceMediaTab'
import { CaptionCard } from './CaptionTab'
import { VariantsCard } from './VariantsTab'
import { ProcessLogTab } from './ProcessLogTab'

export function TabRow({ active, onChange }: { active: TraceTab; onChange: (tab: TraceTab) => void }) {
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

export function TabContent({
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
