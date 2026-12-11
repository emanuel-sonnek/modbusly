import { CircleAlert, CircleCheck, Loader2, Plug, Plus } from 'lucide-react'
import { ApiError } from '@/api/client'
import type { Device } from '@/api/devices'
import { Link } from '@/components/link'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { DeviceFile } from '@/features/devices/device-file'
import { devicePath } from '@/lib/router'

interface DevicesViewProps {
  devices: Device[] | undefined
  /** The device file's path; undefined while loading or when devices are unavailable. */
  file: string | undefined
  error: unknown
  /** What the last save or delete did, shown once. */
  notice: string | null
  retrying: boolean
  onRetry: () => void
  onConnect: (device: Device) => void
}

/** The saved devices (workflows §4). */
export function DevicesView({ devices, file, error, notice, retrying, onRetry, onConnect }: DevicesViewProps) {
  return (
    <section aria-labelledby="view-title" className="space-y-6">
      <div className="space-y-2">
        <h1 id="view-title" tabIndex={-1} className="text-2xl font-semibold">
          Devices
        </h1>
        <p className="text-muted-foreground">
          Saved connection settings and saved reads, kept on the computer that runs Modbusly. Devices hold no values and
          never enable writes.
        </p>
        {file !== undefined && <DeviceFile file={file} />}
      </div>

      {notice !== null && (
        <Alert variant="success" role="status">
          <CircleCheck aria-hidden="true" />
          <AlertTitle>{notice}</AlertTitle>
        </Alert>
      )}

      <Button asChild>
        <Link href="/connections/new">
          <Plus aria-hidden="true" />
          New device
        </Link>
      </Button>

      <DeviceList devices={devices} error={error} retrying={retrying} onRetry={onRetry} onConnect={onConnect} />
    </section>
  )
}

interface DeviceListProps {
  devices: Device[] | undefined
  error: unknown
  retrying: boolean
  onRetry: () => void
  onConnect: (device: Device) => void
}

/** The devices with Connect… and a link to each editor; also on the start page. */
export function DeviceList({ devices, error, retrying, onRetry, onConnect }: DeviceListProps) {
  if (error !== null && error !== undefined) {
    const unavailable = error instanceof ApiError && error.code === 'devices_unavailable'
    return (
      <Alert variant="destructive">
        <CircleAlert aria-hidden="true" />
        <AlertTitle>{unavailable ? 'Devices are unavailable.' : 'The devices could not be loaded.'}</AlertTitle>
        <AlertDescription className="space-y-2">
          <p className="break-words">{error instanceof Error ? error.message : 'An unexpected error occurred.'}</p>
          {unavailable && <p>Modbusly does not change a device file it cannot read. Fix or move the file, then retry.</p>}
          <Button size="sm" onClick={onRetry} disabled={retrying}>
            Retry
          </Button>
        </AlertDescription>
      </Alert>
    )
  }
  if (devices === undefined) {
    return (
      <p role="status" className="flex items-center gap-2 text-muted-foreground">
        <Loader2 aria-hidden="true" className="size-4 animate-spin" />
        Loading devices…
      </p>
    )
  }
  if (devices.length === 0) {
    return <p className="text-muted-foreground">No devices yet. Enter the settings in the new connection form and choose Save device… to keep them.</p>
  }
  return (
    <ul aria-label="Devices" className="divide-y rounded-lg border bg-card">
      {devices.map((p) => (
        <li key={p.id} className="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3">
          <div className="min-w-0 flex-1">
            <Link href={devicePath(p.id)} className="font-medium break-words underline-offset-4 hover:underline">
              {p.name}
            </Link>
            <p className="text-sm break-all text-muted-foreground">
              <span className="font-mono">{formatEndpoint(p.host, p.port)}</span>, unit {p.unitId}, {p.reads.length}{' '}
              {p.reads.length === 1 ? 'saved read' : 'saved reads'}
            </p>
          </div>
          <Button
            size="sm"
            variant="outline"
            onClick={() => {
              onConnect(p)
            }}
          >
            <Plug aria-hidden="true" />
            Connect…{' '}
            <span className="sr-only">with {p.name}</span>
          </Button>
        </li>
      ))}
    </ul>
  )
}

function formatEndpoint(host: string, port: number): string {
  return host.includes(':') ? `[${host}]:${String(port)}` : `${host}:${String(port)}`
}
