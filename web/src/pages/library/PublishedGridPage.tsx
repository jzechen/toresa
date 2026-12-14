/**
 * 已上架素材网格页（spec §6「上架网格 browse assets」，票 #35）：
 * 缩略图网格（<img> 直引 file 端点）+ 关键词/媒体类型/许可证过滤 +
 * 时间/评分排序 + 分页；点开单张查看大图、Caption、署名与生成参数。
 * 批量导出（spec §7.4，票 #36）：勾选多件 → 底部操作条发起导出 →
 * 轮询打包状态 → 就绪后触发 zip 下载。
 */
import { useCallback, useEffect, useRef, useState } from 'react'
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

export default function PublishedGridPage() {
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
      setError(err instanceof Error ? err.message : '加载已上架素材失败')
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
    setExportMsg('正在创建导出包…')
    exportMsgIsError.current = false
    try {
      const { exportID } = await createExport([...checked])
      setExportMsg('打包中，请稍候…')
      const done = await pollExportUntilDone(exportID)
      if (done.status === 'failed') {
        exportMsgIsError.current = true
        setExportMsg('打包失败，请重试或减少勾选数量')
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
      setExportMsg('导出包已开始下载')
      setChecked(new Set())
    } catch (err) {
      exportMsgIsError.current = true
      setExportMsg(err instanceof Error ? err.message : '导出失败，请稍后重试')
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
    <div className="page page-wide">
      <h2>已上架素材</h2>

      <div className="card filter-card">
        <form className="row" onSubmit={submitKeyword}>
          <input
            className="keyword-input"
            value={keywordInput}
            placeholder="搜索 prompt / 标题…"
            maxLength={200}
            onChange={(e) => setKeywordInput(e.target.value)}
          />
          <button type="submit" className="pri" disabled={loading}>
            搜索
          </button>
        </form>
        <div className="row filter-row">
          <label className="dim small">媒体类型</label>
          <select value={mediaType} onChange={(e) => setMediaType(e.target.value)}>
            <option value="">全部</option>
            <option value="image">图片</option>
          </select>
          <label className="dim small">排序</label>
          <select value={sortBy} onChange={(e) => setSortBy(e.target.value as 'createdAt' | 'score')}>
            <option value="createdAt">上架时间</option>
            <option value="score">美学评分</option>
          </select>
          <select value={order} onChange={(e) => setOrder(e.target.value as 'asc' | 'desc')}>
            <option value="desc">降序</option>
            <option value="asc">升序</option>
          </select>
          <span className="spacer" />
          <span className="dim small">共 {total} 件</span>
        </div>
        <div className="row filter-row license-row">
          <label className="dim small">许可</label>
          {LICENSE_OPTIONS.map((opt) => (
            <label key={opt.code} className="license-item">
              <input type="checkbox" checked={licenses.includes(opt.code)} onChange={() => toggleLicense(opt.code)} />
              {opt.label}
            </label>
          ))}
        </div>
      </div>

      {error && <div className="error-text">{error}</div>}
      {!error && !loading && assets.length === 0 && (
        <div className="dim pub-empty">暂无已上架素材。可在管理端「终审队列」通过待审素材上架。</div>
      )}

      <div className="pub-grid" data-testid="published-grid">
        {assets.map((a) => (
          <div key={a.assetID} className="pub-cell-wrap">
            <input
              type="checkbox"
              className="pub-check"
              aria-label={`选择素材 ${a.assetID}`}
              checked={checked.has(a.assetID)}
              onChange={() => toggleCheck(a.assetID)}
            />
            <button type="button" className="pub-cell" onClick={() => setSelected(a)} title={a.caption || a.prompt}>
              <img src={assetFileURL(a.assetID)} alt={a.caption || a.prompt} loading="lazy" />
              <div className="pub-cell-meta">
                <span className="dim small">{a.license.toUpperCase()}</span>
                {typeof a.score === 'number' && <span className="dim small">★ {a.score.toFixed(1)}</span>}
              </div>
            </button>
          </div>
        ))}
      </div>

      {checked.size > 0 && (
        <div className="card row export-bar">
          <span>
            已选 {checked.size} 件
            {checked.size > EXPORT_COUNT_LIMIT && (
              <span className="error-text">（超出单包 {EXPORT_COUNT_LIMIT} 条上限）</span>
            )}
          </span>
          <button className="pri" disabled={exporting || checked.size > EXPORT_COUNT_LIMIT} onClick={startExport}>
            导出选中素材
          </button>
          <button type="button" onClick={checkAllOnPage} disabled={exporting}>
            全选本页
          </button>
          <button type="button" onClick={clearChecked} disabled={exporting}>
            清除选择
          </button>
          <button type="button" onClick={sendToAgent} data-testid="send-to-agent">
            发给 agent
          </button>
          {exportMsg && (
            <span className={`small ${exportMsgIsError.current ? 'error-text' : 'dim'}`}>{exportMsg}</span>
          )}
        </div>
      )}

      {total > PAGE_SIZE && (
        <div className="row pager">
          <button disabled={offset === 0 || loading} onClick={() => { const next = Math.max(0, offset - PAGE_SIZE); setOffset(next); load(next) }}>
            上一页
          </button>
          <span className="dim small">
            第 {offset / PAGE_SIZE + 1} 页 / 共 {Math.ceil(total / PAGE_SIZE)} 页
          </span>
          <button disabled={offset + PAGE_SIZE >= total || loading} onClick={() => { const next = offset + PAGE_SIZE; setOffset(next); load(next) }}>
            下一页
          </button>
        </div>
      )}

      {selected && <AssetDetail asset={selected} onClose={() => setSelected(null)} />}
    </div>
  )
}

/** 单张详情：大图 + Caption + 署名 + 生成参数 */
function AssetDetail({ asset, onClose }: { asset: PublishedAsset; onClose: () => void }) {
  return (
    <div className="modal-mask" onClick={onClose}>
      <div className="card pub-detail" onClick={(e) => e.stopPropagation()}>
        <div className="row">
          <b>素材详情</b>
          <span className="tag">{asset.mediaType}</span>
          <span className="tag">{asset.license.toUpperCase()}{asset.licenseVersion ? ` ${asset.licenseVersion}` : ''}</span>
          <span className="spacer" />
          <button onClick={onClose}>关闭</button>
        </div>
        <img className="pub-detail-img" src={assetFileURL(asset.assetID)} alt={asset.caption || asset.prompt} />
        <dl className="pub-kv">
          {asset.caption && (
            <>
              <dt>Caption</dt>
              <dd>{asset.caption}</dd>
            </>
          )}
          <dt>生成参数</dt>
          <dd>
            <span className="tag">{asset.profile}</span> <span className="tag">{asset.model}</span>{' '}
            <span className="tag">seed {asset.seed}</span>
            {typeof asset.score === 'number' && <span className="tag">★ {asset.score.toFixed(1)}</span>}
          </dd>
          <dt>Prompt</dt>
          <dd>{asset.prompt}</dd>
          <dt>署名</dt>
          <dd>
            {asset.attribution || asset.creator || '—'}
            {asset.creatorURL && (
              <>
                {' '}
                <a href={asset.creatorURL} target="_blank" rel="noreferrer">作者主页</a>
              </>
            )}
          </dd>
          <dt>来源</dt>
          <dd>
            {asset.foreignLandingURL ? (
              <a href={asset.foreignLandingURL} target="_blank" rel="noreferrer">源站落地页</a>
            ) : (
              '—'
            )}
            {asset.licenseURL && (
              <>
                {' · '}
                <a href={asset.licenseURL} target="_blank" rel="noreferrer">许可证文本</a>
              </>
            )}
          </dd>
          <dt>上架时间</dt>
          <dd>{new Date(asset.createdAt).toLocaleString()}</dd>
        </dl>
        <div className="row">
          <a href={resolveAPIURL(asset.downloadURL)} download>
            <button className="pri">下载</button>
          </a>
        </div>
      </div>
    </div>
  )
}
