/**
 * 统一的错误消息提取：有错误时取 Error.message，否则回退到调用方给定文案；
 * 无错误（null/undefined）返回空串，便于页面直接做 `error && ...` 判断。
 */
export function errorMessage(error: unknown, fallback: string): string {
  if (error == null) return ''
  return error instanceof Error ? error.message : fallback
}
