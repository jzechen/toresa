/**
 * 源素材全过程详情页（票 #34，spec §7.4）：
 * 素材库列表点开源素材进入，单请求 GET /material/trace/:sourceID 渲染全过程：
 * 源素材信息 → 采集任务 → 各改造任务（含失败与重试）→ 全部变体（含被拒）
 * → 终审裁决状态。被拒变体保留记录但不可通过文件端点访问。
 */
import { useCallback, useEffect, useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import { MaterialTraceRsp, assetFileURL, getMaterialTrace, sourceThumbnailURL } from '../../api/library'

const SOURCE_STATUS_LABELS: Record<string, string> = {
  collected: '已采集',
  refining: '改造中',
  pending_review: '待审',
}

const COLLECT_STATUS_LABELS: Record<string, string> = {
  pending: '排队中',
  running: '采集中',
  succeeded: '已完成',
  failed: '失败',
}

const REFINE_STATUS_LABELS: Record<string, string> = {
  pending: '排队中',
  running: '改造中',
  succeeded: '已完成',
  failed: '存在失败',
}

const ASSET_STATUS_LABELS: Record<string, string> = {
  pending_review: '待审',
  published: '已上架',
  rejected: '已淘汰',
}

function fmtTime(iso: string): string {
  const t = Date.parse(iso)
  return Number.isNaN(t) ? '-' : new Date(t).toLocaleString()
}

export default function SourceTracePage() {
  const { sourceID = '' } = useParams()
  const [trace, setTrace] = useState<MaterialTraceRsp | null>(null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')

  const load = useCallback(async () => {
    if (!sourceID) return
    setLoading(true)
    setError('')
    try {
      setTrace(await getMaterialTrace(sourceID))
    } catch (err) {
      setError(err instanceof Error ? err.message : '加载全过程详情失败')
    } finally {
      setLoading(false)
    }
  }, [sourceID])

  useEffect(() => {
    void load()
  }, [load])

  return (
    <div className="page page-wide">
      <div className="row">
        <Link to="/lib">← 返回素材库</Link>
      </div>
      <h2>素材全过程</h2>

      {loading && <div className="card dim">加载中…</div>}
      {error && (
        <div className="card">
          <div className="error-text">{error}</div>
          <button className="small-btn" style={{ marginTop: 8 }} onClick={() => void load()}>
            重试
          </button>
        </div>
      )}
      {!loading && !error && !trace && (
        <div className="card dim">
          {sourceID
            ? '未找到该源素材。'
            : '从素材库点开源素材，查看它的采集 → 改造 → 上架全过程。'}
        </div>
      )}
      {trace && <TraceView trace={trace} />}
    </div>
  )
}

function TraceView({ trace }: { trace: MaterialTraceRsp }) {
  const { collect, refinements, assets } = trace
  return (
    <>
      <SourceCard trace={trace} />
      <CollectCard trace={trace} />
      <RefinementsCard refinements={refinements} />
      <AssetsCard assets={assets} />
      <p className="dim small page-hint">
        全过程共 {refinements.length} 个改造任务 · {assets.length} 个变体
        {collect ? ` · 采集任务 ${collect.taskID}` : ''}
      </p>
    </>
  )
}

/** 源素材信息：缩略图、署名义务（license/attribution）、Caption 与状态 */
function SourceCard({ trace }: { trace: MaterialTraceRsp }) {
  const s = trace.source
  const label = SOURCE_STATUS_LABELS[s.status] ?? s.status
  const cls = s.status === 'pending_review' ? 'tag ok' : 'tag'
  return (
    <div className="card trace-card" data-testid="trace-source">
      <div className="trace-media">
        <img className="trace-thumb" src={sourceThumbnailURL(s.sourceID)} alt={s.title} />
      </div>
      <div className="trace-body">
        <div className="row">
          <h3>{s.title || '（无标题）'}</h3>
          <span className={cls}>{label}</span>
        </div>
        <div className="dim small">
          {s.mediaType} · 采集于 {fmtTime(s.collectedAt)}
        </div>
        <dl className="trace-fields">
          <dt>作者</dt>
          <dd>
            {s.creatorURL ? (
              <a href={s.creatorURL} target="_blank" rel="noreferrer">
                {s.creator}
              </a>
            ) : (
              s.creator || '—'
            )}
          </dd>
          <dt>许可</dt>
          <dd>
            {s.license}
            {s.licenseVersion ? ` ${s.licenseVersion}` : ''}
            {s.licenseURL && (
              <>
                {' '}
                <a href={s.licenseURL} target="_blank" rel="noreferrer">
                  许可声明
                </a>
              </>
            )}
          </dd>
          <dt>署名</dt>
          <dd>{s.attribution || '—'}</dd>
          <dt>来源</dt>
          <dd>
            <a href={s.foreignLandingURL || s.sourceURL} target="_blank" rel="noreferrer">
              {s.foreignLandingURL || s.sourceURL}
            </a>
          </dd>
          <dt>Caption</dt>
          <dd>{s.caption || <span className="dim">尚未生成</span>}</dd>
        </dl>
        {s.refineError && <div className="error-text">改造失败：{s.refineError}</div>}
      </div>
    </div>
  )
}

/** 采集任务：来源链路第一环（collect 为 null 表示任务记录缺失） */
function CollectCard({ trace }: { trace: MaterialTraceRsp }) {
  const c = trace.collect
  if (!c) {
    return (
      <div className="card trace-card" data-testid="trace-collect">
        <h3>采集任务</h3>
        <div className="dim small">采集任务记录缺失。</div>
      </div>
    )
  }
  const label = COLLECT_STATUS_LABELS[c.status] ?? c.status
  const cls = c.status === 'succeeded' ? 'tag ok' : c.status === 'failed' ? 'tag bad' : 'tag'
  return (
    <div className="card trace-card" data-testid="trace-collect">
      <h3>采集任务</h3>
      <dl className="trace-fields">
        <dt>任务</dt>
        <dd>
          {c.taskID} <span className={cls}>{label}</span>
        </dd>
        <dt>关键词</dt>
        <dd>{c.keyword}</dd>
        <dt>许可范围</dt>
        <dd>{c.licenses.join(', ')}</dd>
        <dt>进度</dt>
        <dd>
          第 {c.donePages} / {c.pages} 页 · 命中 {c.foundCount} · 入库 {c.savedCount}
        </dd>
      </dl>
      {c.error && <div className="error-text">{c.error}</div>}
    </div>
  )
}

/** 改造任务列表：涉及该源素材的全部任务（含失败与重试，按创建时间升序） */
function RefinementsCard({ refinements }: { refinements: MaterialTraceRsp['refinements'] }) {
  return (
    <div className="card trace-card" data-testid="trace-refinements">
      <h3>改造任务</h3>
      {refinements.length === 0 && <div className="dim small">尚未改造。</div>}
      {refinements.map((r) => {
        const label = REFINE_STATUS_LABELS[r.status] ?? r.status
        const cls = r.status === 'succeeded' ? 'tag ok' : r.status === 'failed' ? 'tag bad' : 'tag'
        return (
          <div key={r.taskID} className="refine-item">
            <div className="row">
              <b>{r.taskID}</b>
              <span className={cls}>{label}</span>
              <span className="spacer" />
              <span className="dim small">
                Caption: {r.captionProfile} · 生成: {r.generateProfile} · 变体数 {r.variantCount}
              </span>
            </div>
            <div className="row small">
              <span>
                进度 {r.doneCount} / {r.total}
              </span>
              <span className="ok-text">成功 {r.succeededCount}</span>
              <span className={r.failedCount > 0 ? 'error-text' : 'dim'}>失败 {r.failedCount}</span>
            </div>
            {r.error && <div className="error-text small">{r.error}</div>}
          </div>
        )
      })}
    </div>
  )
}

/** 全部变体（含被拒）：终审裁决状态与生成参数；被拒变体无预览图 */
function AssetsCard({ assets }: { assets: MaterialTraceRsp['assets'] }) {
  return (
    <div className="card trace-card" data-testid="trace-assets">
      <h3>变体（{assets.length}）</h3>
      {assets.length === 0 && <div className="dim small">尚无变体。</div>}
      <div className="asset-grid">
        {assets.map((a) => (
          <AssetCard key={a.assetID} asset={a} />
        ))}
      </div>
    </div>
  )
}

function AssetCard({ asset }: { asset: MaterialTraceRsp['assets'][number] }) {
  const label = ASSET_STATUS_LABELS[asset.status] ?? asset.status
  const cls = asset.status === 'published' ? 'tag ok' : asset.status === 'rejected' ? 'tag bad' : 'tag'
  const previewable = asset.status !== 'rejected'
  return (
    <div className="asset-cell" data-testid="trace-asset">
      {previewable ? (
        <img className="asset-thumb" src={assetFileURL(asset.assetID)} alt={`变体 ${asset.variantNo}`} loading="lazy" />
      ) : (
        <div className="asset-thumb asset-thumb-missing" title="已淘汰变体不提供文件访问">
          不可见
        </div>
      )}
      <div className="row">
        <span className={cls}>{label}</span>
        <span className="dim small">#{asset.variantNo}</span>
        {asset.score > 0 && <span className="dim small">美学分 {asset.score.toFixed(2)}</span>}
      </div>
      {asset.rejectReason && <div className="error-text small">淘汰原因：{asset.rejectReason}</div>}
      <div className="dim small">
        {asset.profile} · {asset.model} · seed {asset.seed}
      </div>
      <div className="dim small" title={asset.prompt}>
        {asset.prompt}
      </div>
      <div className="dim small">
        任务 {asset.taskID} · {fmtTime(asset.createdAt)}
      </div>
    </div>
  )
}
