import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  ListSourcesRsp,
  SourceMaterialListRsp,
  isRefineFailed,
  sourceThumbnailURL,
} from '@/api/library'
import { MediaThumbnailPlaceholder } from '@/components/media/MediaThumbnailPlaceholder'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'

const STATUS_KEYS: Record<string, string> = {
  collected: 'status.source.collected',
  refining: 'status.source.refining',
  pending_review: 'status.source.pending_review',
}

/** 复选框统一观感 */
const CHECK_CLS = 'size-4 cursor-pointer accent-[var(--primary)]'

/** 源素材分页列表卡片：错误提示 + 表格 + 翻页。 */
export function LibrarySourceTable({
  list,
  selected,
  loading,
  loadError,
  curPage,
  pageCount,
  onToggle,
  onOpen,
  onPrev,
  onNext,
}: {
  list: ListSourcesRsp
  selected: Set<string>
  loading: boolean
  loadError: string
  curPage: number
  pageCount: number
  onToggle: (sourceID: string) => void
  onOpen: (sourceID: string) => void
  onPrev: () => void
  onNext: () => void
}) {
  const { t } = useTranslation()
  return (
    <Card>
      <CardContent className="flex flex-col gap-3">
      {loadError && (
        <p className="text-sm text-destructive" role="alert">
          {loadError}
        </p>
      )}
      <div className="overflow-x-auto">
        <table className="w-full text-sm" data-testid="source-table">
          <thead>
            <tr className="border-b text-left text-muted-foreground">
              <th className="px-1.5 py-2 font-medium" />
              <th className="px-1.5 py-2 font-medium">{t('library.thThumbnail')}</th>
              <th className="px-1.5 py-2 font-medium">{t('library.thTitleAuthor')}</th>
              <th className="px-1.5 py-2 font-medium">{t('library.thStatus')}</th>
              <th className="px-1.5 py-2 font-medium">{t('library.thLicense')}</th>
              <th className="px-1.5 py-2 font-medium">{t('library.thKeyword')}</th>
            </tr>
          </thead>
          <tbody>
            {list.sources.map((s) => (
              <SourceRow
                key={s.sourceID}
                source={s}
                picked={selected.has(s.sourceID)}
                onToggle={() => onToggle(s.sourceID)}
                onOpen={() => onOpen(s.sourceID)}
              />
            ))}
            {list.sources.length === 0 && !loading && (
              <tr>
                <td colSpan={6} className="py-6 text-center text-muted-foreground">
                  {t('library.empty')}
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
      <div className="mt-3 flex items-center justify-center gap-2">
        <Button variant="outline" size="sm" onClick={onPrev} disabled={curPage <= 1 || loading}>
          {t('common.prevPage')}
        </Button>
        <span className="text-xs text-muted-foreground">
          {t('library.pageInfo', { total: list.total, page: curPage, pages: pageCount })}
        </span>
        <Button variant="outline" size="sm" onClick={onNext} disabled={curPage >= pageCount || loading}>
          {t('common.nextPage')}
        </Button>
      </div>
      </CardContent>
    </Card>
  )
}

function SourceRow({
  source,
  picked,
  onToggle,
  onOpen,
}: {
  source: SourceMaterialListRsp
  picked: boolean
  onToggle: () => void
  onOpen: () => void
}) {
  const { t } = useTranslation()
  const [thumbFailed, setThumbFailed] = useState(false)
  const statusKey = STATUS_KEYS[source.status]
  const label = statusKey ? t(statusKey) : source.status
  const pendingReview = source.status === 'pending_review'
  const failed = isRefineFailed(source)
  // 只有图片素材有图片缩略图；音频/视频/3D 的 file 端点是媒体本体，
  // 用 <img> 加载必然破图，统一渲染占位缩略图（图片加载失败同样回退占位）
  const showPlaceholder = source.mediaType !== 'image' || thumbFailed
  return (
    <tr className={`border-b border-border/50 align-top ${failed ? 'bg-destructive/5' : ''}`}>
      <td className="px-1.5 py-2">
        <input
          type="checkbox"
          className={CHECK_CLS}
          checked={picked}
          onChange={onToggle}
          aria-label={t('library.selectAria', { title: source.title })}
        />
      </td>
      <td className="px-1.5 py-2">
        {showPlaceholder ? (
          <MediaThumbnailPlaceholder
            mediaType={source.mediaType}
            className="h-[54px] w-[72px] rounded"
            onClick={onOpen}
          />
        ) : (
          <img
            className="block h-[54px] w-[72px] cursor-pointer rounded object-cover bg-muted"
            src={sourceThumbnailURL(source.sourceID)}
            alt={source.title}
            loading="lazy"
            onClick={onOpen}
            onError={() => setThumbFailed(true)}
          />
        )}
      </td>
      <td className="px-1.5 py-2">
        <div
          className="max-w-72 cursor-pointer truncate hover:text-primary"
          title={source.title}
          onClick={onOpen}
          role="button"
          tabIndex={0}
          onKeyDown={(e) => {
            if (e.key === 'Enter' || e.key === ' ') onOpen()
          }}
        >
          {source.title || t('common.untitled')}
        </div>
        <div className="text-xs text-muted-foreground">{source.creator}</div>
      </td>
      <td className="px-1.5 py-2">
        <Badge variant={pendingReview ? 'default' : 'outline'}>{label}</Badge>
        {failed && (
          <div className="mt-0.5 max-w-64 truncate text-xs text-destructive" title={source.refineError}>
            {source.refineError}
          </div>
        )}
      </td>
      <td className="px-1.5 py-2 text-xs text-muted-foreground">{source.license}</td>
      <td className="px-1.5 py-2 text-xs text-muted-foreground">{source.keyword}</td>
    </tr>
  )
}
