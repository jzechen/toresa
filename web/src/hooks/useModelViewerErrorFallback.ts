/**
 * model-viewer 加载失败监听与回退状态（共享 hook，code-review S7 去重）：
 * React 18 不为自定义元素派发 on* 事件，error 事件须经 ref 手挂——变体预览
 * （MediaPreview）与源素材预览（SourceMediaPreview）的加载失败回退链共用，
 * src 变化时重置回退状态，重新按 3D 交互模型尝试加载。
 */
import { useEffect, useRef, useState } from 'react'

export function useModelViewerErrorFallback(src: string) {
  const [failed, setFailed] = useState(false)
  const viewerRef = useRef<HTMLElement | null>(null)

  // 换模型时重置回退状态：重新按首选方式尝试加载
  useEffect(() => {
    setFailed(false)
  }, [src])

  // React 18 不为自定义元素派发 on* 事件，error 事件经 ref 手挂：
  // glb/gltf 解析或网络失败 → 回退（依赖 failed 在元素重挂后重接监听）
  useEffect(() => {
    const el = viewerRef.current
    if (!el) return
    const onError = () => setFailed(true)
    el.addEventListener('error', onError)
    return () => el.removeEventListener('error', onError)
  }, [src, failed])

  return { viewerRef, failed }
}
