// Save as a device: asks for the name of a new device and says where it is
// stored (docs/ux/workflows.md §1 and §4). Used by Save device… in the new
// connection form and by Save… in the header of a connection without a
// device. Nothing is sent to the Modbus device.
import { CircleAlert, Loader2, Save } from 'lucide-react'
import { useEffect, useId, useRef, useState, type ReactNode, type SubmitEvent } from 'react'
import { ApiError, BackendUnreachableError } from '@/api/client'
import { ModalDialog } from '@/components/modal-dialog'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { validateName } from '@/lib/connection-settings'

interface SaveDeviceDialogProps {
  /** Prefilled and selected, so that typing replaces it and Enter keeps it. */
  initialName: string
  /** What is saved; part of the dialog's description. */
  description: ReactNode
  /** Help below the name field. */
  nameHelp: string
  /** Absolute path of the device file; undefined while it is not known. */
  file: string | undefined
  /** Saves the device; rejects with the API's error, which the dialog shows. */
  onSave: (name: string) => Promise<void>
  onSaved: (name: string) => void
  onCancel: () => void
}

export function SaveDeviceDialog({ initialName, description, nameHelp, file, onSave, onSaved, onCancel }: SaveDeviceDialogProps) {
  const [name, setName] = useState(initialName)
  const [submitted, setSubmitted] = useState(false)
  const [serverError, setServerError] = useState<string | null>(null)
  const [failure, setFailure] = useState<{ title: string; detail: string } | null>(null)
  const [saving, setSaving] = useState(false)
  const nameRef = useRef<HTMLInputElement>(null)
  const descriptionId = useId()
  const storageId = useId()
  const fieldId = useId()

  useEffect(() => {
    nameRef.current?.select()
  }, [])

  const clientError = name.trim() === '' ? 'Enter a name for the device.' : validateName(name, true)
  const error = serverError ?? (submitted ? clientError : undefined)

  async function handleSubmit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault()
    if (saving) {
      return
    }
    setSubmitted(true)
    setFailure(null)
    if (clientError !== undefined) {
      nameRef.current?.focus()
      return
    }
    setSaving(true)
    try {
      await onSave(name.trim())
      onSaved(name.trim())
    } catch (err) {
      setSaving(false)
      showError(err)
    }
  }

  function showError(err: unknown) {
    if (err instanceof ApiError && (err.code === 'device_name_taken' || (err.code === 'invalid_field' && err.field === 'name'))) {
      setServerError(err.code === 'device_name_taken' ? 'Another device has this name. Choose another one.' : `Modbusly refused this name: ${err.message}`)
      nameRef.current?.focus()
      return
    }
    if (err instanceof ApiError && err.code === 'device_limit') {
      setFailure({ title: 'There are too many devices. Nothing was saved.', detail: 'Delete a device you no longer need, then save again.' })
      return
    }
    if (err instanceof ApiError && err.code === 'devices_unavailable') {
      setFailure({ title: 'Devices are unavailable. Nothing was saved.', detail: err.message })
      return
    }
    if (err instanceof BackendUnreachableError) {
      setFailure({ title: 'Modbusly did not answer. Nothing was saved.', detail: 'Check that Modbusly is still running, then try again.' })
      return
    }
    setFailure({ title: 'The device could not be saved.', detail: err instanceof Error ? err.message : String(err) })
  }

  return (
    <ModalDialog
      role="dialog"
      title="Save as a device"
      descriptionId={`${descriptionId} ${storageId}`}
      initialFocus={nameRef}
      dismissible={!saving}
      onDismiss={onCancel}
    >
      <form
        noValidate
        onSubmit={(e) => {
          void handleSubmit(e)
        }}
        className="space-y-4"
      >
        <p id={descriptionId}>{description}</p>
        {failure !== null && (
          <Alert variant="destructive">
            <CircleAlert aria-hidden="true" />
            <AlertTitle>{failure.title}</AlertTitle>
            <AlertDescription>
              <p className="break-words">{failure.detail}</p>
            </AlertDescription>
          </Alert>
        )}
        <div className="space-y-1.5">
          <Label htmlFor={fieldId}>
            Device name
            <span className="font-normal text-muted-foreground">(required)</span>
          </Label>
          <Input
            ref={nameRef}
            id={fieldId}
            value={name}
            required
            autoComplete="off"
            aria-invalid={error !== undefined}
            aria-describedby={error !== undefined ? `${fieldId}-error ${fieldId}-help` : `${fieldId}-help`}
            onChange={(e) => {
              setName(e.target.value)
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
            {nameHelp}
          </p>
        </div>
        <p id={storageId} className="text-sm">
          Stored on the computer that runs Modbusly, in{' '}
          {file === undefined ? (
            <>
              its device file <span className="font-mono">devices.json</span>
            </>
          ) : (
            <span className="font-mono break-all">{file}</span>
          )}
          , not in this browser.
        </p>
        <div className="flex flex-wrap justify-end gap-2">
          <Button type="button" variant="outline" onClick={onCancel} disabled={saving}>
            Cancel
          </Button>
          <Button type="submit" aria-disabled={saving}>
            {saving ? <Loader2 aria-hidden="true" className="animate-spin" /> : <Save aria-hidden="true" />}
            {saving ? 'Saving…' : 'Save device'}
          </Button>
        </div>
      </form>
    </ModalDialog>
  )
}
