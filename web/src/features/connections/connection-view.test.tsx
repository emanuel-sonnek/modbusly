import { screen, waitFor, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { connection, installFakeBackend, json, problem } from '@/test/fake-backend'
import { avoidedTerms, renderApp } from '@/test/render-app'

function main() {
  return within(screen.getByRole('main'))
}

describe('Connection view', () => {
  it('shows host, port, unit identifier, state, write mode and settings', async () => {
    const backend = installFakeBackend()
    const c = connection({ host: '10.0.0.15', port: 1502, unitId: 1, connectTimeoutMs: 500, discardedResponses: 2 })
    backend.connections.push(c)
    renderApp(`/connections/${c.id}`)

    expect(await main().findByRole('heading', { level: 1, name: '10.0.0.15:1502' })).toBeInTheDocument()
    expect(main().getByText('Unit identifier 1')).toBeInTheDocument()
    expect(main().getByText('Connected, no response yet')).toBeInTheDocument()
    expect(main().getAllByText('Read-only').length).toBeGreaterThan(0)
    const settings = main().getByRole('region', { name: 'Connection settings' })
    expect(within(settings).getByText('Connect timeout').nextElementSibling).toHaveTextContent('0.5 s')
    expect(within(settings).getByText('Late or unmatched responses').nextElementSibling).toHaveTextContent('2')
    expect(main().getByRole('region', { name: 'Read values' })).toBeInTheDocument()
  })

  it('shows Responding once the device has answered (S8)', async () => {
    const backend = installFakeBackend()
    const c = connection({ responding: true })
    backend.connections.push(c)
    renderApp(`/connections/${c.id}`)

    expect(await main().findByText('Responding')).toBeInTheDocument()
    expect(main().queryByText('Connected, no response yet')).not.toBeInTheDocument()
  })

  it('shows Writes enabled as a warning when the connection allows writes', async () => {
    const backend = installFakeBackend()
    const c = connection({ writeMode: 'enabled' })
    backend.connections.push(c)
    renderApp(`/connections/${c.id}`)

    expect((await main().findAllByText('Writes enabled'))[0]?.parentElement).toHaveClass('text-warning')
  })

  it('announces a lost connection assertively and reconnects', async () => {
    const backend = installFakeBackend()
    const c = connection({ state: 'lost', lastError: 'closed by the server: mbap: read MBAP header: EOF' })
    backend.connections.push(c)
    const { user } = renderApp(`/connections/${c.id}`)

    const alert = await main().findByRole('alert')
    expect(alert).toHaveTextContent('Connection lost: The device closed the connection.')
    expect(alert).toHaveTextContent(/Likely cause: The device may have restarted/)
    expect(main().getByRole('button', { name: 'Remove' })).toBeInTheDocument()

    await user.click(main().getByRole('button', { name: 'Reconnect' }))

    expect(await main().findByText('Connected, no response yet')).toBeInTheDocument()
    expect(main().queryByRole('alert')).not.toBeInTheDocument()
    expect(main().getByText('Connected to 192.0.2.10:502.')).toHaveAttribute('role', 'status')
    expect(backend.actions()).toEqual([expect.objectContaining({ method: 'POST', path: `/connections/${c.id}/reconnect` })])
  })

  it('explains a reconnect that failed', async () => {
    const backend = installFakeBackend()
    const c = connection({ state: 'lost', lastError: 'closed by the server: EOF' })
    backend.connections.push(c)
    backend.override(`POST /connections/${c.id}/reconnect`, () =>
      json(200, { ...c, state: 'disconnected', lastError: 'dial tcp 192.0.2.10:502: connect: connection refused' }),
    )
    const { user } = renderApp(`/connections/${c.id}`)

    await user.click(await main().findByRole('button', { name: 'Reconnect' }))

    expect(await main().findByText('The device at 192.0.2.10:502 refused the connection.')).toBeInTheDocument()
    expect(main().getByText('Disconnected')).toBeInTheDocument()
    expect(main().getByText('Could not connect to 192.0.2.10:502.')).toHaveAttribute('role', 'status')
  })

  it('shows an error when Modbusly does not answer a reconnect', async () => {
    const backend = installFakeBackend()
    const c = connection({ state: 'lost', lastError: 'closed by the server: EOF' })
    backend.connections.push(c)
    backend.override(`POST /connections/${c.id}/reconnect`, () => Promise.reject(new TypeError('Failed to fetch')))
    const { user } = renderApp(`/connections/${c.id}`)

    await user.click(await main().findByRole('button', { name: 'Reconnect' }))

    expect(await main().findByText('Reconnecting failed.')).toBeInTheDocument()
    expect(main().getByText(/Modbusly did not answer/)).toBeInTheDocument()
  })

  it('disconnects, returns to the start screen and offers to connect again with the same settings', async () => {
    const backend = installFakeBackend()
    const c = connection({ host: '10.0.0.15', unitId: 1, responseTimeoutMs: 5000 })
    backend.connections.push(c)
    const { user } = renderApp(`/connections/${c.id}`)

    await user.click(await main().findByRole('button', { name: 'Disconnect' }))

    expect(await screen.findByRole('heading', { level: 1, name: 'Welcome to Modbusly' })).toHaveFocus()
    expect(backend.actions()).toEqual([expect.objectContaining({ method: 'DELETE', path: `/connections/${c.id}` })])
    expect(main().getByText('Disconnected from 10.0.0.15:502, unit 1.')).toBeInTheDocument()
    expect(within(screen.getByRole('navigation', { name: 'Main' })).getByText('None open')).toBeInTheDocument()

    await user.click(main().getByRole('button', { name: 'Connect again…' }))

    expect(screen.getByRole('textbox', { name: /^Host/ })).toHaveValue('10.0.0.15')
    expect(screen.getByRole('textbox', { name: /^Unit identifier/ })).toHaveValue('1')
    expect(screen.getByRole('textbox', { name: /^Response timeout/ })).toHaveValue('5')
    // Nothing is sent until the user connects.
    expect(backend.actions()).toHaveLength(1)
  })

  it('reports a failed disconnect', async () => {
    const backend = installFakeBackend()
    const c = connection()
    backend.connections.push(c)
    backend.override(`DELETE /connections/${c.id}`, () => problem(500, 'internal_error', 'internal error'))
    const { user } = renderApp(`/connections/${c.id}`)

    await user.click(await main().findByRole('button', { name: 'Disconnect' }))

    expect(await main().findByText('Disconnect failed.')).toBeInTheDocument()
    expect(window.location.pathname).toBe(`/connections/${c.id}`)
  })

  it('says when the connection does not exist in this session', async () => {
    installFakeBackend()
    renderApp(`/connections/${'f'.repeat(32)}`)

    expect(await screen.findByRole('heading', { level: 1, name: 'Connection not found' })).toBeInTheDocument()
  })

  it('shows a loss detected by the periodic refresh', async () => {
    const backend = installFakeBackend()
    const c = connection()
    backend.connections.push(c)
    renderApp(`/connections/${c.id}`)
    await main().findByText('Connected, no response yet')

    backend.connections[0] = { ...c, state: 'lost', lastError: 'closed by the server: EOF' }

    expect(await main().findByRole('alert', {}, { timeout: 4000 })).toHaveTextContent('Connection lost')
  })

  it('uses none of the avoided terms of the glossary (T3)', async () => {
    const backend = installFakeBackend()
    const c = connection({ state: 'lost', lastError: 'closed by the server: EOF' })
    backend.connections.push(c)
    renderApp(`/connections/${c.id}`)

    await main().findByRole('alert')
    await waitFor(() => {
      expect(document.body.textContent).not.toMatch(avoidedTerms)
    })
  })
})
