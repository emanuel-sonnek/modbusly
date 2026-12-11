import { screen, waitFor, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import type { Connection } from '@/api/connections'
import { connection, installFakeBackend, problem } from '@/test/fake-backend'
import { avoidedTerms, renderApp } from '@/test/render-app'

function field(name: RegExp) {
  return screen.getByRole('textbox', { name })
}

function closestAlert(element: HTMLElement): HTMLElement {
  const alert = element.closest<HTMLElement>('[data-slot=alert]')
  if (alert === null) {
    throw new Error('not inside an alert')
  }
  return alert
}

function deferred<T>() {
  let resolve: (value: T) => void = () => undefined
  const promise = new Promise<T>((r) => {
    resolve = r
  })
  return { promise, resolve }
}

describe('New connection form', () => {
  it('offers the defaults of the API: port 502, unit identifier 255, timeouts 3 s and 2 s', async () => {
    installFakeBackend()
    const { user } = renderApp('/connections/new')

    expect(field(/^Host/)).toHaveValue('')
    expect(field(/^Port/)).toHaveValue('502')
    expect(field(/^Unit identifier/)).toHaveValue('255')
    await user.click(screen.getByRole('button', { name: 'Advanced: timeouts' }))
    expect(field(/^Connect timeout/)).toHaveValue('3')
    expect(field(/^Response timeout/)).toHaveValue('2')
  })

  it('links inline help to every field (L3)', async () => {
    installFakeBackend()
    const { user } = renderApp('/connections/new')
    await user.click(screen.getByRole('button', { name: 'Advanced: timeouts' }))

    expect(field(/^Unit identifier/)).toHaveAccessibleDescription(
      'Leave 255 for a device connected directly to the network. For a device behind a gateway, enter its address (1–247).',
    )
    expect(field(/^Port/)).toHaveAccessibleDescription('502 is the registered Modbus TCP port.')
    expect(field(/^Host/)).toHaveAccessibleDescription(/IP address \(IPv4 or IPv6\) or host name/)
    expect(field(/^Response timeout/)).toHaveAccessibleDescription(/Increase it for slow links such as radio or VPN/)
    expect(field(/^Connect timeout/)).toHaveAccessibleDescription(/0\.1 to 60 seconds/)
  })

  it('marks the host as required in text', () => {
    installFakeBackend()
    renderApp('/connections/new')

    expect(field(/^Host/)).toHaveAccessibleName('Host(required)')
    expect(field(/^Host/)).toBeRequired()
  })

  it('validates a field when it loses focus and links the error to it', async () => {
    installFakeBackend()
    const { user } = renderApp('/connections/new')

    await user.clear(field(/^Port/))
    await user.type(field(/^Port/), '70000')
    expect(field(/^Port/)).not.toHaveAttribute('aria-invalid', 'true')
    await user.tab()

    expect(field(/^Port/)).toHaveAttribute('aria-invalid', 'true')
    expect(field(/^Port/)).toHaveAccessibleDescription(/^Enter a whole number from 1 to 65535\./)
  })

  it('shows the error of a field left by clicking a button only after that click', async () => {
    installFakeBackend()
    const { user } = renderApp('/connections/new')
    await user.clear(field(/^Port/))
    await user.type(field(/^Port/), '0')

    // The error appears below the field and pushes the buttons down; shown
    // on pointer down, it would make the click miss.
    await user.click(screen.getByRole('button', { name: 'Advanced: timeouts' }))

    expect(field(/^Connect timeout/)).toBeInTheDocument()
    await waitFor(() => {
      expect(field(/^Port/)).toHaveAttribute('aria-invalid', 'true')
    })
  })

  it('moves focus to an error summary that links to each field, and sends nothing', async () => {
    const backend = installFakeBackend()
    const { user } = renderApp('/connections/new')
    await user.clear(field(/^Unit identifier/))
    await user.type(field(/^Unit identifier/), '300')

    await user.click(screen.getByRole('button', { name: 'Connect' }))

    const summary = closestAlert(screen.getByText('Check 2 fields'))
    expect(summary).toHaveFocus()
    const links = within(summary).getAllByRole('link')
    expect(links.map((l) => l.textContent)).toEqual([
      'Host: Enter the IP address or host name of the device.',
      'Unit identifier: Enter a whole number from 0 to 255.',
    ])
    await user.click(within(summary).getByRole('link', { name: /^Unit identifier/ }))
    expect(field(/^Unit identifier/)).toHaveFocus()
    expect(backend.actions()).toEqual([])
  })

  it('opens the advanced section when a timeout is invalid', async () => {
    installFakeBackend()
    const { user } = renderApp('/connections/new')
    await user.type(field(/^Host/), '192.0.2.10')
    await user.click(screen.getByRole('button', { name: 'Advanced: timeouts' }))
    await user.clear(field(/^Response timeout/))
    await user.type(field(/^Response timeout/), '90')
    await user.click(screen.getByRole('button', { name: 'Advanced: timeouts' }))
    expect(screen.queryByRole('textbox', { name: /^Response timeout/ })).not.toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Connect' }))
    await user.click(screen.getByRole('link', { name: /^Response timeout/ }))

    expect(field(/^Response timeout/)).toHaveFocus()
  })

  it('explains unit identifier 0 as broadcast', async () => {
    installFakeBackend()
    const { user } = renderApp('/connections/new')

    await user.clear(field(/^Unit identifier/))
    await user.type(field(/^Unit identifier/), '0')

    expect(screen.getByText(/Unit identifier 0 is the broadcast address on gateways/)).toBeInTheDocument()
  })

  it('connects and opens the connection, which is connected but not yet responding', async () => {
    const backend = installFakeBackend()
    const { user } = renderApp('/connections/new')
    // '[[' types one '[' (user-event key syntax).
    await user.type(field(/^Host/), '[[fd00::10]')
    await user.clear(field(/^Unit identifier/))
    await user.type(field(/^Unit identifier/), '1')

    await user.click(screen.getByRole('button', { name: 'Connect' }))

    expect(await screen.findByRole('heading', { level: 1, name: '[fd00::10]:502' })).toHaveFocus()
    expect(backend.actions()).toEqual([
      {
        method: 'POST',
        path: '/connections',
        contentType: 'application/json',
        body: { host: 'fd00::10', port: 502, unitId: 1, connectTimeoutMs: 3000, responseTimeoutMs: 2000 },
      },
    ])
    expect(within(screen.getByRole('main')).getByText('Connected, no response yet')).toBeInTheDocument()
    expect(within(screen.getByRole('main')).getAllByText('Read-only')[0]).toBeInTheDocument()
    expect(window.location.pathname).toBe(`/connections/${backend.connections[0]?.id ?? ''}`)
  })

  it('shows progress while connecting and sends one request for repeated clicks', async () => {
    const backend = installFakeBackend()
    const gate = deferred<Connection>()
    backend.connect = () => gate.promise
    const { user } = renderApp('/connections/new')
    await user.type(field(/^Host/), '192.0.2.10')

    await user.click(screen.getByRole('button', { name: 'Connect' }))

    const busy = screen.getByRole('button', { name: /Connecting…/ })
    expect(busy).toBeDisabled()
    expect(screen.getByRole('status')).toHaveTextContent('Connecting to 192.0.2.10:502…')
    await user.click(busy)
    await user.keyboard('{Enter}')
    expect(backend.actions()).toHaveLength(1)

    gate.resolve(connection())
    expect(await screen.findByRole('heading', { level: 1, name: '192.0.2.10:502' })).toBeInTheDocument()
  })

  it('explains a refused connection, keeps the input and removes the failed attempt', async () => {
    const backend = installFakeBackend()
    backend.connect = (s) =>
      connection({
        host: String(s.host),
        state: 'disconnected',
        lastError: 'client: connect to 192.0.2.10:502: dial tcp 192.0.2.10:502: connect: connection refused',
      })
    const { user } = renderApp('/connections/new')
    await user.type(field(/^Host/), '192.0.2.10')

    await user.click(screen.getByRole('button', { name: 'Connect' }))

    const failure = await screen.findByText('The device at 192.0.2.10:502 refused the connection.')
    const alert = closestAlert(failure)
    expect(alert).toHaveFocus()
    expect(alert).toHaveTextContent(/Likely cause: The port may be wrong/)
    expect(within(alert).getByText(/connect: connection refused/)).toBeInTheDocument()
    expect(field(/^Host/)).toHaveValue('192.0.2.10')
    await waitFor(() => {
      expect(backend.actions().map((r) => r.method)).toEqual(['POST', 'DELETE'])
    })
    expect(backend.connections).toEqual([])

    await user.click(within(alert).getByRole('button', { name: 'Check port' }))
    expect(field(/^Port/)).toHaveFocus()
  })

  it('offers Edit host for a name that cannot be resolved', async () => {
    const backend = installFakeBackend()
    backend.connect = () => connection({ state: 'disconnected', lastError: 'dial tcp: lookup plc-1: no such host' })
    const { user } = renderApp('/connections/new')
    await user.type(field(/^Host/), 'plc-1')
    await user.click(screen.getByRole('button', { name: 'Connect' }))

    await user.click(await screen.findByRole('button', { name: 'Edit host' }))

    expect(field(/^Host/)).toHaveFocus()
    expect(screen.getByText('plc-1 could not be found.')).toBeInTheDocument()
  })

  it('tries again with Try again after a connect timeout', async () => {
    const backend = installFakeBackend()
    backend.connect = () =>
      connection({ state: 'disconnected', lastError: 'client: connect timeout after 3s: dial tcp 192.0.2.10:502: i/o timeout' })
    const { user } = renderApp('/connections/new')
    await user.type(field(/^Host/), '192.0.2.10')
    await user.click(screen.getByRole('button', { name: 'Connect' }))
    expect(await screen.findByText('No answer from 192.0.2.10:502 within 3 s.')).toBeInTheDocument()

    backend.connect = () => connection()
    await user.click(screen.getByRole('button', { name: 'Try again' }))

    expect(await screen.findByRole('heading', { level: 1, name: '192.0.2.10:502' })).toBeInTheDocument()
  })

  it('cancels an attempt at once and closes whatever the attempt produced', async () => {
    const backend = installFakeBackend()
    const gate = deferred<Connection>()
    backend.connect = () => gate.promise
    const { user } = renderApp('/connections/new')
    await user.type(field(/^Host/), '192.0.2.10')
    await user.click(screen.getByRole('button', { name: 'Connect' }))

    await user.click(screen.getByRole('button', { name: 'Cancel attempt' }))

    expect(screen.getByRole('button', { name: 'Connect' })).toHaveFocus()
    expect(screen.getByRole('status')).toHaveTextContent('Connection attempt cancelled.')
    gate.resolve(connection())
    await waitFor(() => {
      expect(backend.actions().map((r) => r.method)).toEqual(['POST', 'DELETE'])
    })
    expect(window.location.pathname).toBe('/connections/new')
  })

  it('shows a field the backend refused on that field', async () => {
    const backend = installFakeBackend()
    backend.override('POST /connections', () => problem(400, 'invalid_field', 'address "x:502": "x" is neither…', 'host'))
    const { user } = renderApp('/connections/new')
    await user.type(field(/^Host/), 'plc')

    await user.click(screen.getByRole('button', { name: 'Connect' }))

    await waitFor(() => {
      expect(field(/^Host/)).toHaveAttribute('aria-invalid', 'true')
    })
    expect(field(/^Host/)).toHaveAccessibleDescription(/^Modbusly refused this value: address/)
    await user.type(field(/^Host/), 'x')
    expect(field(/^Host/)).not.toHaveAttribute('aria-invalid', 'true')
  })

  it('explains the connection limit', async () => {
    const backend = installFakeBackend()
    backend.override('POST /connections', () => problem(409, 'connection_limit', 'limit reached'))
    const { user } = renderApp('/connections/new')
    await user.type(field(/^Host/), 'plc')

    await user.click(screen.getByRole('button', { name: 'Connect' }))

    expect(await screen.findByText('This session has the maximum number of connections open.')).toBeInTheDocument()
  })

  it('says that nothing was sent when Modbusly does not answer', async () => {
    const backend = installFakeBackend()
    backend.override('POST /connections', () => Promise.reject(new TypeError('Failed to fetch')))
    const { user } = renderApp('/connections/new')
    await user.type(field(/^Host/), 'plc')

    await user.click(screen.getByRole('button', { name: 'Connect' }))

    expect(await screen.findByText('Modbusly did not answer. Nothing was sent.')).toBeInTheDocument()
    expect(field(/^Host/)).toHaveValue('plc')
  })

  it('keeps the input when the user leaves the form and comes back (F3)', async () => {
    installFakeBackend()
    const { user } = renderApp('/connections/new')
    await user.type(field(/^Host/), '10.0.0.15')

    await user.click(screen.getByRole('button', { name: 'Cancel' }))
    await user.click(within(screen.getByRole('main')).getByRole('link', { name: 'New connection' }))

    expect(field(/^Host/)).toHaveValue('10.0.0.15')
  })

  it('submits with Enter from a field', async () => {
    const backend = installFakeBackend()
    const { user } = renderApp('/connections/new')

    await user.type(field(/^Host/), '192.0.2.10{Enter}')

    expect(await screen.findByRole('heading', { level: 1, name: '192.0.2.10:502' })).toBeInTheDocument()
    expect(backend.actions()).toHaveLength(1)
  })

  it('uses none of the avoided terms of the glossary (T3)', async () => {
    installFakeBackend()
    const { user } = renderApp('/connections/new')
    await user.click(screen.getByRole('button', { name: 'Advanced: timeouts' }))
    await user.click(screen.getByRole('button', { name: 'Connect' }))

    expect(document.body.textContent).not.toMatch(avoidedTerms)
  })
})
