// Connection status in the status language of docs/ux/design-system.md:
// always icon and text, colour as a third cue (WCAG 1.4.1).
import { CheckCircle2, Loader2, Lock, LockOpen, Plug, Unplug, type LucideIcon } from 'lucide-react'
import { cn } from '@/lib/utils'
import type { Connection, WriteMode } from '@/api/connections'

type Tone = 'muted' | 'info' | 'success' | 'destructive' | 'warning'

interface Presentation {
  icon: LucideIcon
  label: string
  short: string
  tone: Tone
  spin?: boolean
}

const toneClass: Record<Tone, string> = {
  muted: 'text-muted-foreground',
  info: 'text-info',
  success: 'text-success',
  destructive: 'text-destructive',
  warning: 'text-warning',
}

/**
 * Connected and Responding are different states (criterion S8): Modbus has
 * no handshake, so a TCP connection says nothing about whether the device
 * answers. Responding shows only after a valid Modbus response.
 */
export function presentState(c: Pick<Connection, 'state' | 'responding'>): Presentation {
  switch (c.state) {
    case 'connecting':
      return { icon: Loader2, label: 'Connecting…', short: 'Connecting…', tone: 'muted', spin: true }
    case 'connected':
      return c.responding
        ? { icon: CheckCircle2, label: 'Responding', short: 'Responding', tone: 'success' }
        : { icon: Plug, label: 'Connected, no response yet', short: 'Connected', tone: 'info' }
    case 'lost':
      return { icon: Unplug, label: 'Connection lost', short: 'Lost', tone: 'destructive' }
    case 'disconnected':
      return { icon: Unplug, label: 'Disconnected', short: 'Disconnected', tone: 'muted' }
    default: {
      const unknown: never = c.state
      throw new Error(`unknown connection state ${String(unknown)}`)
    }
  }
}

interface StatusProps {
  connection: Pick<Connection, 'state' | 'responding'>
  /** The short label, for the sidebar. */
  compact?: boolean
  className?: string
}

export function ConnectionStatus({ connection, compact = false, className }: StatusProps) {
  const p = presentState(connection)
  const Icon = p.icon
  return (
    <span className={cn('inline-flex items-center gap-1.5', toneClass[p.tone], className)}>
      <Icon aria-hidden="true" className={cn('size-4 shrink-0', p.spin && 'animate-spin')} />
      <span>{compact ? p.short : p.label}</span>
    </span>
  )
}

export function WriteModeStatus({ mode, className }: { mode: WriteMode; className?: string }) {
  const enabled = mode === 'enabled'
  const Icon = enabled ? LockOpen : Lock
  return (
    <span className={cn('inline-flex items-center gap-1.5', enabled ? toneClass.warning : toneClass.muted, className)}>
      <Icon aria-hidden="true" className="size-4 shrink-0" />
      <span>{enabled ? 'Writes enabled' : 'Read-only'}</span>
    </span>
  )
}
