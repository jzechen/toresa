import { createContext, useContext, useEffect, useState, type ReactNode } from "react";

/**
 * 双主题（票 #49）：默认跟随系统 prefers-color-scheme；手动选择（light/dark）
 * 持久化到 localStorage 并优先于系统偏好。
 *
 * 实现上把解析结果落到 <html> 的 .dark 类上，Tailwind 的 dark: 变体
 * （styles.css @custom-variant）据此切换；index.html 里有同逻辑的内联脚本，
 * 在首帧绘制前先设好类，避免刷新闪色。
 */

export type Theme = "light" | "dark" | "system";
export type ResolvedTheme = "light" | "dark";

const THEME_STORAGE_KEY = "toresa-theme";

const ThemeContext = createContext<{
  theme: Theme;
  resolvedTheme: ResolvedTheme;
  setTheme: (theme: Theme) => void;
} | null>(null);

function systemPrefersDark(): boolean {
  return window.matchMedia("(prefers-color-scheme: dark)").matches;
}

export function resolveTheme(theme: Theme): ResolvedTheme {
  if (theme === "system") return systemPrefersDark() ? "dark" : "light";
  return theme;
}

function applyTheme(theme: Theme) {
  const resolved = resolveTheme(theme);
  document.documentElement.classList.toggle("dark", resolved === "dark");
  // 让原生控件（滚动条、自动填充等）也跟随
  document.documentElement.style.colorScheme = resolved;
}

function readStoredTheme(): Theme {
  try {
    const stored = localStorage.getItem(THEME_STORAGE_KEY);
    if (stored === "light" || stored === "dark" || stored === "system") {
      return stored;
    }
  } catch {
    // localStorage 不可用（隐私模式等）时退回跟随系统
  }
  return "system";
}

export function ThemeProvider({ children }: { children: ReactNode }) {
  const [theme, setThemeState] = useState<Theme>(readStoredTheme);
  // system 偏好变化时 bump 一下，保证 resolvedTheme 消费者重渲染
  const [, setSystemTick] = useState(0);

  useEffect(() => {
    applyTheme(theme);
    if (theme !== "system") return;
    // 跟随系统时监听偏好变化实时切换
    const media = window.matchMedia("(prefers-color-scheme: dark)");
    const onChange = () => {
      applyTheme("system");
      setSystemTick((t) => t + 1);
    };
    media.addEventListener("change", onChange);
    return () => media.removeEventListener("change", onChange);
  }, [theme]);

  const setTheme = (next: Theme) => {
    setThemeState(next);
    try {
      if (next === "system") {
        localStorage.removeItem(THEME_STORAGE_KEY);
      } else {
        localStorage.setItem(THEME_STORAGE_KEY, next);
      }
    } catch {
      // 写不进去就只在当前会话生效
    }
  };

  return (
    <ThemeContext.Provider
      value={{ theme, resolvedTheme: resolveTheme(theme), setTheme }}
    >
      {children}
    </ThemeContext.Provider>
  );
}

export function useTheme() {
  const ctx = useContext(ThemeContext);
  if (!ctx) throw new Error("useTheme 必须在 <ThemeProvider> 内使用");
  return ctx;
}
