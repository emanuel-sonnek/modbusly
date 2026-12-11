import { screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import type { Connection } from '@/api/connections'
import type { Device, SavedRead } from '@/api/devices'
import { matches } from '@/features/reading/saved-reads-list'
import { defaultLabel } from '@/features/reading/save-read-dialog'
import { connection, DEVICE_FILE, device, installFakeBackend, problem } from '@/test/fake-backend'
import { avoidedTerms, renderApp } from '@/test/render-app'

function main() {
  return within(screen.getByRole('main'))
}

function panel() {
  return within(screen.getByRole('region', { name: 'Read values' }))
}

function list() {
  return within(screen.getByRole('region', { name: 'Saved reads' }))
}

function dialog(name: string) {
  return within(screen.getByRole('dialog', { name }))
}

async function open(connectionOverrides: Partial<Connection> = {}, devices: Device[] = []) {
  const backend = installFakeBackend()
  backend.devices.push(...devices)
  const c = connection(connectionOverrides)
  backend.connections.push(c)
  const app = renderApp(`/connections/${c.id}`)
  await screen.findByRole('region', { name: 'Read values' })
  return { backend, c, ...app }
}

async function setRange(user: ReturnType<typeof renderApp>['user'], start: string, quantity: string) {
  await user.clear(panel().getByRole('textbox', { name: 'Start' }))
  await user.type(panel().getByRole('textbox', { name: 'Start' }), start)
  await user.clear(panel().getByRole('textbox', { name: 'Quantity' }))
  await user.type(panel().getByRole('textbox', { name: 'Quantity' }), quantity)
}

const deviceName: SavedRead = { label: 'Device name', table: 'holdingRegisters', address: 52, quantity: 10 }
const status: SavedRead = { label: 'Status', table: 'coils', address: 0, quantity: 16 }

describe('Saved reads of a connection without a device', () => {
  it('keeps a read with the connection: the label is the range, selected, and Enter saves it', async () => {
    const { backend, c, user } = await open()
    expect(list().getByText(/None yet/)).toBeInTheDocument()
    expect(list().getByText('Kept with this connection until you save it as a device.')).toBeInTheDocument()
    await setRange(user, '52', '10')
    await user.click(panel().getByRole('button', { name: 'Save read…' }))

    const label = dialog('Save this read').getByRole('textbox', { name: /^Label/ })
    expect(label).toHaveFocus()
    expect(label).toHaveValue('Holding registers 52–61')
    expect(dialog('Save this read').getByText(/Kept with this connection until you save it as a device; nothing is written to disk\./)).toBeInTheDocument()
    await user.keyboard('Device name{Enter}')

    expect(await list().findByRole('button', { name: /^Read Device name/ })).toBeInTheDocument()
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(backend.actions()).toEqual([
      expect.objectContaining({ method: 'PATCH', path: `/connections/${c.id}`, body: { reads: [deviceName] } }),
    ])
    expect(backend.devices).toEqual([])
    expect(document.body.textContent).not.toMatch(avoidedTerms)
  })

  it('reads a saved read once, and removes one', async () => {
    const { backend, c, user } = await open({ reads: [deviceName, status] })
    await user.click(list().getByRole('button', { name: /^Read Device name/ }))
    expect(await screen.findByRole('region', { name: 'Values' })).toBeInTheDocument()
    expect(panel().getByRole('textbox', { name: 'Start' })).toHaveValue('52')
    expect(backend.actions()).toEqual([
      expect.objectContaining({ method: 'POST', path: `/connections/${c.id}/read`, body: { functionCode: 3, address: 52, quantity: 10 } }),
    ])

    await user.click(list().getByRole('button', { name: 'Remove Device name' }))
    expect(await list().findByRole('button', { name: /^Read Status/ })).toBeInTheDocument()
    expect(list().queryByRole('button', { name: /^Read Device name/ })).not.toBeInTheDocument()
    expect(backend.actions()[1]).toMatchObject({ method: 'PATCH', path: `/connections/${c.id}`, body: { reads: [status] } })
  })

  it('saves the connection with its reads as a device; later reads go into the device at once', async () => {
    const { backend, c, user } = await open({ name: 'Pump', reads: [deviceName] })
    await user.click(main().getByRole('button', { name: 'Save…' }))
    const save = dialog('Save as a device')
    expect(save.getByRole('textbox', { name: /^Device name/ })).toHaveValue('Pump')
    expect(save.getByText(/and its saved read as a device/)).toBeInTheDocument()
    expect(screen.getByRole('dialog', { name: 'Save as a device' })).toHaveAccessibleDescription(
      expect.stringContaining(`Stored on the computer that runs Modbusly, in ${DEVICE_FILE}, not in this browser.`),
    )
    await user.click(save.getByRole('button', { name: 'Save device' }))

    expect(await list().findByText('Saved in the device Pump.')).toBeInTheDocument()
    expect(main().queryByRole('button', { name: 'Save…' })).not.toBeInTheDocument()
    const created = backend.devices[0]
    expect(created).toMatchObject({ name: 'Pump', host: c.host, port: c.port, unitId: c.unitId, reads: [deviceName] })
    expect(backend.actions()[1]).toMatchObject({ method: 'PATCH', path: `/connections/${c.id}`, body: { deviceId: created?.id, reads: [], name: 'Pump' } })

    await setRange(user, '0', '16')
    await user.click(panel().getByRole('button', { name: 'Save read…' }))
    await user.click(dialog('Save this read').getByRole('button', { name: 'Save read' }))
    expect(await list().findByRole('button', { name: /^Read Holding registers 0–15/ })).toBeInTheDocument()
    expect(backend.actions()[2]).toMatchObject({ method: 'PUT', path: `/devices/${created?.id ?? ''}` })
    expect(backend.devices[0]?.reads).toHaveLength(2)
  })

  it('prefills the device name with host:port and shows a taken name on the field', async () => {
    const { user } = await open({}, [device({ name: '192.0.2.10:502' })])
    await user.click(main().getByRole('button', { name: 'Save…' }))
    const save = dialog('Save as a device')
    expect(save.getByRole('textbox', { name: /^Device name/ })).toHaveValue('192.0.2.10:502')
    await user.click(save.getByRole('button', { name: 'Save device' }))
    expect(await save.findByText('Another device has this name. Choose another one.')).toBeInTheDocument()
  })

  it('asks before disconnecting with reads that are not saved; Cancel keeps everything', async () => {
    const { backend, user } = await open({ reads: [deviceName] })
    await user.click(main().getByRole('button', { name: 'Disconnect' }))
    const confirm = within(screen.getByRole('alertdialog', { name: 'Disconnect without saving?' }))
    expect(confirm.getByText(/1 saved read that is not saved in a device\. Disconnecting discards it\./)).toBeInTheDocument()
    expect(confirm.getByRole('button', { name: 'Cancel' })).toHaveFocus()
    await user.click(confirm.getByRole('button', { name: 'Cancel' }))
    expect(backend.actions()).toEqual([])

    await user.click(main().getByRole('button', { name: 'Disconnect' }))
    await user.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Disconnect without saving' }))
    expect(await screen.findByRole('heading', { level: 1, name: 'Welcome to Modbusly' })).toBeInTheDocument()
    expect(backend.actions()).toEqual([expect.objectContaining({ method: 'DELETE' })])
  })

  it('saves and then disconnects when Save… is chosen on the way to disconnecting', async () => {
    const { backend, user } = await open({ name: 'Meter', reads: [deviceName] })
    await user.click(main().getByRole('button', { name: 'Disconnect' }))
    await user.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Save…' }))
    await user.click(dialog('Save as a device').getByRole('button', { name: 'Save device' }))
    expect(await screen.findByRole('heading', { level: 1, name: 'Welcome to Modbusly' })).toBeInTheDocument()
    expect(backend.devices[0]).toMatchObject({ name: 'Meter', reads: [deviceName] })
    expect(backend.actions().map((a) => a.method)).toEqual(['POST', 'PATCH', 'DELETE'])
  })

  it('disconnects at once without reads', async () => {
    const { user } = await open()
    await user.click(main().getByRole('button', { name: 'Disconnect' }))
    expect(await screen.findByRole('heading', { level: 1, name: 'Welcome to Modbusly' })).toBeInTheDocument()
  })
})

describe('Saved reads of a connection of a device', () => {
  it('lists the device\'s reads and saves a new one into the device at once', async () => {
    const d = device({ name: 'Boiler room meter', reads: [status] })
    const { backend, user } = await open({ deviceId: d.id }, [d])
    expect(list().getByText('Saved in the device Boiler room meter.')).toBeInTheDocument()
    expect(main().queryByRole('button', { name: 'Save…' })).not.toBeInTheDocument()
    await setRange(user, '52', '10')
    await user.click(panel().getByRole('button', { name: 'Save read…' }))
    await user.clear(dialog('Save this read').getByRole('textbox', { name: /^Label/ }))
    await user.type(dialog('Save this read').getByRole('textbox', { name: /^Label/ }), 'Device name{Enter}')

    expect(await list().findByRole('button', { name: /^Read Device name/ })).toBeInTheDocument()
    expect(backend.actions()).toEqual([
      expect.objectContaining({ method: 'PUT', path: `/devices/${d.id}`, body: expect.objectContaining({ reads: [status, deviceName] }) as unknown }),
    ])
  })

  it('shows a taken label on the label field and keeps the read form', async () => {
    const d = device({ reads: [deviceName] })
    const { backend, user } = await open({ deviceId: d.id }, [d])
    backend.override(`PUT /devices/${d.id}`, () => problem(400, 'invalid_field', 'is the label of saved read 1 already', 'reads[1].label'))
    await setRange(user, '0', '4')
    await user.click(panel().getByRole('button', { name: 'Save read…' }))
    await user.type(dialog('Save this read').getByRole('textbox', { name: /^Label/ }), 'device name')
    await user.click(dialog('Save this read').getByRole('button', { name: 'Save read' }))
    expect(await dialog('Save this read').findByText('There is a saved read with this label already. Choose another one.')).toBeInTheDocument()
    await user.click(dialog('Save this read').getByRole('button', { name: 'Cancel' }))
    expect(panel().getByRole('textbox', { name: 'Quantity' })).toHaveValue('4')
  })

  it('says when the device was deleted meanwhile', async () => {
    const d = device()
    const { backend, user } = await open({ deviceId: d.id }, [d])
    backend.override(`PUT /devices/${d.id}`, () => problem(404, 'device_not_found', 'no device with this ID'))
    await user.click(panel().getByRole('button', { name: 'Save read…' }))
    await user.click(dialog('Save this read').getByRole('button', { name: 'Save read' }))
    expect(await dialog('Save this read').findByText('The device of this connection no longer exists.')).toBeInTheDocument()
  })
})

describe('The list of saved reads', () => {
  it('offers a filter from six reads on, by label, table and address', async () => {
    const reads: SavedRead[] = Array.from({ length: 6 }, (_, i) => ({ label: `Read ${String(i)}`, table: 'holdingRegisters', address: i * 10, quantity: 2 }))
    reads[5] = { label: 'Pump state', table: 'coils', address: 100, quantity: 8 }
    const { user } = await open({ reads })
    const filter = list().getByRole('searchbox', { name: 'Filter saved reads' })
    await user.type(filter, 'coils')
    expect(list().getAllByRole('button', { name: /^Read / })).toHaveLength(1)
    await user.clear(filter)
    await user.type(filter, 'nothing like this')
    expect(list().getByText('No saved read matches “nothing like this”.')).toBeInTheDocument()
  })

  it('shows no filter for fewer reads', async () => {
    await open({ reads: [deviceName] })
    expect(list().queryByRole('searchbox')).not.toBeInTheDocument()
  })

  it('matches every word of the filter', () => {
    expect(matches(deviceName, 'device 52')).toBe(true)
    expect(matches(deviceName, 'holding')).toBe(true)
    expect(matches(deviceName, 'coils')).toBe(false)
    expect(matches(deviceName, '  ')).toBe(true)
  })

  it('suggests the range as the label', () => {
    expect(defaultLabel({ table: 'holdingRegisters', address: 52, quantity: 10 })).toBe('Holding registers 52–61')
    expect(defaultLabel({ table: 'coils', address: 7, quantity: 1 })).toBe('Coils 7')
  })
})
