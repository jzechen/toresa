/**
 * TanStack Query 全局客户端：服务端状态（请求缓存 / 轮询 / 失效重拉）。
 *
 * 默认行为对齐改造前的页面手写拉取语义：失败立即呈现（不自动重试）、
 * 窗口聚焦不额外重拉、数据即缓存但视为 stale（挂载即后台刷新）。
 */
import { QueryClient } from '@tanstack/react-query'

export const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      retry: false,
      refetchOnWindowFocus: false,
      staleTime: 0,
      refetchOnMount: 'always',
    },
    mutations: {
      retry: false,
    },
  },
})
