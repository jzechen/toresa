/**
 * agent 域端点（票 #37/#38、spec §7.5）：
 *   POST /agent/chats                      新建会话
 *   GET  /agent/chats?offset=&limit=       会话分页列表
 *   GET  /agent/chats/:chatID/messages     会话全部消息历史
 *   POST /agent/chats/:chatID/messages     发送消息（可带勾选素材）→ SSE 流
 *   POST /agent/chats/:chatID/confirms     确认/取消确认卡 → SSE 续流
 *
 * SSE 读取：messages/confirms 是 POST，不能用 EventSource，用 fetch 流式读取解析。
 * 帧类型（back/pkg/manager/dto/agent.go）：
 *   delta           → { text }                                   增量文本（可能一次性整轮）
 *   pending_confirm → { confirmID, tool, args, summary }          写工具确认卡
 *   done            → { actions, messageID }
 *   error           → { code, msg }
 */
import { MANAGER_BASE, ApiError, getJSON, postJSON } from './client'
import type { AgentSelection } from '../state/agentSelection'
import i18n from '@/lib/i18n'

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

/** 确认卡数据（pending_confirm 帧） */
export interface PendingConfirm {
  confirmID: string
  tool: string
  args: unknown
  summary: string
}

/** 解析出的 SSE 事件（与后端 AgentEvent 帧对应） */
export type AgentStreamEvent =
  | { type: 'delta'; text: string }
  | { type: 'pending_confirm'; confirm: PendingConfirm }
  | { type: 'done'; actions: unknown[]; messageID: string }
  | { type: 'error'; code: number; msg: string }

/** 流被服务端中断（未收到 done/error 即结束）时的错误 */
export class AgentStreamAbortedError extends Error {
  constructor() {
    super(i18n.t('error.streamAborted'))
    this.name = 'AgentStreamAbortedError'
  }
}

/**
 * 发送消息并以流式消费 SSE 响应。每个完整帧回调一次 onEvent；
 * error 帧抛 ApiError（调用方以此在界面上呈现）。
 * 兼容两种后端形态：连续多段 delta 与整轮一次性单 delta。
 * selection 为素材库勾选带入的上下文（spec §8：临时注入，不持久化），可省。
 */
export async function streamAgentMessage(
  chatID: string,
  content: string,
  selection: AgentSelection | null,
  onEvent: (ev: AgentStreamEvent) => void,
  signal?: AbortSignal,
): Promise<void> {
  await postAgentSSE(
    `${AGENT_BASE}/chats/${chatID}/messages`,
    selection ? { content, selection } : { content },
    onEvent,
    signal,
  )
}

/** 确认卡确认/取消：确认 → 后端执行写工具并续跑（SSE 续流）。 */
export async function streamConfirm(
  chatID: string,
  confirmID: string,
  action: 'confirm' | 'cancel',
  onEvent: (ev: AgentStreamEvent) => void,
  signal?: AbortSignal,
): Promise<void> {
  await postAgentSSE(`${AGENT_BASE}/chats/${chatID}/confirms`, { confirmID, action }, onEvent, signal)
}

/** POST SSE 公共骨架：发起请求、校验响应、按空行分帧解析。 */
async function postAgentSSE(
  url: string,
  payload: unknown,
  onEvent: (ev: AgentStreamEvent) => void,
  signal?: AbortSignal,
): Promise<void> {
  const resp = await fetch(url, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', 'Accept-Language': i18n.language },
    body: JSON.stringify(payload),
    signal,
  })

  // 流开始前的失败（404/400 等）：统一 JSON 错误壳
  if (!resp.ok || !resp.body) {
    let msg = i18n.t('error.requestFailed', { status: resp.status })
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
  let sawPendingConfirm = false // 流以确认卡结束（无 done），不算中断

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
      const p = JSON.parse(data) as { text?: string }
      onEvent({ type: 'delta', text: p.text ?? '' })
      return false
    }
    if (event === 'pending_confirm') {
      const p = JSON.parse(data) as PendingConfirm
      sawPendingConfirm = true
      onEvent({
        type: 'pending_confirm',
        confirm: {
          confirmID: p.confirmID ?? '',
          tool: p.tool ?? '',
          args: p.args ?? {},
          summary: p.summary ?? '',
        },
      })
      return false // 确认卡不是终态：等待用户操作（流到此结束，无 done）
    }
    if (event === 'done') {
      const p = JSON.parse(data) as { actions?: unknown[]; messageID?: string }
      terminated = true
      onEvent({ type: 'done', actions: p.actions ?? [], messageID: p.messageID ?? '' })
      return true
    }
    if (event === 'error') {
      const p = JSON.parse(data) as { code?: number; msg?: string }
      terminated = true
      onEvent({ type: 'error', code: p.code ?? 0, msg: p.msg ?? i18n.t('common.unknownError') })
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

  if (!terminated && !sawPendingConfirm) {
    throw new AgentStreamAbortedError()
  }
}
