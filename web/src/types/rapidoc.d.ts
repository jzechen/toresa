/**
 * RapiDoc web component 的 JSX 类型声明（React 18 对自定义元素不生成内置声明）。
 * 属性名以 node_modules/rapidoc/dist/rapidoc-options.schema.json 为准。
 */
import type { DetailedHTMLProps, HTMLAttributes } from 'react'

type RapiDocProps = DetailedHTMLProps<HTMLAttributes<HTMLElement>, HTMLElement> & {
  'spec-url'?: string
  'render-style'?: 'view' | 'read' | 'focused' | string
  'show-header'?: boolean | string
  'allow-try'?: boolean | string
  'allow-auth-authentication'?: boolean | string
  'schema-style'?: 'table' | 'tree' | string
  theme?: 'light' | 'dark' | string
  'primary-color'?: string
}

declare global {
  namespace JSX {
    interface IntrinsicElements {
      'rapi-doc': RapiDocProps
    }
  }
}
