import { CloudOff, Globe, Laptop, RefreshCw, TriangleAlert } from 'lucide-react'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'

/**
 * Modbusly itself does not answer (workflows §5, "Backend unreachable"),
 * as opposed to a device that does not answer.
 */
export function BackendUnreachableBanner({ onRetry, retrying }: { onRetry: () => void; retrying: boolean }) {
  return (
    <div className="border-b px-4 py-3">
      <Alert variant="destructive" role="alert">
        <CloudOff aria-hidden="true" />
        <AlertTitle>Lost contact with Modbusly. Is it still running?</AlertTitle>
        <AlertDescription>
          <p>
            The web page cannot reach the Modbusly program. Connections to devices are not affected by this message;
            they end only when Modbusly stops.
          </p>
          <Button className="mt-2" variant="outline" size="sm" onClick={onRetry} disabled={retrying}>
            <RefreshCw aria-hidden="true" className={retrying ? 'animate-spin' : undefined} />
            {retrying ? 'Retrying…' : 'Retry'}
          </Button>
        </AlertDescription>
      </Alert>
    </div>
  )
}

/** An answer of the API that the page cannot interpret, for example after an update. */
export function UnexpectedAnswerBanner({ message, onRetry }: { message: string; onRetry: () => void }) {
  return (
    <div className="border-b px-4 py-3">
      <Alert variant="destructive" role="alert">
        <TriangleAlert aria-hidden="true" />
        <AlertTitle>Modbusly sent an answer this page does not understand.</AlertTitle>
        <AlertDescription>
          <p>Reloading the page usually helps if Modbusly was updated. Details: {message}</p>
          <Button className="mt-2" variant="outline" size="sm" onClick={onRetry}>
            <RefreshCw aria-hidden="true" />
            Retry
          </Button>
        </AlertDescription>
      </Alert>
    </div>
  )
}

/** Permanent warning while Modbusly serves the network (--allow-remote; docs/security.md). */
export function ExposedBanner() {
  return (
    <div className="border-b px-4 py-3">
      <Alert variant="warning">
        <Globe aria-hidden="true" />
        <AlertTitle>Exposed on the network</AlertTitle>
        <AlertDescription>
          Modbusly was started with <code className="font-mono">--allow-remote</code>. Anyone on the network who has
          the launch link can use it, and the traffic is not encrypted.
        </AlertDescription>
      </Alert>
    </div>
  )
}

interface StatusBarProps {
  exposed: boolean | undefined
  version: string | undefined
  connectionCount: number | undefined
}

export function StatusBar({ exposed, version, connectionCount }: StatusBarProps) {
  return (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-1">
      {exposed === true ? (
        <span className="inline-flex items-center gap-1.5 text-warning">
          <Globe aria-hidden="true" className="size-4" />
          Exposed on the network at {window.location.host}
        </span>
      ) : (
        <span className="inline-flex items-center gap-1.5">
          <Laptop aria-hidden="true" className="size-4" />
          {exposed === false ? 'Local only' : 'Modbusly'} at {window.location.host}
        </span>
      )}
      {connectionCount !== undefined && (
        <span>
          {connectionCount === 1 ? '1 connection' : `${String(connectionCount)} connections`}
        </span>
      )}
      {version !== undefined && <span className="ml-auto">Version {version}</span>}
    </div>
  )
}
