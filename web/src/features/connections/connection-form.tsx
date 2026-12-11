import { useQueryClient } from '@tanstack/react-query'
import { BookmarkPlus, ChevronRight, CircleAlert, CircleCheck, Info, Loader2, Save, Trash2 } from 'lucide-react'
import {
  useEffect,
  useId,
  useRef,
  useState,
  type ComponentProps,
  type Dispatch,
  type ReactNode,
  type RefObject,
  type SetStateAction,
  type SubmitEvent,
} from 'react'
import { flushSync } from 'react-dom'
import { ApiError, BackendUnreachableError, isSessionMissing } from '@/api/client'
import type { Connection, NewConnection } from '@/api/connections'
import type { Device, DeviceDraft } from '@/api/devices'
import { Link } from '@/components/link'
import { ModalDialog } from '@/components/modal-dialog'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { explainConnectFailure, formatAddress, type Explanation } from '@/features/connections/connection-errors'
import { queryKeys, useCreateConnection, useDeleteConnection, useStoreConnection } from '@/features/connections/queries'
import { SaveDeviceDialog } from '@/features/connections/save-device-dialog'
import { readId, readLabels, SavedReadsFields } from '@/features/connections/saved-reads-fields'
import {
  apiField,
  fieldOrder,
  defaultValues,
  toRequest,
  validate,
  validateName,
  type FieldErrors,
  type FieldName,
  type FormValues,
} from '@/lib/connection-settings'
import {
  errorOrder,
  hasErrors,
  locateApiField,
  toDraft,
  validateDevice,
  type ReadErrors,
  type ReadField,
  type ReadRow,
} from '@/lib/device-form'
import { navigate } from '@/lib/router'
import { cn } from '@/lib/utils'

const labels: Record<FieldName, string> = {
  name: 'Name',
  host: 'Host',
  port: 'Port',
  unitId: 'Unit identifier',
  connectTimeout: 'Connect timeout (seconds)',
  responseTimeout: 'Response timeout (seconds)',
}

const advancedFields: readonly FieldName[] = ['connectTimeout', 'responseTimeout']

/** Fields the user has left; their errors show from then on. */
type Touched = Partial<Record<FieldName, true>>

/**
 * Returns a blur handler that marks a field as touched, so that its error
 * shows. A blur caused by pressing the mouse on a button is applied only
 * after that click: showing the error at once would push the buttons down
 * between press and release, and the click would miss them.
 */
function useTouchAfterClick(setTouched: Dispatch<SetStateAction<Touched>>) {
  const pointerDown = useRef(false)
  const pending = useRef<FieldName[]>([])

  useEffect(() => {
    function down() {
      pointerDown.current = true
    }
    function up() {
      pointerDown.current = false
      const names = pending.current
      pending.current = []
      if (names.length > 0) {
        // pointerup, mouseup and click run in one task; this runs after them.
        window.setTimeout(() => {
          setTouched((t) => ({ ...t, ...Object.fromEntries(names.map((n) => [n, true])) }))
        }, 0)
      }
    }
    document.addEventListener('pointerdown', down, true)
    document.addEventListener('pointerup', up, true)
    document.addEventListener('pointercancel', up, true)
    return () => {
      document.removeEventListener('pointerdown', down, true)
      document.removeEventListener('pointerup', up, true)
      document.removeEventListener('pointercancel', up, true)
    }
  }, [setTouched])

  return (name: FieldName) => {
    if (pointerDown.current) {
      pending.current.push(name)
    } else {
      setTouched((t) => ({ ...t, [name]: true }))
    }
  }
}

/** Why the last attempt or save did not succeed. */
type Failure =
  | { kind: 'connect'; explanation: Explanation; detail: string | null }
  | { kind: 'request'; title: string; detail: string }

/** Where the settings of a new form came from. A device's ID goes with the connection as a reference to it. */
export type FormSource = { kind: 'device'; id: string; name: string } | { kind: 'recent' } | null

/** What the form edits: unsaved settings, or a saved device. */
export type FormMode =
  | {
      kind: 'new'
      source: FormSource
      /** Absolute path of the device file, shown when saving the settings as a device; undefined while not known. */
      deviceFile: string | undefined
    }
  | {
      kind: 'device'
      device: Device
      reads: ReadRow[]
      onReadsChange: (reads: ReadRow[]) => void
      /** A notice to show when the form opens, such as after the device was created. */
      notice: string | null
      /** Where focus starts: on Connect when the user chose Connect… for the device. */
      focus: 'connect' | 'name' | 'notice'
    }

