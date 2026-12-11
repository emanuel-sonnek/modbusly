import { BookmarkPlus, CircleAlert, CircleCheck, CircleStop, Info, Loader2, Play } from 'lucide-react'
import { useRef, useState, type SubmitEvent } from 'react'
import { flushSync } from 'react-dom'
import { ApiError, BackendUnreachableError, isSessionMissing } from '@/api/client'
import type { Connection } from '@/api/connections'
import type { SavedRead } from '@/api/devices'
import type { ReadRequest, ReadResult } from '@/api/reads'
import { SelectField } from '@/components/select-field'
import { StartField } from '@/components/start-field'
import { TableChoice } from '@/components/table-choice'
import { TextField } from '@/components/text-field'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { useReadTable } from '@/features/reading/queries'
import { ReadDetails } from '@/features/reading/read-details'
import { explainReadError, type ReadExplanation } from '@/features/reading/read-errors'
import {
  changeReadAs,
  changeStart,
  defaultReadValues,
  resolvedStart,
  toReadRequest,
  validateRead,
  type ReadErrors,
  type ReadField,
  type ReadFormValues,
  type TableSwitch,
} from '@/features/reading/read-form'
import { ReadResultView } from '@/features/reading/read-result'
import { SaveReadDialog } from '@/features/reading/save-read-dialog'
import { SavedReadsList } from '@/features/reading/saved-reads-list'
import {
  defaultPollInterval,
  maxFailuresInARow,
  pollIntervals,
  usePoll,
  type CycleOutcome,
  type CycleVerdict,
  type PollInterval,
  type PollStop,
} from '@/features/reading/use-poll'
import { exceptionLabel } from '@/lib/exceptions'
import { dataTables, describeRange, formatFunctionCode, tableInfo, tableOf } from '@/lib/notation'
import { cn } from '@/lib/utils'
import { nextSequence, snapshotOf, type ValuesSnapshot } from '@/lib/values-snapshot'

/** Why the latest read produced no values. */
type Failure =
  | { attempt: number; kind: 'modbus'; result: Extract<ReadResult, { status: 'error' }>; explanation: ReadExplanation }
  | { attempt: number; kind: 'request'; title: string; detail: string }

interface ReadPanelProps {
  connection: Connection
  /** The values of the latest successful read of this connection, kept by the page. */
  shown: ValuesSnapshot | null
  /** Called with the values of each successful read. */
  onValuesRead: (snapshot: ValuesSnapshot) => void
  /** Called after every read, so that the connection's state (Responding, lost) is refreshed. */
  onSettled: () => void
  /**
   * The saved reads shown: those of the connection's device, or, without a
   * device, the connection's own (deviceName null).
   */
  savedReads: { reads: readonly SavedRead[]; deviceName: string | null }
  /** Keeps a read: in the device, or with the connection. */
  onSaveRead: (read: SavedRead) => Promise<void>
  /** Removes a saved read from where it is kept. */
  onRemoveRead: (read: SavedRead) => Promise<void>
}

function intervalLabel(ms: number): string {
  return `${String(ms / 1000)} s`
}

const intervalOptions = pollIntervals.map((ms) => ({ value: String(ms), label: intervalLabel(ms) }))

const stopMessages: Record<Exclude<PollStop, 'user'>, string> = {
  connection: 'Polling stopped: the connection is not open.',
  exception: 'Polling stopped: the device answered with an exception, and would answer the same again.',
  failures: `Polling stopped after ${String(maxFailuresInARow)} failed reads in a row.`,
  request: 'Polling stopped: the read could not be sent.',
}

/**
 * Reading workflow (docs/ux/workflows.md §2, wireframe W3): choose a data
 * table, a start and a quantity, read once per explicit action or poll at
 * an interval the user starts and stops, and see the values with their
 * address, number and freshness. Nothing is read on its own: no re-read on
 * focus or navigation, and polling only after Start polling.
 */
