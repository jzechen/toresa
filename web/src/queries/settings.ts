/**
 * 管理端设置（generation / agent）查询与保存 hooks。
 * 保存成功后重新拉取一次（刷新密钥掩码，页面本地不持有明文）并写入查询缓存。
 */
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  AgentSettings,
  GenerationSettings,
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

export function useSaveGenerationSettingsMutation() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: async (settings: GenerationSettings) => {
      await putGenerationSettings(settings)
      return getGenerationSettings()
    },
    onSuccess: (fresh) => {
      queryClient.setQueryData(settingsKeys.generation(), fresh)
    },
  })
}

export function useSaveAgentSettingsMutation() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: async (settings: AgentSettings) => {
      await putAgentSettings(settings)
      return getAgentSettings()
    },
    onSuccess: (fresh) => {
      queryClient.setQueryData(settingsKeys.agent(), fresh)
    },
  })
}
