import { screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { connection, DEVICE_FILE, installFakeBackend, device, problem } from '@/test/fake-backend'
import { renderApp } from '@/test/render-app'

function main() {
  return within(screen.getByRole('main'))
}

describe('Connecting with saved settings', () => {
  it('connects with a device in two interactions from the start screen (E2), with its name and reference', async () => {
    const backend = installFakeBackend()
    const p = device({ name: 'Boiler room meter', host: '192.0.2.40', port: 1502, unitId: 3, responseTimeoutMs: 5000 })
    backend.devices.push(p)
    const { user } = renderApp('/')

    // 1: Connect… next to the device opens its form, the one form for settings.
    await user.click(await main().findByRole('button', { name: 'Connect… with Boiler room meter' }))
    expect(window.location.pathname).toBe(`/devices/${p.id}`)
    expect(main().getByRole('heading', { level: 1, name: 'Boiler room meter' })).toBeInTheDocument()
    expect(main().getByRole('textbox', { name: /^Host/ })).toHaveValue('192.0.2.40')
    expect(main().getByRole('textbox', { name: /^Name/ })).toHaveValue('Boiler room meter')
    expect(main().getByRole('button', { name: 'Connect' })).toHaveFocus()
    expect(backend.actions()).toEqual([])

    // 2: Enter on the focused Connect.
    await user.keyboard('{Enter}')

    expect(await main().findByText(/unit identifier 3$/)).toBeInTheDocument()
    expect(window.location.pathname).toMatch(/^\/connections\/[0-9a-f]{32}$/)
    expect(backend.actions()).toEqual([
      expect.objectContaining({
        method: 'POST',
        path: '/connections',
        body: { name: 'Boiler room meter', deviceId: p.id, host: '192.0.2.40', port: 1502, unitId: 3, connectTimeoutMs: 3000, responseTimeoutMs: 5000 },
      }),
    ])
    // The header names the connection; the address follows.
    expect(main().getByText(/unit identifier 3$/)).toHaveTextContent('192.0.2.40:1502, unit identifier 3')
    expect(within(screen.getByRole('navigation', { name: 'Main' })).getByRole('link', { name: /^Boiler room meter/ })).toBeInTheDocument()
  })

  it('offers recent connections, fills the form from one, and clears them on request', async () => {
    const backend = installFakeBackend()
    backend.recent = [
      { name: null, deviceId: null, host: '192.0.2.7', port: 502, unitId: 9, connectTimeoutMs: 1000, responseTimeoutMs: 2000, usedAt: '2026-10-29T12:00:00.000Z' },
    ]
    const { user } = renderApp('/')

    expect(await main().findByText(/never saved to disk/)).toBeInTheDocument()
    await user.click(await main().findByRole('button', { name: 'Connect… to 192.0.2.7:502, unit 9' }))
    expect(main().getByText('Settings of a recent connection.')).toBeInTheDocument()
    expect(main().getByRole('textbox', { name: /^Unit identifier/ })).toHaveValue('9')
    expect(main().getByRole('button', { name: 'Connect' })).toHaveFocus()

    await user.click(screen.getByRole('link', { name: 'Start' }))
    await user.click(await main().findByRole('button', { name: 'Clear recent connections' }))
    expect(await main().findByText('None in this session yet.')).toBeInTheDocument()
    expect(backend.actions()).toEqual([expect.objectContaining({ method: 'DELETE', path: '/recent-connections' })])
  })

  it('shows devices on the start screen with a link to manage them', async () => {
    const backend = installFakeBackend()
    backend.devices.push(device({ name: 'Pump station' }))
    renderApp('/')
    expect(await main().findByRole('link', { name: 'Pump station' })).toBeInTheDocument()
    expect(main().getByRole('link', { name: 'Manage devices' })).toHaveAttribute('href', '/devices')
  })
})

describe('Save device… in the new connection form', () => {
  function saveDialog() {
    return within(screen.getByRole('dialog', { name: 'Save as a device' }))
  }

  it('checks the settings first: invalid ones show in the form and open no dialog', async () => {
    const backend = installFakeBackend()
    const { user } = renderApp('/connections/new')
    await user.click(await main().findByRole('button', { name: 'Save device…' }))

    expect(main().getByRole('link', { name: /^Host: / })).toBeInTheDocument()
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(backend.actions()).toEqual([])
  })

  it('asks for the device name, prefilled with host:port and selected, and says where the device is stored', async () => {
    const backend = installFakeBackend()
    const { user } = renderApp('/connections/new')
    await user.type(await main().findByRole('textbox', { name: /^Host/ }), '192.0.2.10')
    await user.click(main().getByRole('button', { name: 'Save device…' }))

    const name = saveDialog().getByRole<HTMLInputElement>('textbox', { name: /^Device name/ })
    expect(name).toHaveValue('192.0.2.10:502')
    expect(name).toHaveFocus()
    expect([name.selectionStart, name.selectionEnd]).toEqual([0, '192.0.2.10:502'.length])
    expect(screen.getByRole('dialog', { name: 'Save as a device' })).toHaveAccessibleDescription(
      expect.stringContaining(`Stored on the computer that runs Modbusly, in ${DEVICE_FILE}, not in this browser.`),
    )
    expect(saveDialog().getByText(/unit identifier 255 as a device/)).toBeInTheDocument()
    expect(backend.actions()).toEqual([])
  })

  it("saves the settings under the dialog's name, opens the device with focus on the notice, and connects from there", async () => {
    const backend = installFakeBackend()
    const { user } = renderApp('/connections/new')
    await user.type(await main().findByRole('textbox', { name: /^Name/ }), 'Meter')
    await user.type(main().getByRole('textbox', { name: /^Host/ }), '192.0.2.10')
    await user.click(main().getByRole('button', { name: 'Save device…' }))
    expect(saveDialog().getByRole('textbox', { name: /^Device name/ })).toHaveValue('Meter')
    await user.keyboard('Meter 2{Enter}')

    const notice = await main().findByText('Saved the new device Meter 2.')
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(window.location.pathname).toBe(`/devices/${backend.devices[0]?.id ?? ''}`)
    expect(notice.closest('[data-autofocus]')).toHaveFocus()
    expect(main().getByRole('heading', { level: 1, name: 'Meter 2' })).toBeInTheDocument()
    // Saving never connects.
    expect(backend.actions()).toEqual([
      expect.objectContaining({
        method: 'POST',
        path: '/devices',
        body: { name: 'Meter 2', host: '192.0.2.10', port: 502, unitId: 255, connectTimeoutMs: 3000, responseTimeoutMs: 2000, reads: [] },
      }),
    ])
    await user.click(main().getByRole('button', { name: 'Connect' }))
    await main().findByText(/, unit identifier 255$/)
    expect(backend.actions()[1]).toMatchObject({ method: 'POST', path: '/connections', body: { name: 'Meter 2', deviceId: backend.devices[0]?.id } })
  })

  it('saves nothing on Cancel or Escape, and returns focus to Save device…', async () => {
    const backend = installFakeBackend()
    const { user } = renderApp('/connections/new')
    await user.type(await main().findByRole('textbox', { name: /^Host/ }), '192.0.2.10')
    const button = main().getByRole('button', { name: 'Save device…' })

    await user.click(button)
    await user.click(saveDialog().getByRole('button', { name: 'Cancel' }))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(button).toHaveFocus()

    await user.keyboard('{Enter}')
    expect(saveDialog().getByRole('textbox', { name: /^Device name/ })).toHaveFocus()
    await user.keyboard('{Escape}')
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(button).toHaveFocus()
    expect(backend.actions()).toEqual([])
    expect(main().getByRole('textbox', { name: /^Host/ })).toHaveValue('192.0.2.10')
  })

  it("shows an empty or taken name on the dialog's field, which keeps focus", async () => {
    const backend = installFakeBackend()
    backend.devices.push(device({ name: 'Meter' }))
    const { user } = renderApp('/connections/new')
    await user.type(await main().findByRole('textbox', { name: /^Host/ }), '192.0.2.10')
    await user.click(main().getByRole('button', { name: 'Save device…' }))
    const name = saveDialog().getByRole('textbox', { name: /^Device name/ })

    await user.clear(name)
    await user.click(saveDialog().getByRole('button', { name: 'Save device' }))
    expect(name).toHaveAccessibleDescription(expect.stringContaining('Enter a name for the device.'))
    expect(name).toHaveFocus()
    expect(backend.actions()).toEqual([])

    await user.type(name, 'meter{Enter}')
    expect(await saveDialog().findByText('Another device has this name. Choose another one.')).toBeInTheDocument()
    expect(name).toHaveAttribute('aria-invalid', 'true')
    expect(name).toHaveFocus()
    expect(backend.devices).toHaveLength(1)
  })

  it('shows in the dialog when devices are unavailable, and saves nothing', async () => {
    const backend = installFakeBackend()
    backend.override('POST /devices', () => problem(503, 'devices_unavailable', 'device: device file unavailable: read-only file system'))
    const { user } = renderApp('/connections/new')
    await user.type(await main().findByRole('textbox', { name: /^Host/ }), '192.0.2.10')
    await user.click(main().getByRole('button', { name: 'Save device…' }))
    await user.click(saveDialog().getByRole('button', { name: 'Save device' }))

    expect(await saveDialog().findByText('Devices are unavailable. Nothing was saved.')).toBeInTheDocument()
    expect(saveDialog().getByText(/read-only file system/)).toBeInTheDocument()
    expect(backend.devices).toEqual([])
    expect(window.location.pathname).toBe('/connections/new')
  })

  it('names devices.json without a path while the path is not known, and still saves', async () => {
    const backend = installFakeBackend()
    backend.override('GET /devices', () => problem(503, 'devices_unavailable', 'device: device file unavailable: no configuration directory'))
    const { user } = renderApp('/connections/new')
    await user.type(await main().findByRole('textbox', { name: /^Host/ }), '192.0.2.10')
    await user.click(main().getByRole('button', { name: 'Save device…' }))

    expect(screen.getByRole('dialog', { name: 'Save as a device' })).toHaveAccessibleDescription(
      expect.stringContaining('Stored on the computer that runs Modbusly, in its device file devices.json, not in this browser.'),
    )
    await user.click(saveDialog().getByRole('button', { name: 'Save device' }))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(backend.actions()).toMatchObject([{ method: 'POST', path: '/devices', body: { name: '192.0.2.10:502' } }])
  })

  it('starts the next new form empty after saving', async () => {
    installFakeBackend()
    const { user } = renderApp('/connections/new')
    await user.type(await main().findByRole('textbox', { name: /^Name/ }), 'Meter 3')
    await user.type(main().getByRole('textbox', { name: /^Host/ }), '192.0.2.11')
    await user.click(main().getByRole('button', { name: 'Save device…' }))
    await user.click(saveDialog().getByRole('button', { name: 'Save device' }))
    await main().findByText('Saved the new device Meter 3.')
    await user.click(screen.getByRole('link', { name: 'New connection' }))
    expect(await main().findByRole('textbox', { name: /^Host/ })).toHaveValue('')
  })

  it('shows a connection without a name as host:port', async () => {
    const backend = installFakeBackend()
    const c = connection()
    backend.connections.push(c)
    renderApp(`/connections/${c.id}`)
    expect(await screen.findByRole('heading', { level: 1, name: '192.0.2.10:502' })).toBeInTheDocument()
  })
})
