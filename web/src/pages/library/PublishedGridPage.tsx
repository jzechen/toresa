/**
 * 已上架素材网格页（spec §6「上架网格 browse assets」，票 #35）：
 * 缩略图网格（<img> 直引 file 端点）+ 关键词/媒体类型/许可证过滤 +
 * 时间/评分排序 + 分页；点开单张查看大图、Caption、署名与生成参数。
 * 批量导出（spec §7.4，票 #36）：勾选多件 → 底部操作条发起导出 →
 * 轮询打包状态 → 就绪后触发 zip 下载。
 */
import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useNavigate } from 'react-router-dom'
import {
  BrowseAssetsRsp,
  PublishedAsset,
  assetFileURL,
  browseAssets,
} from '../../api/assets'
import { EXPORT_COUNT_LIMIT, createExport, pollExportUntilDone } from '../../api/exports'
import { resolveAPIURL } from '../../api/client'
import { AgentSelectionItem, setAgentSelection } from '../../state/agentSelection'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

/** Openverse 许可代码（与采集页一致） */
const LICENSE_OPTIONS: Array<{ code: string; label: string }> = [
  { code: 'cc0', label: 'CC0' },
  { code: 'pdm', label: 'PDM' },
  { code: 'by', label: 'CC BY' },
  { code: 'by-sa', label: 'CC BY-SA' },
  { code: 'by-nc', label: 'CC BY-NC' },
  { code: 'by-nc-sa', label: 'CC BY-NC-SA' },
  { code: 'by-nd', label: 'CC BY-ND' },
  { code: 'by-nc-nd', label: 'CC BY-NC-ND' },
]

const PAGE_SIZE = 24

/** 下拉框统一观感（原生 select + token 化边框/圆角，shadcn 暂未引入 Select 组件） */
const SELECT_CLS =
  'h-9 rounded-md border border-input bg-transparent px-2 text-sm outline-none focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50 disabled:cursor-not-allowed disabled:opacity-50'

/** 复选框统一观感 */
const CHECK_CLS = 'size-4 cursor-pointer accent-[var(--primary)]'