export interface DeviceActions {
  create: (draft: DeviceDraft) => Promise<Device>
  update: (id: string, draft: DeviceDraft) => Promise<Device>
  remove: (id: string) => Promise<void>
}

interface ConnectionFormProps {
  /** The settings as typed; kept by the caller so that they survive navigation. */
  values: FormValues
  onValuesChange: (values: FormValues) => void
  mode: FormMode
  devices: DeviceActions
  onConnected: (connection: Connection) => void
  /** A new form saved its settings as a device. */
  onDeviceCreated: (device: Device) => void
  onDeviceDeleted: (name: string) => void
}

/**
 * The one form for connection settings (wireframes W2 and W7, workflows
 * §1 and §4). A new form connects, or saves the settings as a device after
 * asking for its name; a saved device's form also edits its saved reads,
 * saves and deletes it.
 * Connecting never saves, and saving never connects or sends anything to a
 * device.
 */
export function ConnectionForm({ values, onValuesChange, mode, devices, onConnected, onDeviceCreated, onDeviceDeleted }: ConnectionFormProps) {
  const queryClient = useQueryClient()
  const create = useCreateConnection()
  const remove = useDeleteConnection()
  const store = useStoreConnection()
  const isDevice = mode.kind === 'device'
  const source: FormSource = mode.kind === 'new' ? mode.source : { kind: 'device', id: mode.device.id, name: mode.device.name }

  const [touched, setTouched] = useState<Touched>({})
  const [submitted, setSubmitted] = useState(false)
  // A save was tried: the name is required and saved reads are checked from then on.
  const [saveTried, setSaveTried] = useState(false)
  const [serverErrors, setServerErrors] = useState<FieldErrors>({})
  const [serverReadErrors, setServerReadErrors] = useState<Record<string, ReadErrors>>({})
  const [showSummary, setShowSummary] = useState(false)
  const [failure, setFailure] = useState<Failure | null>(null)
  const [attempt, setAttempt] = useState<{ id: number; address: string } | null>(null)
  const [advancedOpen, setAdvancedOpen] = useState(
    () => values.connectTimeout !== defaultValues.connectTimeout || values.responseTimeout !== defaultValues.responseTimeout,
  )
  const [announcement, setAnnouncement] = useState('')
  const [saving, setSaving] = useState(false)
  const [notice, setNotice] = useState<string | null>(mode.kind === 'device' ? mode.notice : null)
  const [confirmDelete, setConfirmDelete] = useState(false)
  // Save device… of a new form: the dialog that asks for the device's name.
  const [savingAsDevice, setSavingAsDevice] = useState(false)
  const [deleting, setDeleting] = useState(false)

  const touch = useTouchAfterClick(setTouched)
  const nextAttempt = useRef(0)
  const cancelled = useRef(new Set<number>())
  const formRef = useRef<HTMLFormElement>(null)
  const summaryRef = useRef<HTMLDivElement>(null)
  const failureRef = useRef<HTMLDivElement>(null)
  const connectRef = useRef<HTMLButtonElement>(null)
  const cancelDeleteRef = useRef<HTMLButtonElement>(null)
  const nameRef = useRef<HTMLInputElement>(null)
  const hostRef = useRef<HTMLInputElement>(null)
  const portRef = useRef<HTMLInputElement>(null)
  const unitIdRef = useRef<HTMLInputElement>(null)
  const connectTimeoutRef = useRef<HTMLInputElement>(null)
  const responseTimeoutRef = useRef<HTMLInputElement>(null)

  const reads = mode.kind === 'device' ? mode.reads : []
  const clientErrors = validate(values)
  // A device's name is required; a new form's name is optional, and Save
  // device… asks for the device's name in its dialog.
  const nameError = isDevice ? validateName(values.name, true) : undefined
  if (nameError !== undefined) {
    clientErrors.name = nameError
  }
  function errorOf(name: FieldName): string | undefined {
    const shown = submitted || touched[name] === true || (name === 'name' && saveTried)
    return serverErrors[name] ?? (shown ? clientErrors[name] : undefined)
  }
  const deviceErrors = validateDevice({ settings: values, reads })
  const readErrors: Record<string, ReadErrors> = {}
  for (const row of reads) {
    const errs = { ...(saveTried ? deviceErrors.reads[row.key] : undefined), ...defined(serverReadErrors[row.key] ?? {}) }
    if (Object.keys(errs).length > 0) {
      readErrors[row.key] = errs
    }
  }
  const listError = saveTried ? deviceErrors.list : undefined
  const summaryFields = fieldOrder.filter((name) => errorOf(name) !== undefined)
  const summaryReads = errorOrder({ settings: values, reads }, { settings: {}, reads: readErrors })
  const summaryCount = summaryFields.length + summaryReads.length

  function focusField(name: FieldName) {
    if (advancedFields.includes(name)) {
      flushSync(() => {
        setAdvancedOpen(true)
      })
    }
    const refs = { name: nameRef, host: hostRef, port: portRef, unitId: unitIdRef, connectTimeout: connectTimeoutRef, responseTimeout: responseTimeoutRef }
    const input = refs[name].current
    input?.focus()
    input?.select()
  }

  function focusRead(key: string, field: ReadField) {
    const el = document.getElementById(readId(key, field))
    el?.focus()
    if (el instanceof HTMLInputElement) {
      el.select()
    }
  }

  function change(name: FieldName, value: string) {
    onValuesChange({ ...values, [name]: value })
    setNotice(null)
    if (serverErrors[name] !== undefined) {
      setServerErrors((errors) => Object.fromEntries(Object.entries(errors).filter(([field]) => field !== name)))
    }
  }

  function changeReads(rows: ReadRow[]) {
    if (mode.kind === 'device') {
      mode.onReadsChange(rows)
    }
    setNotice(null)
  }

  function clearReadError(key: string, field: ReadField) {
    if (serverReadErrors[key]?.[field] !== undefined) {
      setServerReadErrors((e) => ({ ...e, [key]: { ...e[key], [field]: undefined } }))
    }
  }

  /** Shows the summary and moves focus to it (docs/ux/design-system.md, Forms and errors). */
  function showErrors(update: () => void) {
    flushSync(() => {
      update()
      setShowSummary(true)
      setFailure(null)
      setNotice(null)
    })
    summaryRef.current?.focus()
  }

  function handleSubmit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault()
    if (attempt !== null || saving) {
      return
    }
    const errors = validate(values)
    if (Object.keys(errors).length > 0) {
      showErrors(() => {
        setSubmitted(true)
        if (advancedFields.some((name) => errors[name] !== undefined)) {
          setAdvancedOpen(true)
        }
      })
      return
    }
    void connect()
  }

  async function connect() {
    const settings: NewConnection = { ...toRequest(values), ...(source?.kind === 'device' ? { deviceId: source.id } : {}) }
    const id = ++nextAttempt.current
    const address = formatAddress(settings)
    setShowSummary(false)
    setFailure(null)
    setServerErrors({})
    setAttempt({ id, address })
    setAnnouncement(`Connecting to ${address}…`)

    let connection: Connection
    try {
      connection = await create.mutateAsync(settings)
    } catch (err) {
      if (cancelled.current.delete(id)) {
        return
      }
      setAttempt(null)
      handleRequestError(err)
      return
    }

    if (cancelled.current.delete(id)) {
      // Cancelled while connecting: the attempt went on in the backend
      // until its connect timeout; whatever it produced is closed again.
      remove.mutate(connection.id)
      return
    }
    setAttempt(null)
    if (connection.state === 'connected') {
      await store(connection)
      setAnnouncement(`Connected to ${address}.`)
      onConnected(connection)
      return
    }
    // The API keeps a failed attempt as a disconnected connection that can
    // be reconnected. Here the form is the place to try again, so it is
    // removed and the input stays as typed.
    remove.mutate(connection.id)
    showFailure({ kind: 'connect', explanation: explainConnectFailure(connection.lastError, settings), detail: connection.lastError })
  }

  function handleRequestError(err: unknown) {
    if (err instanceof ApiError && err.code === 'invalid_field' && err.field !== undefined && err.field in apiField) {
      const name = apiField[err.field]
      if (name !== undefined) {
        showErrors(() => {
          setServerErrors({ [name]: `Modbusly refused this value: ${err.message}` })
        })
        return
      }
    }
    if (isSessionMissing(err)) {
      // The shell shows the session-missing view once the status says so.
      void queryClient.invalidateQueries({ queryKey: queryKeys.status })
      return
    }
    if (err instanceof ApiError && err.code === 'connection_limit') {
      showFailure({
        kind: 'request',
        title: 'This session has the maximum number of connections open.',
        detail: 'Disconnect one of them, then connect again.',
      })
      return
    }
    if (err instanceof BackendUnreachableError) {
      showFailure({ kind: 'request', title: 'Modbusly did not answer. Nothing was sent.', detail: 'Check that Modbusly is still running, then try again.' })
      return
    }
    showFailure({ kind: 'request', title: 'The connection could not be created.', detail: err instanceof Error ? err.message : String(err) })
  }

  // Save device… of a new form: checks the settings, then asks for the
  // device's name. Nothing is saved before the dialog's Save device.
  function askToSave() {
    if (attempt !== null) {
      return
    }
    const errors = validate(values)
    if (Object.keys(errors).length > 0) {
      showErrors(() => {
        setSubmitted(true)
        if (advancedFields.some((n) => errors[n] !== undefined)) {
          setAdvancedOpen(true)
        }
      })
      return
    }
    setShowSummary(false)
    setFailure(null)
    setNotice(null)
    setSavingAsDevice(true)
  }

  // Saves a new form's settings as a device named name, without saved
  // reads. Errors go to the dialog; nothing is sent to the device.
  async function createDevice(name: string): Promise<Device> {
    try {
      return await devices.create(toDraft({ settings: { ...values, name }, reads: [] }))
    } catch (err) {
      if (isSessionMissing(err)) {
        void queryClient.invalidateQueries({ queryKey: queryKeys.status })
      }
      throw err
    }
  }

  // Saves a device's settings and saved reads in the device file. The name
  // is required; nothing is sent to the device.
  async function save() {
    if (mode.kind !== 'device' || saving || attempt !== null) {
      return
    }
    const errors = validate(values)
    const name = validateName(values.name, true)
    const all = validateDevice({ settings: values, reads })
    const invalid = Object.keys(errors).length > 0 || name !== undefined || hasErrors(all)
    if (invalid) {
      showErrors(() => {
        setSubmitted(true)
        setSaveTried(true)
        if (advancedFields.some((n) => errors[n] !== undefined)) {
          setAdvancedOpen(true)
        }
      })
      return
    }
    const draft: DeviceDraft = toDraft({ settings: values, reads })
    setSaving(true)
    setFailure(null)
    setNotice(null)
    setServerErrors({})
    setServerReadErrors({})
    setAnnouncement('Saving…')
    try {
      const saved = await devices.update(mode.device.id, draft)
      flushSync(() => {
        setNotice(`Saved the device ${saved.name}.`)
        setAnnouncement('')
      })
    } catch (err) {
      setAnnouncement('')
      handleSaveError(err)
    } finally {
      setSaving(false)
    }
  }

  function handleSaveError(err: unknown) {
    if (err instanceof ApiError && err.field !== undefined && ['invalid_field', 'missing_field', 'device_name_taken'].includes(err.code)) {
      const location = locateApiField({ settings: values, reads }, err.field)
      if (location !== null) {
        const message = err.code === 'device_name_taken' ? 'Another device has this name. Choose another one.' : `Modbusly refused this value: ${err.message}`
        showErrors(() => {
          if (location.kind === 'setting') {
            setServerErrors((e) => ({ ...e, [location.field]: message }))
          } else {
            setServerReadErrors((e) => ({ ...e, [location.key]: { ...e[location.key], [location.field]: message } }))
          }
        })
        return
      }
    }
    if (err instanceof ApiError) {
      switch (err.code) {
        case 'devices_unavailable':
          showFailure({ kind: 'request', title: 'Devices are unavailable. Nothing was saved.', detail: err.message })
          return
        case 'device_limit':
          showFailure({ kind: 'request', title: 'There are too many devices. Nothing was saved.', detail: 'Delete a device you no longer need, then save again.' })
          return
        case 'device_not_found':
          showFailure({ kind: 'request', title: 'This device no longer exists.', detail: 'It may have been deleted in another tab or by another Modbusly.' })
          return
      }
    }
    if (err instanceof BackendUnreachableError) {
      showFailure({ kind: 'request', title: 'Modbusly did not answer. Nothing was saved.', detail: 'Check that Modbusly is still running, then try again.' })
      return
    }
    if (isSessionMissing(err)) {
      void queryClient.invalidateQueries({ queryKey: queryKeys.status })
      return
    }
    showFailure({ kind: 'request', title: 'The device could not be saved.', detail: err instanceof Error ? err.message : String(err) })
  }

  async function doDelete() {
    if (mode.kind !== 'device' || deleting) {
      return
    }
    setDeleting(true)
    try {
      await devices.remove(mode.device.id)
      setConfirmDelete(false)
      onDeviceDeleted(mode.device.name)
    } catch (err) {
      setConfirmDelete(false)
      if (err instanceof BackendUnreachableError) {
        showFailure({ kind: 'request', title: 'Modbusly did not answer. Nothing was deleted.', detail: 'Check that Modbusly is still running, then try again.' })
      } else if (err instanceof ApiError && err.code === 'device_not_found') {
        showFailure({ kind: 'request', title: 'This device no longer exists.', detail: 'It may have been deleted in another tab or by another Modbusly.' })
      } else {
        showFailure({ kind: 'request', title: 'The device could not be deleted.', detail: err instanceof Error ? err.message : String(err) })
      }
    } finally {
      setDeleting(false)
    }
  }

  function showFailure(f: Failure) {
    flushSync(() => {
      setFailure(f)
      setAnnouncement('')
    })
    failureRef.current?.focus()
  }

  function cancel() {
    if (attempt === null) {
      return
    }
    cancelled.current.add(attempt.id)
    flushSync(() => {
      setAttempt(null)
      setAnnouncement('Connection attempt cancelled. Nothing was sent to the device.')
    })
    connectRef.current?.focus()
  }

  function runAction(explanation: Explanation) {
    switch (explanation.action) {
      case 'checkPort':
        focusField('port')
        return
      case 'editHost':
        focusField('host')
        return
      case 'tryAgain':
      case 'reconnect':
        formRef.current?.requestSubmit()
        return
    }
  }

  const connecting = attempt !== null
  const focus = mode.kind === 'device' ? (notice !== null && mode.focus === 'notice' ? 'notice' : mode.focus) : source === null ? 'host' : 'connect'

  return (
    <section aria-labelledby="view-title" className="space-y-6">
      <div className="space-y-2">
        {isDevice && (
          <p>
            <Link href="/devices" className="text-sm underline underline-offset-4">
              Devices
            </Link>
          </p>
        )}
        <h1 id="view-title" tabIndex={-1} className="text-2xl font-semibold break-words">
          {mode.kind === 'device' ? mode.device.name : 'New connection'}
        </h1>
        <p className="max-w-prose text-pretty text-muted-foreground">
          {isDevice
            ? 'A saved device: its connection settings and the reads you send to it again and again, kept on the computer that runs Modbusly. Connect uses the settings as shown; Save keeps your changes. A device never enables writes: every connection starts read-only.'
            : 'Modbusly opens a TCP connection to the device. It sends no Modbus request until you read or write.'}
        </p>
      </div>

      {mode.kind === 'new' && source !== null && (
        <Alert variant="info">
          <Info aria-hidden="true" />
          <AlertTitle>
            {source.kind === 'device' ? `Settings from the device ${source.name}.` : 'Settings of a recent connection.'}
          </AlertTitle>
          <AlertDescription>
            <p>Check them, then press Connect. The connection starts read-only.</p>
          </AlertDescription>
        </Alert>
      )}
      {notice !== null && (
        <Alert variant="success" role="status" tabIndex={-1} data-autofocus={focus === 'notice' ? '' : undefined}>
          <CircleCheck aria-hidden="true" />
          <AlertTitle>{notice}</AlertTitle>
        </Alert>
      )}

      {showSummary && summaryCount > 0 && (
        <Alert variant="destructive" ref={summaryRef} tabIndex={-1}>
          <CircleAlert aria-hidden="true" />
          <AlertTitle>{summaryCount === 1 ? 'Check 1 field' : `Check ${String(summaryCount)} fields`}</AlertTitle>
          <AlertDescription>
            <ul className="list-disc pl-5">
              {summaryFields.map((name) => (
                <li key={name}>
                  <a
                    href={`#${name}`}
                    className="text-foreground underline underline-offset-4"
                    onClick={(e) => {
                      e.preventDefault()
                      focusField(name)
                    }}
                  >
                    {labels[name]}: {errorOf(name)}
                  </a>
                </li>
              ))}
              {summaryReads.map((l) =>
                l.kind === 'read' ? (
                  <li key={readId(l.key, l.field)}>
                    <a
                      href={`#${readId(l.key, l.field)}`}
                      className="text-foreground underline underline-offset-4"
                      onClick={(e) => {
                        e.preventDefault()
                        focusRead(l.key, l.field)
                      }}
                    >
                      {`Saved read ${String((l.index ?? 0) + 1)}, ${readLabels[l.field].toLowerCase()}: ${String(readErrors[l.key]?.[l.field])}`}
                    </a>
                  </li>
                ) : null,
              )}
            </ul>
          </AlertDescription>
        </Alert>
      )}

      {failure !== null && <FailureAlert failure={failure} alertRef={failureRef} onAction={runAction} />}

      <form ref={formRef} noValidate onSubmit={handleSubmit} className="space-y-5" aria-describedby="required-note">
        <p id="required-note" className="text-sm text-muted-foreground">
          {isDevice ? 'Name and host are required; the other fields have defaults.' : 'Host is required; the other fields have defaults.'}
        </p>
        <Field
          name="name"
          label="Name"
          required={isDevice}
          value={values.name}
          error={errorOf('name')}
          inputRef={nameRef}
          onChange={change}
          onBlur={touch}
          focusOnOpen={focus === 'name'}
          help={
            isDevice
              ? 'Shown on the start page and as the name of connections opened with this device.'
              : 'Optional, for example Boiler room meter. Shown instead of host:port.'
          }
          inputProps={{ autoComplete: 'off' }}
        />
        <Field
          name="host"
          label="Host"
          required
          value={values.host}
          error={errorOf('host')}
          inputRef={hostRef}
          onChange={change}
          onBlur={touch}
          help="IP address (IPv4 or IPv6) or host name of the device or gateway, for example 192.168.0.10."
          focusOnOpen={focus === 'host'}
          inputProps={{ autoComplete: 'off', autoCapitalize: 'none', spellCheck: false }}
        />
        <div className="grid gap-5 sm:grid-cols-2">
          <Field
            name="port"
            label="Port"
            value={values.port}
            error={errorOf('port')}
            inputRef={portRef}
            onChange={change}
            onBlur={touch}
            help="502 is the registered Modbus TCP port."
            inputProps={{ inputMode: 'numeric', autoComplete: 'off', className: 'font-mono tabular-nums' }}
          />
          <Field
            name="unitId"
            label="Unit identifier"
            value={values.unitId}
            error={errorOf('unitId')}
            inputRef={unitIdRef}
            onChange={change}
            onBlur={touch}
            help="Leave 255 for a device connected directly to the network. For a device behind a gateway, enter its address (1–247)."
            inputProps={{ inputMode: 'numeric', autoComplete: 'off', className: 'font-mono tabular-nums' }}
          >
            {values.unitId.trim() === '0' && (
              <p className="flex gap-1.5 text-sm text-info">
                <Info aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
                Unit identifier 0 is the broadcast address on gateways: devices behind them may act on a write without
                answering.
              </p>
            )}
          </Field>
        </div>

        <Collapsible open={advancedOpen} onOpenChange={setAdvancedOpen}>
          <CollapsibleTrigger asChild>
            <Button type="button" variant="ghost" className="-ml-2.5 data-open:[&>svg]:rotate-90">
              <ChevronRight aria-hidden="true" className="transition-transform" />
              Advanced: timeouts
            </Button>
          </CollapsibleTrigger>
          <CollapsibleContent className="mt-3 grid gap-5 sm:grid-cols-2">
            <Field
              name="connectTimeout"
              label={labels.connectTimeout}
              value={values.connectTimeout}
              error={errorOf('connectTimeout')}
              inputRef={connectTimeoutRef}
              onChange={change}
              onBlur={touch}
              help="How long to wait for the TCP connection: 0.1 to 60 seconds."
              inputProps={{ inputMode: 'decimal', autoComplete: 'off', className: 'font-mono tabular-nums' }}
            />
            <Field
              name="responseTimeout"
              label={labels.responseTimeout}
              value={values.responseTimeout}
              error={errorOf('responseTimeout')}
              inputRef={responseTimeoutRef}
              onChange={change}
              onBlur={touch}
              help="How long to wait for each answer: 0.1 to 60 seconds. Increase it for slow links such as radio or VPN."
              inputProps={{ inputMode: 'decimal', autoComplete: 'off', className: 'font-mono tabular-nums' }}
            />
          </CollapsibleContent>
        </Collapsible>

        {mode.kind === 'device' ? (
          <SavedReadsFields
            rows={mode.reads}
            errors={readErrors}
            listError={listError}
            onRowsChange={changeReads}
            onFieldChange={clearReadError}
            onAnnounce={setAnnouncement}
          />
        ) : (
          <p className="text-sm text-muted-foreground">Save the device to add saved reads.</p>
        )}

        <div className="flex flex-wrap items-center gap-3 border-t pt-5">
          <Button
            ref={connectRef}
            type="submit"
            size="lg"
            disabled={connecting}
            aria-describedby="connect-status"
            // Saved settings are complete: focus waits on Connect, so that
            // one more press connects (E2).
            data-autofocus={focus === 'connect' ? '' : undefined}
          >
            {connecting && <Loader2 aria-hidden="true" className="animate-spin" />}
            {connecting ? 'Connecting…' : 'Connect'}
          </Button>
          {!connecting && (
            <Button
              type="button"
              size="lg"
              variant="outline"
              disabled={saving}
              onClick={() => {
                if (isDevice) {
                  void save()
                } else {
                  askToSave()
                }
              }}
            >
              {saving ? <Loader2 aria-hidden="true" className="animate-spin" /> : isDevice ? <Save aria-hidden="true" /> : <BookmarkPlus aria-hidden="true" />}
              {saving ? 'Saving…' : isDevice ? 'Save' : 'Save device…'}
            </Button>
          )}
          {connecting ? (
            <Button type="button" size="lg" variant="outline" onClick={cancel}>
              Cancel attempt
            </Button>
          ) : (
            <Button
              type="button"
              size="lg"
              variant="ghost"
              onClick={() => {
                navigate(isDevice ? '/devices' : '/')
              }}
            >
              Cancel
            </Button>
          )}
          {isDevice && !connecting && (
            <Button
              type="button"
              size="lg"
              variant="ghost"
              className="text-destructive sm:ml-auto"
              onClick={() => {
                setConfirmDelete(true)
              }}
            >
              <Trash2 aria-hidden="true" />
              Delete…
            </Button>
          )}
        </div>
        <p id="connect-status" role="status" className={cn('text-sm', !connecting && 'sr-only')}>
          {announcement}
        </p>
      </form>

      {savingAsDevice && mode.kind === 'new' && (
        <NewDeviceDialog
          values={values}
          file={mode.deviceFile}
          onSave={createDevice}
          onSaved={onDeviceCreated}
          onClose={() => {
            setSavingAsDevice(false)
          }}
        />
      )}

      {confirmDelete && mode.kind === 'device' && (
        <ModalDialog
          title="Delete this device?"
          descriptionId="delete-device-description"
          initialFocus={cancelDeleteRef}
          dismissible={!deleting}
          onDismiss={() => {
            setConfirmDelete(false)
          }}
        >
          <p id="delete-device-description">
            The device <span className="font-medium">{mode.device.name}</span> and its {mode.device.reads.length}{' '}
            {mode.device.reads.length === 1 ? 'saved read' : 'saved reads'} are removed from this computer. Open connections
            stay as they are.
          </p>
          <div className="mt-5 flex flex-wrap justify-end gap-2">
            <Button
              ref={cancelDeleteRef}
              variant="outline"
              onClick={() => {
                setConfirmDelete(false)
              }}
            >
              Cancel
            </Button>
            <Button
              variant="destructive"
              onClick={() => {
                void doDelete()
              }}
              aria-disabled={deleting}
            >
              <Trash2 aria-hidden="true" />
              {deleting ? 'Deleting…' : 'Delete device'}
            </Button>
          </div>
        </ModalDialog>
      )}
    </section>
  )
}

