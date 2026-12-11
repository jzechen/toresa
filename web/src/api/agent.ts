/**
 * agent 域端点（票 #37、spec §7.5）：
 *   POST /agent/chats                      新建会话
 *   GET  /agent/chats?offset=&limit=       会话分页列表
 *   GET  /agent/chats/:chatID/messages     会话全部消息历史
 *   POST /agent/chats/:chatID/messages     发送消息 → SSE 流
 *
 * SSE 读取：messages 是 POST，不能用 EventSource，用 fetch 流式读取解析。
 * 帧类型（pkg/manager/dto/agent.go）：
 *   delta → { text }              增量文本（可能一次性整轮，两种形态都兼容）
 *   done  → { actions, messageID }
 *   error → { code, msg }
 */
import { MANAGER_BASE, ApiError, getJSON, postJSON } from './client'

const AGENT_BASE = `${MANAGER_BASE}/agent`

export interface CreateChatRsp {
  chatID: string
}

export interface AgentChatSummary {
  chatID: string
  summary: string
  updatedAt: string
}

export interface ListChatsRsp {
  total: number
  chats: AgentChatSummary[]
}

export interface AgentChatMessage {
  id: string
  role: 'user' | 'assistant' | 'system'
  content: string
  createdAt: string
}

export interface ChatMessagesRsp {
  messages: AgentChatMessage[]
}

export function createChat(): Promise<CreateChatRsp> {
  return postJSON<CreateChatRsp>(`${AGENT_BASE}/chats`, {})
}

export function listChats(offset = 0, limit = 50): Promise<ListChatsRsp> {
  return getJSON<ListChatsRsp>(`${AGENT_BASE}/chats?offset=${offset}&limit=${limit}`)
}

export function getChatMessages(chatID: string): Promise<ChatMessagesRsp> {
  return getJSON<ChatMessagesRsp>(`${AGENT_BASE}/chats/${chatID}/messages`)
}

/** 解析出的 SSE 事件（与后端 AgentEvent 帧对应） */
export type AgentStreamEvent =
  | { type: 'delta'; text: string }
  | { type: 'done'; actions: unknown[]; messageID: string }
  | { type: 'error'; code: number; msg: string }

/** 流被服务端中断（未收到 done/error 即结束）时的错误 */
export class AgentStreamAbortedError extends Error {
  constructor() {
    super('连接中断，回复未完成')
    this.name = 'AgentStreamAbortedError'
  }
}

/**
 * 发送消息并以流式消费 SSE 响应。每个完整帧回调一次 onEvent；
 * error 帧抛 ApiError（调用方以此在界面上呈现）。
 * 兼容两种后端形态：连续多段 delta 与整轮一次性单 delta。
 */
export async function streamAgentMessage(
  chatID: string,
  content: string,
  onEvent: (ev: AgentStreamEvent) => void,
): Promise<void> {
  const resp = await fetch(`${AGENT_BASE}/chats/${chatID}/messages`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ content }),
  })

  // 流开始前的失败（404/400 等）：统一 JSON 错误壳
  if (!resp.ok || !resp.body) {
    let msg = `请求失败（HTTP ${resp.status}）`
    let code = resp.status
    try {
      const body = (await resp.json()) as { code?: number; msg?: string }
      if (body?.msg) msg = body.msg
      if (typeof body?.code === 'number') code = body.code
    } catch {
      // 非 JSON 响应体，保持默认消息
    }
    throw new ApiError(code, msg, resp.status)
  }

  const reader = resp.body.getReader()
  const decoder = new TextDecoder()
  let buffer = ''
  let terminated = false // 已收到 done/error 帧

  const dispatch = (frame: string): boolean => {
    // frame 形如 "event: delta\ndata: {...}"（已按空行切块）
    let event = ''
    let data = ''
    for (const line of frame.split('\n')) {
      if (line.startsWith('event:')) event = line.slice(6).trim()
      else if (line.startsWith('data:')) data += line.slice(5).trim()
    }
    if (!event) return false

    if (event === 'delta') {
      const payload = JSON.parse(data) as { text?: string }
      onEvent({ type: 'delta', text: payload.text ?? '' })
      return false
    }
    if (event === 'done') {
      const payload = JSON.parse(data) as { actions?: unknown[]; messageID?: string }
      terminated = true
      onEvent({ type: 'done', actions: payload.actions ?? [], messageID: payload.messageID ?? '' })
      return true
    }
    if (event === 'error') {
      const payload = JSON.parse(data) as { code?: number; msg?: string }
      terminated = true
      onEvent({ type: 'error', code: payload.code ?? 0, msg: payload.msg ?? '未知错误' })
      return true
    }
    return false
  }

  try {
    for (;;) {
      const { done, value } = await reader.read()
      if (done) break
      buffer += decoder.decode(value, { stream: true })

      // SSE 以空行分帧；最后一块可能不完整，留待下一批
      let idx: number
      while ((idx = buffer.indexOf('\n\n')) >= 0) {
        const frame = buffer.slice(0, idx)
        buffer = buffer.slice(idx + 2)
        if (dispatch(frame)) break
      }
      if (terminated) break
    }
  } finally {
    reader.releaseLock()
  }

  if (!terminated) {
    throw new AgentStreamAbortedError()
  }
}
