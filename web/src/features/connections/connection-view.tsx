import { CircleAlert, Loader2, Lock, LockOpen, RefreshCw, Save, Settings2, TriangleAlert, Unplug } from 'lucide-react'
import { useRef, useState, type ReactNode } from 'react'
import { ApiError, BackendUnreachableError } from '@/api/client'
import type { Connection, NewConnection } from '@/api/connections'
import { Link } from '@/components/link'
import { ModalDialog } from '@/components/modal-dialog'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { explainConnectFailure, explainLoss, formatAddress } from '@/features/connections/connection-errors'
import { ConnectionStatus, WriteModeStatus } from '@/features/connections/connection-status'
import { EditSettingsDialog, type SettingsUpdate } from '@/features/connections/edit-settings-dialog'
import { SaveDeviceDialog } from '@/features/connections/save-device-dialog'
import { useDeleteConnection, useReconnect, useSetWriteMode } from '@/features/connections/queries'
import { connectionPath, diagnosticsPath, type ConnectionViewName } from '@/lib/router'
import { cn } from '@/lib/utils'

interface ConnectionViewProps {
  id: string
  /** The session's connections; undefined while the first list loads. */
  connections: Connection[] | undefined
  /** Which view of the workspace the URL names. */
  view: ConnectionViewName
  /** Called after the connection was closed and removed. */
  onClosed: (settings: NewConnection) => void
  /** The data area of the workspace (reading and writing). */
  renderData: (connection: Connection) => ReactNode
  /** The diagnostics view of the workspace. */
  renderDiagnostics: (connection: Connection) => ReactNode
  /** The name of the saved device the connection refers to, if it is known. */
  deviceNameOf: (connection: Connection) => string | null
  /** Saves new settings of the connection to its device. */
  onSaveToDevice: (connection: Connection, settings: SettingsUpdate) => Promise<void>
  /** Saves a connection without a device, with its saved reads, as a device named name. */
  onSaveAsDevice: (connection: Connection, name: string) => Promise<void>
  /** Absolute path of the device file, shown when saving as a device; undefined while not known. */
  deviceFile: string | undefined
}

/**
 * The workspace of one connection: header with state and the views Data
 * (reading, writing and the connection's settings) and Diagnostics, which
 * keeps advanced protocol detail apart from everyday work.
 */
export function ConnectionView({ id, connections, view, onClosed, renderData, renderDiagnostics, deviceNameOf, onSaveToDevice, onSaveAsDevice, deviceFile }: ConnectionViewProps) {
  if (connections === undefined) {
    return (
      <p role="status" className="flex items-center gap-2 text-muted-foreground">
        <Loader2 aria-hidden="true" className="size-4 animate-spin" />
        Loading connection…
      </p>
    )
  }
  const connection = connections.find((c) => c.id === id)
  if (connection === undefined) {
    return (
      <section aria-labelledby="view-title" className="space-y-4">
        <h1 id="view-title" tabIndex={-1} className="text-2xl font-semibold">
          Connection not found
        </h1>
        <p>
          This connection is not open in this session. It may have been disconnected in another tab, or Modbusly was
          restarted.
        </p>
        <Button asChild>
          <Link href="/connections/new">New connection</Link>
        </Button>
      </section>
    )
  }
  // Keyed by ID, so that a switch to another connection starts with fresh
  // action state.
  return (
    <ConnectionWorkspace
      key={connection.id}
      connection={connection}
      view={view}
      onClosed={onClosed}
      renderData={renderData}
      renderDiagnostics={renderDiagnostics}
      deviceName={deviceNameOf(connection)}
      onSaveToDevice={(s) => onSaveToDevice(connection, s)}
      onSaveAsDevice={onSaveAsDevice}
      deviceFile={deviceFile}
    />
  )
}