interface NewDeviceDialogProps {
  /** The new form's settings, valid. */
  values: FormValues
  file: string | undefined
  onSave: (name: string) => Promise<Device>
  onSaved: (device: Device) => void
  onClose: () => void
}

/** Save as a device for a new form: the name, prefilled with the form's name or host:port. */
function NewDeviceDialog({ values, file, onSave, onSaved, onClose }: NewDeviceDialogProps) {
  const created = useRef<Device | null>(null)
  const settings = toRequest(values)
  const address = formatAddress(settings)
  return (
    <SaveDeviceDialog
      initialName={settings.name ?? address}
      description={
        <>
          Saves the settings of <span className="font-mono">{address}</span>, unit identifier {settings.unitId} as a device.
          Add saved reads in the device&apos;s form. A device never enables writes.
        </>
      }
      nameHelp="Shown on the start page and under Devices."
      file={file}
      onSave={async (name) => {
        created.current = await onSave(name)
      }}
      onSaved={() => {
        onClose()
        if (created.current !== null) {
          onSaved(created.current)
        }
      }}
      onCancel={onClose}
    />
  )
}

/** The entries of errors that hold a message; a server error the user has since edited is undefined. */
function defined<K extends string>(errors: Partial<Record<K, string>>): Partial<Record<K, string>> {
  return Object.fromEntries(Object.entries(errors).filter(([, v]) => v !== undefined)) as Partial<Record<K, string>>
}

