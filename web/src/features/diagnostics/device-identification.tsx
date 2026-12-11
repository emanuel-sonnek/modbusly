// Device identification (workflows §6, APP §6.21): read the identification
// objects by stream access (basic, regular, extended) or one object by
// individual access. It is a read: it needs an open connection but no write
// mode, and sends one access per press of the button. A device without
// support answers exception 01, which is shown as "not supported", not as
// a failure.
import { CircleAlert, Info, Loader2 } from 'lucide-react'
import { useId, useRef, useState, type SubmitEvent } from 'react'
import { ApiError, BackendUnreachableError } from '@/api/client'
import type { Connection } from '@/api/connections'
import type { DeviceIdentification, ReadDeviceIdCode } from '@/api/diagnostics'
import { Link } from '@/components/link'
import { TextField } from '@/components/text-field'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { Table, TableBody, TableCaption, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { errorSummary, formatObjectId, parseObjectId } from '@/features/diagnostics/describe'
import { useReadDeviceIdentification } from '@/features/diagnostics/queries'
import { exceptionLabel } from '@/lib/exceptions'
import { diagnosticsPath } from '@/lib/router'

const accesses: { code: ReadDeviceIdCode; label: string; description: string }[] = [
  { code: 1, label: 'Basic', description: 'Vendor name, product code and revision: the objects every device that supports identification has.' },
  { code: 2, label: 'Regular', description: 'Adds vendor URL, product name, model name and application name, where present.' },
  { code: 3, label: 'Extended', description: 'Adds the private, product-specific objects 0x80–0xFF.' },
  { code: 4, label: 'One object', description: 'Reads a single object by its ID (individual access).' },
]

function formatHexBytes(hex: string): string {
  return (hex.match(/.{1,2}/g) ?? []).join(' ')
}

interface DeviceIdentificationPanelProps {
  connection: Connection
  /** Called after every access, so that the connection's state is refreshed. */
  onSettled: () => void
}

export function DeviceIdentificationPanel({ connection: c, onSettled }: DeviceIdentificationPanelProps) {
  const uid = useId()
  const read = useReadDeviceIdentification(c.id)
  const [code, setCode] = useState<ReadDeviceIdCode>(1)
  const [objectInput, setObjectInput] = useState('0x00')
  const [objectError, setObjectError] = useState<string | undefined>(undefined)
  const [result, setResult] = useState<DeviceIdentification | null>(null)
  const [requestError, setRequestError] = useState<string | null>(null)
  const [announcement, setAnnouncement] = useState('')
  const objectRef = useRef<HTMLInputElement>(null)
  const connected = c.state === 'connected'

  function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault()
    if (read.isPending || !connected) {
      return
    }
    let objectId: number | undefined
    if (code === 4) {
      const parsed = parseObjectId(objectInput)
      if ('error' in parsed) {
        setObjectError(parsed.error)
        objectRef.current?.focus()
        return
      }
      objectId = parsed.id
    }
    setObjectError(undefined)
    setRequestError(null)
    setAnnouncement('Reading the device identification…')
    read.mutate(code === 4 ? { readDeviceIdCode: code, objectId } : { readDeviceIdCode: code }, {
      onSuccess: (r) => {
        setResult(r)
        setAnnouncement(
          r.status === 'ok'
            ? `Read ${String(r.objects.length)} identification ${r.objects.length === 1 ? 'object' : 'objects'}.`
            : `Device identification failed: ${errorSummary(r.error, 'deviceIdentification').label}.`,
        )
      },
      onError: (err) => {
        setResult(null)
        const message =
          err instanceof BackendUnreachableError
            ? 'Modbusly did not answer. Check that it is still running, then try again.'
            : err instanceof ApiError && err.code === 'connection_not_found'
              ? 'This connection no longer exists in this session.'
              : err.message
        setRequestError(message)
        setAnnouncement(`Device identification failed. ${message}`)
      },
      onSettled,
    })
  }

  return (
    <section aria-labelledby="devid-title" className="space-y-4 rounded-lg border p-4">
      <div className="space-y-1">
        <h3 id="devid-title" className="text-lg font-semibold">
          Device identification
        </h3>
        <p className="text-sm text-muted-foreground">
          FC 2B / 0E Read Device Identification (APP §6.21). A read: it works with writes turned off and changes
          nothing on the device.
        </p>
      </div>
      <form onSubmit={submit} noValidate className="space-y-4">
        <div className="space-y-2">
          <p id={`${uid}-access`} className="text-sm font-medium">
            Objects to read
          </p>
          <RadioGroup
            value={String(code)}
            onValueChange={(v) => {
              const a = accesses.find((x) => String(x.code) === v)
              if (a !== undefined) {
                setCode(a.code)
              }
            }}
            aria-labelledby={`${uid}-access`}
            className="grid gap-3 sm:grid-cols-2"
          >
            {accesses.map((a) => (
              <div key={a.code} className="flex items-start gap-2.5">
                <RadioGroupItem
                  id={`${uid}-${String(a.code)}`}
                  value={String(a.code)}
                  aria-describedby={`${uid}-${String(a.code)}-help`}
                  className="mt-0.5"
                />
                <div className="space-y-0.5">
                  <Label htmlFor={`${uid}-${String(a.code)}`} className="leading-5">
                    {a.label}
                  </Label>
                  <p id={`${uid}-${String(a.code)}-help`} className="text-sm text-muted-foreground">
                    {a.description}
                  </p>
                </div>
              </div>
            ))}
          </RadioGroup>
        </div>
        {code === 4 && (
          <TextField
            label="Object ID"
            value={objectInput}
            error={objectError}
            help="0–255 or 0x00–0xFF: 0x00–0x06 are the standard objects, 0x80–0xFF private ones."
            inputRef={objectRef}
            className="max-w-[10rem]"
            onChange={(v) => {
              setObjectInput(v)
              if (objectError !== undefined) {
                setObjectError('error' in parseObjectId(v) ? objectError : undefined)
              }
            }}
          />
        )}
        <div className="space-y-2">
          <Button type="submit" disabled={read.isPending || !connected} aria-describedby={connected ? undefined : `${uid}-needs`}>
            {read.isPending && <Loader2 aria-hidden="true" className="animate-spin" />}
            {read.isPending ? 'Reading…' : 'Read identification'}
          </Button>
          {!connected && (
            <p id={`${uid}-needs`} className="text-sm text-muted-foreground">
              Device identification needs an open connection. Use Reconnect at the top of the page.
            </p>
          )}
        </div>
      </form>
      <p role="status" className="sr-only">
        {announcement}
      </p>

      {requestError !== null && (
        <Alert variant="destructive">
          <CircleAlert aria-hidden="true" />
          <AlertTitle>Device identification failed.</AlertTitle>
          <AlertDescription>
            <p>{requestError}</p>
          </AlertDescription>
        </Alert>
      )}
      {result !== null && <IdentificationResult result={result} connectionId={c.id} />}
    </section>
  )
}

