/**
 * 素材库页（票 #33）：源素材分页列表（筛选/分页）→ 勾选批量触发改造
 * （Caption/生成 Profile 与变体数）→ 改造进度轮询（成功/失败计数）
 * → 失败素材同参一键重发（重发语义 = 同参 POST /refinements，spec §7.2）。
 */
import { useEffect, useRef, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate } from 'react-router-dom'
import { ListSourcesReq, RefinementRsp, isRefineTerminal } from '@/api/library'
import { ApiError } from '@/api/client'
import { useSourcesQuery, useRefineTasksQuery, useTriggerRefinementMutation, libraryKeys } from '@/queries/library'
import { useExportJob } from '@/hooks/useExportJob'
import { errorMessage } from '@/lib/errors'
import { AgentSelectionItem, setAgentSelection, openAgentDrawer } from '@/state/agent'
import { RefineParams, useRefineParamsStore } from '@/state/preferences'
import { Button } from '@/components/ui/button'
import { LibraryFilterCard } from './LibraryFilterCard'
import { LibraryUploadCard } from './LibraryUploadCard'
import { LibraryRefineBar, LibraryRefineTaskList } from './LibraryRefinePanel'
import { LibrarySourceTable } from './LibrarySourceTable'

const PAGE_SIZE = 20

