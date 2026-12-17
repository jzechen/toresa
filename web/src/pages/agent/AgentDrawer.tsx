/**
 * agent 右抽屉（票 #37/#38，spec §6 变体 A「右抽屉常驻」）：
 * 会话列表/新建/切换 + 消息流 + 写工具确认卡 + 素材库勾选带入。
 *
 * 流式读取：POST SSE 用 fetch 流式解析（不能用 EventSource，见 api/agent.ts）；
 * 前端同时兼容两种后端形态——连续多段 delta 与整轮一次性单 delta（逐帧追加渲染）。
 * 确认卡（pending_confirm 帧）：渲染工具名/参数摘要 + 确认/取消按钮，
 * 操作后 POST confirms 并继续消费续跑 SSE 流（可能再出下一张卡，链式确认）。
 * error 帧与断流（AgentStreamAbortedError）都在消息流内呈现为错误条目。
 *
 * 回复气泡经 Markdown 渲染（components/markdown.tsx）；用户气泡保持纯文本。
 * 流式期间发送键变「停止」：AbortController 中断 SSE，已收到的部分保留为普通消息。
 * 自动滚动只在接近底部时跟随，上翻历史不被拽回。
 *
 * 状态分层：会话列表/消息历史走 TanStack Query（queries/agent）；抽屉开关与
 * 勾选素材走全局 agent store；流式气泡、输入、发送态为组件本地状态。
 */
import { useCallback, useEffect, useRef, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import {
  AgentChatMessage,
  AgentStreamAbortedError,
  AgentStreamEvent,
  PendingConfirm,
  streamAgentMessage,
  streamConfirm,
} from '../../api/agent'
import { ApiError } from '../../api/client'
import { agentKeys, useChatMessagesQuery, useChatsQuery, useCreateChatMutation } from '@/queries/agent'
import { useAgentSelection, useAgentStore } from '../../state/agent'
import { Markdown } from '@/components/markdown'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Textarea } from '@/components/ui/textarea'
import { ChevronLeft, ChevronRight, X } from 'lucide-react'
import { cn } from '@/lib/utils'

interface Bubble {
  /** 组件内稳定标识（列表 key）；流式落定后 id 才是后端消息 ID */
  uid: string
  role: AgentChatMessage['role']
  content: string
  /** 流式回复落定后的消息 ID（done 帧 messageID） */
  id?: string
  /** 本次回复失败（error 帧或断流） */
  failed?: boolean
  /** 用户主动停止生成 */
  stopped?: boolean
  /** 写工具确认卡（pending_confirm 帧） */
  confirm?: ConfirmCard
}

/** 气泡稳定 key：crypto.randomUUID 在 localhost/HTTPS 下可用（登录后页面即安全上下文） */
const newUID = () =>
  typeof crypto.randomUUID === 'function' ? crypto.randomUUID() : `b-${Date.now()}-${Math.random()}`

interface ConfirmCard extends PendingConfirm {
  /** pending 待操作；confirmed/canceled 已处理（按钮置灰，卡片留档） */
  status: 'pending' | 'confirmed' | 'canceled'
}

/** 写工具 → 语言包键（agent.tool*）；未知工具原样展示工具名 */
const TOOL_KEYS: Record<string, string> = {
  create_collect_task: 'agent.toolCreateCollectTask',
  trigger_refinement: 'agent.toolTriggerRefinement',
}

/** 距底部小于该像素视为「贴底」，流式追加时才自动跟随滚动 */
const PIN_THRESHOLD_PX = 80

