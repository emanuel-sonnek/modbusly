import { screen, within } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import { DEVICE_FILE, installFakeBackend, problem, device } from '@/test/fake-backend'
import { avoidedTerms, renderApp } from '@/test/render-app'

function main() {
  return within(screen.getByRole('main'))
}

describe('Devices', () => {
  it('lists the saved devices with their settings, and says they never enable writes', async () => {
    const backend = installFakeBackend()
    backend.devices.push(device({ name: 'Boiler room meter', reads: [{ label: 'Voltages', table: 'inputRegisters', address: 0, quantity: 6 }] }))
    renderApp('/devices')

    expect(await main().findByRole('link', { name: 'Boiler room meter' })).toHaveAttribute('href', `/devices/${backend.devices[0]?.id ?? ''}`)
    expect(main().getByText(/unit 1, 1 saved read/)).toHaveTextContent('192.0.2.40:502, unit 1, 1 saved read')
    expect(main().getByText(/never enable writes/)).toBeInTheDocument()
    expect(main().getByRole('button', { name: 'Connect… with Boiler room meter' })).toBeInTheDocument()
    expect(document.title).toBe('Devices – Modbusly')
    expect(document.body.textContent).not.toMatch(avoidedTerms)
  })

  it('says when there are none', async () => {
    installFakeBackend()
    renderApp('/devices')
    expect(await main().findByText(/No devices yet/)).toBeInTheDocument()
  })

  it('explains an unavailable device file with the reason Modbusly gave, and retries', async () => {
    const backend = installFakeBackend()
    let unavailable = true
    backend.override('GET /devices', () =>
      unavailable
        ? problem(503, 'devices_unavailable', 'device: device file unavailable: /home/u/.config/modbusly/devices.json: schemaVersion 9 is not supported')
        : new Response(JSON.stringify({ devices: [], file: DEVICE_FILE }), { status: 200 }),
    )
    const { user } = renderApp('/devices')

    const alert = await main().findByText('Devices are unavailable.')
    expect(alert.parentElement).toHaveTextContent(/schemaVersion 9 is not supported/)
    expect(alert.parentElement).toHaveTextContent(/Modbusly does not change a device file it cannot read/)
    unavailable = false
    await user.click(main().getByRole('button', { name: 'Retry' }))
    expect(await main().findByText(/No devices yet/)).toBeInTheDocument()
  })
})

describe('Where devices are stored', () => {
  const clipboard = Object.getOwnPropertyDescriptor(window.navigator, 'clipboard')
  afterEach(() => {
    if (clipboard !== undefined) {
      Object.defineProperty(window.navigator, 'clipboard', clipboard)
    }
  })

  it('shows the device file Modbusly reports, also before the first device is saved', async () => {
    installFakeBackend()
    renderApp('/devices')

    const line = await main().findByText(/^Stored in/)
    expect(line).toHaveTextContent(`Stored in ${DEVICE_FILE} on the computer that runs Modbusly.`)
    expect(main().getByText(/To back up your devices, copy this file/)).toBeInTheDocument()
    expect(main().getByText(/No devices yet/)).toBeInTheDocument()
  })

  it('copies the path and says so', async () => {
    installFakeBackend()
    const { user } = renderApp('/devices')

    await user.click(await main().findByRole('button', { name: 'Copy path' }))

    expect(await window.navigator.clipboard.readText()).toBe(DEVICE_FILE)
    expect(main().getByText('Path copied.')).toHaveAttribute('aria-live', 'polite')
  })

  it('says when the path could not be copied', async () => {
    installFakeBackend()
    const { user } = renderApp('/devices')
    Object.defineProperty(window.navigator, 'clipboard', {
      configurable: true,
      value: { writeText: () => Promise.reject(new DOMException('Denied', 'NotAllowedError')) },
    })

    await user.click(await main().findByRole('button', { name: 'Copy path' }))

    expect(await main().findByText('The path could not be copied. Select it and copy it instead.')).toBeInTheDocument()
  })

  it('offers no Copy path without the Clipboard API, as on a remote http origin', async () => {
    installFakeBackend()
    renderApp('/devices')
    Object.defineProperty(window.navigator, 'clipboard', { configurable: true, value: undefined })

    // Rendered after the clipboard went away: the device list arrives later.
    expect(await main().findByText(/^Stored in/)).toHaveTextContent(DEVICE_FILE)
    expect(main().queryByRole('button', { name: 'Copy path' })).not.toBeInTheDocument()
  })

  it('shows no path when devices are unavailable; the alert explains instead', async () => {
    const backend = installFakeBackend()
    backend.override('GET /devices', () => problem(503, 'devices_unavailable', 'device: device file unavailable: no configuration directory'))
    renderApp('/devices')

    expect(await main().findByText('Devices are unavailable.')).toBeInTheDocument()
    expect(main().queryByText(/^Stored in/)).not.toBeInTheDocument()
  })
})

