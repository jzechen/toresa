/** 溯源页「源素材」页签：全模态预览与导出勾选。 */
import { useTranslation } from 'react-i18next'
import type { MaterialTraceRsp } from '@/api/library'
import type { ExportItem } from '@/api/exports'
import { SourceMediaPreview } from '@/components/media/SourceMediaPreview'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { CHECK_CLS, KV, exportItemKey } from './shared'

/** 源素材页签（票 #113 页签骨架 + #114 全模态预览）：预览由 SourceMediaPreview
 * 提供——image/audio/video 走源文件端点直出（Range 可拖动），3D 源素材经
 * zip 条目端点加载 gltf，zip 缺失/损坏时回退来源缩略图；归档失败在预览下方
 * 提示「仅外链」。卡片保留署名义务与来源链接。票 #118 起可勾选导出源素材；
 * #119 增加「导出完整谱系」一键动作（includeDownstream，全部尝试随包） */
export function SourceMediaCard({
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
