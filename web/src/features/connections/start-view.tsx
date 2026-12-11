import { History, Info, Plug, Plus } from 'lucide-react'
import type { ReactNode } from 'react'
import type { Connection, NewConnection, RecentConnection } from '@/api/connections'
import { Link } from '@/components/link'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { formatAddress } from '@/features/connections/connection-errors'
import { ConnectionStatus } from '@/features/connections/connection-status'
import { connectionPath } from '@/lib/router'

interface StartViewProps {
  connections: Connection[] | undefined
  /** The settings of the connection the user just disconnected, if any. */
  closed: NewConnection | null
  onConnectAgain: (settings: NewConnection) => void
  onDismissClosed: () => void
  /** The devices with their Connect… actions. */
  devices: ReactNode
  recent: RecentConnection[] | undefined
  onConnectRecent: (recent: RecentConnection) => void
  onClearRecent: () => void
  clearingRecent: boolean
}

/** Start screen (wireframe W1). */
export function StartView({
  connections,
  closed,
  onConnectAgain,
  onDismissClosed,
  devices,
  recent,
  onConnectRecent,
  onClearRecent,
  clearingRecent,
}: StartViewProps) {
  return (
    <section aria-labelledby="view-title" className="space-y-6">
      <div className="space-y-2">
        <h1 id="view-title" tabIndex={-1} className="text-2xl font-semibold">
          Welcome to Modbusly
        </h1>
        <p>Connect to a Modbus TCP device or gateway to inspect it.</p>
      </div>

      {closed !== null && (
        <Alert variant="info">
          <Info aria-hidden="true" />
          <AlertTitle>
            Disconnected from {formatAddress(closed)}, unit {closed.unitId}.
          </AlertTitle>
          <AlertDescription>
            <div className="mt-2 flex flex-wrap gap-2">
              <Button
                size="sm"
                onClick={() => {
                  onConnectAgain(closed)
                }}
              >
                Connect again…
              </Button>
              <Button size="sm" variant="ghost" onClick={onDismissClosed}>
                Dismiss
              </Button>
            </div>
          </AlertDescription>
        </Alert>
      )}

      <Button asChild size="lg">
        <Link href="/connections/new">
          <Plus aria-hidden="true" />
          New connection
        </Link>
      </Button>

      {connections !== undefined && connections.length > 0 && (
        <section aria-labelledby="open-connections" className="space-y-2">
          <h2 id="open-connections" className="text-lg font-semibold">
            Open connections
          </h2>
          <ul className="divide-y rounded-lg border bg-card">
            {connections.map((c) => (
              <li key={c.id} className="flex flex-wrap items-center gap-x-4 gap-y-1 px-4 py-3">
                <Link href={connectionPath(c.id)} className="font-medium break-all underline-offset-4 hover:underline">
                  {c.name ?? <span className="font-mono">{formatAddress(c)}</span>}
                </Link>
                <span className="text-sm text-muted-foreground">
                  {c.name !== null && <><span className="font-mono">{formatAddress(c)}</span>, </>}unit {c.unitId}
                </span>
                <ConnectionStatus connection={c} className="text-sm" />
              </li>
            ))}
          </ul>
        </section>
      )}

      <section aria-labelledby="start-devices" className="space-y-2">
        <div className="flex flex-wrap items-baseline justify-between gap-x-4">
          <h2 id="start-devices" className="text-lg font-semibold">
            Devices
          </h2>
          <Link href="/devices" className="text-sm underline underline-offset-4">
            Manage devices
          </Link>
        </div>
        {devices}
      </section>

      <section aria-labelledby="start-recent" className="space-y-2">
        <h2 id="start-recent" className="text-lg font-semibold">
          Recent connections
        </h2>
        <p className="text-sm text-muted-foreground">
          Modbusly remembers the last 10 connections of this session until it stops. They are never saved to disk; save a
          device to keep settings.
        </p>
        {recent !== undefined && recent.length > 0 ? (
          <>
            <ul aria-labelledby="start-recent" className="divide-y rounded-lg border bg-card">
              {recent.map((r) => {
                const label = r.name ?? formatAddress(r)
                return (
                  <li key={`${r.host}:${String(r.port)}:${String(r.unitId)}`} className="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3">
                    <History aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" />
                    <div className="min-w-0 flex-1">
                      <p className={r.name === null ? 'font-mono font-medium break-all' : 'font-medium break-words'}>{label}</p>
                      <p className="text-sm break-all text-muted-foreground">
                        {r.name !== null && <><span className="font-mono">{formatAddress(r)}</span>, </>}unit {r.unitId}
                      </p>
                    </div>
                    <Button
                      size="sm"
                      variant="outline"
                      onClick={() => {
                        onConnectRecent(r)
                      }}
                    >
                      <Plug aria-hidden="true" />
                      Connect…{' '}
                      <span className="sr-only">
                        to {label}, unit {r.unitId}
                      </span>
                    </Button>
                  </li>
                )
              })}
            </ul>
            <Button size="sm" variant="ghost" onClick={onClearRecent} disabled={clearingRecent}>
              Clear recent connections
            </Button>
          </>
        ) : (
          <p className="text-sm">{recent === undefined ? 'Loading…' : 'None in this session yet.'}</p>
        )}
      </section>

      <section aria-labelledby="what-is-sent" className="space-y-2 text-muted-foreground">
        <h2 id="what-is-sent" className="text-lg font-semibold text-foreground">
          What connecting does
        </h2>
        <p>
          Connecting opens a TCP connection to the device and sends nothing else: Modbus has no handshake, and Modbusly
          never sends a request on its own. Every connection starts read-only.
        </p>
      </section>
    </section>
  )
}
