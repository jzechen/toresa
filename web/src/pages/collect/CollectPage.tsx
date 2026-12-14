import { useCallback, useEffect, useRef, useState } from 'react'
import {
  CollectTaskRsp,
  CreateCollectTaskReq,
  createCollectTask,
  getCollectTask,
  isTerminal,
} from '../../api/collect'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

/** Openverse 许可代码（POST /collections licenses 字段取值） */
const LICENSE_OPTIONS: Array<{ code: string; label: string }> = [
  { code: 'cc0', label: 'CC0 公共领域' },
  { code: 'pdm', label: '公共领域标记' },
  { code: 'by', label: 'CC BY' },
  { code: 'by-sa', label: 'CC BY-SA' },
  { code: 'by-nc', label: 'CC BY-NC' },
  { code: 'by-nc-sa', label: 'CC BY-NC-SA' },
  { code: 'by-nd', label: 'CC BY-ND' },
  { code: 'by-nc-nd', label: 'CC BY-NC-ND' },
]

const STATUS_LABELS: Record<string, string> = {
  pending: '排队中',
  running: '采集中',
  succeeded: '已完成',
  failed: '失败',
}

const POLL_INTERVAL_MS = 1000

const DEFAULT_FORM: CreateCollectTaskReq = {
  keyword: '',
  pages: 5,
  licenses: ['cc0', 'pdm', 'by', 'by-sa'],
}

/** 复选框统一观感 */
const CHECK_CLS = 'size-4 cursor-pointer accent-[var(--primary)]'

export default function CollectPage() {
  const [form, setForm] = useState<CreateCollectTaskReq>(DEFAULT_FORM)
  const [creating, setCreating] = useState(false)
  const [formError, setFormError] = useState('')
  const [task, setTask] = useState<CollectTaskRsp | null>(null)
  const [pollError, setPollError] = useState('')

  // 轮询：创建成功后每秒拉取任务进度，至终态停止；组件卸载或换任务时清理。
  const timerRef = useRef<number | null>(null)
  const stopPolling = useCallback(() => {
    if (timerRef.current !== null) {
      window.clearInterval(timerRef.current)
      timerRef.current = null
    }
  }, [])

  useEffect(() => stopPolling, [stopPolling])

  const poll = useCallback(
    (taskID: string) => {
      stopPolling()
      timerRef.current = window.setInterval(async () => {
        try {
          const rsp = await getCollectTask(taskID)
          setTask(rsp)
          setPollError('')
          if (isTerminal(rsp.status)) stopPolling()
        } catch (err) {
          // 单次轮询失败（网络抖动/限流）不终止任务，保留上一次进度继续轮询
          setPollError(err instanceof Error ? err.message : '查询进度失败')
        }
      }, POLL_INTERVAL_MS)
    },
    [stopPolling],
  )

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
      setFormError('请填写关键词')
      return
    }
    if (form.licenses.length === 0) {
      setFormError('请至少选择一种许可范围')
      return
    }
    setFormError('')
    setCreating(true)
    try {
      const rsp = await createCollectTask({ keyword, pages: form.pages, licenses: form.licenses })
      setTask({
        taskID: rsp.taskID,
        status: 'pending',
        keyword,
        pages: form.pages,
        donePages: 0,
        foundCount: 0,
        savedCount: 0,
        licenses: form.licenses,
      })
      poll(rsp.taskID)
    } catch (err) {
      setFormError(err instanceof Error ? err.message : '创建采集任务失败')
    } finally {
      setCreating(false)
    }
  }

  return (
    <div className="mx-auto w-full max-w-3xl">
      <h2 className="mb-4 text-xl font-semibold">采集工作台</h2>

      <Card className="max-w-xl">
        <CardContent>
          <form className="flex flex-col gap-4" onSubmit={submit}>
            <div className="flex flex-col gap-2">
              <Label htmlFor="collect-keyword" className="w-24 text-muted-foreground">
                关键词
              </Label>
              <Input
                id="collect-keyword"
                value={form.keyword}
                placeholder="如：山景"
                maxLength={200}
                onChange={(e) => setForm((prev) => ({ ...prev, keyword: e.target.value }))}
              />
            </div>
            <div className="flex flex-col gap-2">
              <Label htmlFor="collect-pages" className="w-24 text-muted-foreground">
                翻页上限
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
                  1~12 页（Openverse 单关键词最多约 12 页结果）
                </span>
              </div>
            </div>
            <div className="flex flex-col gap-2">
              <Label className="w-24 text-muted-foreground">许可范围</Label>
              <div className="grid grid-cols-[repeat(2,minmax(160px,1fr))] gap-x-4 gap-y-1">
                {LICENSE_OPTIONS.map((opt) => (
                  <Label key={opt.code} className="cursor-pointer gap-1.5 text-[13px] font-normal">
                    <input
                      type="checkbox"
                      className={CHECK_CLS}
                      checked={form.licenses.includes(opt.code)}
                      onChange={() => toggleLicense(opt.code)}
                    />
                    {opt.label}
                  </Label>
                ))}
              </div>
            </div>
            <div className="flex items-center gap-2">
              <Button type="submit" disabled={creating}>
                {creating ? '创建中…' : '创建采集任务'}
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

      {task && <TaskProgress task={task} pollError={pollError} />}
      {!task && (
        <p className="mt-4 text-[13px] text-muted-foreground">
          创建任务后此处展示实时进度：翻页进度、命中与入库数量。
        </p>
      )}
    </div>
  )
}

function TaskProgress({ task, pollError }: { task: CollectTaskRsp; pollError: string }) {
  const done = isTerminal(task.status)
  const percent = task.pages > 0 ? Math.min(100, Math.round((task.donePages / task.pages) * 100)) : 0
  const statusLabel = STATUS_LABELS[task.status] ?? task.status

  return (
    <Card className="mt-4 max-w-xl" data-testid="collect-progress">
      <CardContent className="flex flex-col gap-2">
        <div className="flex items-center gap-2">
          <b>采集任务 {task.taskID}</b>
          <Badge
            variant={task.status === 'succeeded' ? 'default' : task.status === 'failed' ? 'destructive' : 'outline'}
          >
            {statusLabel}
          </Badge>
          <span className="flex-1" />
          <span className="text-sm text-muted-foreground">{task.keyword}</span>
        </div>
        <div className="my-1 h-2 w-full overflow-hidden rounded bg-muted">
          <div className="h-full bg-primary transition-[width] duration-300" style={{ width: `${percent}%` }} />
        </div>
        <div className="flex flex-wrap items-center gap-4 text-[13px]">
          <span>
            已翻页 {task.donePages} / {task.pages}
          </span>
          <span>命中 {task.foundCount}</span>
          <span>入库 {task.savedCount}</span>
          <span className="flex-1" />
          <span className="text-muted-foreground">许可：{task.licenses.join(', ')}</span>
        </div>
        {task.status === 'failed' && task.error && (
          <p className="text-sm text-destructive">{task.error}</p>
        )}
        {pollError && <p className="text-xs text-muted-foreground">进度查询异常：{pollError}</p>}
        {done && (
          <p className={task.status === 'succeeded' ? 'text-sm text-emerald-600 dark:text-emerald-400' : 'text-xs text-muted-foreground'}>
            {task.status === 'succeeded'
              ? '采集完成，源素材已入库，可在素材库查看。'
              : '任务失败，可调整关键词或许可范围重试。'}
          </p>
        )}
      </CardContent>
    </Card>
  )
}
