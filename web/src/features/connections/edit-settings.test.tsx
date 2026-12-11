import { screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import type { Connection } from '@/api/connections'
import type { Device } from '@/api/devices'
import { connection, device, installFakeBackend, problem } from '@/test/fake-backend'
import { avoidedTerms, renderApp } from '@/test/render-app'

function main() {
  return within(screen.getByRole('main'))
}

function dialog() {
  return within(screen.getByRole('dialog', { name: 'Edit connection settings' }))
}

async function open(overrides: Partial<Connection> = {}, devices: Device[] = []) {
  const backend = installFakeBackend()
  backend.devices.push(...devices)
  const c = connection(overrides)
  backend.connections.push(c)
  const app = renderApp(`/connections/${c.id}`)
  await main().findByRole('button', { name: 'Edit settings…' })
  return { backend, c, ...app }
}

describe('Edit settings of an open connection', () => {
  it('opens prefilled with focus on the host, and changes the unit identifier with one PATCH', async () => {
    const { backend, c, user } = await open({ unitId: 1, writeMode: 'enabled' })
    await user.click(main().getByRole('button', { name: 'Edit settings…' }))
    expect(dialog().getByRole('textbox', { name: /^Host/ })).toHaveFocus()
    expect(dialog().getByRole('textbox', { name: /^Host/ })).toHaveValue('192.0.2.10')
    expect(dialog().getByText(/A new host, port or unit identifier turns them off/)).toBeInTheDocument()
    const unit = dialog().getByRole('textbox', { name: /^Unit identifier/ })
    await user.clear(unit)
    await user.type(unit, '7')
    await user.click(dialog().getByRole('button', { name: 'Apply' }))

    expect(await main().findByText(/^Unit identifier 7$/)).toBeInTheDocument()
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(screen.getByText(/Connected with the new settings\. Writes were turned off: the connection is read-only\./)).toBeInTheDocument()
    expect(main().getByRole('button', { name: 'Enable writes…' })).toBeInTheDocument()
    expect(backend.actions()).toEqual([
      expect.objectContaining({
        method: 'PATCH',
        path: `/connections/${c.id}`,
        body: { name: '', host: '192.0.2.10', port: 502, unitId: 7, connectTimeoutMs: 3000, responseTimeoutMs: 2000 },
      }),
    ])
    expect(window.location.pathname).toBe(`/connections/${c.id}`)
    expect(document.body.textContent).not.toMatch(avoidedTerms)
  })

  it('checks the fields first and sends nothing for invalid input', async () => {
    const { backend, user } = await open()
    await user.click(main().getByRole('button', { name: 'Edit settings…' }))
    const port = dialog().getByRole('textbox', { name: /^Port/ })
    await user.clear(port)
    await user.type(port, '0')
    await user.click(dialog().getByRole('button', { name: 'Apply' }))
    expect(port).toHaveFocus()
    expect(port).toHaveAccessibleDescription(/Enter a whole number from 1 to 65535\./)
    expect(backend.actions()).toEqual([])
  })

  it('shows a value the backend refuses on its field', async () => {
    const { backend, c, user } = await open()
    backend.override(`PATCH /connections/${c.id}`, () => problem(400, 'invalid_field', 'is neither an IP address nor a host name', 'host'))
    await user.click(main().getByRole('button', { name: 'Edit settings…' }))
    await user.click(dialog().getByRole('button', { name: 'Apply' }))
    expect(await dialog().findByText('Modbusly refused this value: is neither an IP address nor a host name')).toBeInTheDocument()
    expect(dialog().getByRole('textbox', { name: /^Host/ })).toHaveFocus()
  })

  it('cancels without sending anything', async () => {
    const { backend, user } = await open()
    await user.click(main().getByRole('button', { name: 'Edit settings…' }))
    await user.click(dialog().getByRole('button', { name: 'Cancel' }))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(main().getByRole('button', { name: 'Edit settings…' })).toHaveFocus()
    expect(backend.actions()).toEqual([])
  })

  it('offers Also save to device, off by default, for a connection of a device, and saves only the settings', async () => {
    const d = device({ name: 'Boiler room meter', host: '192.0.2.10', unitId: 1, reads: [{ label: 'Device name', table: 'holdingRegisters', address: 52, quantity: 10 }] })
    const { backend, c, user } = await open({ deviceId: d.id, unitId: 1 }, [d])
    await user.click(main().getByRole('button', { name: 'Edit settings…' }))
    const save = dialog().getByRole('checkbox', { name: /^Also save to device Boiler room meter/ })
    expect(save).not.toBeChecked()
    const unit = dialog().getByRole('textbox', { name: /^Unit identifier/ })
    await user.clear(unit)
    await user.type(unit, '3')
    await user.click(save)
    await user.click(dialog().getByRole('button', { name: 'Apply' }))

    expect(await main().findByText(/^Unit identifier 3$/)).toBeInTheDocument()
    expect(screen.getByText(/Saved them to the device Boiler room meter\./)).toBeInTheDocument()
    expect(backend.actions()).toEqual([
      expect.objectContaining({ method: 'PATCH', path: `/connections/${c.id}` }),
      expect.objectContaining({
        method: 'PUT',
        path: `/devices/${d.id}`,
        body: { name: 'Boiler room meter', host: '192.0.2.10', port: 502, unitId: 3, connectTimeoutMs: 3000, responseTimeoutMs: 2000, reads: d.reads },
      }),
    ])
  })

  it('leaves the device as it is without Also save to device', async () => {
    const d = device({ unitId: 1 })
    const { backend, user } = await open({ deviceId: d.id, unitId: 1 }, [d])
    await user.click(main().getByRole('button', { name: 'Edit settings…' }))
    const unit = dialog().getByRole('textbox', { name: /^Unit identifier/ })
    await user.clear(unit)
    await user.type(unit, '3')
    await user.click(dialog().getByRole('button', { name: 'Apply' }))
    expect(await main().findByText(/^Unit identifier 3$/)).toBeInTheDocument()
    expect(backend.actions().map((a) => a.method)).toEqual(['PATCH'])
    expect(backend.devices[0]?.unitId).toBe(1)
  })

  it('offers no device option for a connection without a device', async () => {
    const { user } = await open()
    await user.click(main().getByRole('button', { name: 'Edit settings…' }))
    expect(dialog().queryByRole('checkbox')).not.toBeInTheDocument()
  })
})
