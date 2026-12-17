/**
 * 批量导出任务流程（发起 → 轮询打包状态 → 就绪下载 zip）。
 * 跨素材库页 / 已上架页 / 溯源页复用（票 #36/#118/#119），内部用 mutation
 * 包裹异步流程，保留各页面原有的进度消息与下载副作用。
 */
import { useCallback, useState } from 'react'
import { useMutation } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { CreateExportReq, ExportRsp, createExport, pollExportUntilDone } from '@/api/exports'
import { resolveAPIURL } from '@/api/client'

export interface RunExportOptions {
  /** 就绪文案拼入打包警告（缺省只显示就绪） */
  includeWarnings?: boolean
  /** 打包 failed 状态是否按错误样式呈现（缺省 true） */
  failedIsError?: boolean
  /** 就绪并触发下载后回调（如清空勾选） */
  onSuccess?: (rsp: ExportRsp, exportID: string) => void
}

export function useExportJob() {
  const { t } = useTranslation()
  const [exporting, setExporting] = useState(false)
  const [message, setMessage] = useState('')
  const [messageIsError, setMessageIsError] = useState(false)

  const exportMutation = useMutation({
    mutationFn: async (req: CreateExportReq) => {
      const { exportID } = await createExport(req)
      setMessage(t('published.exportPacking'))
      const done = await pollExportUntilDone(exportID)
      return { exportID, done }
    },
  })

  const runExport = useCallback(
    async (req: CreateExportReq, opts?: RunExportOptions) => {
      if (exporting) return
      setExporting(true)
      setMessage(t('published.exportCreating'))
      setMessageIsError(false)
      try {
        const { exportID, done } = await exportMutation.mutateAsync(req)
        if (done.status === 'failed') {
          setMessageIsError(opts?.failedIsError ?? true)
          setMessage(t('published.exportFailed'))
          return
        }
        // 就绪：借助隐藏 <a> 触发浏览器下载 zip（downloadURL 为后端下发相对路径）
        const link = document.createElement('a')
        link.href = resolveAPIURL(done.downloadURL)
        link.download = `toresa-export-${exportID}.zip`
        document.body.appendChild(link)
        link.click()
        link.remove()
        if (opts?.includeWarnings && done.warnings?.length) {
          setMessage(t('published.exportReadyWithWarnings', { warnings: done.warnings.join('；') }))
        } else {
          setMessage(t('published.exportReady'))
        }
        opts?.onSuccess?.(done, exportID)
      } catch (err) {
        setMessageIsError(true)
        setMessage(err instanceof Error && err.message ? err.message : t('published.exportError'))
      } finally {
        setExporting(false)
      }
    },
    [exporting, exportMutation, t],
  )

  const clearMessage = useCallback(() => setMessage(''), [])

  return { exporting, message, messageIsError, runExport, clearMessage }
}