export function ReadPanel({ connection: c, shown, onValuesRead, onSettled, savedReads, onSaveRead, onRemoveRead }: ReadPanelProps) {
  const read = useReadTable(c.id)
  const poll = usePoll(c.id, handleCycle)
  const [pollInterval, setPollInterval] = useState<PollInterval>(defaultPollInterval)
  const [values, setValues] = useState<ReadFormValues>(defaultReadValues)
  const [switched, setSwitched] = useState<TableSwitch | null>(null)
  const [submitted, setSubmitted] = useState(false)
  const [serverErrors, setServerErrors] = useState<ReadErrors>({})
  const [failure, setFailure] = useState<Failure | null>(null)
  const [announcement, setAnnouncement] = useState('')
  // The range Save read… saves, while its dialog is open.
  const [saving, setSaving] = useState<Omit<SavedRead, 'label'> | null>(null)
  const [savedNotice, setSavedNotice] = useState<string | null>(null)
  const [removing, setRemoving] = useState(false)
  const startRef = useRef<HTMLInputElement>(null)
  const quantityRef = useRef<HTMLInputElement>(null)
  const tablesRef = useRef<HTMLDivElement>(null)

  const connected = c.state === 'connected'
  const polling = poll.state.run !== null
  // A poll ends as soon as the page learns that the connection is not
  // open, not only at its next cycle (workflows §2: polling pauses on loss).
  if (polling && !connected) {
    poll.stop('connection')
    setAnnouncement(stopMessages.connection)
  }

  const clientErrors = validateRead(values)
  function errorOf(field: ReadField): string | undefined {
    return serverErrors[field] ?? (submitted ? clientErrors[field] : undefined)
  }
  const valid = Object.keys(clientErrors).length === 0
  const request = valid ? toReadRequest(values) : null
  const info = tableInfo[values.table]

  function update(next: ReadFormValues, nextSwitched: TableSwitch | null) {
    setValues(next)
    setSwitched(nextSwitched)
    setServerErrors({})
    setSavedNotice(null)
  }

  function focus(field: ReadField) {
    const input = (field === 'start' ? startRef : quantityRef).current
    input?.focus()
    input?.select()
  }

  function handleSubmit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault()
    submit(values)
  }

  /** Checks the form's input; returns its request, or null after moving focus to the first invalid field. */
  function validRequest(next: ReadFormValues): ReadRequest | null {
    const errors = validateRead(next)
    const firstInvalid = (['start', 'quantity'] as const).find((f) => errors[f] !== undefined)
    if (firstInvalid !== undefined) {
      // Two fields: focus moves to the first invalid one, whose error is
      // linked with aria-describedby and therefore read out.
      flushSync(() => {
        setSubmitted(true)
      })
      focus(firstInvalid)
      return null
    }
    return toReadRequest(next)
  }

  /** Checks the form and the connection; returns the request to send, or null. */
  function checked(next: ReadFormValues): ReadRequest | null {
    if (validRequest(next) === null) {
      return null
    }
    if (!connected) {
      setAnnouncement('Reading needs an open connection. Nothing was sent.')
      return null
    }
    return toReadRequest(next)
  }

  function submit(next: ReadFormValues) {
    if (read.isPending || polling) {
      return
    }
    const req = checked(next)
    if (req !== null) {
      send(req, resolvedStart(next)?.via === 'address')
    }
  }

  /** Fills the form with a saved read and reads it once. */
  function readSaved(r: SavedRead) {
    const next: ReadFormValues = { table: r.table, start: String(r.address), quantity: String(r.quantity), readAs: 'address' }
    update(next, null)
    submit(next)
  }

  /** Removes a saved read; a failure is announced and shown below the form. */
  async function removeSaved(r: SavedRead) {
    if (removing) {
      return
    }
    setRemoving(true)
    try {
      await onRemoveRead(r)
      setSavedNotice(null)
      setAnnouncement(`Removed the saved read ${r.label}.`)
    } catch (err) {
      const message = `The saved read ${r.label} could not be removed: ${err instanceof Error ? err.message : String(err)}`
      setSavedNotice(message)
      setAnnouncement(message)
    } finally {
      setRemoving(false)
    }
  }

  /** Opens Save read… for the form's range; an invalid input is shown first. */
  function openSave() {
    const req = validRequest(values)
    if (req !== null) {
      setSavedNotice(null)
      setSaving({ table: tableOf(req.functionCode), address: req.address, quantity: req.quantity })
    }
  }

  /** Reads the range shown again: a manual refresh, one request. */
  function readAgain() {
    if (shown === null || read.isPending || polling || !connected) {
      return
    }
    send(shown.result.request, false)
  }

  function send(req: ReadRequest, enteredAsAddress: boolean) {
    const attempt = nextSequence()
    const table = tableOf(req.functionCode)
    setAnnouncement(`Reading ${describeRange(table, req.address, req.quantity)}…`)
    setServerErrors({})
    read.mutate(req, {
      onSuccess: (result) => {
        if (result.status === 'ok') {
          onValuesRead(snapshotOf(attempt, result))
          setFailure(null)
          setAnnouncement(`Read ${String(req.quantity)} ${req.quantity === 1 ? tableInfo[table].singular : tableInfo[table].plural}.`)
          return
        }
        const explanation = explain(result, enteredAsAddress)
        setFailure({ attempt, kind: 'modbus', result, explanation })
        setAnnouncement(`Read failed. ${explanation.title}`)
      },
      onError: (err) => {
        handleRequestError(attempt, err)
      },
      onSettled,
    })
  }

  function explain(result: Extract<ReadResult, { status: 'error' }>, enteredAsAddress: boolean): ReadExplanation {
    const req = result.request
    return explainReadError(result.error, {
      address: req.address,
      enteredAsAddress,
      functionName: tableInfo[tableOf(req.functionCode)].functionName,
      unitId: c.unitId,
      responseTimeoutMs: c.responseTimeoutMs,
    })
  }

  function startPolling() {
    if (polling || read.isPending) {
      return
    }
    const req = checked(values)
    if (req === null) {
      return
    }
    setServerErrors({})
    poll.start(req, pollInterval)
    setAnnouncement(
      `Polling ${describeRange(tableOf(req.functionCode), req.address, req.quantity)} every ${intervalLabel(pollInterval)}. Updates are not announced.`,
    )
  }

  function stopPolling() {
    poll.stop()
    setAnnouncement('Polling stopped. The values below are the last ones read.')
  }

  /**
   * One poll cycle: its values replace those shown, without an
   * announcement (criterion A3); a failure is shown as for a single read,
   * and decides whether polling goes on.
   */
  function handleCycle(outcome: CycleOutcome): CycleVerdict {
    if (outcome.kind === 'error') {
      handleRequestError(outcome.attempt, outcome.error)
      onSettled()
      return 'request'
    }
    const { result, attempt } = outcome
    if (result.status === 'ok') {
      // The first answer may have made the device Responding.
      const refresh = !c.responding || failure !== null
      onValuesRead(snapshotOf(attempt, result))
      setFailure(null)
      if (refresh) {
        onSettled()
      }
      return 'ok'
    }
    const explanation = explain(result, false)
    setFailure({ attempt, kind: 'modbus', result, explanation })
    onSettled()
    switch (result.error.code) {
      case 'exception':
        setAnnouncement(`Read failed. ${explanation.title} ${stopMessages.exception}`)
        return 'exception'
      case 'not_connected':
      case 'connection_lost':
      case 'closed':
      case 'cancelled':
        setAnnouncement(`Read failed. ${explanation.title} ${stopMessages.connection}`)
        return 'connection'
      default:
        // Timeouts, protocol and transport errors: the next cycle may succeed.
        setAnnouncement(`Read failed. ${explanation.title}`)
        return 'failed'
    }
  }

  function handleRequestError(attempt: number, err: unknown) {
    if (err instanceof ApiError && err.code === 'invalid_field' && (err.field === 'address' || err.field === 'quantity')) {
      const field: ReadField = err.field === 'address' ? 'start' : 'quantity'
      flushSync(() => {
        setServerErrors({ [field]: `Modbusly refused this value: ${err.message}` })
        setAnnouncement('Nothing was sent.')
      })
      focus(field)
      return
    }
    let title = 'The read could not be sent.'
    let detail = err instanceof Error ? err.message : String(err)
    if (err instanceof BackendUnreachableError) {
      title = 'Modbusly did not answer.'
      detail = 'Check that Modbusly is still running, then read again.'
    } else if (err instanceof ApiError && err.code === 'connection_not_found') {
      title = 'This connection no longer exists in this session.'
      detail = 'It may have been disconnected in another tab.'
    } else if (isSessionMissing(err)) {
      title = 'This page has no session with Modbusly.'
      detail = 'Open the link Modbusly printed at startup.'
    } else if (err instanceof TypeError) {
      title = 'Modbusly sent an answer this page cannot interpret. No values are shown.'
    }
    setFailure({ attempt, kind: 'request', title, detail })
    setAnnouncement(`Read failed. ${title}`)
  }

  const stopMessage = poll.state.stopped !== null && poll.state.stopped !== 'user' && !polling ? stopMessages[poll.state.stopped] : null

  function runAction(explanation: ReadExplanation, address: number) {
    switch (explanation.action) {
      case 'readAgain':
        submit(values)
        return
      case 'tryPreviousAddress': {
        // Read as an address, also where the new text would be ambiguous.
        const next: ReadFormValues = { ...values, start: String(address - 1), readAs: 'address' }
        update(next, null)
        submit(next)
        return
      }
      case 'readFewer':
        focus('quantity')
        return
      case 'chooseTable':
        tablesRef.current?.querySelector<HTMLElement>('[data-state=checked]')?.focus()
        return
      case 'reconnect':
      case null:
        return
    }
  }

  const failureIsLatest = failure !== null && (shown === null || failure.attempt > shown.attempt)
  const pending = read.isPending

  return (
    <section aria-labelledby="read-title" className="space-y-5">
      <div className="space-y-1">
        <h2 id="read-title" className="text-lg font-semibold">
          Read values
        </h2>
        <p className="text-sm text-muted-foreground">
          Each press of <span className="font-medium text-foreground">Read</span> sends one request. To keep values
          current, start polling: it reads again at the interval you choose, one request at a time, until you stop it.
        </p>
      </div>

      <SavedReadsList
        reads={savedReads.reads}
        deviceName={savedReads.deviceName}
        readDisabled={pending || polling || !connected}
        readDisabledId={connected ? undefined : 'read-needs-connection'}
        removing={removing}
        onRead={readSaved}
        onRemove={(r) => {
          void removeSaved(r)
        }}
      />

      <form noValidate onSubmit={handleSubmit} className="space-y-5 rounded-lg border bg-card p-4">
        {/* The range is fixed while polling, so the values always match the form. */}
        <fieldset disabled={polling} className="min-w-0 space-y-5">
        <legend className="sr-only">What to read</legend>
        <TableChoice
          tables={dataTables}
          value={values.table}
          groupRef={tablesRef}
          onChange={(table) => {
            update({ ...values, table }, null)
          }}
        />
        {switched !== null && (
          <p className="flex gap-1.5 text-sm text-info">
            <Info aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
            Data table switched to {tableInfo[switched.to].label}: the legacy reference {switched.reference} starts with{' '}
            {tableInfo[switched.to].legacyDigit}.
          </p>
        )}

        <div className="grid gap-5 sm:grid-cols-2">
          <StartField
            start={values.start}
            readAs={values.readAs}
            table={values.table}
            error={errorOf('start')}
            inputRef={startRef}
            onChange={(start) => {
              const next = changeStart(values, start)
              update(next.values, next.switched)
            }}
            onReadAsChange={(readAs) => {
              const next = changeReadAs(values, readAs, switched)
              update(next.values, next.switched)
            }}
          />
          <TextField
            label="Quantity"
            value={values.quantity}
            error={errorOf('quantity')}
            inputRef={quantityRef}
            inputMode="numeric"
            help={`How many ${info.plural} to read: 1 to ${String(info.maxQuantity)} in one request.`}
            onChange={(quantity) => {
              update({ ...values, quantity }, switched)
            }}
          />
        </div>

        </fieldset>

        <p className="text-sm text-muted-foreground">
          {request === null
            ? 'Correct the start or quantity to see what will be read.'
            : `${formatFunctionCode(request.functionCode)} ${info.functionName}, ${describeRange(values.table, request.address, request.quantity)}, 1 request`}
        </p>

        <div className="flex flex-wrap items-end gap-3">
          <Button
            type="submit"
            size="lg"
            disabled={pending || polling || !connected}
            aria-describedby={connected ? undefined : 'read-needs-connection'}
          >
            {pending && <Loader2 aria-hidden="true" className="animate-spin" />}
            {pending ? 'Reading…' : 'Read'}
          </Button>
          <div className="w-28">
            <SelectField
              label="Poll every"
              value={String(pollInterval)}
              options={intervalOptions}
              disabled={polling}
              onValueChange={(v) => {
                setPollInterval(Number(v) as PollInterval)
              }}
            />
          </div>
          <Button type="button" size="lg" variant="outline" onClick={openSave}>
            <BookmarkPlus aria-hidden="true" />
            Save read…
          </Button>
          {polling ? (
            <Button type="button" size="lg" variant="outline" onClick={stopPolling}>
              <CircleStop aria-hidden="true" />
              Stop polling
            </Button>
          ) : (
            <Button type="button" size="lg" variant="outline" disabled={pending || !connected} onClick={startPolling}>
              <Play aria-hidden="true" />
              Start polling
            </Button>
          )}
          <p id="read-status" role="status" className={cn('text-sm', !pending && 'sr-only')}>
            {pending ? `${announcement} Waiting up to ${String(c.responseTimeoutMs / 1000)} s for the device.` : announcement}
          </p>
        </div>
        <p className="text-sm text-muted-foreground">
          Polling only reads. It pauses while this tab is hidden and stops when you leave this connection or close the
          tab, when the connection is lost, on an exception, or after {maxFailuresInARow} failed reads in a row.
        </p>
        {savedNotice !== null && (
          <p className="flex gap-1.5 text-sm font-medium">
            <CircleCheck aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-success" />
            {savedNotice}
          </p>
        )}
        {stopMessage !== null && (
          <p className="flex gap-1.5 text-sm font-medium">
            <Info aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-info" />
            {stopMessage}
          </p>
        )}
        {!connected && (
          <p id="read-needs-connection" className="text-sm text-muted-foreground">
            {c.state === 'connecting'
              ? 'Reading is possible once the connection is open.'
              : 'Reading needs an open connection. Use Reconnect at the top of the page.'}
          </p>
        )}
      </form>

      {failure !== null && failureIsLatest && (
        <FailureAlert
          failure={failure}
          connectionId={c.id}
          disabled={pending || polling || !connected}
          onAction={(explanation) => {
            if (failure.kind === 'modbus') {
              runAction(explanation, failure.result.request.address)
            }
          }}
        />
      )}

      {saving !== null && (
        <SaveReadDialog
          range={saving}
          deviceName={savedReads.deviceName}
          onSave={onSaveRead}
          onSaved={(label) => {
            setSaving(null)
            const message =
              savedReads.deviceName === null
                ? `Kept the read ${label} with this connection. Save the connection to keep it as a device.`
                : `Saved the read ${label} in the device ${savedReads.deviceName}.`
            setSavedNotice(message)
            setAnnouncement(message)
          }}
          onCancel={() => {
            setSaving(null)
          }}
        />
      )}

      <ReadResultView
        shown={shown}
        latestFailed={failureIsLatest}
        busy={pending}
        formRequest={request}
        connectionId={c.id}
        poll={poll.state.run === null ? null : { intervalMs: poll.state.run.intervalMs, paused: poll.state.paused, skipped: poll.state.skipped }}
        canReadAgain={connected && !pending && !polling}
        onReadAgain={readAgain}
      />
    </section>
  )
}

