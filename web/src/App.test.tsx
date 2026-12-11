import { act, screen, waitFor, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { connection, installFakeBackend, problem } from '@/test/fake-backend'
import { avoidedTerms, renderApp } from '@/test/render-app'

describe('App shell', () => {
  it('shows exactly one level-one heading, naming the start view', async () => {
    installFakeBackend()
    renderApp()

    const headings = await screen.findAllByRole('heading', { level: 1 })
    expect(headings).toHaveLength(1)
    expect(headings[0]).toHaveTextContent('Welcome to Modbusly')
  })

  it('provides banner, navigation, main and contentinfo landmarks', async () => {
    installFakeBackend()
    renderApp()

    expect(screen.getByRole('banner')).toHaveTextContent('Modbusly')
    expect(screen.getByRole('navigation', { name: 'Main' })).toBeInTheDocument()
    expect(screen.getByRole('main')).toContainElement(screen.getByRole('heading', { level: 1 }))
    await waitFor(() => {
      expect(screen.getByRole('contentinfo')).toHaveTextContent('Local only')
    })
  })

  it('offers a skip link to the main content as the first tab stop', async () => {
    installFakeBackend()
    const { user } = renderApp()

    await user.tab()

    const skipLink = screen.getByRole('link', { name: 'Skip to main content' })
    expect(skipLink).toHaveFocus()
    expect(skipLink).toHaveAttribute('href', `#${screen.getByRole('main').id}`)
  })

  it('shows the version and the number of connections in the status bar', async () => {
    const backend = installFakeBackend()
    backend.connections.push(connection())
    renderApp()

    const footer = screen.getByRole('contentinfo')
    await waitFor(() => {
      expect(footer).toHaveTextContent('Version test')
    })
    expect(footer).toHaveTextContent('1 connection')
  })

  it('collapses the navigation behind a menu button that reports its state', async () => {
    installFakeBackend()
    const { user } = renderApp()

    const menu = screen.getByRole('button', { name: 'Menu' })
    expect(menu).toHaveAttribute('aria-expanded', 'false')
    expect(menu).toHaveAttribute('aria-controls', 'sidebar')

    await user.click(menu)
    expect(menu).toHaveAttribute('aria-expanded', 'true')

    // Navigating closes it again.
    await user.click(within(screen.getByRole('navigation', { name: 'Main' })).getByRole('link', { name: 'New connection' }))
    expect(screen.getByRole('button', { name: 'Menu' })).toHaveAttribute('aria-expanded', 'false')
  })

  it('uses none of the avoided terms of the glossary (T3)', async () => {
    installFakeBackend()
    renderApp()

    await screen.findByText('Version test')
    expect(document.body.textContent).not.toMatch(avoidedTerms)
  })
})

describe('Navigation', () => {
  it('opens the new connection form from the start screen and keeps the URL in step', async () => {
    installFakeBackend()
    const { user } = renderApp()

    await user.click(within(screen.getByRole('main')).getByRole('link', { name: 'New connection' }))

    expect(window.location.pathname).toBe('/connections/new')
    expect(screen.getByRole('heading', { level: 1, name: 'New connection' })).toBeInTheDocument()
    // Focus moves into the new view: its host field (workflows §1).
    expect(screen.getByRole('textbox', { name: /^Host/ })).toHaveFocus()
    await waitFor(() => {
      expect(document.title).toBe('New connection – Modbusly')
    })
  })

  it('follows the browser back button', async () => {
    installFakeBackend()
    const { user } = renderApp()
    await user.click(within(screen.getByRole('main')).getByRole('link', { name: 'New connection' }))

    act(() => {
      window.history.back()
    })

    expect(await screen.findByRole('heading', { level: 1, name: 'Welcome to Modbusly' })).toHaveFocus()
  })

  it('renders the view of the URL it was loaded with', async () => {
    const backend = installFakeBackend()
    const c = connection({ host: '10.0.0.15', unitId: 1 })
    backend.connections.push(c)
    renderApp(`/connections/${c.id}`)

    expect(await screen.findByRole('heading', { level: 1, name: '10.0.0.15:502' })).toBeInTheDocument()
  })

  it('shows a not-found view for unknown paths', () => {
    installFakeBackend()
    renderApp('/settings')

    expect(screen.getByRole('heading', { level: 1, name: 'Page not found' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Go to the start page' })).toHaveAttribute('href', '/')
  })

  it('marks the current page in the navigation', async () => {
    const backend = installFakeBackend()
    const c = connection()
    backend.connections.push(c)
    renderApp(`/connections/${c.id}`)

    const nav = screen.getByRole('navigation', { name: 'Main' })
    const current = await within(nav).findByRole('link', { current: 'page' })
    expect(current).toHaveAttribute('href', `/connections/${c.id}`)
    expect(current).toHaveTextContent('192.0.2.10:502')
    expect(current).toHaveTextContent('Connected')
  })
})

describe('Theme', () => {
  it('follows the system preference by default', async () => {
    installFakeBackend()
    window.__prefersDark = true
    renderApp()

    await waitFor(() => {
      expect(document.documentElement).toHaveClass('dark')
    })
    expect(screen.getByRole('button', { name: 'Theme: System' })).toBeInTheDocument()
  })

  it('applies and stores a chosen theme', async () => {
    installFakeBackend()
    const { user } = renderApp()

    await user.click(screen.getByRole('button', { name: 'Theme: System' }))
    await user.click(await screen.findByRole('menuitemradio', { name: 'Dark' }))

    expect(document.documentElement).toHaveClass('dark')
    expect(window.localStorage.getItem('modbusly.theme')).toBe('dark')
    expect(screen.getByRole('button', { name: 'Theme: Dark' })).toBeInTheDocument()
  })

  it('says in the open menu that the theme is stored in this browser only', async () => {
    installFakeBackend()
    const { user } = renderApp()

    await user.click(screen.getByRole('button', { name: 'Theme: System' }))
    const menu = await screen.findByRole('menu')

    expect(within(menu).getByText('Stored in this browser only.')).toBeInTheDocument()
    expect(menu).toHaveAccessibleDescription('Stored in this browser only.')
  })

  it('moves with the arrow keys only between the three choices, not to the note', async () => {
    installFakeBackend()
    const { user } = renderApp()

    screen.getByRole('button', { name: 'Theme: System' }).focus()
    await user.keyboard('{Enter}')
    expect(await screen.findByRole('menuitemradio', { name: 'System' })).toHaveFocus()
    await user.keyboard('{ArrowDown}{ArrowDown}{ArrowDown}')
    expect(screen.getByRole('menuitemradio', { name: 'Dark' })).toHaveFocus()
    await user.keyboard('{Enter}')

    expect(window.localStorage.getItem('modbusly.theme')).toBe('dark')
    expect(screen.getByRole('button', { name: 'Theme: Dark' })).toHaveFocus()
  })

  it('keeps a stored theme over the system preference', async () => {
    installFakeBackend()
    window.__prefersDark = true
    window.localStorage.setItem('modbusly.theme', 'light')
    renderApp()

    expect(screen.getByRole('button', { name: 'Theme: Light' })).toBeInTheDocument()
    await waitFor(() => {
      expect(document.documentElement).not.toHaveClass('dark')
    })
  })

  it('forgets the stored theme when System is chosen again', async () => {
    installFakeBackend()
    window.localStorage.setItem('modbusly.theme', 'dark')
    const { user } = renderApp()

    await user.click(screen.getByRole('button', { name: 'Theme: Dark' }))
    await user.click(await screen.findByRole('menuitemradio', { name: 'System' }))

    expect(window.localStorage.getItem('modbusly.theme')).toBeNull()
    expect(document.documentElement).not.toHaveClass('dark')
  })
})

describe('Backend and session states', () => {
  it('asks for the launch link when the API answers 401', async () => {
    const backend = installFakeBackend()
    backend.override('GET /status', () => problem(401, 'session_required', 'no valid session'))
    backend.override('GET /connections', () => problem(401, 'session_required', 'no valid session'))
    renderApp('/connections/new')

    expect(await screen.findByRole('heading', { level: 1, name: 'Open Modbusly with its launch link' })).toBeInTheDocument()
    expect(screen.getByText(/session\?token=/)).toBeInTheDocument()
    // Nothing to navigate to without a session.
    expect(screen.queryByRole('navigation')).not.toBeInTheDocument()
    expect(screen.queryByRole('textbox')).not.toBeInTheDocument()
  })

  it('says that Modbusly itself is unreachable and recovers on Retry', async () => {
    const backend = installFakeBackend()
    let down = true
    const realFetch = globalThis.fetch
    globalThis.fetch = (input, init) => (down ? Promise.reject(new TypeError('Failed to fetch')) : realFetch(input, init))
    const { user } = renderApp()

    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('Lost contact with Modbusly. Is it still running?')

    down = false
    backend.connections.push(connection())
    await user.click(within(alert).getByRole('button', { name: 'Retry' }))

    await waitFor(() => {
      expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    })
    expect(screen.getByRole('contentinfo')).toHaveTextContent('1 connection')
  })

  it('reports an answer it cannot interpret instead of rendering it', async () => {
    const backend = installFakeBackend()
    backend.override('GET /connections', () => new Response(JSON.stringify({ connections: [{ id: 1 }] }), { status: 200 }))
    renderApp()

    expect(await screen.findByRole('alert')).toHaveTextContent('Modbusly sent an answer this page does not understand.')
  })

  it('warns permanently while Modbusly is exposed on the network', async () => {
    const backend = installFakeBackend()
    backend.exposed = true
    renderApp()

    expect(await screen.findByText('Exposed on the network')).toBeInTheDocument()
    expect(screen.getByRole('contentinfo')).toHaveTextContent('Exposed on the network')
  })
})
