import { describe, expect, it } from 'vitest'
import {
  changeReadAs,
  changeStart,
  defaultReadValues,
  toReadRequest,
  validateRead,
  type ReadFormValues,
} from '@/features/reading/read-form'

function values(overrides: Partial<ReadFormValues> = {}): ReadFormValues {
  return { ...defaultReadValues, ...overrides }
}

describe('validateRead', () => {
  it('accepts the defaults: holding registers from address 0, quantity 10', () => {
    expect(validateRead(defaultReadValues)).toEqual({})
    expect(toReadRequest(defaultReadValues)).toEqual({ functionCode: 3, address: 0, quantity: 10 })
  })

  it.each([
    ['holdingRegisters', 125],
    ['inputRegisters', 125],
    ['coils', 2000],
    ['discreteInputs', 2000],
  ] as const)('limits %s to %i per request (APP §6.1–§6.4)', (table, max) => {
    expect(validateRead(values({ table, quantity: String(max) }))).toEqual({})
    expect(validateRead(values({ table, quantity: String(max + 1) })).quantity).toBe(
      `Enter a whole number from 1 to ${String(max)}: one request reads at most ${String(max)} ${table === 'holdingRegisters' ? 'holding registers' : table === 'inputRegisters' ? 'input registers' : table === 'coils' ? 'coils' : 'discrete inputs'}.`,
    )
  })

  it.each(['0', '', ' ', '-1', '1.5', 'ten', '100000'])('rejects quantity %j', (quantity) => {
    expect(validateRead(values({ quantity })).quantity).toMatch(/^Enter a whole number from 1 to 125/)
  })

  it('rejects a range that would end beyond address 65535 and says how many fit', () => {
    expect(validateRead(values({ start: '65530', quantity: '6' }))).toEqual({})
    expect(validateRead(values({ start: '65530', quantity: '7' })).quantity).toBe(
      'From address 65530, at most 6 holding registers fit: the last address is 65535.',
    )
    expect(validateRead(values({ start: '#65536', quantity: '2' })).quantity).toBe(
      'From address 65535, at most 1 holding register fits: the last address is 65535.',
    )
  })

  it('asks for a start when the field is empty', () => {
    expect(validateRead(values({ start: '' })).start).toBe(
      'Enter where to start: an address such as 0, a number such as #1, or a legacy reference such as 40001.',
    )
  })

  it('explains the accepted notations for input it cannot read', () => {
    expect(validateRead(values({ start: '0x10' })).start).toBe(
      'Enter an address from 0 to 65535, a number from #1 to #65536, or a legacy reference such as 40001 or 400001.',
    )
  })

  it('rejects a legacy reference to another data table than the selected one', () => {
    expect(validateRead(values({ table: 'coils', start: '400001' })).start).toBe(
      '400001 is a legacy reference to holding registers, but Coils is selected. Choose Holding registers, or enter an address or number.',
    )
  })

  it('throws instead of building a request from invalid input', () => {
    expect(() => toReadRequest(values({ start: '' }))).toThrow('invalid')
  })
})

describe('L2: 40001, #1 and 0 all read holding register address 0', () => {
  it.each(['40001', '400001', '#1', '0'])('%s', (start) => {
    const next = changeStart(values({ table: 'holdingRegisters' }), start).values
    expect(toReadRequest(next)).toEqual({ functionCode: 3, address: 0, quantity: 10 })
  })
})

describe('changeStart', () => {
  it('switches the data table to the one a legacy reference names, and says from where', () => {
    const { values: next, switched } = changeStart(values({ table: 'holdingRegisters' }), '30001')
    expect(next).toMatchObject({ table: 'inputRegisters', start: '30001', readAs: 'reference' })
    expect(switched).toEqual({ from: 'holdingRegisters', to: 'inputRegisters', reference: '30001' })
    expect(toReadRequest(next)).toEqual({ functionCode: 4, address: 0, quantity: 10 })
  })

  it('keeps the table for a legacy reference to the selected table', () => {
    const { values: next, switched } = changeStart(values({ table: 'holdingRegisters' }), '40001')
    expect(next.table).toBe('holdingRegisters')
    expect(switched).toBeNull()
  })

  it('keeps the table for addresses and numbers', () => {
    expect(changeStart(values({ table: 'coils' }), '#10')).toEqual({ values: values({ table: 'coils', start: '#10' }), switched: null })
  })

  it('reads a new start as legacy reference again after the user chose address', () => {
    const chosen = values({ start: '40001', readAs: 'address' })
    expect(changeStart(chosen, '40002').values.readAs).toBe('reference')
  })
})

describe('changeReadAs', () => {
  it('restores the previous data table when an ambiguous start is read as an address', () => {
    const typed = changeStart(values({ table: 'coils' }), '30001')
    expect(typed.values.table).toBe('inputRegisters')

    const asAddress = changeReadAs(typed.values, 'address', typed.switched)
    expect(asAddress.values).toMatchObject({ table: 'coils', readAs: 'address' })
    expect(asAddress.switched).toBeNull()
    expect(toReadRequest(asAddress.values)).toEqual({ functionCode: 1, address: 30001, quantity: 10 })
  })

  it('switches again when the user goes back to the legacy reference', () => {
    const typed = changeStart(values({ table: 'coils' }), '30001')
    const asAddress = changeReadAs(typed.values, 'address', typed.switched)
    const back = changeReadAs(asAddress.values, 'reference', asAddress.switched)
    expect(back.values.table).toBe('inputRegisters')
    expect(back.switched).toEqual({ from: 'coils', to: 'inputRegisters', reference: '30001' })
  })
})
