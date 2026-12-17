/** 已上架素材浏览查询 hook。 */
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { BrowseAssetsReq, browseAssets } from '@/api/assets'

export const assetsKeys = {
  all: ['assets'] as const,
  browse: (req: BrowseAssetsReq) => [...assetsKeys.all, 'browse', req] as const,
}

export function useBrowseAssetsQuery(req: BrowseAssetsReq, enabled = true) {
  return useQuery({
    queryKey: assetsKeys.browse(req),
    queryFn: () => browseAssets(req),
    enabled,
    // 筛选/翻页切换时保留旧网格直到新响应返回
    placeholderData: keepPreviousData,
  })
}
