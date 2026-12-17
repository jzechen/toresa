/** 溯源页「特征描述」页签：按改造尝试展示历史 Caption。 */
import { useTranslation } from 'react-i18next'
import type { MaterialTraceRsp, SourceAttemptRsp } from '@/api/library'
import type { ExportItem } from '@/api/exports'
import { Badge } from '@/components/ui/badge'
import { Card, CardContent } from '@/components/ui/card'
import { ATTEMPT_STATUS_KEYS, CHECK_CLS, exportItemKey } from './shared'

/** 特征描述（Caption，ADR-0003）：语音源为转写文本。票 #115 起按尝试展示
 * 历史 caption（最新在前）；无尝试文档的存量源素材回退 source.caption */
export function CaptionCard({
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
