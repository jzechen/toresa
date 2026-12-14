/**
 * 素材库页（票 #33）：源素材分页列表（筛选/分页）→ 勾选批量触发改造
 * （Caption/生成 Profile 与变体数）→ 改造进度轮询（成功/失败计数）
 * → 失败素材同参一键重发（重发语义 = 同参 POST /refinements，spec §7.2）。
 */
import { useCallback, useEffect, useRef, useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import {
  ListSourcesReq,
  ListSourcesRsp,
  RefinementRsp,
  SourceMaterialListRsp,
  getRefinement,
  isRefineFailed,
  isRefineTerminal,
  listSources,
  sourceThumbnailURL,
  triggerRefinement,
} from '../../api/library'
import { ApiError } from '../../api/client'
import { AgentSelectionItem, setAgentSelection } from '../../state/agentSelection'

const PAGE_SIZE = 20
const POLL_INTERVAL_MS = 1000

/** 上次成功使用的改造参数（localStorage 持久化，重发/再次选材时带出） */
const REFINE_PARAMS_KEY = 'toresa.refineParams'

interface RefineParams {
  captionProfile: string
  generateProfile: string
  variantCount: number
}

function loadRefineParams(): RefineParams {
  try {
    const raw = localStorage.getItem(REFINE_PARAMS_KEY)
    if (raw) {
      const p = JSON.parse(raw) as RefineParams
      if (p.captionProfile && p.generateProfile) return p
    }
  } catch {
    // 损坏的本地记录按缺省处理
  }
  return { captionProfile: '', generateProfile: '', variantCount: 4 }
}

const STATUS_LABELS: Record<string, string> = {
  collected: '已采集',
  refining: '改造中',
  pending_review: '待审',
}

export default function LibraryPage() {
  const navigate = useNavigate()
  // 筛选条件（输入态）与生效态（点「查询」后应用）分离，避免边输边刷
  const [filters, setFilters] = useState<ListSourcesReq>({})
  const [list, setList] = useState<ListSourcesRsp>({ total: 0, sources: [] })
  const [offset, setOffset] = useState(0)
  const [loading, setLoading] = useState(false)
  const [loadError, setLoadError] = useState('')

  const [selected, setSelected] = useState<Set<string>>(new Set())
  const [refineParams, setRefineParams] = useState<RefineParams>(loadRefineParams)
  const [triggerError, setTriggerError] = useState('')

  const [task, setTask] = useState<RefinementRsp | null>(null)
  const [pollError, setPollError] = useState('')

  const fetchList = useCallback(
    async (req: ListSourcesReq, off: number) => {
      setLoading(true)
      setLoadError('')
      try {
        const rsp = await listSources({ ...req, offset: off, limit: PAGE_SIZE })
        setList(rsp)
        // 翻页/筛选后清掉已不在当前页的选择，避免幽灵勾选
        setSelected(new Set())
      } catch (err) {
        setLoadError(err instanceof Error ? err.message : '加载素材列表失败')
      } finally {
        setLoading(false)
      }
    },
    [],
  )

  useEffect(() => {
    void fetchList({}, 0)
  }, [fetchList])

  // 改造任务进度轮询：至终态停止，终态后刷新列表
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
          const rsp = await getRefinement(taskID)
          setTask(rsp)
          setPollError('')
          if (isRefineTerminal(rsp.status)) {
            stopPolling()
            void fetchList(filters, offset)
          }
        } catch (err) {
          // 单次轮询失败不终止任务，保留上一次进度继续轮询
          setPollError(err instanceof Error ? err.message : '查询改造进度失败')
        }
      }, POLL_INTERVAL_MS)
    },
    [stopPolling, fetchList, filters, offset],
  )

  const applyFilters = () => {
    setOffset(0)
    void fetchList(filters, 0)
  }

  const gotoPage = (page: number) => {
    const off = (page - 1) * PAGE_SIZE
    setOffset(off)
    void fetchList(filters, off)
  }

  const toggleSelect = (sourceID: string) => {
    setSelected((prev) => {
      const next = new Set(prev)
      if (next.has(sourceID)) next.delete(sourceID)
      else next.add(sourceID)
      return next
    })
  }

  const toggleSelectAll = () => {
    const eligible = list.sources.filter((s) => s.status !== 'pending_review')
    const allPicked = eligible.length > 0 && eligible.every((s) => selected.has(s.sourceID))
    setSelected(allPicked ? new Set() : new Set(eligible.map((s) => s.sourceID)))
  }

  const saveParams = (p: RefineParams) => {
    setRefineParams(p)
    try {
      localStorage.setItem(REFINE_PARAMS_KEY, JSON.stringify(p))
    } catch {
      // 持久化失败不影响本页使用
    }
  }

  const trigger = async (sourceIDs: string[], params: RefineParams) => {
    setTriggerError('')
    try {
      const rsp = await triggerRefinement({
        sourceIDs,
        captionProfile: params.captionProfile,
        generateProfile: params.generateProfile,
        variantCount: params.variantCount,
      })
      saveParams(params)
      setTask({
        taskID: rsp.taskID,
        status: 'pending',
        captionProfile: params.captionProfile,
        generateProfile: params.generateProfile,
        variantCount: params.variantCount,
        total: sourceIDs.length,
        doneCount: 0,
        succeededCount: 0,
        failedCount: 0,
        sourceIDs,
      })
      poll(rsp.taskID)
      return true
    } catch (err) {
      setTriggerError(err instanceof ApiError ? err.message : '触发改造失败')
      return false
    }
  }

  const triggerSelected = async () => {
    if (selected.size === 0) return
    if (!refineParams.captionProfile.trim() || !refineParams.generateProfile.trim()) {
      setTriggerError('请填写 Caption 与生成模型的 Profile 名称（在管理端「密钥 / Profile」中配置）')
      return
    }
    await trigger([...selected], refineParams)
  }

  /** 勾选素材发给 agent（票 #38）：组装 selection（id+title+prompt）带入对话上下文 */
  const sendToAgent = () => {
    if (selected.size === 0) return
    const items: AgentSelectionItem[] = list.sources
      .filter((s) => selected.has(s.sourceID))
      .map((s) => ({ id: s.sourceID, title: s.title, prompt: s.keyword }))
    setAgentSelection({ sources: items, assets: [] })
    navigate('/agent')
  }

  /** 失败素材同参重发：直接复用终态任务里的 sourceIDs 与参数，
   *  已成功的源素材（pending_review）会被服务端跳过，只补跑失败的那部分 */
  const retryFailed = async () => {
    if (!task) return
    await trigger(task.sourceIDs, {
      captionProfile: task.captionProfile,
      generateProfile: task.generateProfile,
      variantCount: task.variantCount,
    })
  }

  const pageCount = Math.max(1, Math.ceil(list.total / PAGE_SIZE))
  const curPage = Math.floor(offset / PAGE_SIZE) + 1

  return (
    <div className="page page-wide">
      <div className="row">
        <h2>素材库</h2>
        <span className="spacer" />
        <Link to="/lib/published" className="dim small">
          已上架网格 →
        </Link>
      </div>

      <FilterCard filters={filters} setFilters={setFilters} onApply={applyFilters} loading={loading} />

      <div className="card refine-bar" data-testid="refine-bar">
        <div className="row">
          <span>
            已选 <b data-testid="selected-count">{selected.size}</b> 项
          </span>
          <button className="small-btn" onClick={toggleSelectAll} disabled={list.sources.length === 0}>
            全选可改造
          </button>
          <span className="spacer" />
          <label>
            Caption Profile{' '}
            <input
              className="profile-input"
              value={refineParams.captionProfile}
              placeholder="如 vlm-caption"
              onChange={(e) => setRefineParams((p) => ({ ...p, captionProfile: e.target.value }))}
            />
          </label>
          <label>
            生成 Profile{' '}
            <input
              className="profile-input"
              value={refineParams.generateProfile}
              placeholder="如 image-gen"
              onChange={(e) => setRefineParams((p) => ({ ...p, generateProfile: e.target.value }))}
            />
          </label>
          <label>
            变体数{' '}
            <input
              type="number"
              min={4}
              max={8}
              value={refineParams.variantCount}
              style={{ width: 64 }}
              onChange={(e) =>
                setRefineParams((p) => ({ ...p, variantCount: Number(e.target.value) }))
              }
            />
          </label>
          <button className="pri" onClick={triggerSelected} disabled={selected.size === 0}>
            批量改造
          </button>
          <button onClick={sendToAgent} disabled={selected.size === 0} data-testid="send-to-agent">
            发给 agent
          </button>
        </div>
        {triggerError && <div className="error-text">{triggerError}</div>}
        <div className="dim small form-hint-row">
          待审素材不可重复改造；改造失败的素材可勾选后再次触发（同参重发）。
        </div>
      </div>

      {task && (
        <RefineProgress task={task} pollError={pollError} onRetryFailed={retryFailed} />
      )}

      <div className="card source-table-card">
        {loadError && <div className="error-text">{loadError}</div>}
        <table className="source-table" data-testid="source-table">
          <thead>
            <tr>
              <th />
              <th>缩略图</th>
              <th>标题 / 作者</th>
              <th>状态</th>
              <th>许可</th>
              <th>关键词</th>
            </tr>
          </thead>
          <tbody>
            {list.sources.map((s) => (
              <SourceRow
                key={s.sourceID}
                source={s}
                picked={selected.has(s.sourceID)}
                onToggle={() => toggleSelect(s.sourceID)}
                onOpen={() => navigate(`/lib/trace/${encodeURIComponent(s.sourceID)}`)}
              />
            ))}
            {list.sources.length === 0 && !loading && (
              <tr>
                <td colSpan={6} className="dim" style={{ textAlign: 'center', padding: 20 }}>
                  暂无源素材，先到「采集工作台」创建采集任务。
                </td>
              </tr>
            )}
          </tbody>
        </table>
        <div className="row pager">
          <button onClick={() => gotoPage(curPage - 1)} disabled={curPage <= 1 || loading}>
            上一页
          </button>
          <span className="dim small">
            共 {list.total} 条 · 第 {curPage} / {pageCount} 页
          </span>
          <button onClick={() => gotoPage(curPage + 1)} disabled={curPage >= pageCount || loading}>
            下一页
          </button>
        </div>
      </div>
    </div>
  )
}

