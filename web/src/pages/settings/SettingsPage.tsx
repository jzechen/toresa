/**
 * 密钥设置页（spec §6 管理端侧栏「密钥设置」，ADR-0006）：
 * generation profiles（端点/模型/Adapter/密钥）+ 初筛参数 + agent 节
 * （主备端点/模型名，T10 agent 票的配置来源）。保存即热生效，无需重启。
 *
 * 密钥框：占位符显示当前掩码（*** + 末 4 位），留空提交 = 保留旧值，
 * 填写新值 = 覆盖。页面不回显、不持有明文密钥。
 */
import { useCallback, useEffect, useState } from 'react'
import {
  AgentSettings,
  GenerationSettings,
  ProviderProfileSetting,
  getAgentSettings,
  getGenerationSettings,
  putAgentSettings,
  putGenerationSettings,
} from '../../api/settings'

const PROFILE_TYPE_LABELS: Record<string, string> = {
  caption: '视觉理解（caption）',
  generate: '图片生成（generate）',
  score: '美学评分（score）',
}

export default function SettingsPage() {
  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState('')
  const [gen, setGen] = useState<GenerationSettings | null>(null)
  const [agent, setAgent] = useState<AgentSettings | null>(null)

  const reload = useCallback(async () => {
    setLoading(true)
    setLoadError('')
    try {
      const [g, a] = await Promise.all([getGenerationSettings(), getAgentSettings()])
      setGen(g)
      setAgent(a)
    } catch (err) {
      setLoadError(err instanceof Error ? err.message : '加载配置失败')
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void reload()
  }, [reload])

  if (loading) {
    return (
      <section className="admin-page">
        <h2>密钥设置</h2>
        <p className="dim">加载配置中…</p>
      </section>
    )
  }
  if (loadError || !gen || !agent) {
    return (
      <section className="admin-page">
        <h2>密钥设置</h2>
        <p className="error-text">{loadError || '加载配置失败'}</p>
        <button onClick={() => void reload()}>重试</button>
      </section>
    )
  }

  return (
    <section className="admin-page">
      <h2>密钥设置</h2>
      <p className="dim small">
        配置保存在 MongoDB settings 集合并立即热生效（无需重启）；密钥只显示掩码（末 4 位），
        留空提交即保留旧值。
      </p>
      <GenerationSection initial={gen} />
      <AgentSection initial={agent} />
    </section>
  )
}

/** generation 节：profiles 列表 + 初筛参数 */
function GenerationSection({ initial }: { initial: GenerationSettings }) {
  const [profiles, setProfiles] = useState<ProviderProfileSetting[]>(initial.profiles)
  const [screening, setScreening] = useState(initial.screening)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [saved, setSaved] = useState(false)

  const updateProfile = (index: number, patch: Partial<ProviderProfileSetting>) => {
    setSaved(false)
    setProfiles((prev) => prev.map((p, i) => (i === index ? { ...p, ...patch } : p)))
  }

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    setSaving(true)
    setError('')
    setSaved(false)
    try {
      await putGenerationSettings({ profiles, screening })
      setSaved(true)
      // 重新拉取以刷新掩码占位（新配置的密钥已生效，本地不持有明文）
      const fresh = await getGenerationSettings()
      setProfiles(fresh.profiles)
      setScreening(fresh.screening)
    } catch (err) {
      setError(err instanceof Error ? err.message : '保存失败')
    } finally {
      setSaving(false)
    }
  }

  return (
    <form className="card form-card settings-block" onSubmit={submit}>
      <h3>模型 Profile（generation）</h3>
      {profiles.map((p, i) => (
        <fieldset key={`${p.name}-${i}`} className="profile-fieldset">
          <legend>
            {p.name} <span className="tag">{PROFILE_TYPE_LABELS[p.type] ?? p.type}</span>
          </legend>
          <table className="forms">
            <tbody>
              <tr>
                <td>端点</td>
                <td>
                  <input
                    value={p.baseURL}
                    placeholder="https://…/compatible-mode/v1"
                    onChange={(e) => updateProfile(i, { baseURL: e.target.value })}
                  />
                </td>
              </tr>
              <tr>
                <td>模型名</td>
                <td>
                  <input value={p.model} onChange={(e) => updateProfile(i, { model: e.target.value })} />
                </td>
              </tr>
              <tr>
                <td>Adapter</td>
                <td>
                  <input
                    value={p.adapter}
                    placeholder="留空 = OpenAI 兼容主干"
                    onChange={(e) => updateProfile(i, { adapter: e.target.value })}
                  />
                </td>
              </tr>
              <tr>
                <td>密钥</td>
                <td>
                  <input
                    type="password"
                    value={p.apiKey ?? ''}
                    placeholder={p.apiKeyMasked ? `已配置（${p.apiKeyMasked}），留空保留` : '未配置'}
                    onChange={(e) => updateProfile(i, { apiKey: e.target.value })}
                  />
                </td>
              </tr>
            </tbody>
          </table>
        </fieldset>
      ))}

      <h3>初筛参数（screening）</h3>
      <table className="forms">
        <tbody>
          <tr>
            <td>评分 profile</td>
            <td>
              <input
                value={screening.profile}
                placeholder="留空 = 初筛关闭"
                onChange={(e) => {
                  setSaved(false)
                  setScreening((prev) => ({ ...prev, profile: e.target.value }))
                }}
              />
            </td>
          </tr>
          <tr>
            <td>美学阈值</td>
            <td>
              <input
                type="number"
                step="0.1"
                min={0}
                value={screening.aestheticThreshold}
                onChange={(e) => {
                  setSaved(false)
                  setScreening((prev) => ({ ...prev, aestheticThreshold: Number(e.target.value) }))
                }}
              />
              <span className="form-hint">低于该值自动淘汰；0 = 不按分数淘汰</span>
            </td>
          </tr>
          <tr>
            <td>去重距离</td>
            <td>
              <input
                type="number"
                min={0}
                value={screening.dedupDistance}
                onChange={(e) => {
                  setSaved(false)
                  setScreening((prev) => ({ ...prev, dedupDistance: Number(e.target.value) }))
                }}
              />
              <span className="form-hint">感知指纹汉明距离 ≤ 该值判为雷同</span>
            </td>
          </tr>
        </tbody>
      </table>

      <div className="row">
        <button className="pri" type="submit" disabled={saving}>
          {saving ? '保存中…' : '保存 generation 配置'}
        </button>
        {saved && <span className="ok-text">已保存并热生效</span>}
        {error && <span className="error-text">{error}</span>}
      </div>
    </form>
  )
}

