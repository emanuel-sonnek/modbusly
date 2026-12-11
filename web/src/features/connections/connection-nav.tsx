import { BookMarked, House, Plus } from 'lucide-react'
import type { ReactNode } from 'react'
import type { Connection } from '@/api/connections'
import { Link } from '@/components/link'
import { Button } from '@/components/ui/button'
import { formatAddress } from '@/features/connections/connection-errors'
import { ConnectionStatus } from '@/features/connections/connection-status'
import { connectionPath } from '@/lib/router'
import { cn } from '@/lib/utils'

interface ConnectionNavProps {
  connections: Connection[] | undefined
  pathname: string
}

function NavLink({ href, current, children }: { href: string; current: boolean; children: ReactNode }) {
  return (
    <Link
      href={href}
      aria-current={current ? 'page' : undefined}
      className={cn(
        'flex min-h-9 items-center gap-2 rounded-md px-2 py-1.5 text-sm hover:bg-sidebar-accent hover:text-sidebar-accent-foreground',
        current && 'bg-sidebar-accent font-medium text-sidebar-accent-foreground',
      )}
    >
      {children}
    </Link>
  )
}

/** Global navigation and the session's connections with their state. */
export function ConnectionNav({ connections, pathname }: ConnectionNavProps) {
  return (
    <nav aria-label="Main" className="flex flex-col gap-5 p-3">
      <ul>
        <li>
          <NavLink href="/" current={pathname === '/'}>
            <House aria-hidden="true" className="size-4" />
            Start
          </NavLink>
        </li>
        <li>
          <NavLink href="/devices" current={pathname === '/devices' || pathname.startsWith('/devices/')}>
            <BookMarked aria-hidden="true" className="size-4" />
            Devices
          </NavLink>
        </li>
      </ul>
      <div className="flex flex-col gap-1">
        <p id="nav-connections" className="px-2 text-xs font-semibold text-muted-foreground">
          Connections
        </p>
        {connections === undefined ? (
          <p className="px-2 text-sm text-muted-foreground">Loading…</p>
        ) : connections.length === 0 ? (
          <p className="px-2 text-sm text-muted-foreground">None open</p>
        ) : (
          <ul aria-labelledby="nav-connections" className="flex flex-col gap-0.5">
            {connections.map((c) => (
              <li key={c.id}>
                <NavLink
                  href={connectionPath(c.id)}
                  current={pathname === connectionPath(c.id) || pathname.startsWith(`${connectionPath(c.id)}/`)}
                >
                  <span className="flex min-w-0 flex-col">
                    <span className={cn('truncate text-sm', c.name === null && 'font-mono tabular-nums')}>{c.name ?? formatAddress(c)}</span>
                    <span className="flex flex-wrap items-center gap-x-2 text-xs">
                      <span className="text-muted-foreground">
                        {c.name !== null && <><span className="font-mono">{formatAddress(c)}</span>, </>}unit {c.unitId}
                      </span>
                      <ConnectionStatus connection={c} compact />
                    </span>
                  </span>
                </NavLink>
              </li>
            ))}
          </ul>
        )}
      </div>
      <Button asChild variant="outline" className="justify-start">
        <Link href="/connections/new" aria-current={pathname === '/connections/new' ? 'page' : undefined}>
          <Plus aria-hidden="true" />
          New connection
        </Link>
      </Button>
    </nav>
  )
}