describe('Device form', () => {
  // Many user-event steps: a longer limit, so that a loaded machine does not fail it (docs/validation.md).
  it('saves a new device from the new connection form, then adds saved reads without any connection', { timeout: 15_000 }, async () => {
    const backend = installFakeBackend()
    const { user } = renderApp('/devices')
    await user.click(await main().findByRole('link', { name: 'New device' }))
    expect(window.location.pathname).toBe('/connections/new')
    expect(main().getByText('Save the device to add saved reads.')).toBeInTheDocument()

    await user.type(main().getByRole('textbox', { name: /^Name/ }), 'Boiler room meter')
    await user.type(main().getByRole('textbox', { name: /^Host/ }), '192.0.2.40')
    await user.clear(main().getByRole('textbox', { name: /^Unit identifier/ }))
    await user.type(main().getByRole('textbox', { name: /^Unit identifier/ }), '1')
    await user.click(main().getByRole('button', { name: 'Save device…' }))
    await user.click(within(screen.getByRole('dialog', { name: 'Save as a device' })).getByRole('button', { name: 'Save device' }))
    expect(await main().findByText('Saved the new device Boiler room meter.')).toBeInTheDocument()
    const id = backend.devices[0]?.id ?? ''
    expect(window.location.pathname).toBe(`/devices/${id}`)

    await user.click(main().getByRole('button', { name: 'Add saved read' }))
    expect(main().getByRole('textbox', { name: 'Label of saved read 1' })).toHaveFocus()
    await user.keyboard('Device name')
    expect(main().getByRole('combobox', { name: 'Data table of saved read 1' })).toHaveValue('holdingRegisters')
    await user.clear(main().getByRole('textbox', { name: 'Start address of saved read 1' }))
    await user.type(main().getByRole('textbox', { name: 'Start address of saved read 1' }), '52')
    expect(main().getByRole('textbox', { name: 'Quantity of saved read 1' })).toHaveValue('10')
    await user.click(main().getByRole('button', { name: 'Add saved read' }))
    await user.keyboard('Voltages')
    await user.selectOptions(main().getByRole('combobox', { name: 'Data table of saved read 2' }), 'Input registers')
    await user.clear(main().getByRole('textbox', { name: 'Quantity of saved read 2' }))
    await user.type(main().getByRole('textbox', { name: 'Quantity of saved read 2' }), '6')
    await user.click(main().getByRole('button', { name: 'Save' }))

    expect(await main().findByText('Saved the device Boiler room meter.')).toBeInTheDocument()
    expect(window.location.pathname).toBe(`/devices/${id}`)
    // Saving sends nothing to any server: the only requests are the two saves.
    expect(backend.actions()).toEqual([
      expect.objectContaining({ method: 'POST', path: '/devices' }),
      expect.objectContaining({
        method: 'PUT',
        path: `/devices/${id}`,
        body: {
          name: 'Boiler room meter',
          host: '192.0.2.40',
          port: 502,
          unitId: 1,
          connectTimeoutMs: 3000,
          responseTimeoutMs: 2000,
          reads: [
            { label: 'Device name', table: 'holdingRegisters', address: 52, quantity: 10 },
            { label: 'Voltages', table: 'inputRegisters', address: 0, quantity: 6 },
          ],
        },
      }),
    ])
  })

  it('opens with focus on the name when the device is chosen by its name', async () => {
    const backend = installFakeBackend()
    backend.devices.push(device())
    const { user } = renderApp('/devices')
    await user.click(await main().findByRole('link', { name: 'Boiler room meter' }))
    expect(main().getByRole('heading', { level: 1, name: 'Boiler room meter' })).toBeInTheDocument()
    expect(main().getByRole('textbox', { name: /^Name/ })).toHaveFocus()
    expect(main().getByRole('button', { name: 'Connect' })).toBeInTheDocument()
    expect(main().getByRole('button', { name: 'Delete…' })).toBeInTheDocument()
  })

  it('shows every problem in a summary that links to its field, and saves nothing', async () => {
    const backend = installFakeBackend()
    const d = device()
    backend.devices.push(d)
    const { user } = renderApp(`/devices/${d.id}`)
    await user.clear(await main().findByRole('textbox', { name: /^Name/ }))
    await user.click(main().getByRole('button', { name: 'Add saved read' }))
    await user.click(main().getByRole('button', { name: 'Add saved read' }))
    await user.type(main().getByRole('textbox', { name: 'Label of saved read 1' }), 'Name')
    await user.clear(main().getByRole('textbox', { name: 'Quantity of saved read 1' }))
    await user.type(main().getByRole('textbox', { name: 'Quantity of saved read 1' }), '126')
    await user.type(main().getByRole('textbox', { name: 'Label of saved read 2' }), 'name')

    await user.click(main().getByRole('button', { name: 'Save' }))

    const summary = main().getByText('Check 3 fields').closest('[tabindex="-1"]')
    expect(summary).toHaveFocus()
    const links = within(summary as HTMLElement).getAllByRole('link').map((l) => l.textContent)
    expect(links).toEqual([
      'Name: Enter a name.',
      'Saved read 1, quantity: Enter a whole number from 1 to 125: one request reads at most 125 holding registers.',
      'Saved read 2, label: Saved read 1 has this label already.',
    ])
    await user.click(within(summary as HTMLElement).getByRole('link', { name: /^Saved read 2, label/ }))
    expect(main().getByRole('textbox', { name: 'Label of saved read 2' })).toHaveFocus()
    expect(main().getByRole('textbox', { name: 'Label of saved read 2' })).toHaveAccessibleDescription(/Saved read 1 has this label already\./)
    expect(backend.actions()).toEqual([])
  })

  it('shows a name another device has on the name field', async () => {
    const backend = installFakeBackend()
    const d = device({ name: 'Boiler' })
    backend.devices.push(d, device({ name: 'Meter' }))
    const { user } = renderApp(`/devices/${d.id}`)
    const name = await main().findByRole('textbox', { name: /^Name/ })
    await user.clear(name)
    await user.type(name, 'METER')
    await user.click(main().getByRole('button', { name: 'Save' }))

    expect(await main().findByRole('link', { name: 'Name: Another device has this name. Choose another one.' })).toBeInTheDocument()
  })

  it('edits a device: removes a saved read and saves with PUT, staying on the device', async () => {
    const backend = installFakeBackend()
    const p = device({
      reads: [
        { label: 'A', table: 'coils', address: 1, quantity: 8 },
        { label: 'B', table: 'coils', address: 2, quantity: 16 },
      ],
    })
    backend.devices.push(p)
    const { user } = renderApp(`/devices/${p.id}`)

    expect(await main().findByRole('heading', { level: 1, name: 'Boiler room meter' })).toBeInTheDocument()
    expect(main().getByRole('textbox', { name: 'Label of saved read 2' })).toHaveValue('B')
    expect(main().getByRole('textbox', { name: 'Quantity of saved read 2' })).toHaveValue('16')
    await user.click(main().getByRole('button', { name: 'Remove saved read 1' }))
    expect(main().getByRole('textbox', { name: 'Label of saved read 1' })).toHaveFocus()
    expect(main().getByRole('textbox', { name: 'Label of saved read 1' })).toHaveValue('B')
    expect(screen.getByText('Saved read 1 removed.')).toBeInTheDocument()
    await user.click(main().getByRole('button', { name: 'Save' }))

    expect(await main().findByText('Saved the device Boiler room meter.')).toBeInTheDocument()
    expect(window.location.pathname).toBe(`/devices/${p.id}`)
    expect(backend.actions()).toEqual([
      expect.objectContaining({
        method: 'PUT',
        path: `/devices/${p.id}`,
        body: { name: p.name, host: p.host, port: 502, unitId: 1, connectTimeoutMs: 3000, responseTimeoutMs: 2000, reads: [{ label: 'B', table: 'coils', address: 2, quantity: 16 }] },
      }),
    ])
  })

  it('connects with the settings as shown, without saving them', async () => {
    const backend = installFakeBackend()
    const p = device({ host: '192.0.2.40', unitId: 1 })
    backend.devices.push(p)
    const { user } = renderApp(`/devices/${p.id}`)
    const unit = await main().findByRole('textbox', { name: /^Unit identifier/ })
    await user.clear(unit)
    await user.type(unit, '7')
    await user.click(main().getByRole('button', { name: 'Connect' }))

    await main().findByText(/, unit identifier 7$/)
    const actions = backend.actions()
    expect(actions).toHaveLength(1)
    expect(actions[0]).toMatchObject({ method: 'POST', path: '/connections', body: { deviceId: p.id, unitId: 7 } })
    expect(backend.devices[0]?.unitId).toBe(1)
  })

  it('deletes only after confirmation; the dialog opens with focus on Cancel', async () => {
    const backend = installFakeBackend()
    const p = device()
    backend.devices.push(p)
    const { user } = renderApp(`/devices/${p.id}`)

    await user.click(await main().findByRole('button', { name: 'Delete…' }))
    const dialog = screen.getByRole('alertdialog', { name: 'Delete this device?' })
    expect(within(dialog).getByRole('button', { name: 'Cancel' })).toHaveFocus()
    expect(dialog).toHaveTextContent(/and its 0 saved reads are removed from this computer\. Open connections stay as they are\./)
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    expect(backend.actions()).toEqual([])

    await user.click(main().getByRole('button', { name: 'Delete…' }))
    await user.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Delete device' }))
    expect(await main().findByRole('status')).toHaveTextContent('Deleted the device Boiler room meter.')
    expect(window.location.pathname).toBe('/devices')
    expect(backend.actions()).toEqual([expect.objectContaining({ method: 'DELETE', path: `/devices/${p.id}` })])
    expect(backend.devices).toEqual([])
  })

  it('says when a device does not exist', async () => {
    installFakeBackend()
    renderApp(`/devices/${'f'.repeat(32)}`)
    expect(await main().findByRole('heading', { level: 1, name: 'Device not found' })).toBeInTheDocument()
  })

  it('has no separate page for a new device', async () => {
    installFakeBackend()
    renderApp('/devices/new')
    expect(await main().findByRole('heading', { level: 1, name: 'Page not found' })).toBeInTheDocument()
  })
})
