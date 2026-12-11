import { Info, Lock, PencilLine } from 'lucide-react'
import { useId, useRef, useState, type SubmitEvent } from 'react'
import { flushSync } from 'react-dom'
import { ApiError } from '@/api/client'
import type { Connection } from '@/api/connections'
import { countOf, newRequestId, type WriteRequest, type WriteResult } from '@/api/writes'
import { StartField } from '@/components/start-field'
import { TableChoice } from '@/components/table-choice'
import { TextField } from '@/components/text-field'
import { Button } from '@/components/ui/button'
import { summarizeValues } from '@/features/writing/format'
import { useReadBack, useWrite } from '@/features/writing/queries'
import { compareReadBack, readBackSummary, readFailure, type ReadBack } from '@/features/writing/read-back'
import {
  changeReadAs,
  changeStart,
  defaultWriteValues,
  functionNames,
  maxValues,
  tableOfWrite,
  toWriteTarget,
  validateWrite,
  writeTables,
  type TableSwitch,
  type WriteErrors,
  type WriteField,
  type WriteFormValues,
  type WriteTable,
  type WriteTarget,
} from '@/features/writing/write-form'
import { explainWriteFailure, explainWriteResult, type OutcomeAction, type OutcomeExplanation } from '@/features/writing/write-outcome'
import { WriteOutcomeView, type Attempt } from '@/features/writing/write-outcome-view'
import { WriteReview } from '@/features/writing/write-review'
import { exceptionLabel } from '@/lib/exceptions'
import { describeRange, formatFunctionCode, tableInfo } from '@/lib/notation'
import { nextSequence, snapshotOf, type ValuesSnapshot } from '@/lib/values-snapshot'

interface Review {
  request: WriteRequest
  repeatOf: 'unknown' | 'accepted' | null
}

interface WritePanelProps {
  connection: Connection
  /** The values of the latest successful read of this connection, for the review. */
  known: ValuesSnapshot | null
  /** Called with the values of a successful read-back. */
  onValuesRead: (snapshot: ValuesSnapshot) => void
  /** Called when a write may have changed the device: confirmed, accepted or unknown. */
  onWritten: (table: WriteTable, address: number, count: number) => void
  /** Called after every request, so that the connection's state is refreshed. */
  onSettled: () => void
}

/**
 * Writing workflow (docs/ux/workflows.md §3): enter values, review them in
 * a dialog, send them once on an explicit action, and see the write
 * outcome. Writes are possible only while the connection's write mode is
 * enabled, which the backend enforces as well; nothing is ever written or
 * repeated on its own (ADR 0003).
 */
