/**
 * 素材库 / 溯源 / 流程日志查询与写操作 hooks。
 * query keys 统一从 libraryKeys 构造，写操作成功后失效对应列表。
 */
import {
  keepPreviousData,
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query'
import {
  AssetRsp,
  ListMaterialEventsReq,
  ListMaterialEventsRsp,
  ListSourcesReq,
  MaterialEventRsp,
  MaterialTraceRsp,
  TriggerRefinementReq,
  getMaterialTrace,
  getSourceMaterial,
  isCollectTerminal,
  isRefineTerminal,
  listMaterialEvents,
  listRefinements,
  listSources,
  listVariants,
  triggerRefinement,
  uploadAudioSource,
} from '@/api/library'
import { useKeepLastQueryData } from './keepLastData'

export const REFINE_LIST_POLL_MS = 3000
/** 任务非终态时的增量轮询间隔（spec §5：沿用现有 3s 轮询，不引入 SSE） */
export const LOG_POLL_MS = 3000
/** trace 聚合刷新间隔：任务进行中刷新以感知终态，停止流程日志轮询 */
const TRACE_POLL_MS = 3000
/** 单页拉取条数（端点上限）与初始加载的向后翻页上限 */
export const EVENTS_PAGE_LIMIT = 200
export const EVENTS_MAX_PAGES = 5

export const libraryKeys = {
  all: ['library'] as const,
  sourcesRoot: () => [...libraryKeys.all, 'sources'] as const,
  sources: (req: ListSourcesReq) => [...libraryKeys.all, 'sources', req] as const,
  refinements: () => [...libraryKeys.all, 'refinements'] as const,
  trace: (sourceID: string) => [...libraryKeys.all, 'trace', sourceID] as const,
  sourceEvents: (params: {
    sourceID: string
    taskIDs: string[]
    stage: string
    level: string
  }) => [...libraryKeys.all, 'sourceEvents', params] as const,
  globalEvents: (params: { stage: string; level: string }) =>
    [...libraryKeys.all, 'globalEvents', params] as const,
}

/* ---------------- 源素材列表 ---------------- */

export function useSourcesQuery(req: ListSourcesReq) {
  const query = useQuery({
    queryKey: libraryKeys.sources(req),
    queryFn: () => listSources(req),
    // 翻页/筛选切换时保留旧列表直到新响应返回（与原页面列表不清空一致）
    placeholderData: keepPreviousData,
  })
  return useKeepLastQueryData(query)
}

export function useTriggerRefinementMutation() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (req: TriggerRefinementReq) => triggerRefinement(req),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: libraryKeys.refinements() })
      void queryClient.invalidateQueries({ queryKey: libraryKeys.sourcesRoot() })
    },
  })
}

export function useUploadAudioSourceMutation() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ file, title }: { file: File; title: string }) =>
      uploadAudioSource(file, title),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: libraryKeys.sourcesRoot() })
      void queryClient.invalidateQueries({ queryKey: libraryKeys.refinements() })
    },
  })
}

/* ---------------- 改造任务列表（轮询） ---------------- */

export function useRefineTasksQuery() {
  return useQuery({
    queryKey: libraryKeys.refinements(),
    queryFn: () => listRefinements(),
    // 有进行中任务时 3s 轮询，全部终态即停
    refetchInterval: (query) => {
      const data = query.state.data
      return data?.refinements.some((task) => !isRefineTerminal(task.status))
        ? REFINE_LIST_POLL_MS
        : false
    },
  })
}

/* ---------------- 素材详情 / 谱系 ---------------- */

export interface TracePageData {
  /** 正常聚合结果；聚合失败降级时仅 fallback 有值 */
  trace: MaterialTraceRsp | null
  fallback: MaterialTraceRsp | null
  variants: AssetRsp[]
}

