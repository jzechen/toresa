/**
 * 源素材全模态预览（票 #114，spec §3.2「源素材页」）：图片/音频/视频直接播放
 * （音频/视频走 file 端点 Range 流，可拖动）；3D 源经 zip 条目端点加载
 * gltf（src 指向根路径，gltf 内贴图/.bin 相对路径由同端点解析），zip 缺失
 * 或损坏时回退来源缩略图，不视为错误页。归档失败（archiveError）在图片
 * 预览下方提示「仅外链」状态。
 */
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import '@google/model-viewer'
import { SourceMaterialRsp, sourceThumbnailURL, sourceZipEntryURL } from '../../api/library'

export function SourceMediaPreview({ source }: { source: SourceMaterialRsp }) {
  const { t } = useTranslation()
  return (
    <div className="flex flex-col gap-1">
      {source.mediaType === 'audio' ? (
        <audio className="h-12 w-full" controls src={sourceThumbnailURL(source.sourceID)} />
      ) : source.mediaType === 'video' ? (
        <video
          className="max-h-[360px] w-full rounded bg-muted object-contain"
          controls
          src={sourceThumbnailURL(source.sourceID)}
        />
      ) : source.mediaType === 'model' ? (
        <ModelPreview source={source} />
      ) : (
        <img
          className="max-h-[360px] w-full rounded bg-muted object-contain"
          src={sourceThumbnailURL(source.sourceID)}
          alt={source.title}
        />
      )}
      {source.archiveError && (
        <p className="text-xs text-muted-foreground">
          {t('trace.archiveErrorHint', { msg: source.archiveError })}
        </p>
      )}
    </div>
  )
}

/** 3D 源预览：model-viewer 加载 zip 条目端点的 gltf；加载失败（zip 缺失/
 * 损坏/无 gltf）回退来源缩略图，无缩略图时给占位块。React 18 不为自定义
 * 元素接事件属性，error 事件经 ref 挂监听。 */
function ModelPreview({ source }: { source: SourceMaterialRsp }) {
  const { t } = useTranslation()
  const [failed, setFailed] = useState(false)
  const viewerRef = useRef<HTMLElement>(null)

  useEffect(() => {
    setFailed(false)
    const el = viewerRef.current
    if (!el) return
    const onError = () => setFailed(true)
    el.addEventListener('error', onError)
    return () => el.removeEventListener('error', onError)
  }, [source.sourceID])

  if (failed) {
    return <SourceFallbackImage source={source} alt={t('trace.modelFallbackAlt')} />
  }
  return (
    <model-viewer
      ref={viewerRef}
      className="h-[360px] w-full rounded bg-muted"
      src={sourceZipEntryURL(source.sourceID)}
      alt={source.title}
      camera-controls
      auto-rotate
      shadow-intensity="1"
    />
  )
}

/** 预览回退图：来源缩略图（外链，审核页同款 no-referrer 直引），
 * 无缩略图时渲染占位框。 */
function SourceFallbackImage({ source, alt }: { source: SourceMaterialRsp; alt: string }) {
  const { t } = useTranslation()
  if (source.thumbnailURL) {
    return (
      <img
        className="max-h-[360px] w-full rounded bg-muted object-contain"
        src={source.thumbnailURL}
        alt={alt}
        referrerPolicy="no-referrer"
      />
    )
  }
  return (
    <div className="flex h-[360px] w-full items-center justify-center rounded bg-muted text-xs text-muted-foreground">
      {t('trace.previewUnavailable')}
    </div>
  )
}
