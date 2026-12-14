/**
 * 管理端密钥/Profile 配置 API（ADR-0006，spec §7.3）：
 * GET/PUT /admin/settings/generation 与 /admin/settings/agent。
 *
 * 密钥语义：GET 只回 apiKeyMasked（*** + 末 4 位）；PUT 传 apiKey="" 表示
 * 保留旧值（页面把密钥框留空即可），传新值覆盖。
 */
import { MANAGER_BASE, getJSON, putJSON } from './client'

/** 生成服务 Profile（caption / audio-caption / generate / score） */
export interface ProviderProfileSetting {
  name: string
  type: string
  baseURL: string
  /** PUT 传新值；留空（""）表示保留旧值。GET 不返回该字段。 */
  apiKey?: string
  /** GET 返回的掩码（*** + 末 4 位），仅作展示 */
  apiKeyMasked?: string
  model: string
  /** 非标协议适配器名（ADR-0002），空表示 OpenAI 兼容主干 */
  adapter: string
}

/** 初筛参数：profile 为空表示初筛关闭 */
export interface ScreeningSetting {
  profile: string
  aestheticThreshold: number
  dedupDistance: number
}

export interface GenerationSettings {
  profiles: ProviderProfileSetting[]
  screening: ScreeningSetting
}

/** agent 端点（OpenAI 兼容）：主备请求级自动切换（spec §8） */
export interface AgentEndpointSetting {
  baseURL: string
  apiKey?: string
  apiKeyMasked?: string
  model: string
}

export interface AgentSettings {
  primary: AgentEndpointSetting
  fallback: AgentEndpointSetting
  /** 单次请求 tool-call 循环上限；传 ≤0 保留现值 */
  maxToolRounds: number
  /** 单轮触发改造批 sourceIDs 上限；传 ≤0 保留现值 */
  maxRefineSources: number
}

export interface ApplySettingsRsp {
  applied: boolean
}

export function getGenerationSettings(): Promise<GenerationSettings> {
  return getJSON<GenerationSettings>(`${MANAGER_BASE}/admin/settings/generation`)
}

export function putGenerationSettings(settings: GenerationSettings): Promise<ApplySettingsRsp> {
  return putJSON<ApplySettingsRsp>(`${MANAGER_BASE}/admin/settings/generation`, settings)
}

export function getAgentSettings(): Promise<AgentSettings> {
  return getJSON<AgentSettings>(`${MANAGER_BASE}/admin/settings/agent`)
}

export function putAgentSettings(settings: AgentSettings): Promise<ApplySettingsRsp> {
  return putJSON<ApplySettingsRsp>(`${MANAGER_BASE}/admin/settings/agent`, settings)
}
