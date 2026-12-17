/** 溯源页「概览」页签：源素材、采集任务与改造任务列表。 */
import { useTranslation } from 'react-i18next'
import type { MaterialTraceRsp } from '@/api/library'
import { sourceThumbnailURL } from '@/api/library'
import { fmtTime } from '@/components/library/EventTimeline'
import { Badge } from '@/components/ui/badge'
import { Card, CardContent } from '@/components/ui/card'
import { COLLECT_STATUS_KEYS, KV, REFINE_STATUS_KEYS, SOURCE_STATUS_KEYS } from './shared'

/** 源素材信息：缩略图、署名义务（license/attribution）、Caption 与状态 */
export function SourceCard({ trace }: { trace: MaterialTraceRsp }) {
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
export function CollectCard({ trace }: { trace: MaterialTraceRsp }) {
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
export function RefinementsCard({ refinements }: { refinements: MaterialTraceRsp['refinements'] }) {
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