interface FieldProps {
  name: FieldName
  label: string
  value: string
  error: string | undefined
  help: string
  required?: boolean
  /** Marks the field the shell focuses when the view opens (workflows §1: host focused). */
  focusOnOpen?: boolean
  inputRef: RefObject<HTMLInputElement | null>
  onChange: (name: FieldName, value: string) => void
  onBlur: (name: FieldName) => void
  inputProps?: Omit<ComponentProps<'input'>, 'id' | 'name' | 'value' | 'onChange' | 'onBlur'>
  children?: ReactNode
}

/** A labelled input with visible help and its error, both linked with aria-describedby. */
function Field({ name, label, value, error, help, required = false, focusOnOpen = false, inputRef, onChange, onBlur, inputProps, children }: FieldProps) {
  const uid = useId()
  const helpId = `${uid}-help`
  const errorId = `${uid}-error`
  return (
    <div className="space-y-1.5">
      <Label htmlFor={name}>
        {label}
        {required && <span className="font-normal text-muted-foreground">(required)</span>}
      </Label>
      <Input
        {...inputProps}
        ref={inputRef}
        id={name}
        name={name}
        value={value}
        required={required}
        data-autofocus={focusOnOpen ? '' : undefined}
        aria-invalid={error !== undefined}
        aria-describedby={error !== undefined ? `${errorId} ${helpId}` : helpId}
        onChange={(e) => {
          onChange(name, e.target.value)
        }}
        onBlur={() => {
          onBlur(name)
        }}
        className={cn('max-w-md', inputProps?.className)}
      />
      {error !== undefined && (
        <p id={errorId} className="flex gap-1.5 text-sm font-medium text-destructive">
          <CircleAlert aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
          {error}
        </p>
      )}
      <p id={helpId} className="text-sm text-muted-foreground">
        {help}
      </p>
      {children}
    </div>
  )
}

