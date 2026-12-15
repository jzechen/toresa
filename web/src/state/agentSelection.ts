/**
 * agent 勾选素材共享状态（spec §8：selection 随消息发送、临时注入不持久化）。
 * 素材库页（LibraryPage / PublishedGridPage）勾选后「发给 agent」写入这里
 * 并唤起抽屉（state/agentDrawer 事件）；抽屉读取并随下一条消息发送，发送后清空。
 * 跨路由共享：localStorage 落底 + 自定义事件通知（与 admin 会话存取同思路）。
 */
import { useEffect, useState } from 'react'

export interface AgentSelectionItem {
  id: string
  title: string
  prompt: string
}

export interface AgentSelection {
  sources: AgentSelectionItem[]
  assets: AgentSelectionItem[]
}

const KEY = 'toresa.agentSelection'
export const SELECTION_CHANGED_EVENT = 'toresa:agent-selection-changed'

export function setAgentSelection(sel: AgentSelection): void {
  try {
    localStorage.setItem(KEY, JSON.stringify(sel))
  } catch {
    // 存不进去不阻塞跳转（抽屉侧读不到只是没有带入块）
  }
  window.dispatchEvent(new Event(SELECTION_CHANGED_EVENT))
}

export function getAgentSelection(): AgentSelection | null {
  try {
    const raw = localStorage.getItem(KEY)
    if (!raw) return null
    const sel = JSON.parse(raw) as AgentSelection
    if (!sel.sources?.length && !sel.assets?.length) return null
    return { sources: sel.sources ?? [], assets: sel.assets ?? [] }
  } catch {
    return null
  }
}

export function clearAgentSelection(): void {
  localStorage.removeItem(KEY)
  window.dispatchEvent(new Event(SELECTION_CHANGED_EVENT))
}

/** 抽屉侧订阅：返回当前勾选块与清除函数。 */
export function useAgentSelection(): [AgentSelection | null, () => void] {
  const [sel, setSel] = useState<AgentSelection | null>(() => getAgentSelection())
  useEffect(() => {
    const sync = () => setSel(getAgentSelection())
    window.addEventListener(SELECTION_CHANGED_EVENT, sync)
    window.addEventListener('storage', sync)
    return () => {
      window.removeEventListener(SELECTION_CHANGED_EVENT, sync)
      window.removeEventListener('storage', sync)
    }
  }, [])
  return [sel, clearAgentSelection]
}
