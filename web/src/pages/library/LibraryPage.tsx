/**
 * 素材库页（票 #33）：源素材分页列表（筛选/分页）→ 勾选批量触发改造
 * （Caption/生成 Profile 与变体数）→ 改造进度轮询（成功/失败计数）
 * → 失败素材同参一键重发（重发语义 = 同参 POST /refinements，spec §7.2）。
 */
import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate } from 'react-router-dom'
import {
  ListSourcesReq,
  ListSourcesRsp,
  RefinementRsp,
  SourceMaterialListRsp,
  isRefineFailed,
  isRefineTerminal,
  listRefinements,
  listSources,
  sourceThumbnailURL,
  triggerRefinement,
  uploadAudioSource,
} from '../../api/library'
import { ApiError, resolveAPIURL } from '../../api/client'
import { createExport, pollExportUntilDone } from '../../api/exports'
import { AgentSelectionItem, setAgentSelection } from '../../state/agentSelection'
import { openAgentDrawer } from '../../state/agentDrawer'
import { ProgressBar } from '@/components/progress-bar'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

const PAGE_SIZE = 20
/** 改造任务面板轮询间隔：有进行中任务时按此刷新列表，全部终态即停 */
const REFINE_LIST_POLL_MS = 3000

/** 上次成功使用的改造参数（localStorage 持久化，重发/再次选材时带出） */
const REFINE_PARAMS_KEY = 'toresa.refineParams'

type RefineMediaType = 'image' | 'audio' | 'video' | 'model'
type RefineMode = 'regeneration' | 'transform'

const REFINED_MEDIA_TYPES: RefineMediaType[] = ['image', 'audio', 'video', 'model']
const REFINED_MODES: RefineMode[] = ['regeneration', 'transform']

interface RefineParams {
  mediaType: RefineMediaType
  mode: RefineMode
  captionProfile: string
  generateProfile: string
  variantCount: number
}

function loadRefineParams(): RefineParams {
  const fallback: RefineParams = {
    mediaType: 'image',
    mode: 'regeneration',
    captionProfile: '',
    generateProfile: '',
    variantCount: 4,
  }
  try {
    const raw = localStorage.getItem(REFINE_PARAMS_KEY)
    if (raw) {
      const p = JSON.parse(raw) as Partial<RefineParams>
      if (p.captionProfile !== undefined || p.generateProfile !== undefined) {
        return {
          ...fallback,
          ...p,
          // 旧记录无 mediaType/mode 字段，或值越界时回退缺省（#74/#75 解锁后的兼容）
          mediaType: REFINED_MEDIA_TYPES.includes(p.mediaType as RefineMediaType)
            ? (p.mediaType as RefineMediaType)
            : fallback.mediaType,
          mode: REFINED_MODES.includes(p.mode as RefineMode)
            ? (p.mode as RefineMode)
            : fallback.mode,
        }
      }
    }
  } catch {
    // 损坏的本地记录按缺省处理
  }
  return fallback
}

const STATUS_KEYS: Record<string, string> = {
  collected: 'status.source.collected',
  refining: 'status.source.refining',
  pending_review: 'status.source.pending_review',
}

/** 下拉框统一观感（原生 select + token 化边框/圆角，shadcn 暂未引入 Select 组件） */
const SELECT_CLS =
  'h-9 rounded-md border border-input bg-transparent px-2 text-sm outline-none focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50 disabled:cursor-not-allowed disabled:opacity-50'

/** 复选框统一观感 */
const CHECK_CLS = 'size-4 cursor-pointer accent-[var(--primary)]'

