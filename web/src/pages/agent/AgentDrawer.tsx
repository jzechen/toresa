/**
 * agent 右抽屉（票 #37，spec §6 变体 A「右抽屉常驻」）：
 * 会话列表/新建/切换 + 消息流。
 *
 * 流式读取：POST SSE 用 fetch 流式解析（不能用 EventSource，见 api/agent.ts）；
 * 前端同时兼容两种后端形态——连续多段 delta 与整轮一次性单 delta（逐帧追加渲染）。
 * error 帧与断流（AgentStreamAbortedError）都在消息流内呈现为错误条目。
 */
import { useCallback, useEffect, useRef, useState } from 'react'
import {
  AgentChatMessage,
  AgentChatSummary,
  AgentStreamAbortedError,
  createChat,
  getChatMessages,
  listChats,
  streamAgentMessage,
} from '../../api/agent'
import { ApiError } from '../../api/client'

interface Bubble {
  role: AgentChatMessage['role']
  content: string
  /** 流式回复落定后的消息 ID（done 帧 messageID） */
  id?: string
  /** 本次回复失败（error 帧或断流） */
  failed?: boolean
}

export default function AgentDrawer() {
  const [chats, setChats] = useState<AgentChatSummary[]>([])
  const [chatID, setChatID] = useState<string>('')
  const [bubbles, setBubbles] = useState<Bubble[]>([])
  const [input, setInput] = useState('')
  const [sending, setSending] = useState(false)
  const [listError, setListError] = useState('')
  const scrollRef = useRef<HTMLDivElement>(null)

  const refreshChats = useCallback(async () => {
    try {
      const rsp = await listChats(0, 50)
      setChats(rsp.chats)
      return rsp.chats
    } catch (e) {
      setListError(e instanceof Error ? e.message : '加载会话列表失败')
      return []
    }
  }, [])

  // 首次进入：拉会话列表，选中最近会话；没有则不预建（点「新建会话」才建）
  useEffect(() => {
    void (async () => {
      const chats = await refreshChats()
      if (chats.length > 0) switchChat(chats[0].chatID)
    })()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  // 消息流追加时滚到底部
  useEffect(() => {
    scrollRef.current?.scrollTo({ top: scrollRef.current.scrollHeight })
  }, [bubbles])

  const switchChat = useCallback(async (id: string) => {
    if (sending) return
    setChatID(id)
    setBubbles([])
    if (!id) return
    try {
      const rsp = await getChatMessages(id)
      setBubbles(
        rsp.messages
          .filter((m) => m.role !== 'system')
          .map((m) => ({ role: m.role, content: m.content, id: m.id })),
      )
    } catch (e) {
      setListError(e instanceof Error ? e.message : '加载会话失败')
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [sending])

  const newChat = useCallback(async () => {
    if (sending) return
    try {
      const rsp = await createChat()
      setListError('')
      setChats((prev) => [
        { chatID: rsp.chatID, summary: '', updatedAt: new Date().toISOString() },
        ...prev,
      ])
      setChatID(rsp.chatID)
      setBubbles([])
    } catch (e) {
      setListError(e instanceof Error ? e.message : '新建会话失败')
    }
  }, [sending])

  const send = useCallback(async () => {
    const content = input.trim()
    if (!content || sending || !chatID) return

    setInput('')
    setSending(true)
    setBubbles((prev) => [...prev, { role: 'user', content }, { role: 'assistant', content: '' }])

    const applyEvent = (fn: (prev: Bubble[]) => Bubble[]) => setBubbles(fn)

    try {
      await streamAgentMessage(chatID, content, (ev) => {
        if (ev.type === 'delta') {
          // delta 可能一次性整轮或连续多段，统一追加到最后一条 assistant
          applyEvent((prev) => {
            const next = [...prev]
            const last = next[next.length - 1]
            next[next.length - 1] = { ...last, content: last.content + ev.text }
            return next
          })
        } else if (ev.type === 'done') {
          applyEvent((prev) => {
            const next = [...prev]
            const last = next[next.length - 1]
            next[next.length - 1] = { ...last, id: ev.messageID }
            return next
          })
        } else {
          // error 帧：标记失败并给出原因
          applyEvent((prev) => {
            const next = [...prev]
            const last = next[next.length - 1]
            next[next.length - 1] = {
              ...last,
              failed: true,
              content: last.content || `发送失败：${ev.msg}`,
            }
            return next
          })
        }
      })
    } catch (e) {
      // 断流或请求级失败
      const msg = e instanceof ApiError || e instanceof AgentStreamAbortedError
        ? e.message
        : '发送失败，请重试'
      applyEvent((prev) => {
        const next = [...prev]
        const last = next[next.length - 1]
        next[next.length - 1] = {
          ...last,
          failed: true,
          content: last.content || `发送失败：${msg}`,
        }
        return next
      })
    } finally {
      setSending(false)
      void refreshChats()
    }
  }, [input, sending, chatID, refreshChats])

  return (
    <aside className="agent-drawer">
      <div className="agent-head">
        <strong>AI agent</strong>
        <button onClick={() => void newChat()} disabled={sending}>
          ＋ 新建会话
        </button>
      </div>

      <div className="agent-chats">
        {listError && <p className="dim">{listError}</p>}
        {chats.length === 0 && !listError && <p className="dim">暂无会话，点「新建会话」开始。</p>}
        {chats.map((c) => (
          <button
            key={c.chatID}
            className={`agent-chat-item${c.chatID === chatID ? ' on' : ''}`}
            onClick={() => void switchChat(c.chatID)}
            disabled={sending}
            title={c.summary || '(空会话)'}
          >
            <span>{c.summary || '(空会话)'}</span>
            <span className="dim">{new Date(c.updatedAt).toLocaleString()}</span>
          </button>
        ))}
      </div>

      <div className="agent-messages" ref={scrollRef}>
        {bubbles.length === 0 && (
          <p className="dim">发消息开始对话。可以让我帮你规划采集任务、检索素材。</p>
        )}
        {bubbles.map((b, i) => (
          <div key={i} className={`agent-bubble ${b.role}${b.failed ? ' failed' : ''}`}>
            {b.content || (b.role === 'assistant' && sending ? '…' : '')}
          </div>
        ))}
      </div>

      <div className="agent-input">
        <textarea
          value={input}
          placeholder={chatID ? '输入消息，Enter 发送' : '先新建会话'}
          disabled={sending || !chatID}
          onChange={(e) => setInput(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && !e.shiftKey) {
              e.preventDefault()
              void send()
            }
          }}
        />
        <button className="pri" disabled={sending || !input.trim() || !chatID} onClick={() => void send()}>
          {sending ? '回复中…' : '发送'}
        </button>
      </div>
    </aside>
  )
}
