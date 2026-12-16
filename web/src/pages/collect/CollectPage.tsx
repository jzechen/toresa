import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  CollectMediaType,
  CollectTaskRsp,
  CreateCollectTaskReq,
  createCollectTask,
  isTerminal,
  listCollectTasks,
} from '../../api/collect'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

/** Openverse 许可代码（POST /collections licenses 字段取值） */
const LICENSE_OPTIONS: Array<{ code: string; labelKey?: string; label?: string }> = [
  { code: 'cc0', labelKey: 'collect.licenseCC0' },
  { code: 'pdm', labelKey: 'collect.licensePDM' },
  { code: 'by', label: 'CC BY' },
  { code: 'by-sa', label: 'CC BY-SA' },
  { code: 'by-nc', label: 'CC BY-NC' },
  { code: 'by-nc-sa', label: 'CC BY-NC-SA' },
  { code: 'by-nd', label: 'CC BY-ND' },
  { code: 'by-nc-nd', label: 'CC BY-NC-ND' },
]

const STATUS_KEYS: Record<string, string> = {
  pending: 'status.collect.pending',
  running: 'status.collect.running',
  succeeded: 'status.collect.succeeded',
  failed: 'status.collect.failed',
}

/** 任务面板轮询间隔：有进行中任务时按此刷新列表，全部终态即停 */
const TASK_LIST_POLL_MS = 3000

/** video 专用来源（#73，全库 PD 零许可歧义）；model 仅 polyhaven（全库 CC0） */
const VIDEO_SOURCE_OPTIONS = [
  { code: 'nasa', labelKey: 'collect.sourceNASA' },
  { code: 'archive', labelKey: 'collect.sourceArchive' },
  { code: 'commons', labelKey: 'collect.sourceCommons' },
] as const

const DEFAULT_FORM: CreateCollectTaskReq = {
  keyword: '',
  pages: 5,
  licenses: ['cc0', 'pdm', 'by', 'by-sa'],
  mediaType: 'image',
}

/** 下拉框统一观感（原生 select + token 化边框/圆角，shadcn 暂未引入 Select 组件） */
const SELECT_CLS =
  'h-9 rounded-md border border-input bg-transparent px-2 text-sm outline-none focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50 disabled:cursor-not-allowed disabled:opacity-50'

/** 复选框统一观感 */
const CHECK_CLS = 'size-4 cursor-pointer accent-[var(--primary)]'

