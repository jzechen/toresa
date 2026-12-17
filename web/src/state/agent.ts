/**
 * Agent 共享状态：右抽屉开关（AppShell 壳层与页面动作共用）与素材库勾选
 * （spec §8：selection 随消息发送、临时注入不持久化；localStorage 落底 +
 * storage 事件跨标签页同步）。合并原先 agentDrawer / agentSelection 两套
 * window 自定义事件机制。
 */
import { create } from 'zustand'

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

function readSelection(): AgentSelection | null {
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

interface AgentState {
  drawerMounted: boolean
  drawerOpen: boolean
  selection: AgentSelection | null
  openDrawer: () => void
  closeDrawer: () => void
  setSelection: (sel: AgentSelection) => void
  clearSelection: () => void
}

export const useAgentStore = create<AgentState>((set) => ({
  drawerMounted: false,
  drawerOpen: false,
  selection: readSelection(),
  // 首次打开才挂载（懒加载），之后关闭仅隐藏不卸载——保留会话与消息流
  openDrawer: () => set({ drawerMounted: true, drawerOpen: true }),
  closeDrawer: () => set({ drawerOpen: false }),
  setSelection: (sel) => {
    try {
      localStorage.setItem(KEY, JSON.stringify(sel))
    } catch {
      // 存不进去不阻塞打开抽屉（读不到只是没有带入块）
    }
    set({
      selection: sel.sources.length || sel.assets.length ? { sources: sel.sources, assets: sel.assets } : null,
    })
  },
  clearSelection: () => {
    try {
      localStorage.removeItem(KEY)
    } catch {
      // 忽略存储清理失败
    }
    set({ selection: null })
  },
}))

// 跨标签页同步：其他标签修改勾选时更新内存状态
if (typeof window !== 'undefined') {
  window.addEventListener('storage', (e) => {
    if (e.key === KEY || e.key === null) {
      useAgentStore.setState({ selection: readSelection() })
    }
  })
}

/** 页面侧唤起 AI 助手抽屉（首次唤起会挂载抽屉组件）。 */
export function openAgentDrawer(): void {
  useAgentStore.getState().openDrawer()
}

/** 页面侧写入勾选素材（随后唤起抽屉）。 */
export function setAgentSelection(sel: AgentSelection): void {
  useAgentStore.getState().setSelection(sel)
}

/** 抽屉侧订阅：返回当前勾选块与清除函数。 */
export function useAgentSelection(): [AgentSelection | null, () => void] {
  const selection = useAgentStore((s) => s.selection)
  const clearSelection = useAgentStore((s) => s.clearSelection)
  return [selection, clearSelection]
}
