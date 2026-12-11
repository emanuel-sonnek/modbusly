// Save read…: keeps the read form's range under a label (docs/ux/workflows.md
// §4). For a connection of a device it saves into the device; otherwise it
// keeps the read with the connection, in Modbusly's memory, until the
// connection is saved as a device. Nothing is sent to the Modbus device.
import { CircleAlert, Loader2, Save } from 'lucide-react'
import { useEffect, useId, useRef, useState, type SubmitEvent } from 'react'
import { ApiError, BackendUnreachableError } from '@/api/client'
import type { SavedRead } from '@/api/devices'
import { ModalDialog } from '@/components/modal-dialog'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { validateName } from '@/lib/connection-settings'
import { describeRange, tableInfo } from '@/lib/notation'

/** "Holding registers 52–61": the label a new saved read starts with. */
export function defaultLabel(range: Omit<SavedRead, 'label'>): string {
  const last = range.address + range.quantity - 1
  return `${tableInfo[range.table].label} ${String(range.address)}${range.quantity > 1 ? `–${String(last)}` : ''}`
}

interface SaveReadDialogProps {
  /** The range to save, as the read form would read it. */
  range: Omit<SavedRead, 'label'>
  /** The device the read goes into, or null: then it is kept with the connection. */
  deviceName: string | null
  /** Saves the read. */
  onSave: (read: SavedRead) => Promise<void>
  onSaved: (label: string) => void
  onCancel: () => void
}

export function SaveReadDialog({ range, deviceName, onSave, onSaved, onCancel }: SaveReadDialogProps) {
  const [label, setLabel] = useState(() => defaultLabel(range))
  const [serverError, setServerError] = useState<string | null>(null)
  const [submitted, setSubmitted] = useState(false)
  const [failure, setFailure] = useState<{ title: string; detail: string } | null>(null)
  const [saving, setSaving] = useState(false)
  const labelRef = useRef<HTMLInputElement>(null)
  const descriptionId = useId()
  const fieldId = useId()

  // The suggested label is selected, so that typing replaces it and Enter keeps it.
  useEffect(() => {
    labelRef.current?.select()
  }, [])

  const clientError = label.trim() === '' ? 'Enter a label, for example Device name.' : validateName(label, true)
  const error = serverError ?? (submitted ? clientError : undefined)

  async function handleSubmit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault()
    if (saving) {
      return
    }
    setSubmitted(true)
    setFailure(null)
    if (clientError !== undefined) {
      labelRef.current?.focus()
      return
    }
    setSaving(true)
    try {
      await onSave({ ...range, label: label.trim() })
      onSaved(label.trim())
    } catch (err) {
      setSaving(false)
      showError(err)
    }
  }

  function showError(err: unknown) {
    if (err instanceof ApiError && err.field !== undefined && /^reads\[\d+\]\.label$/.test(err.field)) {
      setServerError(err.message.includes('already') ? 'There is a saved read with this label already. Choose another one.' : `Modbusly refused this label: ${err.message}`)
      labelRef.current?.focus()
      return
    }
    if (err instanceof ApiError) {
      switch (err.code) {
        case 'device_not_found':
          setFailure({ title: 'The device of this connection no longer exists.', detail: 'It may have been deleted in another tab. Nothing was saved.' })
          return
        case 'devices_unavailable':
          setFailure({ title: 'Devices are unavailable. Nothing was saved.', detail: err.message })
          return
        case 'connection_not_found':
          setFailure({ title: 'This connection no longer exists in this session.', detail: 'It may have been disconnected in another tab. Nothing was saved.' })
          return
      }
    }
    if (err instanceof BackendUnreachableError) {
      setFailure({ title: 'Modbusly did not answer. Nothing was saved.', detail: 'Check that Modbusly is still running, then try again.' })
      return
    }
    setFailure({ title: 'The read could not be saved.', detail: err instanceof Error ? err.message : String(err) })
  }

  const info = tableInfo[range.table]
  return (
    <ModalDialog role="dialog" title="Save this read" descriptionId={descriptionId} initialFocus={labelRef} dismissible={!saving} onDismiss={onCancel}>
      <form
        noValidate
        onSubmit={(e) => {
          void handleSubmit(e)
        }}
        className="space-y-4"
      >
        <p id={descriptionId}>
          {info.functionName}, {describeRange(range.table, range.address, range.quantity)}.{' '}
          {deviceName === null
            ? 'Kept with this connection until you save it as a device; nothing is written to disk.'
            : `Saved in the device ${deviceName}.`}{' '}
          Nothing is sent to the device.
        </p>
        {failure !== null && (
          <Alert variant="destructive">
            <CircleAlert aria-hidden="true" />
            <AlertTitle>{failure.title}</AlertTitle>
            <AlertDescription>
              <p>{failure.detail}</p>
            </AlertDescription>
          </Alert>
        )}
        <div className="space-y-1.5">
          <Label htmlFor={fieldId}>
            Label
            <span className="font-normal text-muted-foreground">(required)</span>
          </Label>
          <Input
            ref={labelRef}
            id={fieldId}
            value={label}
            required
            autoComplete="off"
            aria-invalid={error !== undefined}
            aria-describedby={error !== undefined ? `${fieldId}-error ${fieldId}-help` : `${fieldId}-help`}
            onChange={(e) => {
              setLabel(e.target.value)
              setServerError(null)
            }}
          />
          {error !== undefined && (
            <p id={`${fieldId}-error`} className="flex gap-1.5 text-sm font-medium text-destructive">
              <CircleAlert aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
              {error}
            </p>
          )}
          <p id={`${fieldId}-help`} className="text-sm text-muted-foreground">
            Shown in the list of saved reads, for example Device name.
          </p>
        </div>
        <div className="flex flex-wrap justify-end gap-2">
          <Button type="button" variant="outline" onClick={onCancel} disabled={saving}>
            Cancel
          </Button>
          <Button type="submit" aria-disabled={saving}>
            {saving ? <Loader2 aria-hidden="true" className="animate-spin" /> : <Save aria-hidden="true" />}
            {saving ? 'Saving…' : 'Save read'}
          </Button>
        </div>
      </form>
    </ModalDialog>
  )
}