export default function PublishedGridPage() {
  const { t } = useTranslation()
  const [keywordInput, setKeywordInput] = useState('')
  const [keyword, setKeyword] = useState('')
  const [mediaType, setMediaType] = useState('')
  const [licenses, setLicenses] = useState<string[]>([])
  const [sortBy, setSortBy] = useState<'createdAt' | 'score'>('createdAt')
  const [order, setOrder] = useState<'asc' | 'desc'>('desc')
  const [offset, setOffset] = useState(0)

  const [rsp, setRsp] = useState<BrowseAssetsRsp | null>(null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const [selected, setSelected] = useState<PublishedAsset | null>(null)

  // 批量导出（票 #36）：勾选集合 + 打包进度
  const [checked, setChecked] = useState<Set<string>>(new Set())
  const [exporting, setExporting] = useState(false)
  const [exportMsg, setExportMsg] = useState('')
  const exportMsgIsError = useRef(false)
  const navigate = useNavigate()

  const licenseParam = licenses.join(',')

  const load = useCallback(async (reqOffset: number) => {
    setLoading(true)
    setError('')
    try {
      const data = await browseAssets({
        keyword,
        mediaType,
        license: licenses.join(','),
        sortBy,
        order,
        offset: reqOffset,
        limit: PAGE_SIZE,
      })
      setRsp(data)
    } catch (err) {
      setError(err instanceof Error ? err.message : t('published.errLoad'))
    } finally {
      setLoading(false)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [keyword, mediaType, licenseParam, sortBy, order])

  // 过滤/排序变化即重查并回到第一页
  useEffect(() => {
    setOffset(0)
    load(0)
  }, [load])

  const submitKeyword = (e: React.FormEvent) => {
    e.preventDefault()
    setKeyword(keywordInput.trim())
  }

  const toggleLicense = (code: string) => {
    setLicenses((prev) =>
      prev.includes(code) ? prev.filter((c) => c !== code) : [...prev, code],
    )
  }

  const toggleCheck = (assetID: string) => {
    setChecked((prev) => {
      const next = new Set(prev)
      if (next.has(assetID)) next.delete(assetID)
      else next.add(assetID)
      return next
    })
  }

  const checkAllOnPage = () => {
    setChecked((prev) => {
      const next = new Set(prev)
      for (const a of assets) next.add(a.assetID)
      return next
    })
  }

  const clearChecked = () => {
    setChecked(new Set())
    setExportMsg('')
  }

  /** 发起导出 → 轮询打包状态 → 就绪后触发 zip 下载（票 #36）。 */
  const startExport = async () => {
    if (exporting || checked.size === 0) return
    setExporting(true)
    setExportMsg(t('published.exportCreating'))
    exportMsgIsError.current = false
    try {
      const { exportID } = await createExport([...checked])
      setExportMsg(t('published.exportPacking'))
      const done = await pollExportUntilDone(exportID)
      if (done.status === 'failed') {
        exportMsgIsError.current = true
        setExportMsg(t('published.exportFailed'))
        return
      }
      // 就绪：借助隐藏 <a> 触发浏览器下载 zip
      // （downloadURL 为后端下发的相对路径，先按 API_BASE 解析成绝对地址）
      const link = document.createElement('a')
      link.href = resolveAPIURL(done.downloadURL)
      link.download = `toresa-export-${exportID}.zip`
      document.body.appendChild(link)
      link.click()
      link.remove()
      setExportMsg(t('published.exportReady'))
      setChecked(new Set())
    } catch (err) {
      exportMsgIsError.current = true
      setExportMsg(err instanceof Error ? err.message : t('published.exportError'))
    } finally {
      setExporting(false)
    }
  }

  /** 勾选素材发给 agent（票 #38）：selection（id+title+prompt）随消息带入对话上下文 */
  const sendToAgent = () => {
    if (checked.size === 0) return
    const items: AgentSelectionItem[] = assets
      .filter((a) => checked.has(a.assetID))
      .map((a) => ({ id: a.assetID, title: a.caption || a.prompt, prompt: a.prompt }))
    setAgentSelection({ sources: [], assets: items })
    navigate('/agent')
  }

  const total = rsp?.total ?? 0
  const assets = rsp?.assets ?? []

  return (
    <div className="mx-auto w-full max-w-5xl">
      <h2 className="mb-4 text-xl font-semibold">{t('published.title')}</h2>

      <Card className="mb-4">
        <CardContent className="flex flex-col gap-2">
          <form className="flex items-center gap-2" onSubmit={submitKeyword}>
            <Input
              className="w-80"
              value={keywordInput}
              placeholder={t('published.searchPlaceholder')}
              maxLength={200}
              onChange={(e) => setKeywordInput(e.target.value)}
            />
            <Button type="submit" disabled={loading}>
              {t('published.search')}
            </Button>
          </form>
          <div className="flex flex-wrap items-center gap-2">
            <Label className="text-xs font-normal text-muted-foreground">{t('published.mediaType')}</Label>
            <select className={SELECT_CLS} value={mediaType} onChange={(e) => setMediaType(e.target.value)}>
              <option value="">{t('common.all')}</option>
              <option value="image">{t('common.image')}</option>
            </select>
            <Label className="text-xs font-normal text-muted-foreground">{t('common.sort')}</Label>
            <select className={SELECT_CLS} value={sortBy} onChange={(e) => setSortBy(e.target.value as 'createdAt' | 'score')}>
              <option value="createdAt">{t('published.sortCreatedAt')}</option>
              <option value="score">{t('published.sortScore')}</option>
            </select>
            <select className={SELECT_CLS} value={order} onChange={(e) => setOrder(e.target.value as 'asc' | 'desc')}>
              <option value="desc">{t('common.desc')}</option>
              <option value="asc">{t('common.asc')}</option>
            </select>
            <span className="flex-1" />
            <span className="text-xs text-muted-foreground">{t('published.totalCount', { count: total })}</span>
          </div>
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
            <Label className="text-xs font-normal text-muted-foreground">{t('common.license')}</Label>
            {LICENSE_OPTIONS.map((opt) => (
              <Label key={opt.code} className="cursor-pointer gap-1.5 text-[13px] font-normal">
                <input
                  type="checkbox"
                  className={CHECK_CLS}
                  checked={licenses.includes(opt.code)}
                  onChange={() => toggleLicense(opt.code)}
                />
                {opt.label}
              </Label>
            ))}
          </div>
        </CardContent>
      </Card>

      {error && (
        <p className="text-sm text-destructive" role="alert">
          {error}
        </p>
      )}
      {!error && !loading && assets.length === 0 && (
        <p className="my-6 text-muted-foreground">
          {t('published.empty')}
        </p>
      )}

      <div
        className="grid grid-cols-[repeat(auto-fill,minmax(160px,1fr))] gap-3"
        data-testid="published-grid"
      >
        {assets.map((a) => (
          <div key={a.assetID} className="relative">
            <input
              type="checkbox"
              className={`absolute top-1.5 left-1.5 z-2 ${CHECK_CLS}`}
              aria-label={t('published.selectAria', { id: a.assetID })}
              checked={checked.has(a.assetID)}
              onChange={() => toggleCheck(a.assetID)}
            />
            <button
              type="button"
              className="flex w-full cursor-pointer flex-col overflow-hidden rounded-md border text-left transition-colors hover:border-primary"
              onClick={() => setSelected(a)}
              title={a.caption || a.prompt}
            >
              {a.mediaType === 'video' ? (
                <video
                  src={assetFileURL(a.assetID)}
                  className="block aspect-square w-full bg-muted object-cover"
                />
              ) : a.mediaType === 'model' ? (
                // 3D 变体（#75）：网格卡片用静态占位（不做交互式加载），
                // 详情弹窗内经 model-viewer 交互式浏览
                <div className="flex aspect-square w-full items-center justify-center bg-muted text-xs text-muted-foreground">
                  {t('published.modelPlaceholder')}
                </div>
              ) : (
                <img
                  src={assetFileURL(a.assetID)}
                  alt={a.caption || a.prompt}
                  loading="lazy"
                  className="block aspect-square w-full bg-muted object-cover"
                />
              )}
              <div className="flex w-full items-center justify-between px-2 py-1">
                <span className="text-xs text-muted-foreground">{a.license.toUpperCase()}</span>
                {typeof a.score === 'number' && (
                  <span className="text-xs text-muted-foreground">★ {a.score.toFixed(1)}</span>
                )}
              </div>
            </button>
          </div>
        ))}
      </div>

      {checked.size > 0 && (
        <Card className="mt-4">
          <CardContent className="flex flex-wrap items-center gap-3">
            <span className="text-sm">
              {t('published.selectedCount', { count: checked.size })}
              {checked.size > EXPORT_COUNT_LIMIT && (
                <span className="text-destructive">
                  {t('published.overLimit', { limit: EXPORT_COUNT_LIMIT })}
                </span>
              )}
            </span>
            <Button disabled={exporting || checked.size > EXPORT_COUNT_LIMIT} onClick={startExport}>
              {t('published.exportSelected')}
            </Button>
            <Button type="button" variant="outline" onClick={checkAllOnPage} disabled={exporting}>
              {t('published.selectPage')}
            </Button>
            <Button type="button" variant="outline" onClick={clearChecked} disabled={exporting}>
              {t('published.clearSelection')}
            </Button>
            <Button type="button" variant="outline" onClick={sendToAgent} data-testid="send-to-agent">
              {t('common.sendToAgent')}
            </Button>
            {exportMsg && (
              <span className={`text-xs ${exportMsgIsError.current ? 'text-destructive' : 'text-muted-foreground'}`}>
                {exportMsg}
              </span>
            )}
          </CardContent>
        </Card>
      )}

      {total > PAGE_SIZE && (
        <div className="mt-3 flex items-center justify-center gap-2">
          <Button
            variant="outline"
            size="sm"
            disabled={offset === 0 || loading}
            onClick={() => { const next = Math.max(0, offset - PAGE_SIZE); setOffset(next); load(next) }}
          >
            {t('common.prevPage')}
          </Button>
          <span className="text-xs text-muted-foreground">
            {t('published.pageInfo', { page: offset / PAGE_SIZE + 1, pages: Math.ceil(total / PAGE_SIZE) })}
          </span>
          <Button
            variant="outline"
            size="sm"
            disabled={offset + PAGE_SIZE >= total || loading}
            onClick={() => { const next = offset + PAGE_SIZE; setOffset(next); load(next) }}
          >
            {t('common.nextPage')}
          </Button>
        </div>
      )}

      {selected && <AssetDetail asset={selected} onClose={() => setSelected(null)} />}
    </div>
  )
}

/** 单张详情：大图 + Caption + 署名 + 生成参数（轻量 modal：遮罩点击关闭，不引 radix-dialog） */
function AssetDetail({ asset, onClose }: { asset: PublishedAsset; onClose: () => void }) {
  const { t } = useTranslation()
  return (
    <div
      className="fixed inset-0 z-20 flex items-center justify-center bg-foreground/45 p-4"
      onClick={onClose}
    >
      <Card
        className="max-h-[88vh] w-[min(720px,92vw)] overflow-auto gap-3 py-4"
        onClick={(e) => e.stopPropagation()}
      >
        <CardContent className="flex flex-col gap-3">
          <div className="flex items-center gap-2">
            <b>{t('published.detailTitle')}</b>
            <Badge variant="outline">{asset.mediaType}</Badge>
            <Badge variant="outline">
              {asset.license.toUpperCase()}
              {asset.licenseVersion ? ` ${asset.licenseVersion}` : ''}
            </Badge>
            <span className="flex-1" />
            <Button variant="outline" size="sm" onClick={onClose}>
              {t('common.close')}
            </Button>
          </div>
          {asset.mediaType === 'video' ? (
            <video
              className="max-h-[420px] w-full max-w-full rounded-md bg-muted object-contain"
              controls
              src={assetFileURL(asset.assetID)}
            />
          ) : asset.mediaType === 'model' ? (
            // 3D 变体（#75）：model-viewer 交互式加载 glb
            <model-viewer
              className="h-[420px] w-full rounded-md bg-muted"
              src={assetFileURL(asset.assetID)}
              alt={asset.caption || asset.prompt}
              camera-controls
              auto-rotate
              shadow-intensity="1"
            />
          ) : (
            <img
              className="max-h-[420px] w-full max-w-full rounded-md bg-muted object-contain"
              src={assetFileURL(asset.assetID)}
              alt={asset.caption || asset.prompt}
            />
          )}
          <dl className="text-sm">
            {asset.caption && (
              <>
                <dt className="mt-2 mb-0.5 text-xs text-muted-foreground">Caption</dt>
                <dd className="m-0">{asset.caption}</dd>
              </>
            )}
            <dt className="mt-2 mb-0.5 text-xs text-muted-foreground">{t('common.genParams')}</dt>
            <dd className="m-0 flex flex-wrap gap-1">
              <Badge variant="secondary">{asset.profile}</Badge> <Badge variant="secondary">{asset.model}</Badge>{' '}
              <Badge variant="secondary">seed {asset.seed}</Badge>
              {typeof asset.score === 'number' && <Badge variant="secondary">★ {asset.score.toFixed(1)}</Badge>}
            </dd>
            <dt className="mt-2 mb-0.5 text-xs text-muted-foreground">Prompt</dt>
            <dd className="m-0">{asset.prompt}</dd>
            <dt className="mt-2 mb-0.5 text-xs text-muted-foreground">{t('common.attribution')}</dt>
            <dd className="m-0">
              {asset.attribution || asset.creator || '—'}
              {asset.creatorURL && (
                <>
                  {' '}
                  <a className="break-all text-primary hover:underline" href={asset.creatorURL} target="_blank" rel="noreferrer">
                    {t('published.creatorLink')}
                  </a>
                </>
              )}
            </dd>
            <dt className="mt-2 mb-0.5 text-xs text-muted-foreground">{t('common.source')}</dt>
            <dd className="m-0">
              {asset.foreignLandingURL ? (
                <a className="break-all text-primary hover:underline" href={asset.foreignLandingURL} target="_blank" rel="noreferrer">
                  {t('published.sourceLanding')}
                </a>
              ) : (
                '—'
              )}
              {asset.licenseURL && (
                <>
                  {' · '}
                  <a className="break-all text-primary hover:underline" href={asset.licenseURL} target="_blank" rel="noreferrer">
                    {t('published.licenseText')}
                  </a>
                </>
              )}
            </dd>
            <dt className="mt-2 mb-0.5 text-xs text-muted-foreground">{t('published.publishedAt')}</dt>
            <dd className="m-0">{new Date(asset.createdAt).toLocaleString()}</dd>
          </dl>
          <div className="flex items-center gap-2">
            <Button asChild>
              <a href={resolveAPIURL(asset.downloadURL)} download>
                {t('common.download')}
              </a>
            </Button>
          </div>
        </CardContent>
      </Card>
    </div>
  )
}
