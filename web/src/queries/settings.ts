/**
 * 管理端设置（generation / agent）查询与保存 hooks。
 * 保存成功后重新拉取一次（刷新密钥掩码，页面本地不持有明文）并写入查询缓存。
 */
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  getAgentSettings,
  getGenerationSettings,
  putAgentSettings,
  putGenerationSettings,
} from '@/api/settings'

export const settingsKeys = {
  all: ['settings'] as const,
  generation: () => [...settingsKeys.all, 'generation'] as const,
  agent: () => [...settingsKeys.all, 'agent'] as const,
}

export function useGenerationSettingsQuery() {
  return useQuery({
    queryKey: settingsKeys.generation(),
    queryFn: getGenerationSettings,
  })
}

export function useAgentSettingsQuery() {
  return useQuery({
    queryKey: settingsKeys.agent(),
    queryFn: getAgentSettings,
  })
}

function useSaveSettingsMutation<TSettings>(opts: {
  put: (settings: TSettings) => Promise<unknown>
  get: () => Promise<TSettings>
  queryKey: readonly unknown[]
}) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: async (settings: TSettings) => {
      await opts.put(settings)
      return opts.get()
    },
    onSuccess: (fresh) => {
      queryClient.setQueryData(opts.queryKey, fresh)
    },
  })
}

export function useSaveGenerationSettingsMutation() {
  return useSaveSettingsMutation({
    put: putGenerationSettings,
    get: getGenerationSettings,
    queryKey: settingsKeys.generation(),
  })
}

export function useSaveAgentSettingsMutation() {
  return useSaveSettingsMutation({
    put: putAgentSettings,
    get: getAgentSettings,
    queryKey: settingsKeys.agent(),
  })
}
