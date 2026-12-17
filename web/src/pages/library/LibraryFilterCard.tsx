import { useTranslation } from 'react-i18next'
import { ListSourcesReq } from '@/api/library'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

/** 下拉框统一观感（原生 select + token 化边框/圆角，shadcn 暂未引入 Select 组件） */
const SELECT_CLS =
  'h-9 rounded-md border border-input bg-transparent px-2 text-sm outline-none focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50 disabled:cursor-not-allowed disabled:opacity-50'

export function LibraryFilterCard({
  filters,
  setFilters,
  onApply,
  loading,
}: {
  filters: ListSourcesReq
  setFilters: (f: ListSourcesReq) => void
  onApply: () => void
  loading: boolean
}) {
  const { t } = useTranslation()
  return (
    <Card className="mb-4">
      <CardContent>
      <div className="flex flex-wrap items-center gap-3">
        <Label className="whitespace-nowrap text-muted-foreground">
          {t('library.filterTaskID')}
          <Input
            className="w-44"
            value={filters.taskID ?? ''}
            placeholder={t('library.filterTaskIDPlaceholder')}
            onChange={(e) => setFilters({ ...filters, taskID: e.target.value })}
          />
        </Label>
        <Label className="whitespace-nowrap text-muted-foreground">
          {t('library.filterKeyword')}
          <Input
            className="w-44"
            value={filters.keyword ?? ''}
            placeholder={t('library.filterKeywordPlaceholder')}
            onChange={(e) => setFilters({ ...filters, keyword: e.target.value })}
          />
        </Label>
        <Label className="whitespace-nowrap text-muted-foreground">
          {t('library.filterStatus')}
          <select
            className={SELECT_CLS}
            value={filters.status ?? ''}
            onChange={(e) => setFilters({ ...filters, status: e.target.value })}
          >
            <option value="">{t('common.all')}</option>
            <option value="collected">{t('status.source.collected')}</option>
            <option value="refining">{t('status.source.refining')}</option>
            <option value="pending_review">{t('status.source.pending_review')}</option>
          </select>
        </Label>
        <Label className="whitespace-nowrap text-muted-foreground">
          {t('library.filterType')}
          <select
            className={SELECT_CLS}
            value={filters.mediaType ?? ''}
            onChange={(e) => setFilters({ ...filters, mediaType: e.target.value })}
          >
            <option value="">{t('common.all')}</option>
            <option value="image">{t('common.image')}</option>
            <option value="audio">{t('common.audio')}</option>
            <option value="video">{t('common.video')}</option>
            <option value="model">{t('common.model3d')}</option>
          </select>
        </Label>
        <Label className="whitespace-nowrap text-muted-foreground">
          {t('common.sort')}
          <select
            className={SELECT_CLS}
            value={filters.order ?? 'desc'}
            onChange={(e) => setFilters({ ...filters, order: e.target.value })}
          >
            <option value="desc">{t('library.sortNewest')}</option>
            <option value="asc">{t('library.sortOldest')}</option>
          </select>
        </Label>
        <Button onClick={onApply} disabled={loading}>
          {loading ? t('library.querying') : t('library.query')}
        </Button>
      </div>
      </CardContent>
    </Card>
  )
}
