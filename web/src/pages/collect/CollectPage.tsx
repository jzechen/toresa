import { useCallback, useEffect, useRef, useState } from 'react'
import {
  CollectTaskRsp,
  CreateCollectTaskReq,
  createCollectTask,
  getCollectTask,
  isTerminal,
} from '../../api/collect'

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
    <div className="page">
      <h2>采集工作台</h2>

      <form className="card form-card" onSubmit={submit}>
        <table className="forms">
          <tbody>
            <tr>
              <td>关键词</td>
              <td>
                <input
                  value={form.keyword}
                  placeholder="如：山景"
                  maxLength={200}
                  onChange={(e) => setForm((prev) => ({ ...prev, keyword: e.target.value }))}
                />
              </td>
            </tr>
            <tr>
              <td>翻页上限</td>
              <td>
                <input
                  type="number"
                  min={1}
                  max={12}
                  value={form.pages}
                  style={{ width: 80 }}
                  onChange={(e) => setForm((prev) => ({ ...prev, pages: Number(e.target.value) }))}
                />
                <span className="dim form-hint">1~12 页（Openverse 单关键词最多约 12 页结果）</span>
              </td>
            </tr>
            <tr>
              <td>许可范围</td>
              <td>
                <div className="license-grid">
                  {LICENSE_OPTIONS.map((opt) => (
                    <label key={opt.code} className="license-item">
                      <input
                        type="checkbox"
                        checked={form.licenses.includes(opt.code)}
                        onChange={() => toggleLicense(opt.code)}
                      />
                      {opt.label}
                    </label>
                  ))}
                </div>
              </td>
            </tr>
          </tbody>
        </table>
        <div className="row" style={{ marginTop: 12 }}>
          <button type="submit" className="pri" disabled={creating}>
            {creating ? '创建中…' : '创建采集任务'}
          </button>
          {formError && <span className="error-text">{formError}</span>}
        </div>
      </form>

      {task && <TaskProgress task={task} pollError={pollError} />}
      {!task && <div className="dim page-hint">创建任务后此处展示实时进度：翻页进度、命中与入库数量。</div>}
    </div>
  )
}

function TaskProgress({ task, pollError }: { task: CollectTaskRsp; pollError: string }) {
  const done = isTerminal(task.status)
  const percent = task.pages > 0 ? Math.min(100, Math.round((task.donePages / task.pages) * 100)) : 0
  const statusLabel = STATUS_LABELS[task.status] ?? task.status
  const statusClass = task.status === 'succeeded' ? 'tag ok' : task.status === 'failed' ? 'tag bad' : 'tag'

  return (
    <div className="card progress-card" data-testid="collect-progress">
      <div className="row">
        <b>采集任务 {task.taskID}</b>
        <span className={statusClass}>{statusLabel}</span>
        <span className="spacer" />
        <span className="dim">{task.keyword}</span>
      </div>
      <div className="progress-track">
        <div className="progress-fill" style={{ width: `${percent}%` }} />
      </div>
      <div className="row progress-meta">
        <span>
          已翻页 {task.donePages} / {task.pages}
        </span>
        <span>命中 {task.foundCount}</span>
        <span>入库 {task.savedCount}</span>
        <span className="spacer" />
        <span className="dim">许可：{task.licenses.join(', ')}</span>
      </div>
      {task.status === 'failed' && task.error && <div className="error-text">{task.error}</div>}
      {pollError && <div className="dim small">进度查询异常：{pollError}</div>}
      {done && <div className={task.status === 'succeeded' ? 'ok-text' : 'dim small'}>{task.status === 'succeeded' ? '采集完成，源素材已入库，可在素材库查看。' : '任务失败，可调整关键词或许可范围重试。'}</div>}
    </div>
  )
}
