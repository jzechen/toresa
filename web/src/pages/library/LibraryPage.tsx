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
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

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

/** 下拉框统一观感（原生 select + token 化边框/圆角，shadcn 暂未引入 Select 组件） */
const SELECT_CLS =
  'h-9 rounded-md border border-input bg-transparent px-2 text-sm outline-none focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50 disabled:cursor-not-allowed disabled:opacity-50'

/** 复选框统一观感 */
const CHECK_CLS = 'size-4 cursor-pointer accent-[var(--primary)]'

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
    <div className="mx-auto w-full max-w-5xl">
      <div className="mb-4 flex items-center gap-2">
        <h2 className="text-xl font-semibold">素材库</h2>
        <span className="flex-1" />
        <Link
          to="/lib/published"
          className="text-sm text-muted-foreground hover:text-foreground hover:underline"
        >
          已上架网格 →
        </Link>
      </div>

      <FilterCard filters={filters} setFilters={setFilters} onApply={applyFilters} loading={loading} />

      <Card className="mb-4" data-testid="refine-bar">
        <CardContent className="flex flex-col gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-sm">
            已选 <b data-testid="selected-count">{selected.size}</b> 项
          </span>
          <Button
            variant="outline"
            size="sm"
            onClick={toggleSelectAll}
            disabled={list.sources.length === 0}
          >
            全选可改造
          </Button>
          <span className="flex-1" />
          <Label className="whitespace-nowrap text-muted-foreground">
            Caption Profile{' '}
            <Input
              className="w-40"
              value={refineParams.captionProfile}
              placeholder="如 vlm-caption"
              onChange={(e) => setRefineParams((p) => ({ ...p, captionProfile: e.target.value }))}
            />
          </Label>
          <Label className="whitespace-nowrap text-muted-foreground">
            生成 Profile{' '}
            <Input
              className="w-40"
              value={refineParams.generateProfile}
              placeholder="如 image-gen"
              onChange={(e) => setRefineParams((p) => ({ ...p, generateProfile: e.target.value }))}
            />
          </Label>
          <Label className="whitespace-nowrap text-muted-foreground">
            变体数{' '}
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
          <Button onClick={triggerSelected} disabled={selected.size === 0}>
            批量改造
          </Button>
          <Button variant="outline" onClick={sendToAgent} disabled={selected.size === 0} data-testid="send-to-agent">
            发给 agent
          </Button>
        </div>
        {triggerError && (
          <p className="text-sm text-destructive" role="alert">
            {triggerError}
          </p>
        )}
        <p className="text-xs text-muted-foreground">
          待审素材不可重复改造；改造失败的素材可勾选后再次触发（同参重发）。
        </p>
        </CardContent>
      </Card>

      {task && (
        <RefineProgress task={task} pollError={pollError} onRetryFailed={retryFailed} />
      )}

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
                <th className="px-1.5 py-2 font-medium">缩略图</th>
                <th className="px-1.5 py-2 font-medium">标题 / 作者</th>
                <th className="px-1.5 py-2 font-medium">状态</th>
                <th className="px-1.5 py-2 font-medium">许可</th>
                <th className="px-1.5 py-2 font-medium">关键词</th>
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
                  <td colSpan={6} className="py-6 text-center text-muted-foreground">
                    暂无源素材，先到「采集工作台」创建采集任务。
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
        <div className="mt-3 flex items-center justify-center gap-2">
          <Button variant="outline" size="sm" onClick={() => gotoPage(curPage - 1)} disabled={curPage <= 1 || loading}>
            上一页
          </Button>
          <span className="text-xs text-muted-foreground">
            共 {list.total} 条 · 第 {curPage} / {pageCount} 页
          </span>
          <Button variant="outline" size="sm" onClick={() => gotoPage(curPage + 1)} disabled={curPage >= pageCount || loading}>
            下一页
          </Button>
        </div>
        </CardContent>
      </Card>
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
    <Card className="mb-4">
      <CardContent>
      <div className="flex flex-wrap items-center gap-3">
        <Label className="whitespace-nowrap text-muted-foreground">
          任务 ID
          <Input
            className="w-44"
            value={filters.taskID ?? ''}
            placeholder="按采集任务筛选"
            onChange={(e) => setFilters({ ...filters, taskID: e.target.value })}
          />
        </Label>
        <Label className="whitespace-nowrap text-muted-foreground">
          关键词
          <Input
            className="w-44"
            value={filters.keyword ?? ''}
            placeholder="标题 / 采集关键词"
            onChange={(e) => setFilters({ ...filters, keyword: e.target.value })}
          />
        </Label>
        <Label className="whitespace-nowrap text-muted-foreground">
          状态
          <select
            className={SELECT_CLS}
            value={filters.status ?? ''}
            onChange={(e) => setFilters({ ...filters, status: e.target.value })}
          >
            <option value="">全部</option>
            <option value="collected">已采集</option>
            <option value="refining">改造中</option>
            <option value="pending_review">待审</option>
          </select>
        </Label>
        <Label className="whitespace-nowrap text-muted-foreground">
          类型
          <select
            className={SELECT_CLS}
            value={filters.mediaType ?? ''}
            onChange={(e) => setFilters({ ...filters, mediaType: e.target.value })}
          >
            <option value="">全部</option>
            <option value="image">图片</option>
          </select>
        </Label>
        <Label className="whitespace-nowrap text-muted-foreground">
          排序
          <select
            className={SELECT_CLS}
            value={filters.order ?? 'desc'}
            onChange={(e) => setFilters({ ...filters, order: e.target.value })}
          >
            <option value="desc">最新优先</option>
            <option value="asc">最早优先</option>
          </select>
        </Label>
        <Button onClick={onApply} disabled={loading}>
          {loading ? '查询中…' : '查询'}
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
  const label = STATUS_LABELS[source.status] ?? source.status
  const pendingReview = source.status === 'pending_review'
  const failed = isRefineFailed(source)
  return (
    <tr className={`border-b border-border/50 align-top ${failed ? 'bg-destructive/5' : ''}`}>
      <td className="px-1.5 py-2">
        <input
          type="checkbox"
          className={CHECK_CLS}
          checked={picked}
          onChange={onToggle}
          aria-label={`选择 ${source.title}`}
        />
      </td>
      <td className="px-1.5 py-2">
        <img
          className="block h-[54px] w-[72px] cursor-pointer rounded object-cover bg-muted"
          src={sourceThumbnailURL(source.sourceID)}
          alt={source.title}
          loading="lazy"
          onClick={onOpen}
        />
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
          {source.title || '（无标题）'}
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

  return (
    <Card className="mb-4" data-testid="refine-progress">
      <CardContent className="flex flex-col gap-2">
      <div className="flex items-center gap-2">
        <b>改造任务 {task.taskID}</b>
        <Badge variant={task.status === 'succeeded' ? 'default' : task.status === 'failed' ? 'destructive' : 'outline'}>
          {label}
        </Badge>
        <span className="flex-1" />
        <span className="text-xs text-muted-foreground">
          Caption: {task.captionProfile} · 生成: {task.generateProfile} · 变体数 {task.variantCount}
        </span>
      </div>
      <div className="my-3 h-2 w-full overflow-hidden rounded bg-muted">
        <div className="h-full bg-primary transition-[width] duration-300" style={{ width: `${percent}%` }} />
      </div>
      <div className="flex flex-wrap items-center gap-4 text-sm">
        <span>
          进度 {task.doneCount} / {task.total}
        </span>
        <span className="text-emerald-600 dark:text-emerald-400">成功 {task.succeededCount}</span>
        <span className={task.failedCount > 0 ? 'text-destructive' : ''}>失败 {task.failedCount}</span>
        <span className="flex-1" />
        {done && task.failedCount > 0 && (
          <Button size="sm" onClick={onRetryFailed}>
            失败素材同参重发
          </Button>
        )}
      </div>
      {done && task.status === 'succeeded' && (
        <p className="text-sm text-emerald-600 dark:text-emerald-400">改造完成，变体已进入待审队列。</p>
      )}
      {done && task.status === 'failed' && (
        <p className="text-sm text-destructive">{task.error ?? '部分素材改造失败，可同参重发。'}</p>
      )}
      {pollError && <p className="text-xs text-muted-foreground">进度查询异常：{pollError}</p>}
      </CardContent>
    </Card>
  )
}
