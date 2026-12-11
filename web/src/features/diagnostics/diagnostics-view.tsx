// The Diagnostics view of a connection (workflows §6, wireframe W6): device
// identification, the operation history with protocol tracing, and the
// frame inspector for one entry. It is a separate view, so that everyday
// reading and writing show no raw protocol detail. Apart from device
// identification, which sends one read on request, nothing here sends
// anything to the device.
import { CircleAlert, Loader2, Trash2 } from 'lucide-react'
import { useId, useState } from 'react'
import { ApiError, BackendUnreachableError } from '@/api/client'
import type { Connection } from '@/api/connections'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { DeviceIdentificationPanel } from '@/features/diagnostics/device-identification'
import { FrameInspector } from '@/features/diagnostics/frame-inspector'
import { HistoryTable } from '@/features/diagnostics/history-table'
import { useClearHistory, useHistory, useSetTrace } from '@/features/diagnostics/queries'
import { diagnosticsPath, navigate } from '@/lib/router'

interface DiagnosticsViewProps {
  connection: Connection
  /** The history entry in the frame inspector, as the URL names it. */
  entry: number | null
  /** Receives the connection after tracing was switched; the switch counts as done when it resolves. */
  onConnectionChanged: (c: Connection) => Promise<void>
  /** Called after a device identification, so that the connection's state is refreshed. */
  onSettled: () => void
}

function describeRequestError(err: Error): string {
  if (err instanceof BackendUnreachableError) {
    return 'Modbusly did not answer. Check that it is still running, then try again.'
  }
  if (err instanceof ApiError && err.code === 'connection_not_found') {
    return 'This connection no longer exists in this session.'
  }
  return err.message
}

export function DiagnosticsView({ connection: c, entry, onConnectionChanged, onSettled }: DiagnosticsViewProps) {
  const uid = useId()
  const history = useHistory(c.id)
  const trace = useSetTrace(c.id, onConnectionChanged)
  const clear = useClearHistory(c.id)
  const [announcement, setAnnouncement] = useState('')
  // The tracing state asked for while its change runs. Set in the event
  // handler, so that the box keeps the user's choice at once instead of
  // flipping back until the backend has answered.
  const [requestedTrace, setRequestedTrace] = useState<boolean | null>(null)
  const h = history.data
  const requestError = trace.error ?? clear.error

  return (
    <section aria-labelledby="diagnostics-title" className="space-y-6">
      <div className="space-y-1">
        <h2 id="diagnostics-title" tabIndex={-1} data-autofocus={entry === null ? '' : undefined} className="text-xl font-semibold">
          Diagnostics
        </h2>
        <p className="text-muted-foreground">
          Protocol detail for troubleshooting this connection. Only <span className="font-medium">Read identification</span>{' '}
          sends a request; the history shows what was sent, and nothing here writes to the device.
        </p>
      </div>

      <DeviceIdentificationPanel connection={c} onSettled={onSettled} />

      <section aria-labelledby="history-title" className="space-y-4">
        <div className="space-y-1">
          <h3 id="history-title" className="text-lg font-semibold">
            Operation history
          </h3>
          <p className="text-sm text-muted-foreground">
            Reads, writes, device identification and connection events of this connection
            {h === undefined ? '' : `, the latest ${String(h.size)}`}. Kept in memory until the connection is closed.
          </p>
        </div>

        <div className="flex flex-wrap items-start justify-between gap-4">
          <div className="space-y-1">
            <div className="flex items-center gap-2">
              <input
                id={`${uid}-trace`}
                type="checkbox"
                className="size-4 accent-primary"
                checked={requestedTrace ?? c.trace}
                disabled={trace.isPending}
                aria-describedby={`${uid}-trace-help`}
                onChange={(event) => {
                  const on = event.target.checked
                  setRequestedTrace(on)
                  trace.mutate(on, {
                    onSuccess: () => {
                      setAnnouncement(on ? 'Recording frames.' : 'Frames are no longer recorded.')
                    },
                    // The connection now carries the outcome; on an error, the
                    // box shows the state that still holds.
                    onSettled: () => {
                      setRequestedTrace(null)
                    },
                  })
                }}
              />
              <label htmlFor={`${uid}-trace`} className="text-sm font-medium">
                Record frames (protocol tracing)
              </label>
            </div>
            <p id={`${uid}-trace-help`} className="max-w-prose text-sm text-muted-foreground">
              Keeps the bytes of each request and response, including the values written, so that the frame inspector
              can show them. Off by default; frames recorded so far stay until the history is cleared.
            </p>
          </div>
          <Button
            variant="outline"
            disabled={clear.isPending || h === undefined || h.entries.length === 0}
            onClick={() => {
              clear.mutate(undefined, {
                onSuccess: () => {
                  setAnnouncement('History cleared.')
                  if (entry !== null) {
                    navigate(diagnosticsPath(c.id), { replace: true })
                  }
                },
              })
            }}
          >
            <Trash2 aria-hidden="true" />
            Clear history
          </Button>
        </div>
        <p role="status" className="sr-only">
          {announcement}
        </p>

        {requestError !== null && (
          <Alert variant="destructive" role="alert">
            <CircleAlert aria-hidden="true" />
            <AlertTitle>{trace.error !== null ? 'Switching protocol tracing failed.' : 'Clearing the history failed.'}</AlertTitle>
            <AlertDescription>
              <p>{describeRequestError(requestError)}</p>
            </AlertDescription>
          </Alert>
        )}

        {history.isPending && (
          <p role="status" className="flex items-center gap-2 text-muted-foreground">
            <Loader2 aria-hidden="true" className="size-4 animate-spin" />
            Loading the history…
          </p>
        )}
        {history.isError && h === undefined && (
          <Alert variant="destructive">
            <CircleAlert aria-hidden="true" />
            <AlertTitle>The history could not be loaded.</AlertTitle>
            <AlertDescription>
              <p>{describeRequestError(history.error)}</p>
            </AlertDescription>
          </Alert>
        )}
        {h !== undefined && (
          <>
            {h.dropped > 0 && (
              <p className="text-sm text-muted-foreground">
                {h.dropped} older {h.dropped === 1 ? 'entry was' : 'entries were'} dropped to keep the history at{' '}
                {h.size} entries.
              </p>
            )}
            {h.entries.length === 0 ? (
              <p className="text-sm text-muted-foreground">No operations yet. Read or write on the Data view, or read the identification above.</p>
            ) : (
              <HistoryTable connectionId={c.id} entries={h.entries} selected={entry} />
            )}
          </>
        )}
      </section>

      {entry !== null && <FrameInspector key={entry} connectionId={c.id} entry={entry} />}
    </section>
  )
}
