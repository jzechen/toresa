import { useTranslation } from 'react-i18next'
import { RefinementRsp, isRefineTerminal } from '@/api/library'
import { RefineMode, RefineMediaType, RefineParams } from '@/state/preferences'
import { ProgressBar } from '@/components/progress-bar'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

/** 下拉框统一观感（原生 select + token 化边框/圆角，shadcn 暂未引入 Select 组件） */
const SELECT_CLS =
  'h-9 rounded-md border border-input bg-transparent px-2 text-sm outline-none focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50 disabled:cursor-not-allowed disabled:opacity-50'

/** 批量改造操作条：勾选计数、参数表单、触发/发给 Agent/导出操作与提示。 */
export function LibraryRefineBar({
  selectedCount,
  hasSources,
  refineParams,
  setRefineParams,
  onToggleSelectAll,
  onTriggerSelected,
  onSendToAgent,
  onExportLineage,
  exporting,
  triggerError,
  exportStatus,
}: {
  selectedCount: number
  hasSources: boolean
  refineParams: RefineParams
  setRefineParams: (updater: (prev: RefineParams) => RefineParams) => void
  onToggleSelectAll: () => void
  onTriggerSelected: () => void
  onSendToAgent: () => void
  onExportLineage: () => void
  exporting: boolean
  triggerError: string
  exportStatus: string
}) {
  const { t } = useTranslation()
  return (
    <Card className="mb-4" data-testid="refine-bar">
      <CardContent className="flex flex-col gap-2">
      <div className="flex flex-wrap items-center gap-2">
        <span className="text-sm" data-testid="selected-count">
          {t('library.selectedCount', { count: selectedCount })}
        </span>
        <Button
          variant="outline"
          size="sm"
          onClick={onToggleSelectAll}
          disabled={!hasSources}
        >
          {t('library.selectAllEligible')}
        </Button>
        <span className="flex-1" />
        <Label className="whitespace-nowrap text-muted-foreground">
          {t('library.refineMediaType')}{' '}
          <select
            className={SELECT_CLS}
            value={refineParams.mediaType}
            onChange={(e) =>
              setRefineParams((p) => ({ ...p, mediaType: e.target.value as RefineMediaType }))
            }
          >
            <option value="image">{t('common.image')}</option>
            <option value="audio">{t('common.audio')}</option>
            <option value="video">{t('common.video')}</option>
            <option value="model">{t('common.model3d')}</option>
          </select>
        </Label>
        <Label className="whitespace-nowrap text-muted-foreground">
          {t('library.refineMode')}{' '}
          <select
            className={SELECT_CLS}
            value={refineParams.mode}
            onChange={(e) =>
              setRefineParams((p) => ({ ...p, mode: e.target.value as RefineMode }))
            }
          >
            <option value="regeneration">{t('library.modeRegeneration')}</option>
            <option value="transform">{t('library.modeTransform')}</option>
          </select>
        </Label>
        <Label className="whitespace-nowrap text-muted-foreground">
          Caption Profile{' '}
          <Input
            className="w-40"
            value={refineParams.captionProfile}
            placeholder={t('library.captionProfilePlaceholder')}
            onChange={(e) => setRefineParams((p) => ({ ...p, captionProfile: e.target.value }))}
          />
        </Label>
        <Label className="whitespace-nowrap text-muted-foreground">
          {t('library.generateProfile')}{' '}
          <Input
            className="w-40"
            value={refineParams.generateProfile}
            placeholder={t('library.generateProfilePlaceholder')}
            onChange={(e) => setRefineParams((p) => ({ ...p, generateProfile: e.target.value }))}
          />
        </Label>
        <Label className="whitespace-nowrap text-muted-foreground">
          {t('library.variantCount')}{' '}
          <Input
            type="number"
            min={4}
            max={8}
            className="w-16"
            value={refineParams.variantCount}
            onChange={(e) =>
              setRefineParams((p) => ({ ...p, variantCount: Number(e.target.value) }))
            }
          />
        </Label>
        <Button onClick={onTriggerSelected} disabled={selectedCount === 0}>
          {t('library.refineSelected')}
        </Button>
        <Button variant="outline" onClick={onSendToAgent} disabled={selectedCount === 0} data-testid="send-to-agent">
          {t('common.sendToAgent')}
        </Button>
        <Button
          variant="outline"
          onClick={onExportLineage}
          disabled={selectedCount === 0 || exporting}
          data-testid="export-lineage"
        >
          {t('trace.exportFullLineage')}
        </Button>
      </div>
      {triggerError && (
        <p className="text-sm text-destructive" role="alert">
          {triggerError}
        </p>
      )}
      {/* 导出状态与警告（图片源归档失败等，spec §4.3）就地展示，不打断操作 */}
      {exportStatus && (
        <p className="text-xs text-muted-foreground" role="status" data-testid="export-lineage-status">
          {exportStatus}
        </p>
      )}
      <p className="text-xs text-muted-foreground">
        {t('library.refineHint')}
      </p>
      </CardContent>
    </Card>
  )
}

