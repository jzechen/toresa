/**
 * agent 右抽屉（票 #37/#38，spec §6 变体 A「右抽屉常驻」）：
 * 会话列表/新建/切换 + 消息流 + 写工具确认卡 + 素材库勾选带入。
 *
 * 流式读取：POST SSE 用 fetch 流式解析（不能用 EventSource，见 api/agent.ts）；
 * 前端同时兼容两种后端形态——连续多段 delta 与整轮一次性单 delta（逐帧追加渲染）。
 * 确认卡（pending_confirm 帧）：渲染工具名/参数摘要 + 确认/取消按钮，
 * 操作后 POST confirms 并继续消费续跑 SSE 流（可能再出下一张卡，链式确认）。
 * error 帧与断流（AgentStreamAbortedError）都在消息流内呈现为错误条目。
 */
import { useCallback, useEffect, useRef, useState } from 'react'
import {
  AgentChatMessage,
  AgentChatSummary,
  AgentStreamAbortedError,
  AgentStreamEvent,
  PendingConfirm,
  createChat,
  getChatMessages,
  listChats,
  streamAgentMessage,
  streamConfirm,
} from '../../api/agent'
import { ApiError } from '../../api/client'
import { useAgentSelection } from '../../state/agentSelection'

interface Bubble {
  role: AgentChatMessage['role']
  content: string
  /** 流式回复落定后的消息 ID（done 帧 messageID） */
  id?: string
  /** 本次回复失败（error 帧或断流） */
  failed?: boolean
  /** 写工具确认卡（pending_confirm 帧） */
  confirm?: ConfirmCard
}

interface ConfirmCard extends PendingConfirm {
  /** pending 待操作；confirmed/canceled 已处理（按钮置灰，卡片留档） */
  status: 'pending' | 'confirmed' | 'canceled'
}

const TOOL_LABELS: Record<string, string> = {
  create_collect_task: '创建采集任务',
  trigger_refinement: '触发改造',
}

interface AgentDrawerProps {
  /** 关闭抽屉（票 #50：抽屉由 AppShell 全局唤起，头部提供关闭按钮）。可选以兼容旧挂载点。 */
  onClose?: () => void
}

