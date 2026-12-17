/** 溯源页阶段时间线（票 #113：状态与数量由 trace 数据推导）。 */
import { useTranslation } from 'react-i18next'
import type { MaterialTraceRsp } from '@/api/library'
import { Card, CardContent } from '@/components/ui/card'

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

export function StageTimeline({ trace }: { trace: MaterialTraceRsp }) {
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
