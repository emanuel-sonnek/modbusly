// Edit settings…: changes the settings of an open connection
// (docs/ux/workflows.md §4). Applying reconnects with the new settings and
// keeps the connection's history; a new host, port or unit identifier
// returns the write mode to read-only (ADR 0003). For a connection of a
// device, the new settings can be saved to the device as well.
import { CircleAlert, Loader2, RefreshCw } from 'lucide-react'
import { useId, useRef, useState, type RefObject, type SubmitEvent } from 'react'
import { ApiError, BackendUnreachableError } from '@/api/client'
import type { Connection, NewConnection } from '@/api/connections'
import { ModalDialog } from '@/components/modal-dialog'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { useUpdateSettings } from '@/features/connections/queries'
import { apiField, fieldOrder, formValuesOf, normalizeHost, toRequest, validate, type FieldErrors, type FieldName, type FormValues } from '@/lib/connection-settings'
import { cn } from '@/lib/utils'

const labels: Record<FieldName, string> = {
  name: 'Name',
  host: 'Host',
  port: 'Port',
  unitId: 'Unit identifier',
  connectTimeout: 'Connect timeout (seconds)',
  responseTimeout: 'Response timeout (seconds)',
}

export type SettingsUpdate = Omit<NewConnection, 'deviceId'>

interface EditSettingsDialogProps {
  connection: Connection
  /** The name of the connection's device, or null: then the settings cannot be saved to it. */
  deviceName: string | null
  /** Saves the new settings to the connection's device. */
  onSaveToDevice: (settings: SettingsUpdate) => Promise<void>
  /** The connection uses the new settings; message says what happened. */
  onApplied: (connection: Connection, message: string) => void
  onCancel: () => void
}

