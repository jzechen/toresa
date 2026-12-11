/**
 * 终审队列页（spec §6 管理端「终审」）：延续现 /review HTML 审核页的信息结构——
 * 大图 + Caption + 源素材参数对照卡，publish/reject 一键裁决后队列前进。
 * 数据源 GET /material/review-queue（JWT），裁决走现有 decision 端点。
 */
import { useCallback, useEffect, useState } from 'react'
import {
  ReviewDecision,
  ReviewItem,
  assetFileURL,
  decideAsset,
  listReviewQueue,
} from '../../api/review'

const QUEUE_LIMIT = 100

export default function ReviewQueuePage() {
  const [items, setItems] = useState<ReviewItem[]>([])
  const [total, setTotal] = useState(0)
  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState('')
  /** 正在裁决中的素材（按钮禁用，防重复提交） */
  const [deciding, setDeciding] = useState<string | null>(null)
  const [decideError, setDecideError] = useState('')

  const reload = useCallback(async () => {
    setLoading(true)
    try {
      const queue = await listReviewQueue(QUEUE_LIMIT)
      setItems(queue.items)
      setTotal(queue.total)
      setLoadError('')
    } catch (err) {
      setLoadError(err instanceof Error ? err.message : '加载终审队列失败')
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void reload()
  }, [reload])

  const judge = async (item: ReviewItem, decision: ReviewDecision) => {
    setDeciding(item.assetID)
    setDecideError('')
    try {
      await decideAsset(item.assetID, decision)
      // 队列实时前进：以服务端为准重新拉取
      await reload()
    } catch (err) {
      setDecideError(
        `${decision === 'publish' ? '上架' : '淘汰'}失败：${err instanceof Error ? err.message : '未知错误'}`,
      )
    } finally {
      setDeciding(null)
    }
  }

  return (
    <section className="admin-page">
      <div className="row">
        <h2>终审队列</h2>
        <span className="dim">待审 {total} 条</span>
        <span className="spacer" />
        <button onClick={() => void reload()} disabled={loading}>
          刷新
        </button>
      </div>

      {loadError && <div className="error-text">{loadError}</div>}
      {decideError && <div className="error-text">{decideError}</div>}

      {loading && items.length === 0 ? (
        <p className="dim">加载中…</p>
      ) : items.length === 0 ? (
        <p className="dim page-hint">暂无待审素材。</p>
      ) : (
        <div className="review-grid">
          {items.map((item) => (
            <ReviewCard key={item.assetID} item={item} busy={deciding === item.assetID} onJudge={judge} />
          ))}
        </div>
      )}
    </section>
  )
}

function ReviewCard({
  item,
  busy,
  onJudge,
}: {
  item: ReviewItem
  busy: boolean
  onJudge: (item: ReviewItem, decision: ReviewDecision) => Promise<void>
}) {
  return (
    <div className="card review-card" data-testid="review-card">
      <img className="review-img" src={assetFileURL(item.assetID)} alt={`变体 #${item.variantNo}`} />
      <div className="row review-title">
        <b>变体 #{item.variantNo}</b>
        {typeof item.score === 'number' && <span className="tag">初筛评分 {item.score}</span>}
        <span className="spacer" />
        <span className="dim small">{item.mediaType}</span>
      </div>
      <table className="kv">
        <tbody>
          <tr>
            <td className="label">Caption</td>
            <td>{item.caption || <span className="dim">（无）</span>}</td>
          </tr>
          <tr>
            <td className="label">提示词</td>
            <td>{item.prompt}</td>
          </tr>
          <tr>
            <td className="label">生成参数</td>
            <td>
              profile {item.profile} · 模型 {item.model} · seed {item.seed}
            </td>
          </tr>
          <tr>
            <td className="label">源素材</td>
            <td>
              {item.sourceTitle || item.sourceID} · {item.sourceCreator} · {item.sourceLicense}
              {item.sourceURL && (
                <img className="source-img" src={item.sourceURL} alt="源素材" referrerPolicy="no-referrer" />
              )}
            </td>
          </tr>
          <tr>
            <td className="label">署名</td>
            <td>{item.attribution}</td>
          </tr>
          {item.foreignLandingURL && (
            <tr>
              <td className="label">来源</td>
              <td>
                <a href={item.foreignLandingURL} target="_blank" rel="noreferrer">
                  来源落地页
                </a>
              </td>
            </tr>
          )}
        </tbody>
      </table>
      <div className="row review-actions">
        <button className="pri" disabled={busy} onClick={() => void onJudge(item, 'publish')}>
          {busy ? '处理中…' : '通过（上架）'}
        </button>
        <button className="reject" disabled={busy} onClick={() => void onJudge(item, 'reject')}>
          淘汰
        </button>
      </div>
    </div>
  )
}