export async function fetchTracePageData(sourceID: string): Promise<TracePageData> {
  // 全过程聚合与变体列表并行拉取；变体列表失败仅降级为空列表
  const [tRes, vRes] = await Promise.allSettled([getMaterialTrace(sourceID), listVariants(sourceID)])
  if (tRes.status === 'rejected') {
    // 聚合失败降级：单条详情可用时仅渲染源素材卡，不整体报错
    try {
      const s = await getSourceMaterial(sourceID)
      if (vRes.status === 'rejected') {
        console.warn('load variants failed, render trace only:', vRes.reason)
      }
      return {
        trace: null,
        fallback: { source: s, collect: null, refinements: [], attempts: [], assets: [] },
        variants: [],
      }
    } catch {
      throw tRes.reason
    }
  }
  let value = tRes.value
  if (value.source == null) {
    // 聚合成功但 source 缺失：补拉单条详情兜底（同时避免 SourceCard 空引用）
    try {
      value = { ...value, source: await getSourceMaterial(sourceID) }
    } catch {
      // 详情也缺失：保持原样，由调用方按错误/空态呈现
    }
  }
  if (vRes.status === 'rejected') {
    console.warn('load variants failed, render trace only:', vRes.reason)
  }
  return {
    trace: value,
    fallback: null,
    variants: vRes.status === 'fulfilled' ? vRes.value.assets : [],
  }
}

export function useMaterialTraceQuery(sourceID: string) {
  return useQuery({
    queryKey: libraryKeys.trace(sourceID),
    queryFn: () => fetchTracePageData(sourceID),
    enabled: !!sourceID,
    // 任务进行中刷新 trace，进入终态后 taskActive 翻转、流程日志停止轮询
    refetchInterval: (query) =>
      traceHasActiveTask(query.state.data?.trace ?? null) ? TRACE_POLL_MS : false,
  })
}

/* ---------------- 流程日志 ---------------- */

/** 流程日志初始加载：向后翻页取满近期事件（上限 EVENTS_MAX_PAGES 页） */
async function fetchEventsBackfill(
  params: Pick<ListMaterialEventsReq, 'sourceID' | 'taskIDs' | 'stage' | 'level'>,
): Promise<MaterialEventRsp[]> {
  let all: MaterialEventRsp[] = []
  let offset = 0
  for (let i = 0; i < EVENTS_MAX_PAGES; i++) {
    const rsp = await listMaterialEvents({
      ...params,
      offset,
      limit: EVENTS_PAGE_LIMIT,
    })
    all = all.concat(rsp.events)
    if (rsp.events.length < EVENTS_PAGE_LIMIT) break
    offset += rsp.events.length
  }
  return all
}

/** 溯源页流程日志：初始向后翻页加载；任务非终态时 3s 轮询增量追加
 * （after = 最后一条事件的 at）。轮询失败静默保留已有事件。 */
export function useSourceEventsQuery(params: {
  sourceID: string
  taskIDs: string[]
  stage: string
  level: string
  /** 采集任务或任一改造任务进行中（终态后停止轮询） */
  active: boolean
}) {
  const queryClient = useQueryClient()
  const base = {
    sourceID: params.sourceID,
    taskIDs: params.taskIDs,
    stage: params.stage,
    level: params.level,
  }
  return useQuery({
    queryKey: libraryKeys.sourceEvents(base),
    enabled: !!params.sourceID,
    queryFn: async ({ queryKey }) => {
      const prev = queryClient.getQueryData<MaterialEventRsp[]>(queryKey)
      if (prev && prev.length > 0) {
        const rsp = await listMaterialEvents({
          ...base,
          after: prev[prev.length - 1].at,
          limit: EVENTS_PAGE_LIMIT,
        })
        return rsp.events.length > 0 ? prev.concat(rsp.events) : prev
      }
      return fetchEventsBackfill(base)
    },
    refetchInterval: () => (params.active ? LOG_POLL_MS : false),
  })
}

/** 全局流程日志页（倒序、加载更多）：useInfiniteQuery 按 offset 分页。 */
export function useGlobalEventsQuery(stage: string, level: string, limit: number) {
  return useInfiniteQuery({
    queryKey: libraryKeys.globalEvents({ stage, level }),
    queryFn: ({ pageParam }) =>
      listMaterialEvents({
        stage: stage || undefined,
        level: level || undefined,
        order: 'desc',
        offset: pageParam,
        limit,
      }),
    initialPageParam: 0,
    getNextPageParam: (lastPage: ListMaterialEventsRsp, allPages: ListMaterialEventsRsp[]) => {
      if (lastPage.events.length < limit) return undefined
      const loaded = allPages.reduce((n, p) => n + p.events.length, 0)
      return loaded
    },
  })
}

/** 溯源日志是否仍有进行中任务（决定是否轮询）。 */
export function traceHasActiveTask(trace: MaterialTraceRsp | null): boolean {
  if (!trace) return false
  return (
    (trace.collect != null && !isCollectTerminal(trace.collect.status)) ||
    trace.refinements.some((r) => !isRefineTerminal(r.status))
  )
}