interface FailureAlertProps {
  failure: Failure
  alertRef: RefObject<HTMLDivElement | null>
  onAction: (explanation: Explanation) => void
}

const actionLabels: Record<Explanation['action'], string> = {
  checkPort: 'Check port',
  editHost: 'Edit host',
  tryAgain: 'Try again',
  reconnect: 'Try again',
}

/** What happened, the likely cause and one primary action (workflows §5). */
function FailureAlert({ failure, alertRef, onAction }: FailureAlertProps) {
  return (
    <Alert variant="destructive" ref={alertRef} tabIndex={-1}>
      <CircleAlert aria-hidden="true" />
      <AlertTitle>{failure.kind === 'connect' ? failure.explanation.title : failure.title}</AlertTitle>
      <AlertDescription className="space-y-2">
        {failure.kind === 'connect' ? (
          <>
            <p>
              <span className="font-medium text-foreground">Likely cause: </span>
              {failure.explanation.cause}
            </p>
            <Button
              size="sm"
              onClick={() => {
                onAction(failure.explanation)
              }}
            >
              {actionLabels[failure.explanation.action]}
            </Button>
            {failure.detail !== null && (
              <details className="text-sm">
                <summary className="w-fit cursor-pointer rounded-sm">Details</summary>
                <p className="mt-1 font-mono text-xs break-all">{failure.detail}</p>
              </details>
            )}
          </>
        ) : (
          <p>{failure.detail}</p>
        )}
      </AlertDescription>
    </Alert>
  )
}
