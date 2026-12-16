/**
 * 全模态素材预览（票 #113）：按媒体类型渲染图片/音频/视频/3D 播放器。
 * 3D 用 @google/model-viewer 交互式加载（可旋转/缩放），加载失败回退快照
 * （snapshot 端点），快照也缺失时降级为占位提示。素材详情谱系页与上架
 * 详情弹窗共用。
 */
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import '@google/model-viewer'
import { Badge } from '@/components/ui/badge'

export interface MediaPreviewProps {
  /** image | audio | video | model（未知类型按 image 处理） */
  mediaType: string
  /** 文件端点地址（后端下发的相对路径或经 resolveAPIURL 解析后的地址） */
  fileURL: string
  /** 3D 快照回退地址（可选；非 3D 变体不传） */
  snapshotURL?: string
  alt: string
  className?: string
}

/** 播放器统一高度（卡片/弹窗各自传 className 覆盖尺寸） */
const DEFAULT_CLS = 'block max-h-[420px] w-full max-w-full rounded-md bg-muted object-contain'

export function MediaPreview({ mediaType, fileURL, snapshotURL, alt, className }: MediaPreviewProps) {
  const { t } = useTranslation()
  const cls = className ?? DEFAULT_CLS

  const [imgFailed, setImgFailed] = useState(false)
  const [modelFailed, setModelFailed] = useState(false)
  const [snapshotFailed, setSnapshotFailed] = useState(false)
  const viewerRef = useRef<HTMLElement | null>(null)

  // 换素材时重置回退状态：重新按首选方式尝试加载
  useEffect(() => {
    setImgFailed(false)
    setModelFailed(false)
    setSnapshotFailed(false)
  }, [fileURL])

  // React 18 不为自定义元素派发 on* 事件，model-viewer 的 error 经 ref 手挂：
  // glb 解析/网络失败 → 回退快照
  useEffect(() => {
    const el = viewerRef.current
    if (!el) return
    const onError = () => setModelFailed(true)
    el.addEventListener('error', onError)
    return () => el.removeEventListener('error', onError)
  }, [fileURL, modelFailed])

  if (mediaType === 'audio') {
    return <audio className={cls} controls src={fileURL} />
  }
  if (mediaType === 'video') {
    return <video className={cls} controls src={fileURL} />
  }
  if (mediaType === 'model') {
    if (!modelFailed) {
      return (
        <model-viewer
          ref={viewerRef}
          className={cls}
          src={fileURL}
          alt={alt}
          camera-controls
          auto-rotate
          shadow-intensity="1"
        />
      )
    }
    if (snapshotURL && !snapshotFailed) {
      // 3D 加载失败 → 快照回退（明确标注，用户知道看到的不是交互模型）
      return (
        <div className="relative">
          <img className={cls} src={snapshotURL} alt={alt} onError={() => setSnapshotFailed(true)} />
          <Badge variant="outline" className="absolute top-2 left-2 bg-background/80">
            {t('preview.snapshotFallback')}
          </Badge>
        </div>
      )
    }
    return <PreviewUnavailable label={t('preview.unavailable')} className={cls} />
  }
  // image 与未知类型
  if (!imgFailed) {
    return <img className={cls} src={fileURL} alt={alt} onError={() => setImgFailed(true)} />
  }
  return <PreviewUnavailable label={t('preview.unavailable')} className={cls} />
}

/** 占位：预览不可用（对象缺失/格式不支持），不是错误页 */
function PreviewUnavailable({ label, className }: { label: string; className: string }) {
  return (
    <div className={`flex items-center justify-center rounded-md bg-muted text-xs text-muted-foreground ${className}`}>
      {label}
    </div>
  )
}