export default function AgentDrawer() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  // 抽屉开合由全局 agent store 持有：关闭=平移出屏隐藏，组件不卸载（会话状态保留）
  const open = useAgentStore((s) => s.drawerOpen)
  const onClose = useAgentStore((s) => s.closeDrawer)
  const chatsQuery = useChatsQuery()
  const chats = chatsQuery.data ?? []
  const createChatMutation = useCreateChatMutation()
  const [chatID, setChatID] = useState<string>('')
  const [bubbles, setBubbles] = useState<Bubble[]>([])
  const [input, setInput] = useState('')
  const [sending, setSending] = useState(false)
  /** 历史会话栏展开/收起（收起后对话区占满抽屉） */
  const [historyOpen, setHistoryOpen] = useState(true)
  const [listError, setListError] = useState('')
  const [selection, clearSelection] = useAgentSelection()
  const scrollRef = useRef<HTMLDivElement>(null)
  /** 是否贴底：onScroll 实时更新，流式 delta 追加时据此决定是否跟随 */
  const pinnedRef = useRef(true)
  /** 本轮流式的中断器：停止生成用 */
  const abortRef = useRef<AbortController | null>(null)
  const messagesQuery = useChatMessagesQuery(chatID)
  const { refetch: refetchMessages, data: messagesData } = messagesQuery
  /** 已同步到本地气泡的消息数据：避免同一份查询数据重复覆盖流式本地状态 */
  const appliedMessagesRef = useRef<{ chatID: string; data: AgentChatMessage[] } | null>(null)

  const chatsError = chatsQuery.error
    ? chatsQuery.error instanceof Error
      ? chatsQuery.error.message
      : t('agent.errList')
    : ''
  const messagesError = messagesQuery.error
    ? messagesQuery.error instanceof Error
      ? messagesQuery.error.message
      : t('agent.errLoadChat')
    : ''
  const shownError = listError || messagesError || chatsError

  const refreshChats = useCallback(() => {
    void queryClient.invalidateQueries({ queryKey: agentKeys.chats() })
  }, [queryClient])

  // 服务端消息历史同步为本地气泡（流式增量仍由 consumeStream 本地维护）
  useEffect(() => {
    if (!chatID || !messagesData) return
    const applied = appliedMessagesRef.current
    if (applied && applied.chatID === chatID && applied.data === messagesData) return
    appliedMessagesRef.current = { chatID, data: messagesData }
    setBubbles(
      messagesData
        .filter((m) => m.role !== 'system')
        .map((m) => ({ uid: m.id, role: m.role, content: m.content, id: m.id })),
    )
  }, [chatID, messagesData])

  // 消息流追加时贴底跟随（用户上翻后不再拽回，见 pinnedRef）
  useEffect(() => {
    if (pinnedRef.current) {
      scrollRef.current?.scrollTo({ top: scrollRef.current.scrollHeight })
    }
  }, [bubbles])

  const switchChat = useCallback(
    (id: string) => {
      if (sending) return
      pinnedRef.current = true
      if (id === chatID) {
        // 点当前会话：等价于重新拉取历史消息
        appliedMessagesRef.current = null
        if (id) void refetchMessages()
      }
      setChatID(id)
      setBubbles([])
    },
    [sending, chatID, refetchMessages],
  )

  // 首次进入：拉会话列表，选中最近会话；没有则不预建（点「新建会话」才建）。
  const autoSelectedRef = useRef(false)
  useEffect(() => {
    if (autoSelectedRef.current || chatsQuery.data === undefined) return
    autoSelectedRef.current = true
    if (chatsQuery.data.length > 0) {
      pinnedRef.current = true
      appliedMessagesRef.current = null
      setChatID(chatsQuery.data[0].chatID)
      setBubbles([])
    }
  }, [chatsQuery.data])

  const newChat = useCallback(async () => {
    if (sending) return
    try {
      const rsp = await createChatMutation.mutateAsync()
      setListError('')
      appliedMessagesRef.current = null
      setChatID(rsp.chatID)
      setBubbles([])
    } catch (e) {
      setListError(e instanceof Error ? e.message : t('agent.errNewChat'))
    }
  }, [t, sending, createChatMutation])

  /** 是否有待操作的确认卡（此时禁用输入，先处理卡片） */
  const hasPendingConfirm = bubbles.some((b) => b.confirm?.status === 'pending')

  const patchLast = (fn: (b: Bubble) => Bubble) =>
    setBubbles((prev) => {
      if (prev.length === 0) return prev
      const next = [...prev]
      next[next.length - 1] = fn(next[next.length - 1])
      return next
    })

  /** 停止生成：中断当前 SSE 流（send/confirm 共用同一个控制器） */
  const stop = useCallback(() => {
    abortRef.current?.abort()
  }, [])

  /** 消费一条 SSE 流（messages / confirms 共用）：delta 追加、确认卡成卡、error 标失败 */
  const consumeStream = async (
    run: (onEvent: (ev: AgentStreamEvent) => void, signal: AbortSignal) => Promise<void>,
  ) => {
    // 新起一条 assistant 气泡承接续跑输出
    const uid = newUID()
    const controller = new AbortController()
    abortRef.current = controller
    setBubbles((prev) => [...prev, { uid, role: 'assistant', content: '' }])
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
            content: b.content || t('agent.sendFailedWith', { msg: ev.msg }),
          }))
        }
      }, controller.signal)
    } catch (e) {
      // 用户主动停止：已收到的部分保留为普通消息，不算失败
      if (controller.signal.aborted) {
        patchLast((b) => ({ ...b, stopped: true, content: b.content || t('agent.stopped') }))
      } else {
        const msg =
          e instanceof ApiError || e instanceof AgentStreamAbortedError
            ? e.message
            : t('agent.sendFailed')
        patchLast((b) => ({ ...b, failed: true, content: b.content || t('agent.sendFailedWith', { msg }) }))
      }
    } finally {
      abortRef.current = null
      setSending(false)
      refreshChats()
    }
  }

  const send = useCallback(async () => {
    const content = input.trim()
    if (!content || sending || !chatID || hasPendingConfirm) return

    setInput('')
    setSending(true)
    pinnedRef.current = true
    setBubbles((prev) => [...prev, { uid: newUID(), role: 'user', content }])
    // 勾选素材随本条消息发送（spec §8：临时注入本轮，发完即清）
    const withSelection = selection
    if (selection) clearSelection()

    await consumeStream((onEvent, signal) =>
      streamAgentMessage(chatID, content, withSelection, onEvent, signal),
    )
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [input, sending, chatID, hasPendingConfirm, selection, refreshChats])

  const resolve = useCallback(
    async (confirmID: string, action: 'confirm' | 'cancel') => {
      if (sending || !chatID) return
      setSending(true)
      pinnedRef.current = true
      // 卡片置为已处理态（留档），后续输出走新气泡
      setBubbles((prev) =>
        prev.map((b) =>
          b.confirm?.confirmID === confirmID
            ? { ...b, confirm: { ...b.confirm, status: action === 'confirm' ? 'confirmed' : 'canceled' } }
            : b,
        ),
      )
      await consumeStream((onEvent, signal) => streamConfirm(chatID, confirmID, action, onEvent, signal))
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [sending, chatID, refreshChats],
  )

  return (
    <aside
      className={cn(
        'fixed inset-y-0 right-0 z-40 flex w-[600px] max-w-[92vw] flex-col border-l bg-card shadow-lg transition-transform duration-200',
        open ? 'translate-x-0' : 'translate-x-full',
      )}
      aria-hidden={!open}
    >
      <div className="flex items-center justify-between border-b px-3.5 py-3">
        <span className="font-semibold">{t('agent.title')}</span>
        <div className="flex items-center gap-2">
          <Button variant="outline" size="sm" onClick={() => void newChat()} disabled={sending}>
            {t('agent.newChat')}
          </Button>
          {onClose && (
            <Button
              variant="ghost"
              size="icon"
              className="size-8"
              onClick={onClose}
              aria-label={t('agent.closeAria')}
              title={t('common.close')}
            >
              <X className="size-4" />
            </Button>
          )}
        </div>
      </div>

      <div className="flex min-h-0 flex-1">
        {/* 历史会话侧栏：与对话区分栏渲染，避免列表项（摘要+时间）被误读为对话消息；可收起 */}
        <div
          className={cn(
            'flex shrink-0 flex-col border-r',
            historyOpen ? 'w-36' : 'w-10',
          )}
        >
          <div className="flex items-center justify-between border-b py-2 pl-2.5 pr-1">
            {historyOpen && (
              <span className="text-xs font-medium text-muted-foreground">{t('agent.history')}</span>
            )}
            <Button
              variant="ghost"
              size="icon"
              className="size-7 shrink-0"
              onClick={() => setHistoryOpen((v) => !v)}
              aria-label={historyOpen ? t('agent.hideHistory') : t('agent.showHistory')}
              title={historyOpen ? t('agent.hideHistory') : t('agent.showHistory')}
            >
              {historyOpen ? <ChevronRight className="size-4" /> : <ChevronLeft className="size-4" />}
            </Button>
          </div>
          {historyOpen && (
            <div className="flex flex-1 flex-col gap-1 overflow-auto p-2">
              {shownError && <p className="text-xs text-muted-foreground">{shownError}</p>}
              {chats.length === 0 && !shownError && (
                <p className="text-xs text-muted-foreground">{t('agent.noChats')}</p>
              )}
              {chats.map((c) => (
                <button
                  key={c.chatID}
                  className={cn(
                    'flex w-full flex-col items-start gap-0.5 rounded-md px-2 py-1.5 text-left hover:bg-accent disabled:cursor-default',
                    c.chatID === chatID && 'bg-accent font-semibold text-primary',
                  )}
                  onClick={() => switchChat(c.chatID)}
                  disabled={sending}
                  title={c.summary || t('agent.emptyChat')}
                  aria-current={c.chatID === chatID || undefined}
                >
                  <span className="max-w-full overflow-hidden text-ellipsis whitespace-nowrap text-[13px]">
                    {c.summary || t('agent.emptyChat')}
                  </span>
                  <span className="text-[11px] text-muted-foreground">
                    {new Date(c.updatedAt).toLocaleString()}
                  </span>
                </button>
              ))}
            </div>
          )}
        </div>

        {/* 对话区：仅当前会话的消息流 + 输入 */}
        <div className="flex min-w-0 flex-1 flex-col">
          <div
            className="flex flex-1 flex-col gap-2.5 overflow-auto p-3.5"
            ref={scrollRef}
            onScroll={(e) => {
              const el = e.currentTarget
              pinnedRef.current = el.scrollHeight - el.scrollTop - el.clientHeight < PIN_THRESHOLD_PX
            }}
          >
            {bubbles.length === 0 && (
              <p className="text-sm text-muted-foreground">{t('agent.hint')}</p>
            )}
            {bubbles.map((b) => (
              <div
                key={b.uid}
                className={cn(
                  'max-w-[85%] rounded-[10px] px-3 py-2 break-words',
                  b.role === 'user'
                    ? 'self-end bg-primary text-primary-foreground whitespace-pre-wrap'
                    : 'self-start bg-muted',
                  b.failed && 'bg-destructive/10 text-destructive',
                )}
              >
                {b.role === 'assistant' && !b.failed && b.content ? (
                  <Markdown content={b.content} />
                ) : (
                  <>
                    {b.content || (b.role === 'assistant' && sending ? '…' : '')}
                    {b.stopped && b.content && (
                      <span className="ml-1 text-xs opacity-70">{t('agent.stoppedSuffix')}</span>
                    )}
                  </>
                )}
                {b.confirm && <ConfirmCardView card={b.confirm} onResolve={resolve} disabled={sending} />}
              </div>
            ))}
          </div>

      {selection && (
        <div
          className="flex items-center gap-2 border-t border-dashed px-3 py-2 text-[13px]"
          data-testid="agent-selection"
        >
          <span>
            {t('agent.selectionCount', {
              count: selection.sources.length + selection.assets.length,
            })}
            {selection.sources.length > 0 &&
              t('agent.selectionSources', { count: selection.sources.length })}
            {selection.assets.length > 0 &&
              t('agent.selectionAssets', { count: selection.assets.length })}
          </span>
          <span className="min-w-0 flex-1 truncate text-xs text-muted-foreground">
            {[...selection.sources, ...selection.assets].map((s) => s.title || s.id).join('、')}
          </span>
          <Button variant="ghost" size="sm" onClick={clearSelection} disabled={sending}>
            {t('agent.removeSelection')}
          </Button>
        </div>
      )}

      <div className="flex items-end gap-2 border-t p-2.5">
        <Textarea
          className="max-h-40 min-h-16 flex-1 resize-none"
          value={input}
          placeholder={
            hasPendingConfirm
              ? t('agent.placeholderConfirm')
              : chatID
                ? t('agent.placeholderInput')
                : t('agent.placeholderNewChat')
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
        {sending ? (
          <Button variant="outline" onClick={stop} data-testid="agent-stop">
            {t('agent.stop')}
          </Button>
        ) : (
          <Button
            disabled={!input.trim() || !chatID || hasPendingConfirm}
            onClick={() => void send()}
          >
            {t('common.send')}
          </Button>
        )}
          </div>
        </div>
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
  const { t } = useTranslation()
  const pending = card.status === 'pending'
  return (
    <div
      className={cn(
        'mt-2 flex flex-col gap-1.5 rounded-lg border border-l-[3px] border-l-primary p-2.5 whitespace-normal',
        !pending && 'border-l-border opacity-75',
      )}
      data-testid="agent-confirm-card"
    >
      <div className="flex items-center gap-2">
        <Badge variant="outline">{TOOL_KEYS[card.tool] ? t(TOOL_KEYS[card.tool]) : card.tool}</Badge>
        <b>
          {pending
            ? t('agent.needConfirm')
            : card.status === 'confirmed'
              ? t('agent.executed')
              : t('agent.canceled')}
        </b>
      </div>
      <p className="text-[13px]">{card.summary}</p>
      {card.args != null && Object.keys(card.args as object).length > 0 && (
        <details>
          <summary className="cursor-pointer text-xs text-muted-foreground">{t('agent.argsDetail')}</summary>
          <pre className="mt-1 max-h-[180px] overflow-auto rounded-md bg-muted p-1.5 text-[11px] break-all whitespace-pre-wrap">
            {JSON.stringify(card.args, null, 2)}
          </pre>
        </details>
      )}
      <div className="flex items-center gap-2">
        <Button size="sm" disabled={!pending || disabled} onClick={() => void onResolve(card.confirmID, 'confirm')}>
          {t('agent.confirmRun')}
        </Button>
        <Button size="sm" variant="outline" disabled={!pending || disabled} onClick={() => void onResolve(card.confirmID, 'cancel')}>
          {t('common.cancel')}
        </Button>
      </div>
    </div>
  )
}