function IdentificationResult({ result: r, connectionId }: { result: DeviceIdentification; connectionId: string }) {
  const inspect = (
    <Link href={diagnosticsPath(connectionId, r.historyId)} className="font-medium underline underline-offset-4">
      Inspect the frames (entry #{r.historyId})
    </Link>
  )
  if (r.status === 'error') {
    const e = r.error
    if (e.exceptionCode === 0x01) {
      return (
        <Alert variant="info">
          <Info aria-hidden="true" />
          <AlertTitle>Not supported by this device (exception 01)</AlertTitle>
          <AlertDescription className="space-y-2">
            <p>The device answered that it does not implement device identification. Nothing is wrong with the connection.</p>
            {inspect}
          </AlertDescription>
        </Alert>
      )
    }
    if (e.exceptionCode === 0x02 && r.request.objectId !== undefined) {
      return (
        <Alert variant="info">
          <Info aria-hidden="true" />
          <AlertTitle>The device has no object {formatObjectId(r.request.objectId)} (exception 02)</AlertTitle>
          <AlertDescription className="space-y-2">
            <p>Choose another object ID, or read the regular or extended objects to see which ones exist.</p>
            {inspect}
          </AlertDescription>
        </Alert>
      )
    }
    const s = errorSummary(e, 'deviceIdentification')
    return (
      <Alert variant="destructive">
        <CircleAlert aria-hidden="true" />
        <AlertTitle>{exceptionLabel(e) ?? s.label}</AlertTitle>
        <AlertDescription className="space-y-2">
          <p>{s.explanation}</p>
          <p className="font-mono text-xs wrap-anywhere">{e.message}</p>
          {inspect}
        </AlertDescription>
      </Alert>
    )
  }
  const level = r.conformity
  return (
    <div className="space-y-3">
      <p className="text-sm">
        <span className="font-medium">Conformity level </span>
        <span className="font-mono">0x{level.level.toString(16).toUpperCase().padStart(2, '0')}</span>: {level.category}{' '}
        identification, {level.individualAccess ? 'stream and individual access' : 'stream access only'}.
      </p>
      {r.deviations.length > 0 && (
        <Alert variant="warning">
          <Info aria-hidden="true" />
          <AlertTitle>Deviation: the response departs from the specification</AlertTitle>
          <AlertDescription>
            <ul className="list-disc ps-5">
              {r.deviations.map((d, i) => (
                // Deviations have no identity of their own; the list never reorders.
                <li key={`${d.field}-${String(i)}`}>
                  {d.field}: {d.detail} ({d.spec})
                </li>
              ))}
            </ul>
          </AlertDescription>
        </Alert>
      )}
      {r.objects.length === 0 ? (
        <p className="text-sm text-muted-foreground">The device sent no objects.</p>
      ) : (
        <Table
          container={{ role: 'region', 'aria-label': 'Identification objects', tabIndex: 0, className: 'rounded-lg border bg-card' }}
          className="text-sm"
        >
          <TableCaption className="sr-only">Identification objects the device sent</TableCaption>
          <TableHeader>
            <TableRow className="hover:bg-transparent">
              <TableHead scope="col" className="px-3">
                Object
              </TableHead>
              <TableHead scope="col" className="px-3">
                Name
              </TableHead>
              <TableHead scope="col" className="px-3">
                Category
              </TableHead>
              <TableHead scope="col" className="px-3">
                Value
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {r.objects.map((o) => (
              <TableRow key={o.id}>
                <TableHead scope="row" className="h-auto px-3 py-2 font-mono font-normal">
                  {formatObjectId(o.id)}
                </TableHead>
                <TableCell className="px-3">{o.name}</TableCell>
                <TableCell className="px-3">{o.category}</TableCell>
                <TableCell className="min-w-[12rem] px-3 whitespace-normal">
                  {o.text !== null ? (
                    <span className="wrap-anywhere">{o.text}</span>
                  ) : (
                    <span className="font-mono wrap-anywhere">
                      {formatHexBytes(o.hex)} <span className="font-sans text-muted-foreground">(not text)</span>
                    </span>
                  )}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
      <p className="text-sm">{inspect}</p>
    </div>
  )
}
