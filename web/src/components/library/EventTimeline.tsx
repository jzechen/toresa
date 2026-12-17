/**
 * 流程事件时间线共享件（spec material-lineage §5）：事件行、阶段/级别筛选
 * chip 与常量。素材详情页的「流程日志」页签与全局「流程日志」页共用——
 * 事件文案由语言包渲染（trace.log.*，未知码回退原值）。
 */
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'

import { Badge } from '@/components/ui/badge'
import type { MaterialEventRsp } from '@/api/library'

/** 流程事件阶段全集（spec §5） */
export const EVENT_STAGES = ['collect', 'archive', 'caption', 'refine', 'screen', 'review', 'export'] as const

/** 事件级别全集（#117 验收：级别筛选；缺省全部，再次点击同项取消） */
export const EVENT_LEVELS = ['info', 'warn', 'error'] as const

export function fmtTime(iso: string): string {
  const t = Date.parse(iso)
  return Number.isNaN(t) ? '-' : new Date(t).toLocaleString()
}

/** 事件级别配色：error 红、warn 琥珀、info 灰 */
export function levelTextCls(level: string): string {
  if (level === 'error') return 'text-destructive'
  if (level === 'warn') return 'text-amber-600 dark:text-amber-400'
  return 'text-muted-foreground'
}

/** 阶段筛选 chip：全部 / 各阶段（选中高亮）；testid 用阶段键，不随语言变化 */
export function StageChip({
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

/** 单条事件行：时间 · 阶段 · 事件（语言包渲染，未知码回退原值） · 级别；
 * 次行摘要：错误消息（destructive）/ 跳过原因 / 初筛结果（分数·规则·淘汰
 * 原因，#117）/ 终审审计（审核人·理由，#120）/ 未知事件的 k=v 全量。
 * sourceHref 提供时（全局流程日志页），行尾追加「查看素材」链接跳详情。 */
export function EventRow({ evt, sourceHref }: { evt: MaterialEventRsp; sourceHref?: string }) {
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
      {(summary || (sourceHref && evt.sourceID)) && (
        <div className={`pl-[10.5rem] text-xs break-words ${evt.detail.error ? 'text-destructive' : 'text-muted-foreground'}`}>
          {summary}
          {sourceHref && evt.sourceID && (
            <Link
              to={`${sourceHref}/${evt.sourceID}`}
              className="ml-2 whitespace-nowrap text-primary hover:underline"
              data-testid="events-open-source"
            >
              {t('events.openSource')}
            </Link>
          )}
        </div>
      )}
    </li>
  )
}
