/** 溯源页底部导出操作条（票 #118）。 */
import { useTranslation } from 'react-i18next'
import { EXPORT_COUNT_LIMIT } from '@/api/exports'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { CHECK_CLS } from './shared'

export function ExportBar({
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
