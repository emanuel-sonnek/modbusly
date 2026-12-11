// Data tables and the three ways a start can be written (GLOSSARY.md):
//
//   address           0–65535, zero-based, as sent in the PDU (APP §4.4)
//   number            #1–#65536, one-based: number X is address X−1 (APP §4.4)
//   legacy reference  a leading digit for the data table (0 coils, 1 discrete
//                     inputs, 3 input registers, 4 holding registers) and the
//                     number in four or five digits: 40001 or 400001 is
//                     holding register address 0. A device-manual convention,
//                     not part of the specification (docs/compliance.md §9).
//
// Five digits such as 40001 can be a legacy reference or an address; that
// input is ambiguous, and the reading form asks which one is meant.
import type { ReadFunctionCode } from '@/api/reads'

export type DataTable = 'coils' | 'discreteInputs' | 'inputRegisters' | 'holdingRegisters'

export interface TableInfo {
  /** Plural, capitalised, for options and headings. */
  label: string
  singular: string
  plural: string
  /** One-line explanation for beginners (workflows §2). */
  description: string
  functionCode: ReadFunctionCode
  functionName: string
  /** Leading digit of the legacy reference. */
  legacyDigit: string
  bits: boolean
  /** The most items one request may read (APP §6.1–§6.4). */
  maxQuantity: number
}

export const tableInfo: Record<DataTable, TableInfo> = {
  coils: {
    label: 'Coils',
    singular: 'coil',
    plural: 'coils',
    description: 'Read/write bits',
    functionCode: 1,
    functionName: 'Read Coils',
    legacyDigit: '0',
    bits: true,
    maxQuantity: 2000,
  },
  discreteInputs: {
    label: 'Discrete inputs',
    singular: 'discrete input',
    plural: 'discrete inputs',
    description: 'Read-only bits',
    functionCode: 2,
    functionName: 'Read Discrete Inputs',
    legacyDigit: '1',
    bits: true,
    maxQuantity: 2000,
  },
  inputRegisters: {
    label: 'Input registers',
    singular: 'input register',
    plural: 'input registers',
    description: 'Read-only 16-bit values',
    functionCode: 4,
    functionName: 'Read Input Registers',
    legacyDigit: '3',
    bits: false,
    maxQuantity: 125,
  },
  holdingRegisters: {
    label: 'Holding registers',
    singular: 'holding register',
    plural: 'holding registers',
    description: 'Read/write 16-bit values, often settings',
    functionCode: 3,
    functionName: 'Read Holding Registers',
    legacyDigit: '4',
    bits: false,
    maxQuantity: 125,
  },
}

/** The order of workflows §2. */
export const dataTables: readonly DataTable[] = ['coils', 'discreteInputs', 'inputRegisters', 'holdingRegisters']

export const MAX_ADDRESS = 0xffff

export interface LegacyReference {
  /** As typed, for example "40001". */
  text: string
  table: DataTable
  address: number
}

export type StartInput =
  | { kind: 'empty' }
  | { kind: 'invalid' }
  | { kind: 'address'; address: number }
  | { kind: 'number'; address: number }
  | { kind: 'reference'; reference: LegacyReference }
  /** Five digits that are both a valid address and a legacy reference. */
  | { kind: 'ambiguous'; address: number; reference: LegacyReference }

/** Parses the start field. Accepts surrounding spaces, nothing else. */
export function parseStart(input: string): StartInput {
  const text = input.trim()
  if (text === '') {
    return { kind: 'empty' }
  }
  const number = /^#\s*([1-9]\d{0,4})$/.exec(text)
  if (number?.[1] !== undefined) {
    const n = Number(number[1])
    return n <= MAX_ADDRESS + 1 ? { kind: 'number', address: n - 1 } : { kind: 'invalid' }
  }
  if (!/^\d+$/.test(text)) {
    return { kind: 'invalid' }
  }
  const address = /^(0|[1-9]\d{0,4})$/.test(text) && Number(text) <= MAX_ADDRESS ? Number(text) : undefined
  const reference = parseReference(text)
  if (address !== undefined && reference !== undefined) {
    return { kind: 'ambiguous', address, reference }
  }
  if (reference !== undefined) {
    return { kind: 'reference', reference }
  }
  if (address !== undefined) {
    return { kind: 'address', address }
  }
  return { kind: 'invalid' }
}

const tableByDigit: Record<string, DataTable> = { '0': 'coils', '1': 'discreteInputs', '3': 'inputRegisters', '4': 'holdingRegisters' }

// Five digits: table digit and number 0001–9999. Six digits: table digit
// and number 00001–65536.
function parseReference(text: string): LegacyReference | undefined {
  if (text.length !== 5 && text.length !== 6) {
    return undefined
  }
  const table = tableByDigit[text.charAt(0)]
  const n = Number(text.slice(1))
  if (table === undefined || n < 1 || n > MAX_ADDRESS + 1) {
    return undefined
  }
  return { text, table, address: n - 1 }
}

/** How an ambiguous start is read; the default is the legacy reference (criterion L2). */
export type ReadAs = 'reference' | 'address'

export interface ResolvedStart {
  address: number
  via: 'address' | 'number' | 'reference'
  /** The data table a legacy reference names. */
  reference?: LegacyReference
}

export function resolveStart(input: StartInput, readAs: ReadAs): ResolvedStart | undefined {
  switch (input.kind) {
    case 'empty':
    case 'invalid':
      return undefined
    case 'address':
      return { address: input.address, via: 'address' }
    case 'number':
      return { address: input.address, via: 'number' }
    case 'reference':
      return { address: input.reference.address, via: 'reference', reference: input.reference }
    case 'ambiguous':
      return readAs === 'address'
        ? { address: input.address, via: 'address' }
        : { address: input.reference.address, via: 'reference', reference: input.reference }
    default: {
      const unknown: never = input
      throw new Error(`unknown start input ${JSON.stringify(unknown)}`)
    }
  }
}

/** `0 (#1)`: the address and its number. */
export function formatAddress(address: number): string {
  return `${String(address)} (#${String(address + 1)})`
}

/** `0x03E8`: a register value as four upper-case hexadecimal digits. */
export function formatHex(value: number): string {
  return `0x${value.toString(16).toUpperCase().padStart(4, '0')}`
}

/** `FC 03`: function codes are written as two hexadecimal digits. */
export function formatFunctionCode(code: number): string {
  return `FC ${code.toString(16).toUpperCase().padStart(2, '0')}`
}

/** "holding register at address 0 (#1)" or "holding registers at addresses 0–9 (#1–#10)". */
export function describeRange(table: DataTable, address: number, quantity: number): string {
  const info = tableInfo[table]
  if (quantity === 1) {
    return `${info.singular} at address ${formatAddress(address)}`
  }
  const last = address + quantity - 1
  return `${info.plural} at addresses ${String(address)}–${String(last)} (#${String(address + 1)}–#${String(last + 1)})`
}

/** The data table a read function code reads (APP §6.1–§6.4). */
export function tableOf(functionCode: ReadFunctionCode): DataTable {
  switch (functionCode) {
    case 1:
      return 'coils'
    case 2:
      return 'discreteInputs'
    case 3:
      return 'holdingRegisters'
    case 4:
      return 'inputRegisters'
  }
}