const actionLabels: Record<Exclude<ReadExplanation['action'], null | 'tryPreviousAddress'>, string> = {
  readAgain: 'Read again',
  readFewer: 'Read fewer',
  chooseTable: 'Choose another data table',
  reconnect: '',
}

/** What happened, the likely cause and one primary action (workflows §5); the Modbus detail on demand. */
function FailureAlert({
  failure,
  connectionId,
  disabled,
  onAction,
}: {
  failure: Failure
  connectionId: string
  disabled: boolean
  onAction: (explanation: ReadExplanation) => void
}) {
  if (failure.kind === 'request') {
    return (
      <Alert variant="destructive">
        <CircleAlert aria-hidden="true" />
        <AlertTitle>{failure.title}</AlertTitle>
        <AlertDescription>
          <p>{failure.detail}</p>
        </AlertDescription>
      </Alert>
    )
  }
  const { explanation: e, result } = failure
  const exception = exceptionLabel(result.error)
  const action = e.action
  let label: string | null = null
  if (action === 'tryPreviousAddress') {
    label = `Try address ${String(result.request.address - 1)}`
  } else if (action !== null && action !== 'reconnect') {
    label = actionLabels[action]
  }
  return (
    <Alert variant="destructive">
      <CircleAlert aria-hidden="true" />
      <AlertTitle>{e.title}</AlertTitle>
      <AlertDescription className="space-y-2">
        {exception !== null && <p className="font-medium text-foreground">{exception}</p>}
        <p>
          <span className="font-medium text-foreground">Likely cause: </span>
          {e.cause}
          {action === 'reconnect' && ' Use Reconnect at the top of the page.'}
        </p>
        {!result.error.sent && <p>Nothing was sent to the device.</p>}
        {label !== null && (
          <Button
            size="sm"
            // Actions that read need the connection; the others only move focus.
            disabled={disabled && (action === 'readAgain' || action === 'tryPreviousAddress')}
            onClick={() => {
              onAction(e)
            }}
          >
            {label}
          </Button>
        )}
        <ReadDetails result={result} connectionId={connectionId} />
      </AlertDescription>
    </Alert>
  )
}