export function WritePanel({ connection: c, known, onValuesRead, onWritten, onSettled }: WritePanelProps) {
  const write = useWrite(c.id)
  const readBack = useReadBack(c.id)
  const [form, setForm] = useState<WriteFormValues>(defaultWriteValues)
  const [switched, setSwitched] = useState<TableSwitch | null>(null)
  const [submitted, setSubmitted] = useState(false)
  const [serverErrors, setServerErrors] = useState<WriteErrors>({})
  const [review, setReview] = useState<Review | null>(null)
  const [attempt, setAttempt] = useState<Attempt | null>(null)
  const [readBackState, setReadBackState] = useState<ReadBack | null>(null)
  const [announcement, setAnnouncement] = useState('')
  // Set synchronously on Write, so that a second press before React
  // re-renders sends nothing (criterion S5). The request identifier of the
  // review is the second guard: the API never sends it twice.
  const sending = useRef(false)
  const reviewButtonRef = useRef<HTMLButtonElement>(null)
  const headingRef = useRef<HTMLHeadingElement>(null)
  const startRef = useRef<HTMLInputElement>(null)
  const valuesRef = useRef<HTMLInputElement>(null)
  const tablesRef = useRef<HTMLDivElement>(null)
  const uid = useId()

  const connected = c.state === 'connected'
  const enabled = c.writeMode === 'enabled'
  const clientErrors = validateWrite(form)
  function errorOf(field: WriteField): string | undefined {
    return serverErrors[field] ?? (submitted ? clientErrors[field] : undefined)
  }
  const target = Object.keys(clientErrors).length === 0 ? toWriteTarget(form) : null

  function update(next: WriteFormValues, nextSwitched: TableSwitch | null) {
    setForm(next)
    setSwitched(nextSwitched)
    setServerErrors({})
  }

  function focus(field: WriteField) {
    const input = (field === 'start' ? startRef : valuesRef).current
    input?.focus()
    input?.select()
  }

  function openReview(next: WriteTarget, repeatOf: Review['repeatOf']) {
    // One request identifier per review: everything sent from it is one
    // user action, which the API sends at most once.
    setReview({ request: { ...next, requestId: newRequestId() }, repeatOf })
  }

  function handleSubmit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault()
    if (write.isPending || review !== null) {
      return
    }
    const errors = validateWrite(form)
    const firstInvalid = (['start', 'values'] as const).find((f) => errors[f] !== undefined)
    if (firstInvalid !== undefined) {
      flushSync(() => {
        setSubmitted(true)
      })
      focus(firstInvalid)
      return
    }
    if (!connected) {
      setAnnouncement('Writing needs an open connection. Nothing was sent.')
      return
    }
    openReview(toWriteTarget(form), null)
  }

  function send() {
    if (review === null || sending.current || !connected) {
      return
    }
    sending.current = true
    const req = review.request
    const id = nextSequence()
    write.mutate(req, {
      onSuccess: (result) => {
        finish(id, req, explainWriteResult(result, { unitId: c.unitId, responseTimeoutMs: c.responseTimeoutMs }), result)
      },
      onError: (err) => {
        if (err instanceof ApiError && err.code === 'invalid_field' && ['address', 'coils', 'registers'].includes(err.field ?? '')) {
          const field: WriteField = err.field === 'address' ? 'start' : 'values'
          setServerErrors({ [field]: `Modbusly refused this value: ${err.message}` })
        }
        finish(id, req, explainWriteFailure(err), null)
      },
      onSettled: () => {
        sending.current = false
        setReview(null)
        onSettled()
      },
    })
  }

  function finish(id: number, req: WriteRequest, explanation: OutcomeExplanation, result: WriteResult | null) {
    setAttempt({ id, request: req, explanation, result, at: result?.at ?? new Date().toISOString() })
    setReadBackState(null)
    const table = tableOfWrite(req.functionCode)
    const range = describeRange(table, req.address, countOf(req.values))
    if (explanation.outcome !== 'rejected' && explanation.outcome !== 'notSent') {
      onWritten(table, req.address, countOf(req.values))
    }
    switch (explanation.outcome) {
      case 'confirmed':
        setAnnouncement(`Write confirmed: ${range} set to ${summarizeValues(req.values)}.`)
        return
      case 'rejected': {
        const label = result?.error ? exceptionLabel(result.error) : null
        setAnnouncement(`Write rejected${label === null ? '' : ` with ${label}`}. Nothing was changed.`)
        return
      }
      case 'accepted':
        setAnnouncement('Write accepted: the device has not finished processing it.')
        return
      case 'notSent':
        setAnnouncement(`Nothing was sent. ${explanation.cause}`)
        return
      case 'unknown':
        // The outcome banner is an assertive alert of its own.
        setAnnouncement('')
        return
    }
  }

  function readCurrent(a: Attempt) {
    if (readBack.isPending || !connected) {
      return
    }
    const table = tableOfWrite(a.request.functionCode)
    const count = countOf(a.request.values)
    const id = nextSequence()
    setReadBackState({ attemptId: a.id, status: 'pending' })
    setAnnouncement(`Reading ${describeRange(table, a.request.address, count)}…`)
    readBack.mutate(
      { functionCode: tableInfo[table].functionCode, address: a.request.address, quantity: count },
      {
        onSuccess: (result) => {
          if (result.status === 'ok') {
            onValuesRead(snapshotOf(id, result))
            const state = compareReadBack(a.id, a.request, result)
            setReadBackState(state)
            setAnnouncement(readBackSummary(state))
            return
          }
          const text = exceptionLabel(result.error) ?? readFailure(result.error.code, c.responseTimeoutMs)
          setReadBackState({ attemptId: a.id, status: 'failed', text })
          setAnnouncement(`Reading back failed: ${text}`)
        },
        onError: () => {
          setReadBackState({ attemptId: a.id, status: 'failed', text: 'Modbusly did not answer the read, or its answer could not be interpreted.' })
          setAnnouncement('Reading back failed.')
        },
        onSettled,
      },
    )
  }

  function runAction(a: Attempt, action: OutcomeAction) {
    switch (action.kind) {
      case 'readBack':
        readCurrent(a)
        return
      case 'writeAgain': {
        const outcome = a.explanation.outcome
        openReview(targetOf(a.request), outcome === 'unknown' || outcome === 'accepted' ? outcome : null)
        return
      }
      case 'edit':
        focus(action.field)
        return
      case 'useMultiple': {
        update({ ...form, multiple: true }, switched)
        const again = targetOf(a.request)
        openReview({ ...again, functionCode: again.values.kind === 'coils' ? 15 : 16 }, null)
        return
      }
      case 'dismiss':
        setAttempt(null)
        setReadBackState(null)
        ;(reviewButtonRef.current ?? headingRef.current)?.focus()
        return
    }
  }

  return (
    <section aria-labelledby="write-title" className="space-y-5 border-l-4 border-warning pl-4">
      <div className="space-y-1">
        <h2 id="write-title" ref={headingRef} tabIndex={-1} className="flex items-center gap-2 text-lg font-semibold">
          <PencilLine aria-hidden="true" className="size-5 shrink-0 text-warning" />
          Write values
        </h2>
        <p className="text-sm text-muted-foreground">
          Writes change the device&rsquo;s behaviour. Each write is shown for review before it is sent, sent once, and
          never repeated automatically.
        </p>
        <p className="text-sm">
          Writes go to <span className="font-mono break-all">{c.host}:{c.port}</span>, unit identifier {c.unitId}.
        </p>
      </div>

      {!enabled ? (
        <p className="flex gap-1.5 text-sm">
          <Lock aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
          <span>
            Writes are off for this connection. Use{' '}
            <span className="font-medium">Enable writes…</span> at the top of the page to write values.
          </span>
        </p>
      ) : (
        <form noValidate onSubmit={handleSubmit} className="space-y-5 rounded-lg border border-warning bg-card p-4">
          <TableChoice
            tables={writeTables}
            value={form.table}
            groupRef={tablesRef}
            onChange={(table) => {
              update({ ...form, table }, null)
            }}
          />
          {switched !== null && (
            <p className="flex gap-1.5 text-sm text-info">
              <Info aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
              Data table switched to {tableInfo[switched.to].label}: the legacy reference {switched.reference} starts
              with {tableInfo[switched.to].legacyDigit}.
            </p>
          )}

          <div className="grid gap-5 sm:grid-cols-[minmax(0,1fr)_minmax(0,2fr)]">
            <StartField
              start={form.start}
              readAs={form.readAs}
              table={form.table}
              error={errorOf('start')}
              inputRef={startRef}
              onChange={(start) => {
                const next = changeStart(form, start)
                update(next.values, next.switched)
              }}
              onReadAsChange={(readAs) => {
                const next = changeReadAs(form, readAs, switched)
                update(next.values, next.switched)
              }}
            />
            <TextField
              label="Values"
              value={form.values}
              error={errorOf('values')}
              inputRef={valuesRef}
              className="w-full"
              help={
                form.table === 'coils'
                  ? `One state per coil from the start: 1 or ON, 0 or OFF. Separate several with commas or spaces; up to ${String(maxValues.coils)}.`
                  : `One value per holding register from the start: 0 to 65535, or hexadecimal such as 0x00FF. Separate several with commas or spaces; up to ${String(maxValues.holdingRegisters)}.`
              }
              onChange={(values) => {
                update({ ...form, values }, switched)
              }}
            />
          </div>

          <div className="flex items-start gap-2.5">
            <input
              id={`${uid}-multiple`}
              type="checkbox"
              checked={form.multiple}
              aria-describedby={`${uid}-multiple-help`}
              onChange={(e) => {
                update({ ...form, multiple: e.target.checked }, switched)
              }}
              className="mt-0.5 size-4 shrink-0 accent-primary"
            />
            <div className="space-y-0.5">
              <label htmlFor={`${uid}-multiple`} className="text-sm leading-5 font-medium">
                Use {form.table === 'coils' ? functionNames[15] : functionNames[16]} for a single value
              </label>
              <p id={`${uid}-multiple-help`} className="text-sm text-muted-foreground">
                For devices that do not support {form.table === 'coils' ? functionNames[5] : functionNames[6]}.
              </p>
            </div>
          </div>

          <p className="text-sm text-muted-foreground">
            {target === null
              ? 'Correct the start or values to see what will be written.'
              : `${formatFunctionCode(target.functionCode)} ${functionNames[target.functionCode]}, ${describeRange(form.table, target.address, countOf(target.values))}, ${String(countOf(target.values))} ${countOf(target.values) === 1 ? 'value' : 'values'}`}
          </p>

          <div className="flex flex-wrap items-center gap-3">
            <Button
              ref={reviewButtonRef}
              type="submit"
              size="lg"
              disabled={!connected}
              aria-describedby={connected ? undefined : `${uid}-needs-connection`}
            >
              <PencilLine aria-hidden="true" />
              Review write…
            </Button>
          </div>
          {!connected && (
            <p id={`${uid}-needs-connection`} className="text-sm text-muted-foreground">
              {c.state === 'connecting'
                ? 'Writing is possible once the connection is open.'
                : 'Writing needs an open connection. Use Reconnect at the top of the page.'}
            </p>
          )}
        </form>
      )}

      <p role="status" className="sr-only">
        {announcement}
      </p>

      {attempt !== null && (
        <WriteOutcomeView
          attempt={attempt}
          connectionId={c.id}
          readBack={readBackState?.attemptId === attempt.id ? readBackState : null}
          canSend={connected && enabled}
          canRead={connected}
          onAction={(action) => {
            runAction(attempt, action)
          }}
        />
      )}

      {review !== null && (
        <WriteReview
          connection={c}
          request={review.request}
          repeatOf={review.repeatOf}
          known={known}
          sending={write.isPending}
          returnFocus={reviewButtonRef}
          onCancel={() => {
            if (!sending.current) {
              setReview(null)
              setAnnouncement('Write cancelled. Nothing was sent.')
            }
          }}
          onWrite={send}
        />
      )}
    </section>
  )
}

function targetOf(req: WriteRequest): WriteTarget {
  return { functionCode: req.functionCode, address: req.address, values: req.values }
}
