/**
 * 查询失败时保留最后一次成功数据（与原手写列表失败时保留旧列表一致）：
 * TanStack Query 在新 key 查询失败后 query.data 会变为 undefined，导致旧列表/
 * 网格丢失。这里用最后一次成功响应兜底，错误状态仍由 query.error 呈现。
 */
import { useEffect, useState } from 'react'
import type { UseQueryResult } from '@tanstack/react-query'

export function useKeepLastQueryData<TData>(
  query: UseQueryResult<TData, Error>,
): UseQueryResult<TData, Error> {
  const [lastData, setLastData] = useState<TData | undefined>(undefined)
  useEffect(() => {
    if (query.data !== undefined) setLastData(query.data)
  }, [query.data])
  if (query.data === undefined && query.error != null && lastData !== undefined) {
    return { ...query, data: lastData } as UseQueryResult<TData, Error>
  }
  return query
}