function settingsOf(c: Connection): NewConnection {
  return {
    ...(c.name === null ? {} : { name: c.name }),
    ...(c.deviceId === null ? {} : { deviceId: c.deviceId }),
    host: c.host,
    port: c.port,
    unitId: c.unitId,
    connectTimeoutMs: c.connectTimeoutMs,
    responseTimeoutMs: c.responseTimeoutMs,
  }
}

function describeRequestError(err: unknown): string {
  if (err instanceof BackendUnreachableError) {
    return 'Modbusly did not answer. Check that it is still running, then try again.'
  }
  if (err instanceof ApiError && err.code === 'connection_not_found') {
    return 'This connection no longer exists in this session.'
  }
  return err instanceof Error ? err.message : String(err)
}

interface WorkspaceProps {
  connection: Connection
  view: ConnectionViewName
  onClosed: (s: NewConnection) => void
  renderData: (connection: Connection) => ReactNode
  renderDiagnostics: (connection: Connection) => ReactNode
  deviceName: string | null
  onSaveToDevice: (settings: SettingsUpdate) => Promise<void>
  onSaveAsDevice: (connection: Connection, name: string) => Promise<void>
  deviceFile: string | undefined
}

function ConnectionWorkspace({ connection: c, view, onClosed, renderData, renderDiagnostics, deviceName, onSaveToDevice, onSaveAsDevice, deviceFile }: WorkspaceProps) {
  const reconnect = useReconnect()
  const remove = useDeleteConnection()
  const writeMode = useSetWriteMode()
  const [announcement, setAnnouncement] = useState('')
  const [confirmingWrites, setConfirmingWrites] = useState(false)
  const [editing, setEditing] = useState(false)
  // Save… is open; 'disconnect' if the user chose it on the way to disconnecting.
  const [savingAs, setSavingAs] = useState<'save' | 'disconnect' | null>(null)
  const [confirmingDisconnect, setConfirmingDisconnect] = useState(false)
  const keepRef = useRef<HTMLButtonElement>(null)
  // Saved reads that exist only with this connection, in Modbusly's memory.
  const unsavedReads = deviceName === null ? c.reads.length : 0
  const cancelRef = useRef<HTMLButtonElement>(null)
  const address = formatAddress(c)
  const busy = reconnect.isPending || remove.isPending
  const requestError = reconnect.error ?? remove.error ?? writeMode.error

  function doReconnect() {
    setAnnouncement(`Reconnecting to ${address}…`)
    reconnect.mutate(c.id, {
      onSuccess: (updated) => {
        setAnnouncement(
          updated.state === 'connected' ? `Connected to ${address}.` : `Could not connect to ${address}.`,
        )
      },
      onError: () => {
        setAnnouncement('')
      },
    })
  }

  /** Disconnects; with saved reads kept only here, it asks first, so that they are not lost silently. */
  function requestRemove() {
    if (unsavedReads > 0) {
      setConfirmingDisconnect(true)
      return
    }
    doRemove()
  }

  function doRemove() {
    setConfirmingDisconnect(false)
    const settings = settingsOf(c)
    remove.mutate(c.id, {
      onSuccess: () => {
        onClosed(settings)
      },
    })
  }

  // Enabling writes sends nothing to the device; it allows writes, each of
  // which is still reviewed (workflows §3, "Preconditions").
  function changeWriteMode(mode: Connection['writeMode']) {
    setConfirmingWrites(false)
    writeMode.mutate(
      { id: c.id, mode },
      {
        onSuccess: (updated) => {
          setAnnouncement(
            updated.writeMode === 'enabled'
              ? `Writes enabled for ${address}.`
              : `Writes turned off. ${address} is read-only.`,
          )
        },
      },
    )
  }

  const closeLabel = c.state === 'connected' || c.state === 'connecting' ? 'Disconnect' : 'Remove'
  let errorTitle = `${closeLabel} failed.`
  if (reconnect.error !== null) {
    errorTitle = 'Reconnecting failed.'
  } else if (writeMode.error !== null && remove.error === null) {
    errorTitle = 'Changing the write mode failed.'
  }

  return (
    <section aria-labelledby="view-title" className="space-y-6">
      <header className="space-y-3 border-b pb-4">
        <div className="space-y-1">
          <h1
            id="view-title"
            tabIndex={-1}
            className={cn('text-2xl font-semibold break-all', c.name === null && 'font-mono tabular-nums')}
          >
            {c.name ?? address}
          </h1>
          <p className="text-muted-foreground">
            {c.name !== null ? (
              <>
                <span className="font-mono">{address}</span>, unit identifier {c.unitId}
              </>
            ) : (
              `Unit identifier ${String(c.unitId)}`
            )}
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-x-5 gap-y-2">
          {reconnect.isPending ? (
            <ConnectionStatus connection={{ state: 'connecting', responding: false }} />
          ) : (
            <ConnectionStatus connection={c} />
          )}
          <WriteModeStatus mode={c.writeMode} />
        </div>
        <div className="flex flex-wrap gap-2">
          {(c.state === 'lost' || c.state === 'disconnected') && (
            <Button onClick={doReconnect} disabled={busy}>
              <RefreshCw aria-hidden="true" className={reconnect.isPending ? 'animate-spin' : undefined} />
              {reconnect.isPending ? 'Reconnecting…' : 'Reconnect'}
            </Button>
          )}
          {deviceName === null && (
            <Button
              variant="outline"
              disabled={busy}
              onClick={() => {
                setSavingAs('save')
              }}
            >
              <Save aria-hidden="true" />
              Save…
            </Button>
          )}
          <Button variant="outline" onClick={requestRemove} disabled={busy}>
            <Unplug aria-hidden="true" />
            {closeLabel}
          </Button>
          <Button
            variant="outline"
            disabled={busy}
            onClick={() => {
              setEditing(true)
            }}
          >
            <Settings2 aria-hidden="true" />
            Edit settings…
          </Button>
          {/* One button whose label follows the mode, so that focus stays on
              it when the mode changes. Not disabled while the change runs:
              the dialog returns focus to it, and a disabled button cannot
              take focus; repeated presses are ignored instead. */}
          <Button
            variant="outline"
            onClick={() => {
              if (writeMode.isPending) {
                return
              }
              if (c.writeMode === 'readOnly') {
                writeMode.reset()
                setConfirmingWrites(true)
              } else {
                changeWriteMode('readOnly')
              }
            }}
          >
            {c.writeMode === 'readOnly' ? <LockOpen aria-hidden="true" /> : <Lock aria-hidden="true" />}
            {c.writeMode === 'readOnly' ? 'Enable writes…' : 'Turn off writes'}
          </Button>
        </div>
        <p role="status" className="sr-only">
          {announcement}
        </p>
        <nav aria-label="Connection views" className="-mb-4 flex gap-1 pt-2">
          <ViewLink href={connectionPath(c.id)} current={view === 'data'}>
            Data
          </ViewLink>
          <ViewLink href={diagnosticsPath(c.id)} current={view === 'diagnostics'}>
            Diagnostics
          </ViewLink>
        </nav>
      </header>

      {requestError !== null && (
        <Alert variant="destructive" role="alert">
          <CircleAlert aria-hidden="true" />
          <AlertTitle>{errorTitle}</AlertTitle>
          <AlertDescription>{describeRequestError(requestError)}</AlertDescription>
        </Alert>
      )}

      {!reconnect.isPending && <StateNotice connection={c} />}

      {savingAs !== null && (
        <SaveDeviceDialog
          initialName={c.name ?? address}
          description={
            <>
              Saves the settings of <span className="font-mono">{address}</span>, unit identifier {c.unitId}
              {c.reads.length === 0 ? '' : c.reads.length === 1 ? ' and its saved read' : ` and its ${String(c.reads.length)} saved reads`} as a
              device. Reads you save later go into the device at once. A device never enables writes.
            </>
          }
          nameHelp="Shown on the start page and under Devices; also the name of this connection."
          file={deviceFile}
          onSave={(name) => onSaveAsDevice(c, name)}
          onSaved={(name) => {
            const then = savingAs
            setSavingAs(null)
            setAnnouncement(`Saved as the device ${name}.`)
            if (then === 'disconnect') {
              doRemove()
            }
          }}
          onCancel={() => {
            setSavingAs(null)
          }}
        />
      )}

      {confirmingDisconnect && (
        <ModalDialog
          title={`${closeLabel} without saving?`}
          descriptionId="unsaved-reads-description"
          initialFocus={keepRef}
          dismissible
          onDismiss={() => {
            setConfirmingDisconnect(false)
          }}
        >
          <p id="unsaved-reads-description">
            {unsavedReads === 1
              ? 'This connection has 1 saved read that is not saved in a device.'
              : `This connection has ${String(unsavedReads)} saved reads that are not saved in a device.`}{' '}
            {closeLabel === 'Disconnect' ? 'Disconnecting' : 'Removing the connection'} discards {unsavedReads === 1 ? 'it' : 'them'}.
          </p>
          <div className="mt-5 flex flex-wrap justify-end gap-2">
            <Button
              ref={keepRef}
              variant="outline"
              onClick={() => {
                setConfirmingDisconnect(false)
              }}
            >
              Cancel
            </Button>
            <Button
              variant="outline"
              onClick={() => {
                setConfirmingDisconnect(false)
                setSavingAs('disconnect')
              }}
            >
              <Save aria-hidden="true" />
              Save…
            </Button>
            <Button variant="destructive" onClick={doRemove}>
              <Unplug aria-hidden="true" />
              {closeLabel} without saving
            </Button>
          </div>
        </ModalDialog>
      )}

      {editing && (
        <EditSettingsDialog
          connection={c}
          deviceName={deviceName}
          onSaveToDevice={onSaveToDevice}
          onApplied={(_, message) => {
            setEditing(false)
            setAnnouncement(message)
          }}
          onCancel={() => {
            setEditing(false)
          }}
        />
      )}

      {confirmingWrites && (
        <ModalDialog
          title="Enable writes?"
          descriptionId="enable-writes-description"
          initialFocus={cancelRef}
          dismissible
          onDismiss={() => {
            setConfirmingWrites(false)
          }}
        >
          <div id="enable-writes-description" className="space-y-3">
            <p className="flex gap-2 font-medium">
              <TriangleAlert aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-warning" />
              Writes change the device&rsquo;s behaviour.
            </p>
            <p>
              Writes become possible for <span className="font-mono">{address}</span>, unit identifier {c.unitId}.
              Enabling them sends nothing. Modbusly shows each write for review before sending it, sends it once, and
              tells you if the result is unknown.
            </p>
          </div>
          <div className="mt-5 flex flex-wrap justify-end gap-2">
            <Button
              ref={cancelRef}
              variant="outline"
              onClick={() => {
                setConfirmingWrites(false)
              }}
            >
              Cancel
            </Button>
            <Button
              onClick={() => {
                changeWriteMode('enabled')
              }}
            >
              <LockOpen aria-hidden="true" />
              Enable writes
            </Button>
          </div>
        </ModalDialog>
      )}

      {/* The data area stays mounted while diagnostics are shown, so that
          the read form and values survive a look at the diagnostics. */}
      <div hidden={view !== 'data'} className="space-y-6">
      {renderData(reconnect.isPending ? { ...c, state: 'connecting' } : c)}

      <section aria-labelledby="settings-title" className="space-y-3">
        <h2 id="settings-title" className="text-lg font-semibold">
          Connection settings
        </h2>
        <dl className="grid grid-cols-1 gap-x-6 gap-y-2 rounded-lg border bg-card p-4 sm:grid-cols-[max-content_1fr]">
          {c.name !== null && <Setting term="Name">{c.name}</Setting>}
          <Setting term="Host" mono>{c.host}</Setting>
          <Setting term="Port" mono>{c.port}</Setting>
          <Setting term="Unit identifier" mono>{c.unitId}</Setting>
          <Setting term="Connect timeout">{seconds(c.connectTimeoutMs)}</Setting>
          <Setting term="Response timeout">{seconds(c.responseTimeoutMs)}</Setting>
          <Setting term="Write mode">{c.writeMode === 'enabled' ? 'Writes enabled' : 'Read-only'}</Setting>
          <Setting term="Opened">{new Date(c.createdAt).toLocaleString()}</Setting>
          <Setting term="Late or unmatched responses">{c.discardedResponses}</Setting>
        </dl>
      </section>
      </div>

      {view === 'diagnostics' && renderDiagnostics(reconnect.isPending ? { ...c, state: 'connecting' } : c)}
    </section>
  )
}

