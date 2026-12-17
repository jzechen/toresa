/**
 * 终审队列页（spec §6 管理端「终审」）：延续现 /review HTML 审核页的信息结构——
 * 大图 + Caption + 源素材参数对照卡，publish/reject 一键裁决后队列前进。
 * 数据源 GET /material/review-queue（JWT），裁决走现有 decision 端点。
 */
import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import '@google/model-viewer'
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
import { Input } from '@/components/ui/input'

const QUEUE_LIMIT = 100

export default function ReviewQueuePage() {
  const { t } = useTranslation()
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
      setLoadError(err instanceof Error ? err.message : t('review.errLoad'))
    } finally {
      setLoading(false)
    }
  }, [t])

  useEffect(() => {
    void reload()
  }, [reload])

  const judge = async (item: ReviewItem, decision: ReviewDecision, note: string) => {
    setDeciding(item.assetID)
    setDecideError('')
    try {
      // 裁决理由可空（票 #120，spec material-lineage §6）：空串按无理由提交
      await decideAsset(item.assetID, decision, note.trim() || undefined)
      // 队列实时前进：以服务端为准重新拉取
      await reload()
    } catch (err) {
      setDecideError(
        t('review.decideError', {
          action: decision === 'publish' ? t('common.publish') : t('common.reject'),
          msg: err instanceof Error ? err.message : t('common.unknownError'),
        }),
      )
    } finally {
      setDeciding(null)
    }
  }

  return (
    <section>
      <div className="flex items-center gap-2">
        <h2 className="text-xl font-semibold">{t('review.title')}</h2>
        <span className="text-sm text-muted-foreground">{t('review.pendingCount', { count: total })}</span>
        <span className="flex-1" />
        <Button variant="outline" size="sm" onClick={() => void reload()} disabled={loading}>
          {t('review.refresh')}
        </Button>
      </div>

      {loadError && <p className="mt-3 text-sm text-destructive" role="alert">{loadError}</p>}
      {decideError && <p className="mt-3 text-sm text-destructive" role="alert">{decideError}</p>}

      {loading && items.length === 0 ? (
        <p className="mt-4 text-sm text-muted-foreground">{t('common.loading')}</p>
      ) : items.length === 0 ? (
        <p className="mt-4 text-sm text-muted-foreground">{t('review.empty')}</p>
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
  onJudge: (item: ReviewItem, decision: ReviewDecision, note: string) => Promise<void>
}) {
  const { t } = useTranslation()
  // 裁决理由（可空，票 #120）：随本次裁决提交，裁决后卡片离开队列即弃
  const [note, setNote] = useState('')
  return (
    <Card className="gap-3 py-4" data-testid="review-card">
      <CardContent className="flex flex-col gap-2">
        {item.mediaType === 'audio' ? (
          <audio
            className="h-10 w-full"
            controls
            src={assetFileURL(item.assetID)}
          />
        ) : item.mediaType === 'video' ? (
          <video
            className="max-h-[260px] w-full rounded bg-muted object-contain"
            controls
            src={assetFileURL(item.assetID)}
          />
        ) : item.mediaType === 'model' ? (
          // 3D 变体（#75）：model-viewer 交互式加载 glb（可旋转/缩放），
          // 相机控制开启，自动旋转便于静态浏览
          <model-viewer
            className="h-[260px] w-full rounded bg-muted"
            src={assetFileURL(item.assetID)}
            alt={t('review.variantAlt', { no: item.variantNo })}
            camera-controls
            auto-rotate
            shadow-intensity="1"
          />
        ) : (
          <img
            className="h-[260px] w-full rounded bg-muted object-contain"
            src={assetFileURL(item.assetID)}
            alt={t('review.variantAlt', { no: item.variantNo })}
          />
        )}
        <div className="flex items-center gap-2">
          <span className="font-semibold">{t('review.variantNo', { no: item.variantNo })}</span>
          {typeof item.score === 'number' && (
            <Badge variant="outline">{t('review.screeningScore', { score: item.score })}</Badge>
          )}
          <span className="flex-1" />
          <span className="text-xs text-muted-foreground">{item.mediaType}</span>
        </div>
        <table className="w-full border-collapse text-xs">
          <tbody>
            <KvRow label="Caption">{item.caption || <span className="text-muted-foreground">{t('common.none')}</span>}</KvRow>
            <KvRow label={t('review.prompt')}>{item.prompt}</KvRow>
            <KvRow label={t('common.genParams')}>
              {t('review.genParamsValue', {
                profile: item.profile,
                model: item.model,
                seed: item.seed,
              })}
            </KvRow>
            <KvRow label={t('review.sourceLabel')}>
              {item.sourceTitle || item.sourceID} · {item.sourceCreator} · {item.sourceLicense}
              {item.sourceURL && (
                <img
                  className="mt-1 block max-h-20 max-w-[120px] rounded"
                  src={item.sourceURL}
                  alt={t('review.sourceAlt')}
                  referrerPolicy="no-referrer"
                />
              )}
            </KvRow>
            <KvRow label={t('common.attribution')}>{item.attribution}</KvRow>
            {item.foreignLandingURL && (
              <KvRow label={t('common.source')}>
                <a
                  href={item.foreignLandingURL}
                  target="_blank"
                  rel="noreferrer"
                  className="break-all text-primary hover:underline"
                >
                  {t('review.sourceLanding')}
                </a>
              </KvRow>
            )}
          </tbody>
        </table>
        <Input
          className="h-8 text-xs"
          value={note}
          maxLength={500}
          placeholder={t('review.notePlaceholder')}
          aria-label={t('review.noteLabel')}
          disabled={busy}
          onChange={(e) => setNote(e.target.value)}
        />
        <div className="mt-2 flex items-center gap-2">
          <Button size="sm" disabled={busy} onClick={() => void onJudge(item, 'publish', note)}>
            {busy ? t('review.processing') : t('review.approve')}
          </Button>
          <Button
            size="sm"
            variant="outline"
            className="border-destructive/50 text-destructive hover:text-destructive dark:hover:text-destructive"
            disabled={busy}
            onClick={() => void onJudge(item, 'reject', note)}
          >
            {t('common.reject')}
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
