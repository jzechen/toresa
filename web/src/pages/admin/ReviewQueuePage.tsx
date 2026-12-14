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
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'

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
    <section>
      <div className="flex items-center gap-2">
        <h2 className="text-xl font-semibold">终审队列</h2>
        <span className="text-sm text-muted-foreground">待审 {total} 条</span>
        <span className="flex-1" />
        <Button variant="outline" size="sm" onClick={() => void reload()} disabled={loading}>
          刷新
        </Button>
      </div>

      {loadError && <p className="mt-3 text-sm text-destructive">{loadError}</p>}
      {decideError && <p className="mt-3 text-sm text-destructive">{decideError}</p>}

      {loading && items.length === 0 ? (
        <p className="mt-4 text-sm text-muted-foreground">加载中…</p>
      ) : items.length === 0 ? (
        <p className="mt-4 text-sm text-muted-foreground">暂无待审素材。</p>
      ) : (
        <div className="mt-4 grid grid-cols-[repeat(auto-fill,minmax(380px,1fr))] gap-4">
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
    <Card className="gap-3 py-4" data-testid="review-card">
      <CardContent className="flex flex-col gap-2">
        <img
          className="h-[260px] w-full rounded bg-muted object-contain"
          src={assetFileURL(item.assetID)}
          alt={`变体 #${item.variantNo}`}
        />
        <div className="flex items-center gap-2">
          <span className="font-semibold">变体 #{item.variantNo}</span>
          {typeof item.score === 'number' && <Badge variant="outline">初筛评分 {item.score}</Badge>}
          <span className="flex-1" />
          <span className="text-xs text-muted-foreground">{item.mediaType}</span>
        </div>
        <table className="w-full border-collapse text-xs">
          <tbody>
            <KvRow label="Caption">{item.caption || <span className="text-muted-foreground">（无）</span>}</KvRow>
            <KvRow label="提示词">{item.prompt}</KvRow>
            <KvRow label="生成参数">
              profile {item.profile} · 模型 {item.model} · seed {item.seed}
            </KvRow>
            <KvRow label="源素材">
              {item.sourceTitle || item.sourceID} · {item.sourceCreator} · {item.sourceLicense}
              {item.sourceURL && (
                <img
                  className="mt-1 block max-h-20 max-w-[120px] rounded"
                  src={item.sourceURL}
                  alt="源素材"
                  referrerPolicy="no-referrer"
                />
              )}
            </KvRow>
            <KvRow label="署名">{item.attribution}</KvRow>
            {item.foreignLandingURL && (
              <KvRow label="来源">
                <a
                  href={item.foreignLandingURL}
                  target="_blank"
                  rel="noreferrer"
                  className="break-all text-primary hover:underline"
                >
                  来源落地页
                </a>
              </KvRow>
            )}
          </tbody>
        </table>
        <div className="mt-2 flex items-center gap-2">
          <Button size="sm" disabled={busy} onClick={() => void onJudge(item, 'publish')}>
            {busy ? '处理中…' : '通过（上架）'}
          </Button>
          <Button
            size="sm"
            variant="outline"
            className="border-destructive/50 text-destructive hover:text-destructive dark:hover:text-destructive"
            disabled={busy}
            onClick={() => void onJudge(item, 'reject')}
          >
            淘汰
          </Button>
        </div>
      </CardContent>
    </Card>
  )
}

/** 对照表一行：左标签（窄列、次要色）右值，行间细分隔线 */
function KvRow({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <tr className="border-b border-border/50 last:border-b-0">
      <td className="w-[84px] py-[3px] pr-1.5 align-top whitespace-nowrap text-muted-foreground">{label}</td>
      <td className="py-[3px] align-top break-words">{children}</td>
    </tr>
  )
}
