/**
 * 媒体占位缩略图：音频/视频/3D 等没有图片缩略图的素材，以及图片缩略图
 * 加载失败时，在列表/网格卡片里渲染图标 + 类型标签占位，避免浏览器用
 * <img> 加载媒体文件本体出现破图。
 */
import { useTranslation } from 'react-i18next'
import { Box, ImageOff, Music, Video } from 'lucide-react'
import { cn } from '@/lib/utils'

const PLACEHOLDER_CLS =
  'flex select-none flex-col items-center justify-center gap-1 bg-muted text-muted-foreground'

export function MediaThumbnailPlaceholder({
  mediaType,
  className,
  onClick,
}: {
  /** image | audio | video | model */
  mediaType: string
  className?: string
  onClick?: () => void
}) {
  const { t } = useTranslation()
  const { Icon, label } =
    mediaType === 'audio'
      ? { Icon: Music, label: t('common.audio') }
      : mediaType === 'video'
        ? { Icon: Video, label: t('common.video') }
        : mediaType === 'model'
          ? { Icon: Box, label: t('common.model3d') }
          : { Icon: ImageOff, label: t('common.image') }

  return (
    <div
      className={cn(PLACEHOLDER_CLS, onClick && 'cursor-pointer', className)}
      role={onClick ? 'button' : undefined}
      tabIndex={onClick ? 0 : undefined}
      onClick={onClick}
      onKeyDown={
        onClick
          ? (e) => {
              if (e.key === 'Enter' || e.key === ' ') {
                e.preventDefault()
                onClick()
              }
            }
          : undefined
      }
      aria-label={label}
      data-testid="media-placeholder"
      data-media-type={mediaType}
    >
      <Icon className="size-5" aria-hidden />
      <span className="text-[10px] leading-none">{label}</span>
    </div>
  )
}