/** agent 节：主备端点/模型名 + 护栏上限（T10 agent 票消费） */
function AgentSection({ initial }: { initial: AgentSettings }) {
  const [primary, setPrimary] = useState(initial.primary)
  const [fallback, setFallback] = useState(initial.fallback)
  const [maxToolRounds, setMaxToolRounds] = useState(initial.maxToolRounds)
  const [maxRefineSources, setMaxRefineSources] = useState(initial.maxRefineSources)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [saved, setSaved] = useState(false)

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    setSaving(true)
    setError('')
    setSaved(false)
    try {
      await putAgentSettings({
        primary,
        fallback,
        maxToolRounds,
        maxRefineSources,
      })
      setSaved(true)
      const fresh = await getAgentSettings()
      setPrimary(fresh.primary)
      setFallback(fresh.fallback)
      setMaxToolRounds(fresh.maxToolRounds)
      setMaxRefineSources(fresh.maxRefineSources)
    } catch (err) {
      setError(err instanceof Error ? err.message : '保存失败')
    } finally {
      setSaving(false)
    }
  }

  return (
    <form className="card form-card settings-block" onSubmit={submit}>
      <h3>Agent 模型（agent）</h3>
      <EndpointFields
        title="主控端点"
        endpoint={primary}
        onChange={(patch) => {
          setSaved(false)
          setPrimary((prev) => ({ ...prev, ...patch }))
        }}
      />
      <EndpointFields
        title="后备端点"
        endpoint={fallback}
        onChange={(patch) => {
          setSaved(false)
          setFallback((prev) => ({ ...prev, ...patch }))
        }}
      />
      <table className="forms">
        <tbody>
          <tr>
            <td>工具轮数上限</td>
            <td>
              <input
                type="number"
                min={1}
                value={maxToolRounds}
                onChange={(e) => {
                  setSaved(false)
                  setMaxToolRounds(Number(e.target.value))
                }}
              />
              <span className="form-hint">单次请求 tool-call 循环上限（spec §8：默认 8）</span>
            </td>
          </tr>
          <tr>
            <td>改造批上限</td>
            <td>
              <input
                type="number"
                min={1}
                value={maxRefineSources}
                onChange={(e) => {
                  setSaved(false)
                  setMaxRefineSources(Number(e.target.value))
                }}
              />
              <span className="form-hint">单轮触发改造的素材数上限（spec §8：默认 20）</span>
            </td>
          </tr>
        </tbody>
      </table>

      <div className="row">
        <button className="pri" type="submit" disabled={saving}>
          {saving ? '保存中…' : '保存 agent 配置'}
        </button>
        {saved && <span className="ok-text">已保存并热生效</span>}
        {error && <span className="error-text">{error}</span>}
      </div>
    </form>
  )
}

/** agent 端点字段组：主备共用同一表单形状 */
function EndpointFields({
  title,
  endpoint,
  onChange,
}: {
  title: string
  endpoint: { baseURL: string; apiKey?: string; apiKeyMasked?: string; model: string }
  onChange: (patch: { baseURL?: string; apiKey?: string; model?: string }) => void
}) {
  return (
    <fieldset className="profile-fieldset">
      <legend>{title}</legend>
      <table className="forms">
        <tbody>
          <tr>
            <td>端点</td>
            <td>
              <input
                value={endpoint.baseURL}
                placeholder="https://…/v1"
                onChange={(e) => onChange({ baseURL: e.target.value })}
              />
            </td>
          </tr>
          <tr>
            <td>模型名</td>
            <td>
              <input value={endpoint.model} onChange={(e) => onChange({ model: e.target.value })} />
            </td>
          </tr>
          <tr>
            <td>密钥</td>
            <td>
              <input
                type="password"
                value={endpoint.apiKey ?? ''}
                placeholder={endpoint.apiKeyMasked ? `已配置（${endpoint.apiKeyMasked}），留空保留` : '未配置'}
                onChange={(e) => onChange({ apiKey: e.target.value })}
              />
            </td>
          </tr>
        </tbody>
      </table>
    </fieldset>
  )
}
