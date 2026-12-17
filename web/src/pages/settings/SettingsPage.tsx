/**
 * 密钥设置页（spec §6 管理端侧栏「密钥设置」，ADR-0006）：
 * generation profiles（端点/模型/Adapter/密钥）+ 初筛参数 + agent 节
 * （主备端点/模型名，T10 agent 票的配置来源）。保存即热生效，无需重启。
 *
 * 密钥框：占位符显示当前掩码（*** + 末 4 位），留空提交 = 保留旧值，
 * 填写新值 = 覆盖。页面不回显、不持有明文密钥。
 */
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  AgentSettings,
  GenerationSettings,
  ProviderProfileSetting,
} from '../../api/settings'
import {
  useAgentSettingsQuery,
  useGenerationSettingsQuery,
  useSaveAgentSettingsMutation,
  useSaveGenerationSettingsMutation,
} from '@/queries/settings'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

const PROFILE_TYPE_KEYS: Record<string, string> = {
  caption: 'settings.profileTypeCaption',
  'audio-caption': 'settings.profileTypeAudioCaption',
  generate: 'settings.profileTypeGenerate',
  score: 'settings.profileTypeScore',
}

export default function SettingsPage() {
  const { t } = useTranslation()
  const genQuery = useGenerationSettingsQuery()
  const agentQuery = useAgentSettingsQuery()
  const gen = genQuery.data ?? null
  const agent = agentQuery.data ?? null
  const loading =
    genQuery.isPending ||
    agentQuery.isPending ||
    (genQuery.isFetching && !genQuery.data) ||
    (agentQuery.isFetching && !agentQuery.data)
  const errorObj = genQuery.error ?? agentQuery.error
  const loadError = errorObj
    ? errorObj instanceof Error
      ? errorObj.message
      : t('settings.errLoad')
    : ''

  const reload = () => {
    void genQuery.refetch()
    void agentQuery.refetch()
  }

  if (loading) {
    return (
      <section>
        <h2 className="text-xl font-semibold">{t('settings.title')}</h2>
        <p className="mt-3 text-sm text-muted-foreground">{t('settings.loading')}</p>
      </section>
    )
  }
  if (loadError || !gen || !agent) {
    return (
      <section>
        <h2 className="text-xl font-semibold">{t('settings.title')}</h2>
        <p className="mt-3 text-sm text-destructive" role="alert">{loadError || t('settings.errLoad')}</p>
        <Button variant="outline" size="sm" className="mt-2" onClick={reload}>
          {t('common.retry')}
        </Button>
      </section>
    )
  }

  return (
    <section>
      <h2 className="text-xl font-semibold">{t('settings.title')}</h2>
      <p className="mt-1 text-sm text-muted-foreground">{t('settings.desc')}</p>
      <GenerationSection initial={gen} />
      <AgentSection initial={agent} />
    </section>
  )
}

/** generation 节：profiles 列表 + 初筛参数 */
function GenerationSection({ initial }: { initial: GenerationSettings }) {
  const { t } = useTranslation()
  const [profiles, setProfiles] = useState<ProviderProfileSetting[]>(initial.profiles)
  const [screening, setScreening] = useState(initial.screening)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [saved, setSaved] = useState(false)
  const saveMutation = useSaveGenerationSettingsMutation()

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
      // 保存后重新拉取以刷新掩码占位（新配置的密钥已生效，本地不持有明文）
      const fresh = await saveMutation.mutateAsync({ profiles, screening })
      setSaved(true)
      setProfiles(fresh.profiles)
      setScreening(fresh.screening)
    } catch (err) {
      setError(err instanceof Error ? err.message : t('settings.errSave'))
    } finally {
      setSaving(false)
    }
  }

  return (
    <Card className="mt-4 max-w-xl">
      <CardContent className="flex flex-col gap-4">
        <form onSubmit={submit} className="flex flex-col gap-4">
          <h3 className="text-sm font-semibold">{t('settings.genSection')}</h3>
          {profiles.map((p, i) => (
            <fieldset
              key={`${p.name}-${i}`}
              className="rounded-lg border px-3 pt-1.5 pb-3"
            >
              <legend className="flex items-center gap-1.5 px-1.5 text-xs text-muted-foreground">
                {p.name}{' '}
                <Badge variant="outline">
                  {PROFILE_TYPE_KEYS[p.type] ? t(PROFILE_TYPE_KEYS[p.type]) : p.type}
                </Badge>
              </legend>
              <div className="flex flex-col gap-2.5">
                <FieldRow label={t('settings.endpoint')}>
                  <Input
                    value={p.baseURL}
                    placeholder="https://…/compatible-mode/v1"
                    onChange={(e) => updateProfile(i, { baseURL: e.target.value })}
                  />
                </FieldRow>
                <FieldRow label={t('settings.model')}>
                  <Input value={p.model} onChange={(e) => updateProfile(i, { model: e.target.value })} />
                </FieldRow>
                <FieldRow label="Adapter">
                  <Input
                    value={p.adapter}
                    placeholder={t('settings.adapterPlaceholder')}
                    onChange={(e) => updateProfile(i, { adapter: e.target.value })}
                  />
                </FieldRow>
                <FieldRow label={t('settings.apiKey')}>
                  <Input
                    type="password"
                    value={p.apiKey ?? ''}
                    placeholder={
                      p.apiKeyMasked
                        ? t('settings.keyConfigured', { mask: p.apiKeyMasked })
                        : t('settings.keyUnset')
                    }
                    onChange={(e) => updateProfile(i, { apiKey: e.target.value })}
                  />
                </FieldRow>
              </div>
            </fieldset>
          ))}

          <h3 className="text-sm font-semibold">{t('settings.screeningSection')}</h3>
          <FieldRow label={t('settings.scoreProfile')}>
            <Input
              value={screening.profile}
              placeholder={t('settings.scoreProfilePlaceholder')}
              onChange={(e) => {
                setSaved(false)
                setScreening((prev) => ({ ...prev, profile: e.target.value }))
              }}
            />
          </FieldRow>
          <FieldRow label={t('settings.threshold')}>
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
              <span className="text-xs text-muted-foreground">{t('settings.thresholdHint')}</span>
            </div>
          </FieldRow>
          <FieldRow label={t('settings.dedup')}>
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
              <span className="text-xs text-muted-foreground">{t('settings.dedupHint')}</span>
            </div>
          </FieldRow>

          <div className="flex items-center gap-2">
            <Button type="submit" disabled={saving}>
              {saving ? t('settings.saving') : t('settings.saveGen')}
            </Button>
            {saved && (
              <span className="text-sm text-emerald-600 dark:text-emerald-400">{t('settings.saved')}</span>
            )}
            {error && <span className="text-sm text-destructive" role="alert">{error}</span>}
          </div>
        </form>
      </CardContent>
    </Card>
  )
}