export default function CollectPage() {
  const { t } = useTranslation()
  const [form, setForm] = useState<CreateCollectTaskReq>(DEFAULT_FORM)
  const [creating, setCreating] = useState(false)
  const [formError, setFormError] = useState('')

  // 任务面板：近期任务列表（含历史与 agent 创建的任务），有进行中任务时轮询
  const [tasks, setTasks] = useState<CollectTaskRsp[] | null>(null)
  const [listError, setListError] = useState('')

  const loadTasks = useCallback(async () => {
    try {
      const rsp = await listCollectTasks()
      setTasks(rsp.tasks)
      setListError('')
    } catch (err) {
      // 单次轮询失败（网络抖动/限流）不清空已有列表，下一轮继续
      setListError(err instanceof Error ? err.message : t('collect.errPoll'))
    }
  }, [t])

  useEffect(() => {
    void loadTasks()
  }, [loadTasks])

  useEffect(() => {
    if (!tasks?.some((task) => !isTerminal(task.status))) return
    const id = window.setInterval(() => void loadTasks(), TASK_LIST_POLL_MS)
    return () => window.clearInterval(id)
  }, [tasks, loadTasks])

  const toggleLicense = (code: string) => {
    setForm((prev) => ({
      ...prev,
      licenses: prev.licenses.includes(code)
        ? prev.licenses.filter((c) => c !== code)
        : [...prev.licenses, code],
    }))
  }

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    const keyword = form.keyword.trim()
    if (!keyword) {
      setFormError(t('collect.errKeyword'))
      return
    }
    const mediaType = form.mediaType ?? 'image'
    // 许可范围仅 openverse 任务生效（#73）：PD/CC0 专用源的许可由源侧决定
    const openverseTask = mediaType === 'image' || mediaType === 'audio'
    if (openverseTask && form.licenses.length === 0) {
      setFormError(t('collect.errLicenses'))
      return
    }
    setFormError('')
    setCreating(true)
    try {
      await createCollectTask({
        keyword,
        pages: form.pages,
        licenses: form.licenses,
        mediaType,
        // video 可选专用来源（缺省 nasa）；model 仅 polyhaven
        source: mediaType === 'video' ? form.source || 'nasa' : mediaType === 'model' ? 'polyhaven' : undefined,
      })
      void loadTasks()
    } catch (err) {
      setFormError(err instanceof Error ? err.message : t('collect.errCreate'))
    } finally {
      setCreating(false)
    }
  }

  return (
    <div className="mx-auto w-full max-w-3xl">
      <h2 className="mb-4 text-xl font-semibold">{t('collect.title')}</h2>

      <Card className="max-w-xl">
        <CardContent>
          <form className="flex flex-col gap-4" onSubmit={submit}>
            <div className="flex flex-col gap-2">
              <Label htmlFor="collect-mediaType" className="w-24 text-muted-foreground">
                {t('collect.mediaType')}
              </Label>
              <select
                id="collect-mediaType"
                className={`${SELECT_CLS} w-40`}
                value={form.mediaType ?? 'image'}
                onChange={(e) => setForm((prev) => ({ ...prev, mediaType: e.target.value as CollectMediaType }))}
              >
                <option value="image">{t('common.image')}</option>
                <option value="audio">{t('common.audio')}</option>
                <option value="video">{t('common.video')}</option>
                <option value="model">{t('common.model3d')}</option>
              </select>
            </div>
            {form.mediaType === 'video' && (
              <div className="flex flex-col gap-2">
                <Label htmlFor="collect-source" className="w-24 text-muted-foreground">
                  {t('collect.source')}
                </Label>
                <select
                  id="collect-source"
                  className={`${SELECT_CLS} w-40`}
                  value={form.source ?? 'nasa'}
                  onChange={(e) => setForm((prev) => ({ ...prev, source: e.target.value }))}
                >
                  {VIDEO_SOURCE_OPTIONS.map((opt) => (
                    <option key={opt.code} value={opt.code}>
                      {t(opt.labelKey)}
                    </option>
                  ))}
                </select>
              </div>
            )}
            {form.mediaType === 'model' && (
              <p className="text-[13px] text-muted-foreground">
                {t('collect.modelSourceHint')}
              </p>
            )}
            <div className="flex flex-col gap-2">
              <Label htmlFor="collect-keyword" className="w-24 text-muted-foreground">
                {t('common.keyword')}
              </Label>
              <Input
                id="collect-keyword"
                value={form.keyword}
                placeholder={t('collect.keywordPlaceholder')}
                maxLength={200}
                onChange={(e) => setForm((prev) => ({ ...prev, keyword: e.target.value }))}
              />
            </div>
            <div className="flex flex-col gap-2">
              <Label htmlFor="collect-pages" className="w-24 text-muted-foreground">
                {t('collect.pages')}
              </Label>
              <div className="flex items-center gap-2">
                <Input
                  id="collect-pages"
                  type="number"
                  min={1}
                  max={12}
                  className="w-20"
                  value={form.pages}
                  onChange={(e) => setForm((prev) => ({ ...prev, pages: Number(e.target.value) }))}
                />
                <span className="text-xs text-muted-foreground">
                  {t('collect.pagesHint')}
                </span>
              </div>
            </div>
            {(form.mediaType ?? 'image') === 'image' || form.mediaType === 'audio' ? (
              <div className="flex flex-col gap-2">
                <Label className="w-24 text-muted-foreground">{t('collect.licenses')}</Label>
              <div className="grid grid-cols-[repeat(2,minmax(160px,1fr))] gap-x-4 gap-y-1">
                {LICENSE_OPTIONS.map((opt) => (
                  <Label key={opt.code} className="cursor-pointer gap-1.5 text-[13px] font-normal">
                    <input
                      type="checkbox"
                      className={CHECK_CLS}
                      checked={form.licenses.includes(opt.code)}
                      onChange={() => toggleLicense(opt.code)}
                    />
                    {opt.labelKey ? t(opt.labelKey) : opt.label}
                  </Label>
                ))}
              </div>
            </div>
            ) : (
              <p className="text-[13px] text-muted-foreground">{t('collect.licenseSourceHint')}</p>
            )}
            <div className="flex items-center gap-2">
              <Button type="submit" disabled={creating}>
                {creating ? t('collect.creating') : t('collect.submit')}
              </Button>
              {formError && (
                <span className="text-sm text-destructive" role="alert">
                  {formError}
                </span>
              )}
            </div>
          </form>
        </CardContent>
      </Card>

      {tasks !== null && tasks.length === 0 && !listError && (
        <p className="mt-4 text-[13px] text-muted-foreground">
          {t('collect.taskListEmpty')}
        </p>
      )}
      {tasks !== null && tasks.length > 0 && (
        <div className="mt-4 flex flex-col gap-3" data-testid="collect-task-list">
          <h3 className="text-sm font-semibold text-muted-foreground">
            {t('collect.taskListTitle')}
          </h3>
          {listError && (
            <p className="text-sm text-destructive" role="alert">
              {listError}
            </p>
          )}
          {tasks.map((task) => (
            <TaskProgress key={task.taskID} task={task} pollError="" />
          ))}
        </div>
      )}
    </div>
  )
}

