import { Menu, X } from 'lucide-react'
import type { ReactNode } from 'react'
import { Link } from '@/components/link'
import { ThemeMenu } from '@/components/theme-menu'
import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'

interface AppShellProps {
  /** Sidebar navigation; omitted when there is nothing to navigate (no session). */
  nav?: ReactNode
  /** Whether the navigation is shown below 768 px, where it collapses into a menu. */
  navOpen: boolean
  onNavOpenChange: (open: boolean) => void
  /** Persistent banners above the content (exposure, lost backend). */
  banners?: ReactNode
  statusBar: ReactNode
  children: ReactNode
}

/**
 * Layout regions of docs/ux/README.md: header, sidebar, main content and
 * status bar. Below 768 px the sidebar collapses behind a menu button and
 * opens above the content, so nothing needs horizontal scrolling.
 */
export function AppShell({ nav, navOpen, onNavOpenChange, banners, statusBar, children }: AppShellProps) {
  return (
    <div className="flex min-h-svh flex-col">
      <a
        href="#main"
        className="sr-only focus:not-sr-only focus:fixed focus:top-2 focus:left-2 focus:z-50 focus:rounded-md focus:bg-background focus:px-4 focus:py-2 focus:text-foreground"
      >
        Skip to main content
      </a>
      <header className="flex h-14 shrink-0 items-center gap-2 border-b bg-background px-2 sm:px-4">
        {nav !== undefined && (
          <Button
            variant="ghost"
            size="icon"
            className="md:hidden"
            aria-expanded={navOpen}
            aria-controls="sidebar"
            onClick={() => {
              onNavOpenChange(!navOpen)
            }}
          >
            {navOpen ? <X aria-hidden="true" /> : <Menu aria-hidden="true" />}
            <span className="sr-only">Menu</span>
          </Button>
        )}
        <Link href="/" className="flex items-center gap-2 rounded-md px-2 py-1 text-lg font-semibold">
          <img src="/favicon.svg" alt="" className="size-6" />
          Modbusly
        </Link>
        <div className="ml-auto">
          <ThemeMenu />
        </div>
      </header>
      {banners}
      <div className="flex min-h-0 flex-1 flex-col md:flex-row">
        {nav !== undefined && (
          <aside
            id="sidebar"
            className={cn(
              'shrink-0 border-b bg-sidebar text-sidebar-foreground md:block md:w-64 md:border-r md:border-b-0',
              navOpen ? 'block' : 'hidden',
            )}
          >
            {nav}
          </aside>
        )}
        <main id="main" tabIndex={-1} className="min-w-0 flex-1 px-4 py-6 focus-visible:outline-none md:px-8">
          <div className="mx-auto max-w-3xl">{children}</div>
        </main>
      </div>
      <footer className="border-t bg-background px-4 py-2 text-sm text-muted-foreground">{statusBar}</footer>
    </div>
  )
}
