/**
 * Agent 会话列表 / 消息历史查询与新建会话写操作 hooks。
 * 流式回复（SSE）不进入 Query，由 AgentDrawer 本地状态消费。
 */
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { AgentChatSummary, createChat, getChatMessages, listChats } from '@/api/agent'

export const agentKeys = {
  all: ['agent'] as const,
  chats: () => [...agentKeys.all, 'chats'] as const,
  messages: (chatID: string) => [...agentKeys.all, 'messages', chatID] as const,
}

export function useChatsQuery() {
  return useQuery({
    queryKey: agentKeys.chats(),
    queryFn: () => listChats(0, 50).then((rsp) => rsp.chats),
  })
}

export function useChatMessagesQuery(chatID: string) {
  return useQuery({
    queryKey: agentKeys.messages(chatID),
    queryFn: () => getChatMessages(chatID).then((rsp) => rsp.messages),
    enabled: !!chatID,
  })
}

export function useCreateChatMutation() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: () => createChat(),
    onSuccess: (rsp) => {
      const summary: AgentChatSummary = {
        chatID: rsp.chatID,
        summary: '',
        updatedAt: new Date().toISOString(),
      }
      queryClient.setQueryData<AgentChatSummary[]>(agentKeys.chats(), (prev) => [
        summary,
        ...(prev ?? []),
      ])
      // 新建后以服务端列表为准刷新（同时清除此前会话列表查询错误）
      void queryClient.invalidateQueries({ queryKey: agentKeys.chats() })
    },
  })
}
