/**
 * 细进度条（采集/改造任务进度共用）：percent 取 0~100，越界钳制。
 * token 配色（bg-muted 底 + bg-primary 填充），跟随明暗主题。
 */
import { cn } from '@/lib/utils'

export function ProgressBar({ percent, className }: { percent: number; className?: string }) {
  const clamped = Math.min(100, Math.max(0, percent))
  return (
    <div className={cn('h-2 w-full overflow-hidden rounded bg-muted', className)}>
      <div className="h-full bg-primary transition-[width] duration-300" style={{ width: `${clamped}%` }} />
    </div>
  )
}
