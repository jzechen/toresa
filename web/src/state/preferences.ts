/**
 * 用户偏好状态：主题（票 #49）与上次成功使用的改造参数（素材库页）。
 *
 * 主题：默认跟随系统 prefers-color-scheme；手动选择（light/dark）持久化到
 * localStorage 原 key（裸字符串）并优先于系统偏好。解析结果落到 <html> 的
 * .dark 类（Tailwind dark: 变体据此切换）；index.html 有同逻辑的内联脚本
 * 在首帧绘制前先设好类，避免刷新闪色。
 *
 * 改造参数：localStorage 原 key 存裸 JSON，仅在触发改造成功后写入（与旧
 * 页面读写时机一致）。
 */
import { create } from 'zustand'

export type Theme = 'light' | 'dark' | 'system'
export type ResolvedTheme = 'light' | 'dark'

const THEME_STORAGE_KEY = 'toresa-theme'

function systemPrefersDark(): boolean {
  return window.matchMedia('(prefers-color-scheme: dark)').matches
}

function resolveTheme(theme: Theme): ResolvedTheme {
  if (theme === 'system') return systemPrefersDark() ? 'dark' : 'light'
  return theme
}

function applyTheme(theme: Theme) {
  const resolved = resolveTheme(theme)
  document.documentElement.classList.toggle('dark', resolved === 'dark')
  // 让原生控件（滚动条、自动填充等）也跟随
  document.documentElement.style.colorScheme = resolved
}

function readStoredTheme(): Theme {
  try {
    const stored = localStorage.getItem(THEME_STORAGE_KEY)
    if (stored === 'light' || stored === 'dark' || stored === 'system') {
      return stored
    }
  } catch {
    // localStorage 不可用（隐私模式等）时退回跟随系统
  }
  return 'system'
}

interface ThemeState {
  theme: Theme
  /** 系统偏好当前值：system 模式下变化时 bump，驱动消费者重渲染 */
  systemDark: boolean
  setTheme: (next: Theme) => void
  syncSystem: () => void
}

export const useThemeStore = create<ThemeState>((set, get) => ({
  theme: readStoredTheme(),
  systemDark: systemPrefersDark(),
  setTheme: (next) => {
    try {
      if (next === 'system') {
        localStorage.removeItem(THEME_STORAGE_KEY)
      } else {
        localStorage.setItem(THEME_STORAGE_KEY, next)
      }
    } catch {
      // 写不进去就只在当前会话生效
    }
    set({ theme: next })
    applyTheme(next)
  },
  syncSystem: () => {
    set({ systemDark: systemPrefersDark() })
    if (get().theme === 'system') applyTheme('system')
  },
}))

let themeInitialized = false

/** 应用启动时调用一次：落初始主题并监听系统偏好变化。 */
export function initTheme(): void {
  if (themeInitialized) return
  themeInitialized = true
  applyTheme(useThemeStore.getState().theme)
  window.matchMedia('(prefers-color-scheme: dark)').addEventListener('change', () => {
    useThemeStore.getState().syncSystem()
  })
}

export function useTheme(): {
  theme: Theme
  resolvedTheme: ResolvedTheme
  setTheme: (theme: Theme) => void
} {
  const theme = useThemeStore((s) => s.theme)
  const systemDark = useThemeStore((s) => s.systemDark)
  const setTheme = useThemeStore((s) => s.setTheme)
  const resolvedTheme: ResolvedTheme =
    theme === 'system' ? (systemDark ? 'dark' : 'light') : theme
  return { theme, resolvedTheme, setTheme }
}

/* ---- 改造参数 ---- */

const REFINE_PARAMS_KEY = 'toresa.refineParams'

export type RefineMediaType = 'image' | 'audio' | 'video' | 'model'
export type RefineMode = 'regeneration' | 'transform'

const REFINED_MEDIA_TYPES: RefineMediaType[] = ['image', 'audio', 'video', 'model']
const REFINED_MODES: RefineMode[] = ['regeneration', 'transform']

export interface RefineParams {
  mediaType: RefineMediaType
  mode: RefineMode
  captionProfile: string
  generateProfile: string
  variantCount: number
}

export function loadRefineParams(): RefineParams {
  const fallback: RefineParams = {
    mediaType: 'image',
    mode: 'regeneration',
    captionProfile: '',
    generateProfile: '',
    variantCount: 4,
  }
  try {
    const raw = localStorage.getItem(REFINE_PARAMS_KEY)
    if (raw) {
      const p = JSON.parse(raw) as Partial<RefineParams>
      if (p.captionProfile !== undefined || p.generateProfile !== undefined) {
        return {
          ...fallback,
          ...p,
          // 旧记录无 mediaType/mode 字段，或值越界时回退缺省（#74/#75 解锁后的兼容）
          mediaType: REFINED_MEDIA_TYPES.includes(p.mediaType as RefineMediaType)
            ? (p.mediaType as RefineMediaType)
            : fallback.mediaType,
          mode: REFINED_MODES.includes(p.mode as RefineMode)
            ? (p.mode as RefineMode)
            : fallback.mode,
        }
      }
    }
  } catch {
    // 损坏的本地记录按缺省处理
  }
  return fallback
}

interface RefineParamsState {
  params: RefineParams
  /** 输入态更新：只改内存，不写 localStorage */
  setParams: (updater: (prev: RefineParams) => RefineParams) => void
  /** 触发成功后的持久化（与原 saveParams 时机一致） */
  saveParams: (params: RefineParams) => void
  /** 重新从 localStorage 读取（素材库页挂载/卸载时还原未保存草稿） */
  reloadParams: () => void
}

export const useRefineParamsStore = create<RefineParamsState>((set) => ({
  params: loadRefineParams(),
  setParams: (updater) => set((state) => ({ params: updater(state.params) })),
  saveParams: (params) => {
    try {
      localStorage.setItem(REFINE_PARAMS_KEY, JSON.stringify(params))
    } catch {
      // 持久化失败不影响本页使用
    }
    set({ params })
  },
  reloadParams: () => set({ params: loadRefineParams() }),
}))
