/**
 * 已上架素材网格页（spec §6「上架网格 browse assets」，票 #35）：
 * 缩略图网格（<img> 直引 file 端点）+ 关键词/媒体类型/许可证过滤 +
 * 时间/评分排序 + 分页；点开单张查看大图、Caption、署名与生成参数。
 */
import { useCallback, useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import {
  BrowseAssetsRsp,
  PublishedAsset,
  assetFileURL,
  browseAssets,
} from '../../api/assets'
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
  // 勾选（发给 agent 带入上下文，票 #38）：与单张详情（selected）互不干扰
  const [picked, setPicked] = useState<Set<string>>(new Set())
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

  const total = rsp?.total ?? 0
  const assets = rsp?.assets ?? []

  const togglePick = (assetID: string) => {
    setPicked((prev) => {
      const next = new Set(prev)
      if (next.has(assetID)) next.delete(assetID)
      else next.add(assetID)
      return next
    })
  }

  /** 勾选素材发给 agent（票 #38）：selection 随消息带入对话上下文 */
  const sendToAgent = () => {
    if (picked.size === 0) return
    const items: AgentSelectionItem[] = assets
      .filter((a) => picked.has(a.assetID))
      .map((a) => ({ id: a.assetID, title: a.caption || a.prompt, prompt: a.prompt }))
    setAgentSelection({ sources: [], assets: items })
    navigate('/agent')
  }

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
          <button onClick={sendToAgent} disabled={picked.size === 0} data-testid="send-to-agent">
            发给 agent（{picked.size}）
          </button>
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
          <div key={a.assetID} className={`pub-cell-wrap${picked.has(a.assetID) ? ' picked' : ''}`}>
            <label className="pub-pick">
              <input
                type="checkbox"
                checked={picked.has(a.assetID)}
                onChange={() => togglePick(a.assetID)}
                aria-label={`勾选 ${a.caption || a.prompt}`}
              />
            </label>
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
          <a href={asset.downloadURL} download>
            <button className="pri">下载</button>
          </a>
        </div>
      </div>
    </div>
  )
}
