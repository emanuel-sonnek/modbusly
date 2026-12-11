// URL state with the History API (roadmap decision: no routing library).
// The URL names the view, so back, forward and reload work
// (docs/ux/README.md, navigation rules).
import { useSyncExternalStore } from 'react'

/** The views of a connection's workspace: everyday reading and writing, and diagnostics. */
export type ConnectionViewName = 'data' | 'diagnostics'

export type Route =
  | { name: 'start' }
  | { name: 'newConnection' }
  | { name: 'connection'; id: string; view: 'data' }
  | { name: 'connection'; id: string; view: 'diagnostics'; entry: number | null }
  | { name: 'devices' }
  | { name: 'device'; id: string }
  | { name: 'notFound' }

const NAVIGATE = 'modbusly:navigate'

export function parseRoute(pathname: string): Route {
  if (pathname === '/') {
    return { name: 'start' }
  }
  if (pathname === '/connections/new') {
    return { name: 'newConnection' }
  }
  if (pathname === '/devices') {
    return { name: 'devices' }
  }
  // Device IDs are 32 hexadecimal digits as well.
  const device = /^\/devices\/([0-9a-f]{32})$/.exec(pathname)
  if (device?.[1] !== undefined) {
    return { name: 'device', id: device[1] }
  }
  // Connection IDs are 32 hexadecimal digits (docs/api.md, conventions);
  // history entries are numbered from 1.
  const match = /^\/connections\/([0-9a-f]{32})(?:\/(diagnostics)(?:\/([1-9][0-9]{0,14}))?)?$/.exec(pathname)
  if (match?.[1] !== undefined) {
    if (match[2] === undefined) {
      return { name: 'connection', id: match[1], view: 'data' }
    }
    return { name: 'connection', id: match[1], view: 'diagnostics', entry: match[3] === undefined ? null : Number(match[3]) }
  }
  return { name: 'notFound' }
}

export function connectionPath(id: string): string {
  return `/connections/${id}`
}

/** The form of a saved device. */
export function devicePath(id: string): string {
  return `/devices/${id}`
}

/** The diagnostics view of a connection, with one history entry in the frame inspector if given. */
export function diagnosticsPath(id: string, entry?: number): string {
  return entry === undefined ? `/connections/${id}/diagnostics` : `/connections/${id}/diagnostics/${String(entry)}`
}

/** Shows path, adding a history entry unless replace is set. */
export function navigate(path: string, options: { replace?: boolean } = {}): void {
  if (options.replace) {
    window.history.replaceState(null, '', path)
  } else {
    window.history.pushState(null, '', path)
  }
  window.dispatchEvent(new Event(NAVIGATE))
}

function subscribe(onChange: () => void): () => void {
  window.addEventListener('popstate', onChange)
  window.addEventListener(NAVIGATE, onChange)
  return () => {
    window.removeEventListener('popstate', onChange)
    window.removeEventListener(NAVIGATE, onChange)
  }
}

function pathname(): string {
  return window.location.pathname
}

/** The current path; re-renders on navigation. */
export function usePathname(): string {
  return useSyncExternalStore(subscribe, pathname)
}
