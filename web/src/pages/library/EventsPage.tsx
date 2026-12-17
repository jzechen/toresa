/**
 * 全局流程日志页（审计日志入口，spec material-lineage §5）：侧栏「流程日志」
 * 进入，数据源 GET /material/events（锚点全省略 = 全局事件流，最新在前）。
 * 阶段/级别筛选与服务端取值为 AND；offset 向后翻页；事件行由详情页同款
 * EventTimeline 组件渲染，带 source_id 的事件可跳回素材详情。
 */
import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { MaterialEventRsp, listMaterialEvents } from '../../api/library'
import { EVENT_LEVELS, EVENT_STAGES, EventRow, StageChip } from '@/components/library/EventTimeline'
import { Card, CardContent } from '@/components/ui/card'
import { Button } from '@/components/ui/button'

/** 单页条数（服务端上限 200） */
const PAGE_LIMIT = 100

export function EventsPage() {
  const { t } = useTranslation()
  const [stage, setStage] = useState('')
  const [level, setLevel] = useState('')
  const [events, setEvents] = useState<MaterialEventRsp[] | null>(null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState(false)

  const load = useCallback(
    async (offset: number, replace: boolean) => {
      setLoading(true)
      setError(false)
      try {
        const rsp = await listMaterialEvents({ stage: stage || undefined, level: level || undefined, order: 'desc', offset, limit: PAGE_LIMIT })
        setEvents((prev) => (replace ? rsp.events : (prev ?? []).concat(rsp.events)))
      } catch {
        setError(true)
      } finally {
        setLoading(false)
      }
    },
    [stage, level],
  )

  // 初次加载与筛选变化：重拉首页（最新在前）
  useEffect(() => {
    void load(0, true)
  }, [load])

  const loadedCount = events?.length ?? 0

  return (
    <div className="mx-auto w-full max-w-4xl">
      <h2 className="mb-4 text-lg font-semibold" data-testid="events-title">
        {t('events.title')}
      </h2>
      <Card>
        <CardContent className="pt-6">
          {/* 阶段筛选（与素材详情页日志页签同一组 chip 样式） */}
          <div className="mb-3 flex flex-wrap items-center gap-1.5" role="group" aria-label={t('trace.log.filter')}>
            <StageChip stage="all" active={stage === ''} onClick={() => setStage('')} label={t('trace.log.filterAll')} />
            {EVENT_STAGES.map((s) => (
              <StageChip key={s} stage={s} active={stage === s} onClick={() => setStage(s)} label={t(`trace.stage.${s}`)} />
            ))}
          </div>
          {/* 级别筛选（与阶段 AND，#117） */}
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
          {!loading && !error && events !== null && events.length === 0 && (
            <div className="py-6 text-center text-sm text-muted-foreground" data-testid="events-empty">
              {t('events.empty')}
            </div>
          )}
          {!loading && error === false && events !== null && events.length > 0 && (
            <ol className="flex flex-col" data-testid="events-list">
              {events.map((evt) => (
                <EventRow key={evt.id} evt={evt} sourceHref="/lib/trace" />
              ))}
            </ol>
          )}
          {/* 加载更多：offset 向后翻页（服务端 limit ≤200） */}
          {!loading && !error && events !== null && loadedCount > 0 && loadedCount % PAGE_LIMIT === 0 && (
            <div className="pt-3 text-center">
              <Button variant="outline" onClick={() => void load(loadedCount, false)} data-testid="events-load-more">
                {t('events.loadMore')}
              </Button>
            </div>
          )}
        </CardContent>
      </Card>
    </div>
  )
}