function TaskProgress({ task, pollError }: { task: CollectTaskRsp; pollError: string }) {
  const { t } = useTranslation()
  const done = isTerminal(task.status)
  const percent = task.pages > 0 ? Math.min(100, Math.round((task.donePages / task.pages) * 100)) : 0
  const statusKey = STATUS_KEYS[task.status]
  const statusLabel = statusKey ? t(statusKey) : task.status

  return (
    <Card className="mt-4 max-w-xl" data-testid="collect-progress">
      <CardContent className="flex flex-col gap-2">
        <div className="flex items-center gap-2">
          <b>{t('collect.taskTitle', { id: task.taskID })}</b>
          <Badge
            variant={task.status === 'succeeded' ? 'default' : task.status === 'failed' ? 'destructive' : 'outline'}
          >
            {statusLabel}
          </Badge>
          {task.mediaType && (
            <Badge variant="outline">
              {t(`common.${task.mediaType === 'model' ? 'model3d' : task.mediaType}`)}
            </Badge>
          )}
          <span className="flex-1" />
          <span className="text-sm text-muted-foreground">{task.keyword}</span>
        </div>
        <div className="my-1 h-2 w-full overflow-hidden rounded bg-muted">
          <div className="h-full bg-primary transition-[width] duration-300" style={{ width: `${percent}%` }} />
        </div>
        <div className="flex flex-wrap items-center gap-4 text-[13px]">
          <span>{t('collect.donePages', { done: task.donePages, pages: task.pages })}</span>
          <span>{t('collect.found', { n: task.foundCount })}</span>
          <span>{t('collect.saved', { n: task.savedCount })}</span>
          <span className="flex-1" />
          {task.licenses && task.licenses.length > 0 && (
            <span className="text-muted-foreground">
              {t('collect.licenseList', { list: task.licenses.join(', ') })}
            </span>
          )}
        </div>
        {task.status === 'failed' && task.error && (
          <p className="text-sm text-destructive">{task.error}</p>
        )}
        {pollError && <p className="text-xs text-muted-foreground">{t('common.pollError', { msg: pollError })}</p>}
        {done && (
          <p className={task.status === 'succeeded' ? 'text-sm text-emerald-600 dark:text-emerald-400' : 'text-xs text-muted-foreground'}>
            {task.status === 'succeeded' ? t('collect.succeededMsg') : t('collect.failedMsg')}
          </p>
        )}
      </CardContent>
    </Card>
  )
}