export default function LibraryPage() {
  const navigate = useNavigate()
  const { t } = useTranslation()
  // 筛选条件（输入态）与生效态（点「查询」后应用）分离，避免边输边刷
  const [filters, setFilters] = useState<ListSourcesReq>({})
  const [list, setList] = useState<ListSourcesRsp>({ total: 0, sources: [] })
  const [offset, setOffset] = useState(0)
  const [loading, setLoading] = useState(false)
  const [loadError, setLoadError] = useState('')

  const [selected, setSelected] = useState<Set<string>>(new Set())
  const [refineParams, setRefineParams] = useState<RefineParams>(loadRefineParams)
  const [triggerError, setTriggerError] = useState('')
  const [exporting, setExporting] = useState(false)
  const [exportStatus, setExportStatus] = useState('')

  // 改造任务面板：近期任务列表（含历史与 agent 触发的任务），有进行中任务时轮询
  const [refTasks, setRefTasks] = useState<RefinementRsp[] | null>(null)
  const [refListError, setRefListError] = useState('')

  // 自有音频上传（#79，POST /sources/upload，管理端 JWT 门禁）
  const [uploadOpen, setUploadOpen] = useState(false)
  const [uploadFile, setUploadFile] = useState<File | null>(null)
  const [uploadTitle, setUploadTitle] = useState('')
  const [uploading, setUploading] = useState(false)
  const [uploadMsg, setUploadMsg] = useState('')
  const [uploadWarning, setUploadWarning] = useState('')
  const [uploadNeedLogin, setUploadNeedLogin] = useState(false)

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
        setLoadError(err instanceof Error ? err.message : t('library.errLoad'))
      } finally {
        setLoading(false)
      }
    },
    [t],
  )

  useEffect(() => {
    void fetchList({}, 0)
  }, [fetchList])

  /** 各任务上次状态：用于侦测「进入终态」→ 刷新源素材列表（refining → pending_review） */
  const prevStatusesRef = useRef<Map<string, string>>(new Map())

  const loadRefTasks = useCallback(async () => {
    try {
      const rsp = await listRefinements()
      setRefTasks(rsp.refinements)
      setRefListError('')
      let becameTerminal = false
      for (const task of rsp.refinements) {
        const prev = prevStatusesRef.current.get(task.taskID)
        if (prev && !isRefineTerminal(prev) && isRefineTerminal(task.status)) becameTerminal = true
        prevStatusesRef.current.set(task.taskID, task.status)
      }
      if (becameTerminal) void fetchList(filters, offset)
    } catch (err) {
      // 单次轮询失败（网络抖动/限流）不清空已有列表，下一轮继续
      setRefListError(err instanceof Error ? err.message : t('library.errPoll'))
    }
  }, [t, fetchList, filters, offset])

  useEffect(() => {
    void loadRefTasks()
  }, [loadRefTasks])

  useEffect(() => {
    if (!refTasks?.some((task) => !isRefineTerminal(task.status))) return
    const id = window.setInterval(() => void loadRefTasks(), REFINE_LIST_POLL_MS)
    return () => window.clearInterval(id)
  }, [refTasks, loadRefTasks])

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
      await triggerRefinement({
        sourceIDs,
        mediaType: params.mediaType,
        mode: params.mode,
        captionProfile: params.captionProfile,
        generateProfile: params.generateProfile,
        variantCount: params.variantCount,
      })
      saveParams(params)
      void loadRefTasks()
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
    setExporting(true)
    setExportStatus(t('published.exportCreating'))
    try {
      const { exportID } = await createExport({
        items: [...selected].map((id) => ({ kind: 'source' as const, id })),
        includeUpstream: true,
        includeDownstream: true,
        includeLogs: true,
      })
      setExportStatus(t('published.exportPacking'))
      const done = await pollExportUntilDone(exportID)
      if (done.status === 'failed') {
        setExportStatus(t('published.exportFailed'))
        return
      }
      setExportStatus(
        done.warnings && done.warnings.length > 0
          ? t('published.exportReadyWithWarnings', { warnings: done.warnings.join('；') })
          : t('published.exportReady'),
      )
      const a = document.createElement('a')
      // downloadURL 为后端下发的相对路径，dev 下须解析到 manager 源（否则落到
      // vite dev 源拿到 index.html，下载的 zip 无法解压）；生产同源为空串不变
      a.href = resolveAPIURL(done.downloadURL)
      a.download = `toresa-export-${exportID}.zip`
      document.body.appendChild(a)
      a.click()
      a.remove()
    } catch (e) {
      setExportStatus(e instanceof ApiError && e.message ? e.message : t('published.exportError'))
    } finally {
      setExporting(false)
    }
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

  /** 提交自有音频上传：未登录（401）时给出登录引导，成功后刷新列表 */
  const submitUpload = async () => {
    if (!uploadFile || uploading) return
    setUploading(true)
    setUploadMsg('')
    setUploadWarning('')
    setUploadNeedLogin(false)
    try {
      const rsp = await uploadAudioSource(uploadFile, uploadTitle)
      setUploadMsg(t('library.uploadDone', { id: rsp.sourceID }))
      if (rsp.warning) setUploadWarning(rsp.warning)
      setUploadFile(null)
      setUploadTitle('')
      void fetchList(filters, offset)
    } catch (err) {
      if (err instanceof ApiError && err.code === 401) {
        setUploadNeedLogin(true)
      } else {
        setUploadMsg(err instanceof Error ? err.message : t('library.uploadErr'))
      }
    } finally {
      setUploading(false)
    }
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

      <FilterCard filters={filters} setFilters={setFilters} onApply={applyFilters} loading={loading} />

      {uploadOpen && (
        <Card className="mb-4" data-testid="upload-card">
          <CardContent className="flex flex-col gap-2">
            <div className="flex flex-wrap items-center gap-2">
              <Label className="whitespace-nowrap text-muted-foreground">
                {t('library.uploadFile')}{' '}
                <input
                  type="file"
                  className="text-sm"
                  accept=".mp3,.wav,.ogg,.opus,.m4a,.flac,.aac,.weba,audio/*"
                  onChange={(e) => setUploadFile(e.target.files?.[0] ?? null)}
                />
              </Label>
              <Label className="whitespace-nowrap text-muted-foreground">
                {t('library.uploadTitleLabel')}{' '}
                <Input
                  className="w-48"
                  value={uploadTitle}
                  placeholder={t('library.uploadTitlePlaceholder')}
                  onChange={(e) => setUploadTitle(e.target.value)}
                />
              </Label>
              <Button size="sm" onClick={submitUpload} disabled={!uploadFile || uploading}>
                {uploading ? t('library.uploadSubmitting') : t('library.uploadSubmit')}
              </Button>
              <span className="flex-1" />
              <Button variant="ghost" size="sm" onClick={() => setUploadOpen(false)}>
                {t('library.uploadClose')}
              </Button>
            </div>
            <p className="text-xs text-muted-foreground">{t('library.uploadFileHint')}</p>
            {uploadMsg && (
              <p className="text-sm text-emerald-600 dark:text-emerald-400" role="status">
                {uploadMsg}
              </p>
            )}
            {uploadWarning && (
              <p className="text-sm text-amber-600 dark:text-amber-400" role="status">
                {t('library.uploadWarning', { msg: uploadWarning })}
              </p>
            )}
            {uploadNeedLogin && (
              <p className="text-sm text-destructive" role="alert">
                {t('library.uploadNeedLogin')}{' '}
                <Link to="/login" className="text-primary hover:underline">
                  {t('library.uploadGoLogin')}
                </Link>
              </p>
            )}
          </CardContent>
        </Card>
      )}

      <Card className="mb-4" data-testid="refine-bar">
        <CardContent className="flex flex-col gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-sm" data-testid="selected-count">
            {t('library.selectedCount', { count: selected.size })}
          </span>
          <Button
            variant="outline"
            size="sm"
            onClick={toggleSelectAll}
            disabled={list.sources.length === 0}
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
          <Button onClick={triggerSelected} disabled={selected.size === 0}>
            {t('library.refineSelected')}
          </Button>
          <Button variant="outline" onClick={sendToAgent} disabled={selected.size === 0} data-testid="send-to-agent">
            {t('common.sendToAgent')}
          </Button>
          <Button
            variant="outline"
            onClick={() => void exportLineage()}
            disabled={selected.size === 0 || exporting}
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

      {refTasks !== null && refTasks.length > 0 && (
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
              onRetryFailed={() => void retryTask(rt)}
            />
          ))}
        </div>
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
                  onToggle={() => toggleSelect(s.sourceID)}
                  onOpen={() => navigate(`/lib/trace/${encodeURIComponent(s.sourceID)}`)}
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
          <Button variant="outline" size="sm" onClick={() => gotoPage(curPage - 1)} disabled={curPage <= 1 || loading}>
            {t('common.prevPage')}
          </Button>
          <span className="text-xs text-muted-foreground">
            {t('library.pageInfo', { total: list.total, page: curPage, pages: pageCount })}
          </span>
          <Button variant="outline" size="sm" onClick={() => gotoPage(curPage + 1)} disabled={curPage >= pageCount || loading}>
            {t('common.nextPage')}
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
  const statusKey = STATUS_KEYS[source.status]
  const label = statusKey ? t(statusKey) : source.status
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
          aria-label={t('library.selectAria', { title: source.title })}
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
