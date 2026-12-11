import { describe, expect, it } from 'vitest'
import type { DeviceTable } from '@/api/devices'
import {
  deviceFormOf,
  emptyDeviceForm,
  errorOrder,
  hasErrors,
  locateApiField,
  newReadRow,
  toDraft,
  validateDevice,
  type DeviceFormValues,
} from '@/lib/device-form'
import { device } from '@/test/fake-backend'

/** label, table, start address, quantity, as typed */
type ReadInput = [string, DeviceTable, string, string]

function form(overrides: Partial<DeviceFormValues['settings']> = {}, reads: ReadInput[] = []): DeviceFormValues {
  return {
    settings: { ...emptyDeviceForm().settings, name: 'Meter', host: '192.0.2.10', ...overrides },
    reads: reads.map(([label, table, address, quantity]) => ({ ...newReadRow(), label, table, address, quantity })),
  }
}

function readErrors(values: DeviceFormValues) {
  const e = validateDevice(values)
  return values.reads.map((r) => e.reads[r.key])
}

describe('validateDevice', () => {
  it('accepts a device with settings and saved reads', () => {
    const values = form({}, [
      ['Device name', 'holdingRegisters', '52', '10'],
      ['Status bits', 'coils', '0', '2000'],
      ['Last register', 'inputRegisters', '65535', '1'],
    ])
    expect(hasErrors(validateDevice(values))).toBe(false)
  })

  it('requires a name, unlike the connection form', () => {
    expect(validateDevice(form({ name: '  ' })).settings).toEqual({ name: 'Enter a name.' })
  })

  it('checks the settings with the rules of the connection form', () => {
    const e = validateDevice(form({ host: 'plc 1', port: '0', unitId: '256', responseTimeout: '61' }))
    expect(Object.keys(e.settings)).toEqual(['host', 'port', 'unitId', 'responseTimeout'])
  })

  it('requires a label and a start address 0–65535', () => {
    const [a, b, c, d] = readErrors(
      form({}, [
        ['', 'coils', '1', '1'],
        ['B', 'coils', '65536', '1'],
        ['C', 'coils', '-1', '1'],
        ['D', 'coils', '#1', '1'],
      ]),
    )
    expect(a).toEqual({ label: 'Enter a label.' })
    expect(b).toEqual({ address: 'Enter an address from 0 to 65535.' })
    expect(c).toEqual({ address: 'Enter an address from 0 to 65535.' })
    expect(d).toEqual({ address: 'Enter an address from 0 to 65535.' })
  })

  it('limits the quantity to what one read request covers (APP §6.1–§6.4)', () => {
    const [registers, coils, zero, empty] = readErrors(
      form({}, [
        ['A', 'holdingRegisters', '0', '126'],
        ['B', 'coils', '0', '2001'],
        ['C', 'inputRegisters', '0', '0'],
        ['D', 'discreteInputs', '0', ''],
      ]),
    )
    expect(registers).toEqual({ quantity: 'Enter a whole number from 1 to 125: one request reads at most 125 holding registers.' })
    expect(coils).toEqual({ quantity: 'Enter a whole number from 1 to 2000: one request reads at most 2000 coils.' })
    expect(zero).toEqual({ quantity: 'Enter a whole number from 1 to 125: one request reads at most 125 input registers.' })
    expect(empty).toEqual({ quantity: 'Enter a whole number from 1 to 2000: one request reads at most 2000 discrete inputs.' })
  })

  it('refuses a range beyond address 65535', () => {
    const [beyond] = readErrors(form({}, [['A', 'holdingRegisters', '65530', '10']]))
    expect(beyond).toEqual({ quantity: 'From address 65530, at most 6 holding registers fit: the last address is 65535.' })
  })

  it('refuses a label twice, naming the first saved read, but allows the same range under another label', () => {
    const [, again, sameRange] = readErrors(
      form({}, [
        ['Name', 'holdingRegisters', '52', '10'],
        ['name ', 'coils', '0', '1'],
        ['Name again', 'holdingRegisters', '52', '10'],
      ]),
    )
    expect(again).toEqual({ label: 'Saved read 1 has this label already.' })
    expect(sameRange).toBeUndefined()
  })

  it('refuses more than 256 saved reads', () => {
    const reads = Array.from({ length: 257 }, (_, i): ReadInput => [`R${String(i)}`, 'holdingRegisters', String(i), '1'])
    expect(validateDevice(form({}, reads)).list).toBe('A device holds at most 256 saved reads.')
  })
})

describe('errorOrder', () => {
  it('lists settings first, then the saved reads in order', () => {
    const values = form({ name: '' }, [['', 'coils', 'x', '0']])
    const order = errorOrder(values, validateDevice(values))
    expect(order.map((l) => (l.kind === 'setting' ? l.field : `${String(l.index)}.${l.field}`))).toEqual([
      'name',
      '0.label',
      '0.address',
      '0.quantity',
    ])
  })
})

describe('toDraft', () => {
  it('converts the input into what the API saves, trimmed, with milliseconds', () => {
    const values = form({ name: ' Meter ', host: ' [fd00::10] ', connectTimeout: '0,5' }, [[' Device name ', 'holdingRegisters', ' 52 ', ' 10 ']])
    expect(toDraft(values)).toEqual({
      name: 'Meter',
      host: 'fd00::10',
      port: 502,
      unitId: 255,
      connectTimeoutMs: 500,
      responseTimeoutMs: 2000,
      reads: [{ label: 'Device name', table: 'holdingRegisters', address: 52, quantity: 10 }],
    })
  })

  it('throws on invalid input instead of saving it', () => {
    expect(() => toDraft(form({ name: '' }))).toThrow('invalid device')
  })

  it('gives a saved device back unchanged', () => {
    const d = device({ reads: [{ label: 'Device name', table: 'holdingRegisters', address: 52, quantity: 10 }] })
    expect(toDraft(deviceFormOf(d))).toEqual({
      name: d.name,
      host: d.host,
      port: d.port,
      unitId: d.unitId,
      connectTimeoutMs: d.connectTimeoutMs,
      responseTimeoutMs: d.responseTimeoutMs,
      reads: d.reads,
    })
  })
})

describe('newReadRow', () => {
  it('starts a new saved read at holding register 0 with 10 registers, like the read form', () => {
    expect(newReadRow()).toMatchObject({ label: '', table: 'holdingRegisters', address: '0', quantity: '10' })
  })
})

describe('locateApiField', () => {
  it('finds settings and fields of saved reads of the API', () => {
    const values = form({}, [
      ['A', 'coils', '1', '1'],
      ['B', 'coils', '2', '1'],
    ])
    expect(locateApiField(values, 'responseTimeoutMs')).toEqual({ kind: 'setting', field: 'responseTimeout' })
    expect(locateApiField(values, 'reads[1].quantity')).toEqual({ kind: 'read', key: values.reads[1]?.key, field: 'quantity' })
    expect(locateApiField(values, 'reads[0].label')).toEqual({ kind: 'read', key: values.reads[0]?.key, field: 'label' })
    expect(locateApiField(values, 'reads[2].address')).toBeNull()
    expect(locateApiField(values, 'points[0].address')).toBeNull()
    expect(locateApiField(values, 'writeMode')).toBeNull()
  })
})