/** One view of the workspace in its navigation; the current one is marked for assistive technology too. */
function ViewLink({ href, current, children }: { href: string; current: boolean; children: ReactNode }) {
  return (
    <Link
      href={href}
      aria-current={current ? 'page' : undefined}
      className={cn(
        'rounded-t-md border-b-2 px-3 py-2 text-sm font-medium',
        current ? 'border-primary text-foreground' : 'border-transparent text-muted-foreground hover:text-foreground',
      )}
    >
      {children}
    </Link>
  )
}

/** Explains a lost or failed connection and how to recover (workflows §1, §5). */
function StateNotice({ connection: c }: { connection: Connection }) {
  if (c.state === 'lost') {
    const e = explainLoss(c.lastError)
    // Assertive: connection loss is announced as it happens (design system, Dynamic content).
    return (
      <Alert variant="destructive" role="alert">
        <Unplug aria-hidden="true" />
        <AlertTitle>Connection lost: {e.title}</AlertTitle>
        <AlertDescription className="space-y-2">
          <p>
            <span className="font-medium text-foreground">Likely cause: </span>
            {e.cause} Use <span className="font-medium text-foreground">Reconnect</span> to connect again.
          </p>
          <ErrorDetails detail={c.lastError} />
        </AlertDescription>
      </Alert>
    )
  }
  if (c.state === 'disconnected' && c.lastError !== null) {
    const e = explainConnectFailure(c.lastError, c)
    return (
      <Alert variant="destructive">
        <CircleAlert aria-hidden="true" />
        <AlertTitle>{e.title}</AlertTitle>
        <AlertDescription className="space-y-2">
          <p>
            <span className="font-medium text-foreground">Likely cause: </span>
            {e.cause} Use <span className="font-medium text-foreground">Reconnect</span> to try again.
          </p>
          <ErrorDetails detail={c.lastError} />
        </AlertDescription>
      </Alert>
    )
  }
  if (c.state === 'connected' && !c.responding) {
    return (
      <p className="text-sm text-muted-foreground">
        The TCP connection is open. Modbus has no handshake, so whether the device answers shows only with the first
        request.
      </p>
    )
  }
  return null
}

function ErrorDetails({ detail }: { detail: string | null }) {
  if (detail === null) {
    return null
  }
  return (
    <details className="text-sm">
      <summary className="w-fit cursor-pointer rounded-sm">Details</summary>
      <p className="mt-1 font-mono text-xs break-all">{detail}</p>
    </details>
  )
}

/** A setting; mono for an address or identifier the device is addressed by, the body face otherwise. */
function Setting({ term, mono = false, children }: { term: string; mono?: boolean; children: ReactNode }) {
  return (
    <>
      <dt className="text-sm text-muted-foreground">{term}</dt>
      <dd className={cn('text-sm break-words tabular-nums', mono && 'font-mono')}>{children}</dd>
    </>
  )
}

function seconds(ms: number): string {
  return `${String(ms / 1000)} s`
}
