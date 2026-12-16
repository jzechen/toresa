/**
 * 端点目录页（管理区 /admin/api）：用 RapiDoc web component 渲染后端
 * OpenAPI spec（运行时 fetch manager 的 /v1/collector/manager/openapi.json）。
 * 现成渲染器而非自研（对比过 gin-swagger/Scalar/ReDoc 等，选型记录见 PR #57）：
 * 单文件 web component、原生吃 Swagger 2.0、MIT。只读（allow-try=false），
 * 防止从文档页误触写端点；spec 内容是数据，不做翻译。
 */
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useTheme } from '@/components/theme-provider'
import { MANAGER_BASE } from '@/api/client'

/** 从主题 token 解析 --primary（oklch 值，rapidoc 原生吃 CSS 颜色），跟随明暗切换 */
function usePrimaryColor(resolvedTheme: string): string {
  const [color, setColor] = useState('')
  useEffect(() => {
    const v = getComputedStyle(document.documentElement).getPropertyValue('--primary').trim()
    if (v) setColor(v)
  }, [resolvedTheme])
  return color
}

export default function ApiCataloguePage() {
  const { t } = useTranslation()
  const { resolvedTheme } = useTheme()
  const primaryColor = usePrimaryColor(resolvedTheme)

  // 动态注册 rapi-doc 自定义元素（~1MB，独立 chunk 按需加载，不拖累主包）；
  // spec-url 属性已在 JSX 上，模块加载完成即触发元素升级与 spec 拉取
  useEffect(() => {
    void import('rapidoc')
  }, [])

  return (
    <div className="flex h-full flex-col gap-3">
      <div>
        <h1 className="text-xl font-bold">{t('apiCatalogue.title')}</h1>
        <p className="text-sm text-muted-foreground">
          {t('apiCatalogue.desc')}
          <code className="ml-1.5 rounded bg-muted px-1.5 py-0.5 text-[12px]">
            {`${MANAGER_BASE}/openapi.json`}
          </code>
        </p>
      </div>
      <div className="min-h-0 flex-1 overflow-hidden rounded-md border">
        <rapi-doc
          style={{ height: '100%', width: '100%' }}
          spec-url={`${MANAGER_BASE}/openapi.json`}
          render-style="view"
          show-header="false"
          allow-try="false"
          allow-auth-authentication="false"
          schema-style="table"
          theme={resolvedTheme}
          primary-color={primaryColor || undefined}
        />
      </div>
    </div>
  )
}
