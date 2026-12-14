/**
 * i18n 初始化（语言包见 src/locales/，方案见 ADR-0009）。
 * - 默认中文（zh），无 URL 语言前缀；用户切换偏好持久化在 localStorage。
 * - 单 namespace「translation」，前后端语言包同为 JSON（后端经 Accept-Language 翻译接口文案）。
 * - React 已负责转义，插值关闭 i18next 的 escapeValue 防双重转义。
 */
import i18n from 'i18next'
import { initReactI18next } from 'react-i18next'
import zh from '@/locales/zh.json'
import en from '@/locales/en.json'

export const LANG_STORAGE_KEY = 'toresa.lang'
export const SUPPORTED_LANGS = ['zh', 'en'] as const
export type Lang = (typeof SUPPORTED_LANGS)[number]

/** 读取已持久化的语言偏好；无记录或不支持时回退中文。 */
export function resolveInitialLang(): Lang {
  const stored = localStorage.getItem(LANG_STORAGE_KEY)
  return SUPPORTED_LANGS.includes(stored as Lang) ? (stored as Lang) : 'zh'
}

void i18n.use(initReactI18next).init({
  resources: {
    zh: { translation: zh },
    en: { translation: en },
  },
  lng: resolveInitialLang(),
  fallbackLng: 'zh',
  interpolation: { escapeValue: false },
  returnNull: false,
})

/** 切换语言并持久化偏好。 */
export function changeLang(lang: Lang): void {
  localStorage.setItem(LANG_STORAGE_KEY, lang)
  void i18n.changeLanguage(lang)
}

export default i18n
