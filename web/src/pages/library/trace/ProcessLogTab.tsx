/** 流程日志页签（票 #116，spec material-lineage §5）。
 *
 * 事件时间线（at 升序）+ 阶段/级别筛选 + 增量轮询。查询锚点 = sourceID +
 * 采集任务 ID + 历次改造任务 ID（多锚点 OR，#117）：任务级事件
 * （collect.task.*、refine.task.*）只带 task_id，条目级事件带 source_id，
 * 一次拉全该源的谱系事件；阶段/级别筛选走服务端参数；轮询只在采集/改造
 * 任务非终态时进行，以最后一条事件的 at 为 after 游标追加（查询层处理）。
 */
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import type { MaterialTraceRsp } from '@/api/library'
import { EVENT_LEVELS, EVENT_STAGES, EventRow, StageChip } from '@/components/library/EventTimeline'
import { Card, CardContent } from '@/components/ui/card'
import { traceHasActiveTask, useSourceEventsQuery } from '@/queries/library'

export function ProcessLogTab({ sourceID, trace }: { sourceID: string; trace: MaterialTraceRsp }) {
  const { t } = useTranslation()
  const [stage, setStage] = useState('')
  const [level, setLevel] = useState('')

  /** 采集任务或任一改造任务进行中（终态后停止轮询） */
  const taskActive = traceHasActiveTask(trace)

  /** 谱系锚点：源 + 其采集任务 + 历次改造任务（task 级事件按 task_id 命中）；
   * useMemo 稳定身份，避免数组字面量每渲染新建导致查询 key 抖动 */
  const taskIDs = useMemo(
    () => [
      ...(trace.collect?.taskID ? [trace.collect.taskID] : []),
      ...trace.refinements.map((r) => r.taskID),
    ],
    [trace],
  )

  const eventsQuery = useSourceEventsQuery({
    sourceID,
    taskIDs,
    stage,
    level,
    active: taskActive,
  })
  const events = eventsQuery.data ?? []
  // 初始/筛选切换加载中才显示 loading；任务轮询刷新不打断时间线
  const loading = eventsQuery.isFetching && eventsQuery.data === undefined
  // 轮询失败静默（保留已有事件，下一轮重试）；无可用数据时才呈现加载失败
  const error = eventsQuery.isError && eventsQuery.data === undefined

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