export function EditSettingsDialog({ connection: c, deviceName, onSaveToDevice, onApplied, onCancel }: EditSettingsDialogProps) {
  const update = useUpdateSettings()
  const [values, setValues] = useState<FormValues>(() => formValuesOf(c))
  const [alsoSave, setAlsoSave] = useState(false)
  const [submitted, setSubmitted] = useState(false)
  const [serverErrors, setServerErrors] = useState<FieldErrors>({})
  const [failure, setFailure] = useState<{ title: string; detail: string } | null>(null)
  // The connection changed but saving to the device failed: only Close remains.
  const [applied, setApplied] = useState<Connection | null>(null)
  const nameRef = useRef<HTMLInputElement>(null)
  const hostRef = useRef<HTMLInputElement>(null)
  const portRef = useRef<HTMLInputElement>(null)
  const unitIdRef = useRef<HTMLInputElement>(null)
  const connectTimeoutRef = useRef<HTMLInputElement>(null)
  const responseTimeoutRef = useRef<HTMLInputElement>(null)

  /** Moves focus to a field; used in event handlers only. */
  function focusField(name: FieldName) {
    const refs = { name: nameRef, host: hostRef, port: portRef, unitId: unitIdRef, connectTimeout: connectTimeoutRef, responseTimeout: responseTimeoutRef }
    refs[name].current?.focus()
  }
  const descriptionId = useId()
  const errors = { ...(submitted ? validate(values) : {}), ...serverErrors }
  const saving = update.isPending

  const endpointChanges =
    normalizeHost(values.host) !== c.host || values.port.trim() !== String(c.port) || values.unitId.trim() !== String(c.unitId)

  async function handleSubmit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault()
    if (saving || applied !== null) {
      return
    }
    const errs = validate(values)
    const first = fieldOrder.find((f) => errs[f] !== undefined)
    if (first !== undefined) {
      setSubmitted(true)
      focusField(first)
      return
    }
    const settings: SettingsUpdate = toRequest(values)
    setFailure(null)
    let updated: Connection
    try {
      updated = await update.mutateAsync({ id: c.id, settings })
    } catch (err) {
      showError(err)
      return
    }
    const outcome =
      updated.state === 'connected'
        ? 'Connected with the new settings.'
        : 'The new settings are in use, but the connection attempt failed; see the notice below the header.'
    const reset = c.writeMode === 'enabled' && updated.writeMode === 'readOnly' ? ' Writes were turned off: the connection is read-only.' : ''
    if (alsoSave && deviceName !== null) {
      try {
        await onSaveToDevice(settings)
      } catch (err) {
        setApplied(updated)
        setFailure({
          title: `The connection uses the new settings, but the device ${deviceName} could not be saved.`,
          detail: err instanceof Error ? err.message : String(err),
        })
        return
      }
      onApplied(updated, `${outcome}${reset} Saved them to the device ${deviceName}.`)
      return
    }
    onApplied(updated, `${outcome}${reset}`)
  }

  function showError(err: unknown) {
    if (err instanceof ApiError && err.code === 'invalid_field' && err.field !== undefined) {
      const name = apiField[err.field]
      if (name !== undefined) {
        setServerErrors({ [name]: `Modbusly refused this value: ${err.message}` })
        focusField(name)
        return
      }
    }
    if (err instanceof BackendUnreachableError) {
      setFailure({ title: 'Modbusly did not answer. Nothing was changed.', detail: 'Check that Modbusly is still running, then try again.' })
      return
    }
    if (err instanceof ApiError && err.code === 'connection_not_found') {
      setFailure({ title: 'This connection no longer exists in this session.', detail: 'It may have been disconnected in another tab.' })
      return
    }
    setFailure({ title: 'The settings could not be changed.', detail: err instanceof Error ? err.message : String(err) })
  }

  function change(name: FieldName, value: string) {
    setValues({ ...values, [name]: value })
    if (serverErrors[name] !== undefined) {
      setServerErrors((e) => Object.fromEntries(Object.entries(e).filter(([f]) => f !== name)))
    }
  }

  return (
    <ModalDialog
      role="dialog"
      title="Edit connection settings"
      descriptionId={descriptionId}
      initialFocus={hostRef}
      dismissible={!saving}
      onDismiss={applied === null ? onCancel : () => { onApplied(applied, 'The connection uses the new settings.') }}
    >
      <form
        noValidate
        onSubmit={(e) => {
          void handleSubmit(e)
        }}
        className="space-y-4"
      >
        <p id={descriptionId} className="text-sm text-muted-foreground">
          Apply closes the TCP connection and connects again with these settings; the connection keeps its history.
          Requests that are still waiting are not sent again.
        </p>
        {failure !== null && (
          <Alert variant="destructive">
            <CircleAlert aria-hidden="true" />
            <AlertTitle>{failure.title}</AlertTitle>
            <AlertDescription>
              <p className="break-words">{failure.detail}</p>
            </AlertDescription>
          </Alert>
        )}
        <DialogField name="name" label={labels.name} values={values} error={errors.name} inputRef={nameRef} onChange={change} help="Optional; shown instead of host:port." />
        <DialogField name="host" label={labels.host} values={values} error={errors.host} inputRef={hostRef} onChange={change} required help="IP address or host name of the device or gateway." />
        <div className="grid gap-4 sm:grid-cols-2">
          <DialogField name="port" label={labels.port} values={values} error={errors.port} inputRef={portRef} onChange={change} numeric help="1 to 65535; 502 is the registered Modbus TCP port." />
          <DialogField name="unitId" label={labels.unitId} values={values} error={errors.unitId} inputRef={unitIdRef} onChange={change} numeric help="0 to 255; 255 for a device connected directly." />
          <DialogField name="connectTimeout" label={labels.connectTimeout} values={values} error={errors.connectTimeout} inputRef={connectTimeoutRef} onChange={change} numeric help="0.1 to 60 seconds." />
          <DialogField name="responseTimeout" label={labels.responseTimeout} values={values} error={errors.responseTimeout} inputRef={responseTimeoutRef} onChange={change} numeric help="0.1 to 60 seconds." />
        </div>
        {c.writeMode === 'enabled' && (
          <p className={cn('text-sm', endpointChanges && 'font-medium')}>
            Writes are enabled. A new host, port or unit identifier turns them off: the connection is read-only again until
            you enable them for the new device.
          </p>
        )}
        {deviceName !== null && (
          <div className="flex items-start gap-2">
            <input
              id="also-save-to-device"
              type="checkbox"
              checked={alsoSave}
              disabled={applied !== null}
              onChange={(e) => {
                setAlsoSave(e.target.checked)
              }}
              className="mt-1 size-4"
            />
            <Label htmlFor="also-save-to-device" className="font-normal">
              Also save to device {deviceName} (host, port, unit identifier and timeouts; its name and saved reads stay)
            </Label>
          </div>
        )}
        <div className="flex flex-wrap justify-end gap-2">
          {applied === null ? (
            <>
              <Button type="button" variant="outline" onClick={onCancel} disabled={saving}>
                Cancel
              </Button>
              <Button type="submit" aria-disabled={saving}>
                {saving ? <Loader2 aria-hidden="true" className="animate-spin" /> : <RefreshCw aria-hidden="true" />}
                {saving ? 'Connecting…' : 'Apply'}
              </Button>
            </>
          ) : (
            <Button
              type="button"
              onClick={() => {
                onApplied(applied, 'The connection uses the new settings.')
              }}
            >
              Close
            </Button>
          )}
        </div>
      </form>
    </ModalDialog>
  )
}

function DialogField({
  name,
  label,
  values,
  error,
  help,
  inputRef,
  required = false,
  numeric = false,
  onChange,
}: {
  name: FieldName
  label: string
  values: FormValues
  error: string | undefined
  help: string
  inputRef: RefObject<HTMLInputElement | null>
  required?: boolean
  numeric?: boolean
  onChange: (name: FieldName, value: string) => void
}) {
  const uid = useId()
  const id = `${uid}-${name}`
  return (
    <div className="space-y-1.5">
      <Label htmlFor={id}>
        {label}
        {required && <span className="font-normal text-muted-foreground">(required)</span>}
      </Label>
      <Input
        ref={inputRef}
        id={id}
        value={values[name]}
        required={required}
        inputMode={numeric ? 'decimal' : undefined}
        autoComplete="off"
        aria-invalid={error !== undefined}
        aria-describedby={error !== undefined ? `${id}-error ${id}-help` : `${id}-help`}
        onChange={(e) => {
          onChange(name, e.target.value)
        }}
        className={cn(numeric && 'font-mono tabular-nums')}
      />
      {error !== undefined && (
        <p id={`${id}-error`} className="flex gap-1.5 text-sm font-medium text-destructive">
          <CircleAlert aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
          {error}
        </p>
      )}
      <p id={`${id}-help`} className="text-sm text-muted-foreground">
        {help}
      </p>
    </div>
  )
}