/** 近期改造任务列表：有终态诊断与失败同参重发。 */
export function LibraryRefineTaskList({
  refTasks,
  refListError,
  onRetry,
}: {
  refTasks: RefinementRsp[] | null
  refListError: string
  onRetry: (task: RefinementRsp) => void
}) {
  const { t } = useTranslation()
  if (refTasks === null || refTasks.length === 0) return null
  return (
    <div className="mb-4 flex flex-col gap-3" data-testid="refine-task-list">
      <h3 className="text-sm font-semibold text-muted-foreground">
        {t('library.refineTaskListTitle')}
      </h3>
      {refListError && (
        <p className="text-sm text-destructive" role="alert">
          {refListError}
        </p>
      )}
      {refTasks.map((rt) => (
        <RefineProgress
          key={rt.taskID}
          task={rt}
          pollError=""
          onRetryFailed={() => onRetry(rt)}
        />
      ))}
    </div>
  )
}

function RefineProgress({
  task,
  pollError,
  onRetryFailed,
}: {
  task: RefinementRsp
  pollError: string
  onRetryFailed: () => void
}) {
  const done = isRefineTerminal(task.status)
  const percent = task.total > 0 ? Math.min(100, Math.round((task.doneCount / task.total) * 100)) : 0
  const { t } = useTranslation()
  const refineStatusKeys = ['pending', 'running', 'succeeded', 'failed']
  const label = refineStatusKeys.includes(task.status)
    ? t(`status.refine.${task.status}`)
    : task.status

  return (
    <Card className="mb-4" data-testid="refine-progress">
      <CardContent className="flex flex-col gap-2">
      <div className="flex items-center gap-2">
        <b>{t('library.refineTask', { id: task.taskID })}</b>
        <Badge variant={task.status === 'succeeded' ? 'default' : task.status === 'failed' ? 'destructive' : 'outline'}>
          {label}
        </Badge>
        <span className="flex-1" />
        <span className="text-xs text-muted-foreground">
          {t('library.refineMeta', {
            type: t(`common.${task.mediaType === 'model' ? 'model3d' : task.mediaType}`),
            mode: t(task.mode === 'transform' ? 'library.modeTransform' : 'library.modeRegeneration'),
            caption: task.captionProfile,
            generate: task.generateProfile,
            variants: task.variantCount,
          })}
        </span>
      </div>
      <ProgressBar percent={percent} className="my-3" />
      <div className="flex flex-wrap items-center gap-4 text-sm">
        <span>{t('common.progressCount', { done: task.doneCount, total: task.total })}</span>
        <span className="text-emerald-600 dark:text-emerald-400">
          {t('common.succeededCount', { n: task.succeededCount })}
        </span>
        <span className={task.failedCount > 0 ? 'text-destructive' : ''}>
          {t('common.failedCount', { n: task.failedCount })}
        </span>
        <span className="flex-1" />
        {done && task.failedCount > 0 && (
          <Button size="sm" onClick={onRetryFailed}>
            {t('library.retryFailed')}
          </Button>
        )}
      </div>
      {done && task.status === 'succeeded' && (
        <p className="text-sm text-emerald-600 dark:text-emerald-400">{t('library.doneMsg')}</p>
      )}
      {done && task.status === 'failed' && (
        <p className="text-sm text-destructive">{task.error ?? t('library.partialFailMsg')}</p>
      )}
      {pollError && <p className="text-xs text-muted-foreground">{t('common.pollError', { msg: pollError })}</p>}
      </CardContent>
    </Card>
  )
}
