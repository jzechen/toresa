/**
 * 采集任务查询与写操作 hooks：任务面板 3s 轮询（有进行中任务时），
 * 创建任务成功后失效任务列表。
 */
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  CreateCollectTaskReq,
  createCollectTask,
  isTerminal,
  listCollectTasks,
} from '@/api/collect'

/** 任务面板轮询间隔：有进行中任务时按此刷新列表，全部终态即停 */
export const TASK_LIST_POLL_MS = 3000

export const collectKeys = {
  all: ['collect'] as const,
  tasks: () => [...collectKeys.all, 'tasks'] as const,
}

export function useCollectTasksQuery() {
  return useQuery({
    queryKey: collectKeys.tasks(),
    queryFn: () => listCollectTasks(),
    refetchInterval: (query) => {
      const data = query.state.data
      return data?.tasks.some((task) => !isTerminal(task.status)) ? TASK_LIST_POLL_MS : false
    },
  })
}

export function useCreateCollectTaskMutation() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (req: CreateCollectTaskReq) => createCollectTask(req),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: collectKeys.tasks() })
    },
  })
}
