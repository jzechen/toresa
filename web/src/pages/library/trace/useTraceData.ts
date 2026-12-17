/**
 * 溯源页数据 hook：包装服务端 trace/variants 查询，产出页面所需的
 * trace / fallback / variants / loading / error / reload。
 */
import { useTranslation } from 'react-i18next'
import type { AssetRsp, MaterialTraceRsp } from '@/api/library'
import { useMaterialTraceQuery } from '@/queries/library'

export interface TracePageDataState {
  trace: MaterialTraceRsp | null
  fallback: MaterialTraceRsp | null
  variants: AssetRsp[]
  loading: boolean
  error: string
  reload: () => void
}

export function useTraceData(sourceID: string): TracePageDataState {
  const { t } = useTranslation()
  const query = useMaterialTraceQuery(sourceID)
  const data = query.data
  // 无缓存数据时的加载（初次进入 / 失败后重试）显示 loading；
  // 已有缓存时后台刷新不打断内容展示
  const loading = query.isFetching && data === undefined
  const error = query.error
    ? query.error instanceof Error
      ? query.error.message
      : t('trace.errLoad')
    : ''
  return {
    trace: data?.trace ?? null,
    fallback: data?.fallback ?? null,
    variants: data?.variants ?? [],
    loading,
    error,
    reload: () => {
      void query.refetch()
    },
  }
}
