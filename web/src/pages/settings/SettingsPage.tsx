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
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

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
      <section>
        <h2 className="text-xl font-semibold">密钥设置</h2>
        <p className="mt-3 text-sm text-muted-foreground">加载配置中…</p>
      </section>
    )
  }
  if (loadError || !gen || !agent) {
    return (
      <section>
        <h2 className="text-xl font-semibold">密钥设置</h2>
        <p className="mt-3 text-sm text-destructive">{loadError || '加载配置失败'}</p>
        <Button variant="outline" size="sm" className="mt-2" onClick={() => void reload()}>
          重试
        </Button>
      </section>
    )
  }

  return (
    <section>
      <h2 className="text-xl font-semibold">密钥设置</h2>
      <p className="mt-1 text-sm text-muted-foreground">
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
    <Card className="mt-4 max-w-xl">
      <CardContent className="flex flex-col gap-4">
        <form onSubmit={submit} className="flex flex-col gap-4">
          <h3 className="text-sm font-semibold">模型 Profile（generation）</h3>
          {profiles.map((p, i) => (
            <fieldset
              key={`${p.name}-${i}`}
              className="rounded-lg border px-3 pt-1.5 pb-3"
            >
              <legend className="flex items-center gap-1.5 px-1.5 text-xs text-muted-foreground">
                {p.name} <Badge variant="outline">{PROFILE_TYPE_LABELS[p.type] ?? p.type}</Badge>
              </legend>
              <div className="flex flex-col gap-2.5">
                <FieldRow label="端点">
                  <Input
                    value={p.baseURL}
                    placeholder="https://…/compatible-mode/v1"
                    onChange={(e) => updateProfile(i, { baseURL: e.target.value })}
                  />
                </FieldRow>
                <FieldRow label="模型名">
                  <Input value={p.model} onChange={(e) => updateProfile(i, { model: e.target.value })} />
                </FieldRow>
                <FieldRow label="Adapter">
                  <Input
                    value={p.adapter}
                    placeholder="留空 = OpenAI 兼容主干"
                    onChange={(e) => updateProfile(i, { adapter: e.target.value })}
                  />
                </FieldRow>
                <FieldRow label="密钥">
                  <Input
                    type="password"
                    value={p.apiKey ?? ''}
                    placeholder={p.apiKeyMasked ? `已配置（${p.apiKeyMasked}），留空保留` : '未配置'}
                    onChange={(e) => updateProfile(i, { apiKey: e.target.value })}
                  />
                </FieldRow>
              </div>
            </fieldset>
          ))}

          <h3 className="text-sm font-semibold">初筛参数（screening）</h3>
          <FieldRow label="评分 profile">
            <Input
              value={screening.profile}
              placeholder="留空 = 初筛关闭"
              onChange={(e) => {
                setSaved(false)
                setScreening((prev) => ({ ...prev, profile: e.target.value }))
              }}
            />
          </FieldRow>
          <FieldRow label="美学阈值">
            <div className="flex items-center gap-2">
              <Input
                type="number"
                step="0.1"
                min={0}
                className="max-w-32"
                value={screening.aestheticThreshold}
                onChange={(e) => {
                  setSaved(false)
                  setScreening((prev) => ({ ...prev, aestheticThreshold: Number(e.target.value) }))
                }}
              />
              <span className="text-xs text-muted-foreground">低于该值自动淘汰；0 = 不按分数淘汰</span>
            </div>
          </FieldRow>
          <FieldRow label="去重距离">
            <div className="flex items-center gap-2">
              <Input
                type="number"
                min={0}
                className="max-w-32"
                value={screening.dedupDistance}
                onChange={(e) => {
                  setSaved(false)
                  setScreening((prev) => ({ ...prev, dedupDistance: Number(e.target.value) }))
                }}
              />
              <span className="text-xs text-muted-foreground">感知指纹汉明距离 ≤ 该值判为雷同</span>
            </div>
          </FieldRow>

          <div className="flex items-center gap-2">
            <Button type="submit" disabled={saving}>
              {saving ? '保存中…' : '保存 generation 配置'}
            </Button>
            {saved && <span className="text-sm text-emerald-600 dark:text-emerald-400">已保存并热生效</span>}
            {error && <span className="text-sm text-destructive">{error}</span>}
          </div>
        </form>
      </CardContent>
    </Card>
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
    <Card className="mt-4 max-w-xl">
      <CardContent className="flex flex-col gap-4">
        <form onSubmit={submit} className="flex flex-col gap-4">
          <h3 className="text-sm font-semibold">Agent 模型（agent）</h3>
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
          <FieldRow label="工具轮数上限">
            <div className="flex items-center gap-2">
              <Input
                type="number"
                min={1}
                className="max-w-32"
                value={maxToolRounds}
                onChange={(e) => {
                  setSaved(false)
                  setMaxToolRounds(Number(e.target.value))
                }}
              />
              <span className="text-xs text-muted-foreground">单次请求 tool-call 循环上限（spec §8：默认 8）</span>
            </div>
          </FieldRow>
          <FieldRow label="改造批上限">
            <div className="flex items-center gap-2">
              <Input
                type="number"
                min={1}
                className="max-w-32"
                value={maxRefineSources}
                onChange={(e) => {
                  setSaved(false)
                  setMaxRefineSources(Number(e.target.value))
                }}
              />
              <span className="text-xs text-muted-foreground">单轮触发改造的素材数上限（spec §8：默认 20）</span>
            </div>
          </FieldRow>

          <div className="flex items-center gap-2">
            <Button type="submit" disabled={saving}>
              {saving ? '保存中…' : '保存 agent 配置'}
            </Button>
            {saved && <span className="text-sm text-emerald-600 dark:text-emerald-400">已保存并热生效</span>}
            {error && <span className="text-sm text-destructive">{error}</span>}
          </div>
        </form>
      </CardContent>
    </Card>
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
    <fieldset className="rounded-lg border px-3 pt-1.5 pb-3">
      <legend className="px-1.5 text-xs text-muted-foreground">{title}</legend>
      <div className="flex flex-col gap-2.5">
        <FieldRow label="端点">
          <Input
            value={endpoint.baseURL}
            placeholder="https://…/v1"
            onChange={(e) => onChange({ baseURL: e.target.value })}
          />
        </FieldRow>
        <FieldRow label="模型名">
          <Input value={endpoint.model} onChange={(e) => onChange({ model: e.target.value })} />
        </FieldRow>
        <FieldRow label="密钥">
          <Input
            type="password"
            value={endpoint.apiKey ?? ''}
            placeholder={endpoint.apiKeyMasked ? `已配置（${endpoint.apiKeyMasked}），留空保留` : '未配置'}
            onChange={(e) => onChange({ apiKey: e.target.value })}
          />
        </FieldRow>
      </div>
    </fieldset>
  )
}

/** 表单一行：左标签（窄列、次要色）右控件，延续旧表单的信息结构 */
function FieldRow({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="grid grid-cols-[84px_minmax(0,1fr)] items-center gap-2">
      <Label className="whitespace-nowrap text-muted-foreground">{label}</Label>
      <div className="min-w-0">{children}</div>
    </div>
  )
}
