import { CircleAlert, CircleCheck, CircleHelp, Info, type LucideIcon } from 'lucide-react'
import type { ResultSummary, Severity } from '@/features/diagnostics/describe'
import { cn } from '@/lib/utils'

// The status language of docs/ux/design-system.md: icon and text, colour as
// a third cue.
const icons: Record<Severity, { icon: LucideIcon; className: string }> = {
  ok: { icon: CircleCheck, className: 'text-success' },
  info: { icon: Info, className: 'text-info' },
  warning: { icon: CircleHelp, className: 'text-warning' },
  error: { icon: CircleAlert, className: 'text-destructive' },
}

/** The result of an operation as icon and label. */
export function ResultStatus({ summary }: { summary: ResultSummary }) {
  const { icon: Icon, className } = icons[summary.severity]
  return (
    <span className="inline-flex items-start gap-1.5">
      <Icon aria-hidden="true" className={cn('mt-0.5 size-4 shrink-0', className)} />
      {summary.label}
    </span>
  )
}
