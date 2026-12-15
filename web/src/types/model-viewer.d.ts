/**
 * @google/model-viewer web component 的 JSX 类型声明（React 18 对自定义元素
 * 不生成内置声明，同 rapidoc.d.ts 模式）。3D 变体终审交互式预览用（#75）。
 */
import type { DetailedHTMLProps, HTMLAttributes } from 'react'

type ModelViewerProps = DetailedHTMLProps<HTMLAttributes<HTMLElement>, HTMLElement> & {
  src?: string
  alt?: string
  'camera-controls'?: boolean | string
  'auto-rotate'?: boolean | string
  'shadow-intensity'?: string
  exposure?: string
}

declare global {
  namespace JSX {
    interface IntrinsicElements {
      'model-viewer': ModelViewerProps
    }
  }
}
