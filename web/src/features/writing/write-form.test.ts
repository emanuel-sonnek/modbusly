import { describe, expect, it } from 'vitest'
import {
  changeReadAs,
  changeStart,
  defaultWriteValues,
  functionCodeFor,
  parseWriteValues,
  toWriteTarget,
  validateWrite,
  type WriteFormValues,
} from '@/features/writing/write-form'

function form(overrides: Partial<WriteFormValues>): WriteFormValues {
  return { ...defaultWriteValues, ...overrides }
}

describe('parseWriteValues', () => {
  it('reads register values in decimal and hexadecimal, separated by commas, semicolons or spaces', () => {
    expect(parseWriteValues('holdingRegisters', ' 0, 65535;0x00ff  0XABCD 007 ')).toEqual({
      values: { kind: 'registers', registers: [0, 65535, 255, 0xabcd, 7] },
    })
  })

  it('reads coil states as 1, 0, ON or OFF in any case', () => {
    expect(parseWriteValues('coils', '1 0 on OFF On')).toEqual({ values: { kind: 'coils', coils: [true, false, true, false, true] } })
  })

  it.each([
    ['holdingRegisters', '', 'Enter the value to write: 0 to 65535, or hexadecimal such as 0x00FF.'],
    ['coils', ' , ', 'Enter the state to write: 1 or ON, 0 or OFF.'],
    ['holdingRegisters', '65536', '"65536" is not a register value: enter 0 to 65535, or hexadecimal from 0x0000 to 0xFFFF.'],
    ['holdingRegisters', '1, -1', 'Value 2, "-1", is not a register value: enter 0 to 65535, or hexadecimal from 0x0000 to 0xFFFF.'],
    ['holdingRegisters', '0x10000', '"0x10000" is not a register value: enter 0 to 65535, or hexadecimal from 0x0000 to 0xFFFF.'],
    ['holdingRegisters', '1.5', '"1.5" is not a register value: enter 0 to 65535, or hexadecimal from 0x0000 to 0xFFFF.'],
    ['coils', '1 2', 'Value 2, "2", is not a coil state: enter 1 or ON, 0 or OFF.'],
    ['coils', 'true', '"true" is not a coil state: enter 1 or ON, 0 or OFF.'],
  ] as const)('%s "%s": %s', (table, text, error) => {
    expect(parseWriteValues(table, text)).toEqual({ error })
  })

  it('accepts 123 registers and 1968 coils, one more is refused (APP §6.11, §6.12)', () => {
    expect(parseWriteValues('holdingRegisters', Array(123).fill('1').join(' '))).toHaveProperty('values')
    expect(parseWriteValues('holdingRegisters', Array(124).fill('1').join(' '))).toEqual({
      error: 'At most 123 holding registers fit in one write; this list has 124 values.',
    })
    expect(parseWriteValues('coils', Array(1968).fill('1').join(' '))).toHaveProperty('values')
    expect(parseWriteValues('coils', Array(1969).fill('1').join(' '))).toEqual({
      error: 'At most 1968 coils fit in one write; this list has 1969 values.',
    })
  })
})

describe('functionCodeFor', () => {
  it('uses the single-value codes for one value and the multiple-value codes otherwise (workflows §3)', () => {
    expect(functionCodeFor('coils', 1, false)).toBe(5)
    expect(functionCodeFor('holdingRegisters', 1, false)).toBe(6)
    expect(functionCodeFor('coils', 2, false)).toBe(15)
    expect(functionCodeFor('holdingRegisters', 2, false)).toBe(16)
  })

  it('uses Write Multiple for one value when asked to', () => {
    expect(functionCodeFor('coils', 1, true)).toBe(15)
    expect(functionCodeFor('holdingRegisters', 1, true)).toBe(16)
  })
})

describe('validateWrite', () => {
  it('accepts a valid write and converts it', () => {
    const f = form({ start: '#11', values: '1000, 0x07D0' })
    expect(validateWrite(f)).toEqual({})
    expect(toWriteTarget(f)).toEqual({ functionCode: 16, address: 10, values: { kind: 'registers', registers: [1000, 2000] } })
  })

  it('refuses a range that ends after address 65535 and says how many values fit', () => {
    expect(validateWrite(form({ start: '65534', values: '1 2 3' }))).toEqual({
      values: 'From address 65534, at most 2 holding registers fit: the last address is 65535.',
    })
    expect(validateWrite(form({ start: '65535', values: '1 2' }))).toEqual({
      values: 'From address 65535, at most 1 holding register fits: the last address is 65535.',
    })
  })

  it('refuses a legacy reference to a data table that cannot be written', () => {
    expect(validateWrite(form({ start: '300001', values: '1' })).start).toBe(
      '300001 is a legacy reference to input registers, which cannot be written. Only coils and holding registers can be written.',
    )
  })

  it('refuses a legacy reference to the other writable table when that table is not selected', () => {
    expect(validateWrite(form({ table: 'holdingRegisters', start: '000001', values: '1' })).start).toBe(
      '000001 is a legacy reference to coils, but Holding registers is selected. Choose Coils, or enter an address or number.',
    )
  })

  it('refuses an empty or malformed start', () => {
    expect(validateWrite(form({ start: ' ', values: '1' })).start).toMatch(/^Enter where to start/)
    expect(validateWrite(form({ start: '70000', values: '1' })).start).toMatch(/^Enter an address from 0 to 65535/)
  })

  it('toWriteTarget throws on invalid input', () => {
    expect(() => toWriteTarget(form({ values: '' }))).toThrow('invalid form values')
  })
})

describe('changeStart and changeReadAs', () => {
  it('switches the data table for a legacy reference, and back when the input is read as an address', () => {
    const typed = changeStart(form({ table: 'coils' }), '40011')
    expect(typed.values.table).toBe('holdingRegisters')
    expect(typed.switched).toEqual({ from: 'coils', to: 'holdingRegisters', reference: '40011' })

    const asAddress = changeReadAs(typed.values, 'address', typed.switched)
    expect(asAddress.values).toMatchObject({ table: 'coils', readAs: 'address' })
    expect(asAddress.switched).toBeNull()
    expect(validateWrite({ ...asAddress.values, values: '1' })).toEqual({})
    expect(toWriteTarget({ ...asAddress.values, values: '1' }).address).toBe(40011)
  })

  it('switches to coils for a six-digit legacy reference starting with 0', () => {
    expect(changeStart(defaultWriteValues, '000011').values.table).toBe('coils')
  })

  it('does not switch to a read-only table', () => {
    const typed = changeStart(defaultWriteValues, '30001')
    expect(typed.values.table).toBe('holdingRegisters')
    expect(typed.switched).toBeNull()
  })
})
