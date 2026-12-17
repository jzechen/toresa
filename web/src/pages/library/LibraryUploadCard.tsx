import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { ApiError } from '@/api/client'
import { useUploadAudioSourceMutation } from '@/queries/library'
import { errorMessage } from '@/lib/errors'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

/** 自有音频上传卡（#79，POST /sources/upload，管理端 JWT 门禁）。 */
export function LibraryUploadCard({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { t } = useTranslation()
  const uploadMutation = useUploadAudioSourceMutation()
  const [uploadFile, setUploadFile] = useState<File | null>(null)
  const [uploadTitle, setUploadTitle] = useState('')
  const [uploading, setUploading] = useState(false)
  const [uploadMsg, setUploadMsg] = useState('')
  const [uploadWarning, setUploadWarning] = useState('')
  const [uploadNeedLogin, setUploadNeedLogin] = useState(false)

  /** 提交自有音频上传：未登录（401）时给出登录引导，成功后刷新列表 */
  const submitUpload = async () => {
    if (!uploadFile || uploading) return
    setUploading(true)
    setUploadMsg('')
    setUploadWarning('')
    setUploadNeedLogin(false)
    try {
      const rsp = await uploadMutation.mutateAsync({ file: uploadFile, title: uploadTitle })
      setUploadMsg(t('library.uploadDone', { id: rsp.sourceID }))
      if (rsp.warning) setUploadWarning(rsp.warning)
      setUploadFile(null)
      setUploadTitle('')
    } catch (err) {
      if (err instanceof ApiError && err.code === 401) {
        setUploadNeedLogin(true)
      } else {
        setUploadMsg(errorMessage(err, t('library.uploadErr')))
      }
    } finally {
      setUploading(false)
    }
  }

  if (!open) return null
  return (
    <Card className="mb-4" data-testid="upload-card">
      <CardContent className="flex flex-col gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <Label className="whitespace-nowrap text-muted-foreground">
            {t('library.uploadFile')}{' '}
            <input
              type="file"
              className="text-sm"
              accept=".mp3,.wav,.ogg,.opus,.m4a,.flac,.aac,.weba,audio/*"
              onChange={(e) => setUploadFile(e.target.files?.[0] ?? null)}
            />
          </Label>
          <Label className="whitespace-nowrap text-muted-foreground">
            {t('library.uploadTitleLabel')}{' '}
            <Input
              className="w-48"
              value={uploadTitle}
              placeholder={t('library.uploadTitlePlaceholder')}
              onChange={(e) => setUploadTitle(e.target.value)}
            />
          </Label>
          <Button size="sm" onClick={submitUpload} disabled={!uploadFile || uploading}>
            {uploading ? t('library.uploadSubmitting') : t('library.uploadSubmit')}
          </Button>
          <span className="flex-1" />
          <Button variant="ghost" size="sm" onClick={onClose}>
            {t('library.uploadClose')}
          </Button>
        </div>
        <p className="text-xs text-muted-foreground">{t('library.uploadFileHint')}</p>
        {uploadMsg && (
          <p className="text-sm text-emerald-600 dark:text-emerald-400" role="status">
            {uploadMsg}
          </p>
        )}
        {uploadWarning && (
          <p className="text-sm text-amber-600 dark:text-amber-400" role="status">
            {t('library.uploadWarning', { msg: uploadWarning })}
          </p>
        )}
        {uploadNeedLogin && (
          <p className="text-sm text-destructive" role="alert">
            {t('library.uploadNeedLogin')}{' '}
            <Link to="/login" className="text-primary hover:underline">
              {t('library.uploadGoLogin')}
            </Link>
          </p>
        )}
      </CardContent>
    </Card>
  )
}