function FilterCard({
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
  return (
    <div className="card filter-card">
      <div className="row filter-row">
        <label>
          任务 ID
          <input
            value={filters.taskID ?? ''}
            placeholder="按采集任务筛选"
            onChange={(e) => setFilters({ ...filters, taskID: e.target.value })}
          />
        </label>
        <label>
          关键词
          <input
            value={filters.keyword ?? ''}
            placeholder="标题 / 采集关键词"
            onChange={(e) => setFilters({ ...filters, keyword: e.target.value })}
          />
        </label>
        <label>
          状态
          <select
            value={filters.status ?? ''}
            onChange={(e) => setFilters({ ...filters, status: e.target.value })}
          >
            <option value="">全部</option>
            <option value="collected">已采集</option>
            <option value="refining">改造中</option>
            <option value="pending_review">待审</option>
          </select>
        </label>
        <label>
          类型
          <select
            value={filters.mediaType ?? ''}
            onChange={(e) => setFilters({ ...filters, mediaType: e.target.value })}
          >
            <option value="">全部</option>
            <option value="image">图片</option>
          </select>
        </label>
        <label>
          排序
          <select
            value={filters.order ?? 'desc'}
            onChange={(e) => setFilters({ ...filters, order: e.target.value })}
          >
            <option value="desc">最新优先</option>
            <option value="asc">最早优先</option>
          </select>
        </label>
        <button className="pri" onClick={onApply} disabled={loading}>
          {loading ? '查询中…' : '查询'}
        </button>
      </div>
    </div>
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
  const label = STATUS_LABELS[source.status] ?? source.status
  const cls = source.status === 'pending_review' ? 'tag ok' : 'tag'
  const failed = isRefineFailed(source)
  return (
    <tr className={failed ? 'row-failed' : ''}>
      <td>
        <input type="checkbox" checked={picked} onChange={onToggle} aria-label={`选择 ${source.title}`} />
      </td>
      <td>
        <img
          className="thumb thumb-clickable"
          src={sourceThumbnailURL(source.sourceID)}
          alt={source.title}
          loading="lazy"
          onClick={onOpen}
        />
      </td>
      <td>
        <div
          className="source-title source-title-clickable"
          title={source.title}
          onClick={onOpen}
          role="button"
          tabIndex={0}
          onKeyDown={(e) => {
            if (e.key === 'Enter' || e.key === ' ') onOpen()
          }}
        >
          {source.title || '（无标题）'}
        </div>
        <div className="dim small">{source.creator}</div>
      </td>
      <td>
        <span className={cls}>{label}</span>
        {failed && <div className="error-text small refine-error">{source.refineError}</div>}
      </td>
      <td className="dim small">{source.license}</td>
      <td className="dim small">{source.keyword}</td>
    </tr>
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
  const label = { pending: '排队中', running: '改造中', succeeded: '已完成', failed: '存在失败' }[task.status] ?? task.status
  const statusClass = task.status === 'succeeded' ? 'tag ok' : task.status === 'failed' ? 'tag bad' : 'tag'

  return (
    <div className="card progress-card" data-testid="refine-progress">
      <div className="row">
        <b>改造任务 {task.taskID}</b>
        <span className={statusClass}>{label}</span>
        <span className="spacer" />
        <span className="dim small">
          Caption: {task.captionProfile} · 生成: {task.generateProfile} · 变体数 {task.variantCount}
        </span>
      </div>
      <div className="progress-track">
        <div className="progress-fill" style={{ width: `${percent}%` }} />
      </div>
      <div className="row progress-meta">
        <span>
          进度 {task.doneCount} / {task.total}
        </span>
        <span className="ok-text">成功 {task.succeededCount}</span>
        <span className={task.failedCount > 0 ? 'error-text' : ''}>失败 {task.failedCount}</span>
        <span className="spacer" />
        {done && task.failedCount > 0 && (
          <button className="pri" onClick={onRetryFailed}>
            失败素材同参重发
          </button>
        )}
      </div>
      {done && task.status === 'succeeded' && (
        <div className="ok-text">改造完成，变体已进入待审队列。</div>
      )}
      {done && task.status === 'failed' && (
        <div className="error-text">{task.error ?? '部分素材改造失败，可同参重发。'}</div>
      )}
      {pollError && <div className="dim small">进度查询异常：{pollError}</div>}
    </div>
  )
}
