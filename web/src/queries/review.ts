/** 终审队列查询与裁决写操作 hooks。 */
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ReviewDecision, decideAsset, listReviewQueue } from '@/api/review'

export const reviewKeys = {
  all: ['review'] as const,
  queue: (limit: number) => [...reviewKeys.all, 'queue', limit] as const,
}

export function useReviewQueueQuery(limit: number) {
  return useQuery({
    queryKey: reviewKeys.queue(limit),
    queryFn: () => listReviewQueue(limit),
  })
}

export interface DecideAssetVars {
  assetID: string
  decision: ReviewDecision
  note?: string
}

export function useDecideAssetMutation(limit: number) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ assetID, decision, note }: DecideAssetVars) =>
      decideAsset(assetID, decision, note),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: reviewKeys.queue(limit) }),
  })
}
