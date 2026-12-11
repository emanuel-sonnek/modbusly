import { describe, expect, it } from 'vitest'
import {
  describeRange,
  formatAddress,
  formatFunctionCode,
  formatHex,
  parseStart,
  resolveStart,
  tableInfo,
  type StartInput,
} from '@/lib/notation'

describe('parseStart', () => {
  it.each<[string, StartInput]>([
    ['0', { kind: 'address', address: 0 }],
    [' 17 ', { kind: 'address', address: 17 }],
    ['9999', { kind: 'address', address: 9999 }],
    ['65535', { kind: 'address', address: 65535 }],
    // Leading digit 2, 5 or 6 names no data table: only an address.
    ['20001', { kind: 'address', address: 20001 }],
    ['50000', { kind: 'address', address: 50000 }],
    // Number part 0000 is no legacy reference.
    ['40000', { kind: 'address', address: 40000 }],
  ])('reads %j as an address', (input, expected) => {
    expect(parseStart(input)).toEqual(expected)
  })

  it.each<[string, number]>([
    ['#1', 0],
    ['# 2', 1],
    ['#65536', 65535],
  ])('reads %j as number, address %i (APP §4.4: number X is address X−1)', (input, address) => {
    expect(parseStart(input)).toEqual({ kind: 'number', address })
  })

  it.each<[string, keyof typeof tableInfo, number]>([
    ['00001', 'coils', 0],
    ['09999', 'coils', 9998],
    ['000001', 'coils', 0],
    ['065536', 'coils', 65535],
    ['100001', 'discreteInputs', 0],
    ['300010', 'inputRegisters', 9],
    ['400001', 'holdingRegisters', 0],
    ['465536', 'holdingRegisters', 65535],
  ])('reads %j only as a legacy reference to %s, address %i', (input, table, address) => {
    expect(parseStart(input)).toEqual({ kind: 'reference', reference: { text: input, table, address } })
  })

  it.each<[string, keyof typeof tableInfo, number]>([
    ['10001', 'discreteInputs', 0],
    ['30001', 'inputRegisters', 0],
    ['40001', 'holdingRegisters', 0],
    ['49999', 'holdingRegisters', 9998],
  ])('reads %j as ambiguous: address or legacy reference to %s', (input, table, address) => {
    expect(parseStart(input)).toEqual({
      kind: 'ambiguous',
      address: Number(input),
      reference: { text: input, table, address },
    })
  })

  it.each(['', '   '])('reads %j as empty', (input) => {
    expect(parseStart(input)).toEqual({ kind: 'empty' })
  })

  it.each([
    '-1',
    '65536',
    '00000',
    '000000',
    '465537',
    '200001',
    '1000001',
    '#0',
    '#65537',
    '#01',
    '#',
    '0x10',
    '1.5',
    '4e4',
    '١٢', // Arabic-Indic digits are not accepted.
    '40001a',
  ])('rejects %j', (input) => {
    expect(parseStart(input)).toEqual({ kind: 'invalid' })
  })
})

describe('resolveStart', () => {
  const ambiguous = parseStart('40001')

  it('reads an ambiguous start as the legacy reference by default (criterion L2)', () => {
    expect(resolveStart(ambiguous, 'reference')).toEqual({
      address: 0,
      via: 'reference',
      reference: { text: '40001', table: 'holdingRegisters', address: 0 },
    })
  })

  it('reads an ambiguous start as the address when chosen', () => {
    expect(resolveStart(ambiguous, 'address')).toEqual({ address: 40001, via: 'address' })
  })

  it('ignores the choice for unambiguous input', () => {
    expect(resolveStart(parseStart('#1'), 'address')).toEqual({ address: 0, via: 'number' })
    expect(resolveStart(parseStart('400001'), 'address')?.via).toBe('reference')
  })

  it('resolves nothing for empty or invalid input', () => {
    expect(resolveStart(parseStart(''), 'reference')).toBeUndefined()
    expect(resolveStart(parseStart('x'), 'reference')).toBeUndefined()
  })
})

describe('formatting', () => {
  it('shows address and number together', () => {
    expect(formatAddress(0)).toBe('0 (#1)')
    expect(formatAddress(65535)).toBe('65535 (#65536)')
  })

  it('shows register values as four upper-case hexadecimal digits', () => {
    expect(formatHex(0)).toBe('0x0000')
    expect(formatHex(1000)).toBe('0x03E8')
    expect(formatHex(65535)).toBe('0xFFFF')
  })

  it('writes function codes as two hexadecimal digits', () => {
    expect(formatFunctionCode(3)).toBe('FC 03')
  })

  it('describes single items and ranges with address and number', () => {
    expect(describeRange('coils', 4, 1)).toBe('coil at address 4 (#5)')
    expect(describeRange('holdingRegisters', 0, 10)).toBe('holding registers at addresses 0–9 (#1–#10)')
  })

  it('maps each data table to its read function code and limit (APP §6.1–§6.4)', () => {
    expect(Object.fromEntries(Object.entries(tableInfo).map(([k, v]) => [k, [v.functionCode, v.maxQuantity, v.legacyDigit]]))).toEqual({
      coils: [1, 2000, '0'],
      discreteInputs: [2, 2000, '1'],
      holdingRegisters: [3, 125, '4'],
      inputRegisters: [4, 125, '3'],
    })
  })
})