export default function AgentDrawer({ onClose }: AgentDrawerProps) {
  const [chats, setChats] = useState<AgentChatSummary[]>([])
  const [chatID, setChatID] = useState<string>('')
  const [bubbles, setBubbles] = useState<Bubble[]>([])
  const [input, setInput] = useState('')
  const [sending, setSending] = useState(false)
  const [listError, setListError] = useState('')
  const [selection, clearSelection] = useAgentSelection()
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

  /** 是否有待操作的确认卡（此时禁用输入，先处理卡片） */
  const hasPendingConfirm = bubbles.some((b) => b.confirm?.status === 'pending')

  const patchLast = (fn: (b: Bubble) => Bubble) =>
    setBubbles((prev) => {
      if (prev.length === 0) return prev
      const next = [...prev]
      next[next.length - 1] = fn(next[next.length - 1])
      return next
    })

  /** 消费一条 SSE 流（messages / confirms 共用）：delta 追加、确认卡成卡、error 标失败 */
  const consumeStream = async (
    run: (onEvent: (ev: AgentStreamEvent) => void) => Promise<void>,
  ) => {
    // 新起一条 assistant 气泡承接续跑输出
    setBubbles((prev) => [...prev, { role: 'assistant', content: '' }])
    try {
      await run((ev) => {
        if (ev.type === 'delta') {
          patchLast((b) => ({ ...b, content: b.content + ev.text }))
        } else if (ev.type === 'pending_confirm') {
          // 当前 assistant 气泡变成确认卡（复述文本保留在卡上方）
          patchLast((b) => ({
            ...b,
            confirm: { ...ev.confirm, status: 'pending' },
          }))
        } else if (ev.type === 'done') {
          patchLast((b) => ({ ...b, id: ev.messageID }))
        } else {
          patchLast((b) => ({
            ...b,
            failed: true,
            content: b.content || `发送失败：${ev.msg}`,
          }))
        }
      })
    } catch (e) {
      const msg =
        e instanceof ApiError || e instanceof AgentStreamAbortedError ? e.message : '发送失败，请重试'
      patchLast((b) => ({ ...b, failed: true, content: b.content || `发送失败：${msg}` }))
    } finally {
      setSending(false)
      void refreshChats()
    }
  }

  const send = useCallback(async () => {
    const content = input.trim()
    if (!content || sending || !chatID || hasPendingConfirm) return

    setInput('')
    setSending(true)
    setBubbles((prev) => [...prev, { role: 'user', content }])
    // 勾选素材随本条消息发送（spec §8：临时注入本轮，发完即清）
    const withSelection = selection
    if (selection) clearSelection()

    await consumeStream((onEvent) => streamAgentMessage(chatID, content, withSelection, onEvent))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [input, sending, chatID, hasPendingConfirm, selection, refreshChats])

  const resolve = useCallback(
    async (confirmID: string, action: 'confirm' | 'cancel') => {
      if (sending || !chatID) return
      setSending(true)
      // 卡片置为已处理态（留档），后续输出走新气泡
      setBubbles((prev) =>
        prev.map((b) =>
          b.confirm?.confirmID === confirmID
            ? { ...b, confirm: { ...b.confirm, status: action === 'confirm' ? 'confirmed' : 'canceled' } }
            : b,
        ),
      )
      await consumeStream((onEvent) => streamConfirm(chatID, confirmID, action, onEvent))
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [sending, chatID, refreshChats],
  )

  return (
    <aside className="agent-drawer">
      <div className="agent-head">
        <strong>AI agent</strong>
        <div className="row">
          <button onClick={() => void newChat()} disabled={sending}>
            ＋ 新建会话
          </button>
          {onClose && (
            <button onClick={onClose} aria-label="关闭 AI 助手" title="关闭">
              ✕
            </button>
          )}
        </div>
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
          <p className="dim">发消息开始对话。可以让我帮你规划采集任务、检索素材、触发改造。</p>
        )}
        {bubbles.map((b, i) => (
          <div key={i} className={`agent-bubble ${b.role}${b.failed ? ' failed' : ''}`}>
            {b.content || (b.role === 'assistant' && sending ? '…' : '')}
            {b.confirm && <ConfirmCardView card={b.confirm} onResolve={resolve} disabled={sending} />}
          </div>
        ))}
      </div>

      {selection && (
        <div className="agent-selection" data-testid="agent-selection">
          <span>
            已带入素材 {selection.sources.length + selection.assets.length} 项
            {selection.sources.length > 0 && `（源素材 ${selection.sources.length}）`}
            {selection.assets.length > 0 && `（已上架 ${selection.assets.length}）`}
          </span>
          <span className="agent-selection-titles dim small">
            {[...selection.sources, ...selection.assets].map((s) => s.title || s.id).join('、')}
          </span>
          <button className="small-btn" onClick={clearSelection} disabled={sending}>
            移除
          </button>
        </div>
      )}

      <div className="agent-input">
        <textarea
          value={input}
          placeholder={
            hasPendingConfirm
              ? '请先处理上方确认卡'
              : chatID
                ? '输入消息，Enter 发送'
                : '先新建会话'
          }
          disabled={sending || !chatID || hasPendingConfirm}
          onChange={(e) => setInput(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && !e.shiftKey) {
              e.preventDefault()
              void send()
            }
          }}
        />
        <button
          className="pri"
          disabled={sending || !input.trim() || !chatID || hasPendingConfirm}
          onClick={() => void send()}
        >
          {sending ? '回复中…' : '发送'}
        </button>
      </div>
    </aside>
  )
}

/** 确认卡：工具名 + 参数摘要 + 确认/取消（票 #38）。 */
function ConfirmCardView({
  card,
  onResolve,
  disabled,
}: {
  card: ConfirmCard
  onResolve: (confirmID: string, action: 'confirm' | 'cancel') => Promise<void>
  disabled: boolean
}) {
  const pending = card.status === 'pending'
  return (
    <div className={`agent-confirm${pending ? '' : ' done'}`} data-testid="agent-confirm-card">
      <div className="row">
        <span className="tag">{TOOL_LABELS[card.tool] ?? card.tool}</span>
        <b>{pending ? '需要你确认' : card.status === 'confirmed' ? '已执行' : '已取消'}</b>
      </div>
      <p>{card.summary}</p>
      {card.args != null && Object.keys(card.args as object).length > 0 && (
        <details>
          <summary className="dim small">参数详情</summary>
          <pre>{JSON.stringify(card.args, null, 2)}</pre>
        </details>
      )}
      <div className="row">
        <button className="pri" disabled={!pending || disabled} onClick={() => void onResolve(card.confirmID, 'confirm')}>
          确认执行
        </button>
        <button disabled={!pending || disabled} onClick={() => void onResolve(card.confirmID, 'cancel')}>
          取消
        </button>
      </div>
    </div>
  )
}