/** agent 节：主备端点/模型名 + 护栏上限（T10 agent 票消费） */
function AgentSection({ initial }: { initial: AgentSettings }) {
  const { t } = useTranslation()
  const [primary, setPrimary] = useState(initial.primary)
  const [fallback, setFallback] = useState(initial.fallback)
  const [maxToolRounds, setMaxToolRounds] = useState(initial.maxToolRounds)
  const [maxRefineSources, setMaxRefineSources] = useState(initial.maxRefineSources)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [saved, setSaved] = useState(false)
  const saveMutation = useSaveAgentSettingsMutation()

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    setSaving(true)
    setError('')
    setSaved(false)
    try {
      const fresh = await saveMutation.mutateAsync({
        primary,
        fallback,
        maxToolRounds,
        maxRefineSources,
      })
      setSaved(true)
      setPrimary(fresh.primary)
      setFallback(fresh.fallback)
      setMaxToolRounds(fresh.maxToolRounds)
      setMaxRefineSources(fresh.maxRefineSources)
    } catch (err) {
      setError(err instanceof Error ? err.message : t('settings.errSave'))
    } finally {
      setSaving(false)
    }
  }

  return (
    <Card className="mt-4 max-w-xl">
      <CardContent className="flex flex-col gap-4">
        <form onSubmit={submit} className="flex flex-col gap-4">
          <h3 className="text-sm font-semibold">{t('settings.agentSection')}</h3>
          <EndpointFields
            title={t('settings.primaryEndpoint')}
            endpoint={primary}
            onChange={(patch) => {
              setSaved(false)
              setPrimary((prev) => ({ ...prev, ...patch }))
            }}
          />
          <EndpointFields
            title={t('settings.fallbackEndpoint')}
            endpoint={fallback}
            onChange={(patch) => {
              setSaved(false)
              setFallback((prev) => ({ ...prev, ...patch }))
            }}
          />
          <FieldRow label={t('settings.maxToolRounds')}>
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
              <span className="text-xs text-muted-foreground">{t('settings.maxToolRoundsHint')}</span>
            </div>
          </FieldRow>
          <FieldRow label={t('settings.maxRefineSources')}>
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
              <span className="text-xs text-muted-foreground">{t('settings.maxRefineSourcesHint')}</span>
            </div>
          </FieldRow>

          <div className="flex items-center gap-2">
            <Button type="submit" disabled={saving}>
              {saving ? t('settings.saving') : t('settings.saveAgent')}
            </Button>
            {saved && (
              <span className="text-sm text-emerald-600 dark:text-emerald-400">{t('settings.saved')}</span>
            )}
            {error && <span className="text-sm text-destructive" role="alert">{error}</span>}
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
  const { t } = useTranslation()
  return (
    <fieldset className="rounded-lg border px-3 pt-1.5 pb-3">
      <legend className="px-1.5 text-xs text-muted-foreground">{title}</legend>
      <div className="flex flex-col gap-2.5">
        <FieldRow label={t('settings.endpoint')}>
          <Input
            value={endpoint.baseURL}
            placeholder="https://…/v1"
            onChange={(e) => onChange({ baseURL: e.target.value })}
          />
        </FieldRow>
        <FieldRow label={t('settings.model')}>
          <Input value={endpoint.model} onChange={(e) => onChange({ model: e.target.value })} />
        </FieldRow>
        <FieldRow label={t('settings.apiKey')}>
          <Input
            type="password"
            value={endpoint.apiKey ?? ''}
            placeholder={
              endpoint.apiKeyMasked
                ? t('settings.keyConfigured', { mask: endpoint.apiKeyMasked })
                : t('settings.keyUnset')
            }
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
