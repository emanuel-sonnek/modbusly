import { CircleAlert, CircleCheck, CircleHelp, CircleX, Clock, Loader2, type LucideIcon } from 'lucide-react'
import { countOf, type WriteOutcome, type WriteRequest, type WriteResult } from '@/api/writes'
import { TransactionDetails } from '@/components/transaction-details'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { formatWriteValue, summarizeValues } from '@/features/writing/format'
import { readBackSummary, type ReadBack } from '@/features/writing/read-back'
import { functionNames, tableOfWrite } from '@/features/writing/write-form'
import type { OutcomeAction, OutcomeExplanation } from '@/features/writing/write-outcome'
import { exceptionLabel } from '@/lib/exceptions'
import { describeRange, formatAddress, formatFunctionCode } from '@/lib/notation'
import { diagnosticsPath } from '@/lib/router'
import { formatTime } from '@/lib/time'

/** One write as the page saw it: what was sent and what came of it. */
export interface Attempt {
  /** Sequence number (nextSequence). */
  id: number
  request: WriteRequest
  explanation: OutcomeExplanation
  /** The API's answer; null when none arrived or it could not be interpreted. */
  result: WriteResult | null
  /** When Modbusly started the write, or when the page gave up waiting (RFC 3339). */
  at: string
}

interface Presentation {
  variant: 'success' | 'destructive' | 'info' | 'warning'
  icon: LucideIcon
  /** Label in front of the cause. */
  causeLabel: string | null
}

// The status language of docs/ux/design-system.md: icon and text, colour
// as a third cue.
const presentation: Record<WriteOutcome, Presentation> = {
  confirmed: { variant: 'success', icon: CircleCheck, causeLabel: null },
  rejected: { variant: 'destructive', icon: CircleX, causeLabel: 'Likely cause: ' },
  accepted: { variant: 'info', icon: Clock, causeLabel: null },
  unknown: { variant: 'warning', icon: CircleHelp, causeLabel: 'Why it is unknown: ' },
  notSent: { variant: 'destructive', icon: CircleAlert, causeLabel: 'Reason: ' },
}

interface WriteOutcomeViewProps {
  attempt: Attempt
  connectionId: string
  readBack: ReadBack | null
  /** A write can be sent now: connected and writes enabled. */
  canSend: boolean
  /** A read can be sent now. */
  canRead: boolean
  onAction: (action: OutcomeAction) => void
}

/**
 * The write outcome (workflows §3 step 5): what happened to the device, why,
 * and what to do next. An unknown outcome is an assertive alert and stays
 * until it is dismissed (wireframe W5); the other outcomes are announced
 * politely by the panel.
 */
export function WriteOutcomeView({ attempt: a, connectionId, readBack, canSend, canRead, onAction }: WriteOutcomeViewProps) {
  const e = a.explanation
  const p = presentation[e.outcome]
  const Icon = p.icon
  const table = tableOfWrite(a.request.functionCode)
  const count = countOf(a.request.values)
  const target = describeRange(table, a.request.address, count)
  const exception = a.result?.error ? exceptionLabel(a.result.error) : null

  return (
    <Alert variant={p.variant} role={e.outcome === 'unknown' ? 'alert' : undefined} aria-labelledby={`write-outcome-${String(a.id)}`}>
      <Icon aria-hidden="true" />
      <AlertTitle id={`write-outcome-${String(a.id)}`}>{e.title}</AlertTitle>
      <AlertDescription className="space-y-2">
        <p>
          {target.charAt(0).toUpperCase() + target.slice(1)} → <span className="font-mono">{summarizeValues(a.request.values)}</span>,{' '}
          {formatFunctionCode(a.request.functionCode)} {functionNames[a.request.functionCode]}, {formatTime(a.at)}
        </p>
        {exception !== null && <p className="font-medium text-foreground">{exception}</p>}
        <p>
          {p.causeLabel !== null && <span className="font-medium text-foreground">{p.causeLabel}</span>}
          {e.cause}
        </p>
        {e.advice !== null && <p>{e.advice}</p>}
        <ReadBackView readBack={readBack} />
        {e.actions.length > 0 && (
          <div className="flex flex-wrap gap-2 pt-1">
            {e.actions.map((action, i) => (
              <Button
                key={action.kind}
                size="sm"
                variant={i === 0 ? 'default' : 'outline'}
                disabled={needs(action) === 'send' ? !canSend : needs(action) === 'read' ? !canRead || readBack?.status === 'pending' : false}
                onClick={() => {
                  onAction(action)
                }}
              >
                {label(action, count)}
              </Button>
            ))}
          </div>
        )}
        {e.actions.some((x) => needs(x) !== null) && !canRead && (
          <p>Reading and writing need an open connection. Use Reconnect at the top of the page.</p>
        )}
        {a.result !== null && (
          <TransactionDetails
            functionLabel={`${formatFunctionCode(a.request.functionCode)} ${functionNames[a.request.functionCode]}`}
            requestLabel={`address ${String(a.request.address)}, ${String(count)} ${count === 1 ? 'value' : 'values'}`}
            transaction={a.result.transaction}
            error={a.result.error}
            deviations={a.result.deviations}
            diagnostics={{ href: diagnosticsPath(connectionId, a.result.historyId), entry: a.result.historyId }}
          />
        )}
      </AlertDescription>
    </Alert>
  )
}

function needs(action: OutcomeAction): 'send' | 'read' | null {
  switch (action.kind) {
    case 'writeAgain':
    case 'useMultiple':
      return 'send'
    case 'readBack':
      return 'read'
    case 'edit':
    case 'dismiss':
      return null
  }
}

function label(action: OutcomeAction, count: number): string {
  switch (action.kind) {
    case 'readBack':
      return count === 1 ? 'Read current value' : 'Read current values'
    case 'writeAgain':
      return 'Write again…'
    case 'edit':
      return 'Edit and try again'
    case 'useMultiple':
      return 'Use Write Multiple…'
    case 'dismiss':
      return 'Dismiss'
  }
}

function ReadBackView({ readBack }: { readBack: ReadBack | null }) {
  if (readBack === null) {
    return null
  }
  switch (readBack.status) {
    case 'pending':
      return (
        <p className="flex items-center gap-1.5">
          <Loader2 aria-hidden="true" className="size-4 shrink-0 animate-spin" />
          Reading the current values…
        </p>
      )
    case 'failed':
      return <p className="font-medium text-foreground">Reading back failed: {readBack.text}</p>
    case 'done':
      return (
        <div className="space-y-1">
          <p className="font-medium text-foreground">{readBackSummary(readBack)}</p>
          {readBack.mismatches.length > 0 && (
            <ul className="list-disc pl-5 text-sm tabular-nums">
              {readBack.mismatches.slice(0, 10).map((m) => (
                <li key={m.address}>
                  address {formatAddress(m.address)}: {formatWriteValue(m.read)}, written {formatWriteValue(m.written)}
                </li>
              ))}
              {readBack.mismatches.length > 10 && <li>and {String(readBack.mismatches.length - 10)} more</li>}
            </ul>
          )}
        </div>
      )
  }
}