export default function LibraryPage() {
  const navigate = useNavigate()
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  // 筛选条件（输入态）与生效态（点「查询」/翻页时应用）分离，避免边输边刷
  const [filters, setFilters] = useState<ListSourcesReq>({})
  const [appliedReq, setAppliedReq] = useState<ListSourcesReq>({})
  const [offset, setOffset] = useState(0)

  const sourceQuery = useSourcesQuery({ ...appliedReq, offset, limit: PAGE_SIZE })
  const list = sourceQuery.data ?? { total: 0, sources: [] }
  const loading = sourceQuery.isFetching
  const loadError = errorMessage(sourceQuery.error, t('library.errLoad'))

  const [selected, setSelected] = useState<Set<string>>(new Set())
  const refineParams = useRefineParamsStore((s) => s.params)
  const setRefineParams = useRefineParamsStore((s) => s.setParams)
  const saveRefineParams = useRefineParamsStore((s) => s.saveParams)
  const reloadRefineParams = useRefineParamsStore((s) => s.reloadParams)
  const [triggerError, setTriggerError] = useState('')

  // 与原页面读写时机一致：进入时从 localStorage 重读，离开时丢弃未保存草稿
  useEffect(() => {
    reloadRefineParams()
    return () => reloadRefineParams()
  }, [reloadRefineParams])

  // 翻页/筛选成功后清掉已不在当前页的选择，避免幽灵勾选
  const sourceUpdatedAt = sourceQuery.dataUpdatedAt
  useEffect(() => {
    if (sourceUpdatedAt > 0) setSelected(new Set())
  }, [sourceUpdatedAt])

  // 改造任务面板：近期任务列表（含历史与 agent 触发的任务），有进行中任务时轮询
  const refTasksQuery = useRefineTasksQuery()
  const refTasks = refTasksQuery.data?.refinements ?? null
  // 单次轮询失败（网络抖动/限流）不清空已有列表，下一轮继续
  const refListError = errorMessage(refTasksQuery.error, t('library.errPoll'))

  /** 各任务上次状态：用于侦测「进入终态」→ 刷新源素材列表（refining → pending_review） */
  const prevStatusesRef = useRef<Map<string, string>>(new Map())
  useEffect(() => {
    if (!refTasks) return
    let becameTerminal = false
    for (const task of refTasks) {
      const prev = prevStatusesRef.current.get(task.taskID)
      if (prev && !isRefineTerminal(prev) && isRefineTerminal(task.status)) becameTerminal = true
      prevStatusesRef.current.set(task.taskID, task.status)
    }
    if (becameTerminal) {
      void queryClient.invalidateQueries({ queryKey: libraryKeys.sourcesRoot() })
    }
  }, [refTasks, queryClient])

  const triggerMutation = useTriggerRefinementMutation()
  const {
    exporting,
    message: exportStatus,
    runExport,
  } = useExportJob()

  // 自有音频上传（#79，POST /sources/upload，管理端 JWT 门禁）
  const [uploadOpen, setUploadOpen] = useState(false)

  const applyFilters = () => {
    // 条件与页码未变时重复点「查询」也刷新（与旧 fetchList 显式重拉一致）
    const unchanged = offset === 0 && JSON.stringify(appliedReq) === JSON.stringify(filters)
    setOffset(0)
    setAppliedReq(filters)
    if (unchanged) void sourceQuery.refetch()
  }

  const gotoPage = (page: number) => {
    const off = (page - 1) * PAGE_SIZE
    setOffset(off)
    setAppliedReq(filters)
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

  const trigger = async (sourceIDs: string[], params: RefineParams) => {
    setTriggerError('')
    try {
      await triggerMutation.mutateAsync({
        sourceIDs,
        mediaType: params.mediaType,
        mode: params.mode,
        captionProfile: params.captionProfile,
        generateProfile: params.generateProfile,
        variantCount: params.variantCount,
      })
      // 触发成功后持久化并回填表单（重发任务参数不同时同步到表单）
      saveRefineParams(params)
      return true
    } catch (err) {
      setTriggerError(err instanceof ApiError ? err.message : t('library.errTrigger'))
      return false
    }
  }

  const triggerSelected = async () => {
    if (selected.size === 0) return
    // Caption 契约（#75）：image/audio/video 任务必填；model（图生 3D）无 caption 腿
    if (!refineParams.generateProfile.trim()) {
      setTriggerError(
        refineParams.mediaType === 'model' ? t('library.errGenerateProfile') : t('library.errParams'),
      )
      return
    }
    if (refineParams.mediaType !== 'model' && !refineParams.captionProfile.trim()) {
      setTriggerError(t('library.errParams'))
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
    openAgentDrawer()
  }

  /** 勾选源素材导出完整谱系（spec material-lineage §4）：每源一个 source 项 +
   * includeDownstream（该源全部尝试的变体/快照/caption/日志随包），打包轮询
   * 与下载复用 #36 流程；状态与警告就地展示 */
  const exportLineage = async () => {
    if (selected.size === 0 || exporting) return
    await runExport(
      {
        items: [...selected].map((id) => ({ kind: 'source' as const, id })),
        includeUpstream: true,
        includeDownstream: true,
        includeLogs: true,
      },
      { includeWarnings: true, failedIsError: false },
    )
  }

  /** 列表项失败同参重发：复用该任务的 sourceIDs 与参数——已成功的源素材
   *  （pending_review）会被服务端跳过，只补跑失败的那部分 */
  const retryTask = async (task: RefinementRsp) => {
    await trigger(task.sourceIDs, {
      mediaType: task.mediaType,
      mode: task.mode,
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
        <h2 className="text-xl font-semibold">{t('library.title')}</h2>
        <span className="flex-1" />
        <Button
          variant="outline"
          size="sm"
          onClick={() => setUploadOpen((v) => !v)}
          data-testid="upload-toggle"
        >
          {t('library.uploadOpen')}
        </Button>
        <Link
          to="/lib/published"
          className="text-sm text-muted-foreground hover:text-foreground hover:underline"
        >
          {t('library.publishedLink')}
        </Link>
      </div>

      <LibraryFilterCard filters={filters} setFilters={setFilters} onApply={applyFilters} loading={loading} />

      <LibraryUploadCard open={uploadOpen} onClose={() => setUploadOpen(false)} />

      <LibraryRefineBar
        selectedCount={selected.size}
        hasSources={list.sources.length > 0}
        refineParams={refineParams}
        setRefineParams={setRefineParams}
        onToggleSelectAll={toggleSelectAll}
        onTriggerSelected={() => void triggerSelected()}
        onSendToAgent={sendToAgent}
        onExportLineage={() => void exportLineage()}
        exporting={exporting}
        triggerError={triggerError}
        exportStatus={exportStatus}
      />

      <LibraryRefineTaskList
        refTasks={refTasks}
        refListError={refListError}
        onRetry={(task) => void retryTask(task)}
      />

      <LibrarySourceTable
        list={list}
        selected={selected}
        loading={loading}
        loadError={loadError}
        curPage={curPage}
        pageCount={pageCount}
        onToggle={toggleSelect}
        onOpen={(sourceID) => navigate(`/lib/trace/${encodeURIComponent(sourceID)}`)}
        onPrev={() => gotoPage(curPage - 1)}
        onNext={() => gotoPage(curPage + 1)}
      />
    </div>
  )
}
