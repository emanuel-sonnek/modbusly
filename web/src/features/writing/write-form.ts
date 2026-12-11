// State rules and validation of the write form (docs/ux/workflows.md §3).
// The limits mirror the backend (internal/session, internal/modbus): one
// value for Write Single Coil and Write Single Register (APP §6.5, §6.6),
// at most 1968 coils (APP §6.11) and 123 registers (APP §6.12) per write,
// register values 0–65535, and a range that ends at address 65535 at the
// latest (docs/compliance.md §2.1). Nothing is sent for input that fails
// any of them.
import { countOf, type WriteFunctionCode, type WriteRequest, type WriteValues } from '@/api/writes'
import {
  MAX_ADDRESS,
  parseStart,
  resolveStart,
  tableInfo,
  type DataTable,
  type ReadAs,
  type ResolvedStart,
} from '@/lib/notation'

/** Only coils and holding registers can be written (APP §4.3). */
export type WriteTable = Extract<DataTable, 'coils' | 'holdingRegisters'>

export const writeTables: readonly WriteTable[] = ['coils', 'holdingRegisters']

/** The most values one write may carry (APP §6.11, §6.12). */
export const maxValues: Record<WriteTable, number> = { coils: 1968, holdingRegisters: 123 }

export const functionNames: Record<WriteFunctionCode, string> = {
  5: 'Write Single Coil',
  6: 'Write Single Register',
  15: 'Write Multiple Coils',
  16: 'Write Multiple Registers',
}

/** The form's input, kept as typed so that errors and outcomes never clear it. */
export interface WriteFormValues {
  table: WriteTable
  start: string
  /** How an ambiguous start such as 40001 is read. */
  readAs: ReadAs
  /** One value per item from the start, separated by commas, semicolons or spaces. */
  values: string
  /** Use Write Multiple also for one value, for devices without Write Single Coil or Write Single Register. */
  multiple: boolean
}

export const defaultWriteValues: WriteFormValues = {
  table: 'holdingRegisters',
  start: '0',
  readAs: 'reference',
  values: '',
  multiple: false,
}

/** The data table changed because a legacy reference was typed; `from` is restored if the user reads it as an address. */
export interface TableSwitch {
  from: WriteTable
  to: WriteTable
  reference: string
}

export type WriteField = 'start' | 'values'
export type WriteErrors = Partial<Record<WriteField, string>>

/** A write the form describes, before it gets its request identifier. */
export type WriteTarget = Omit<WriteRequest, 'requestId'>

function isWritable(table: DataTable): table is WriteTable {
  return (writeTables as readonly DataTable[]).includes(table)
}

/**
 * Applies a new start. A legacy reference to the other writable data table
 * switches the table, as in reading (workflows §2); one to a read-only
 * table is reported by the validation instead.
 */
export function changeStart(values: WriteFormValues, start: string): { values: WriteFormValues; switched: TableSwitch | null } {
  return switchToReference({ ...values, start, readAs: 'reference' })
}

/** Applies the user's choice for an ambiguous start. */
export function changeReadAs(
  values: WriteFormValues,
  readAs: ReadAs,
  switched: TableSwitch | null,
): { values: WriteFormValues; switched: TableSwitch | null } {
  if (readAs === 'address') {
    return { values: { ...values, readAs, table: switched?.from ?? values.table }, switched: null }
  }
  return switchToReference({ ...values, readAs })
}

function switchToReference(values: WriteFormValues): { values: WriteFormValues; switched: TableSwitch | null } {
  const reference = resolvedStart(values)?.reference
  if (reference === undefined || reference.table === values.table || !isWritable(reference.table)) {
    return { values, switched: null }
  }
  return {
    values: { ...values, table: reference.table },
    switched: { from: values.table, to: reference.table, reference: reference.text },
  }
}

export function resolvedStart(values: WriteFormValues): ResolvedStart | undefined {
  return resolveStart(parseStart(values.start), values.readAs)
}

/** The values typed, as the API takes them, or why they cannot be written. */
export function parseWriteValues(table: WriteTable, text: string): { values: WriteValues } | { error: string } {
  const tokens = text.split(/[\s,;]+/).filter((t) => t !== '')
  const coils = table === 'coils'
  if (tokens.length === 0) {
    return {
      error: coils
        ? 'Enter the state to write: 1 or ON, 0 or OFF.'
        : 'Enter the value to write: 0 to 65535, or hexadecimal such as 0x00FF.',
    }
  }
  const max = maxValues[table]
  if (tokens.length > max) {
    return {
      error: `At most ${String(max)} ${tableInfo[table].plural} fit in one write; this list has ${String(tokens.length)} values.`,
    }
  }
  const parsed: (number | boolean)[] = []
  for (const [i, token] of tokens.entries()) {
    const value = coils ? parseCoil(token) : parseRegister(token)
    if (value === undefined) {
      const which = tokens.length === 1 ? `"${token}"` : `Value ${String(i + 1)}, "${token}",`
      return {
        error: coils
          ? `${which} is not a coil state: enter 1 or ON, 0 or OFF.`
          : `${which} is not a register value: enter 0 to 65535, or hexadecimal from 0x0000 to 0xFFFF.`,
      }
    }
    parsed.push(value)
  }
  return coils
    ? { values: { kind: 'coils', coils: parsed as boolean[] } }
    : { values: { kind: 'registers', registers: parsed as number[] } }
}

function parseCoil(token: string): boolean | undefined {
  switch (token.toUpperCase()) {
    case '1':
    case 'ON':
      return true
    case '0':
    case 'OFF':
      return false
    default:
      return undefined
  }
}

function parseRegister(token: string): number | undefined {
  let value: number
  if (/^\d{1,5}$/.test(token)) {
    value = Number(token)
  } else if (/^0x[0-9a-f]{1,4}$/i.test(token)) {
    value = Number.parseInt(token.slice(2), 16)
  } else {
    return undefined
  }
  return value <= 0xffff ? value : undefined
}

export function validateWrite(form: WriteFormValues): WriteErrors {
  const errors: WriteErrors = {}
  const start = resolvedStart(form)
  const info = tableInfo[form.table]
  if (start === undefined) {
    errors.start =
      form.start.trim() === ''
        ? 'Enter where to start: an address such as 0, a number such as #1, or a legacy reference such as 40001.'
        : 'Enter an address from 0 to 65535, a number from #1 to #65536, or a legacy reference such as 40001 or 400001.'
  } else if (start.reference !== undefined && !isWritable(start.reference.table)) {
    errors.start = `${start.reference.text} is a legacy reference to ${tableInfo[start.reference.table].plural}, which cannot be written. Only coils and holding registers can be written.`
  } else if (start.reference !== undefined && start.reference.table !== form.table) {
    const named = tableInfo[start.reference.table]
    errors.start = `${start.reference.text} is a legacy reference to ${named.plural}, but ${info.label} is selected. Choose ${named.label}, or enter an address or number.`
  }

  const parsed = parseWriteValues(form.table, form.values)
  if ('error' in parsed) {
    errors.values = parsed.error
  } else if (errors.start === undefined && start !== undefined) {
    const count = countOf(parsed.values)
    if (start.address + count - 1 > MAX_ADDRESS) {
      const fit = MAX_ADDRESS - start.address + 1
      const items = fit === 1 ? `${info.singular} fits` : `${info.plural} fit`
      errors.values = `From address ${String(start.address)}, at most ${String(fit)} ${items}: the last address is 65535.`
    }
  }
  return errors
}

/** Write Single for one value unless Write Multiple is asked for; Write Multiple for several (workflows §3, step 2). */
export function functionCodeFor(table: WriteTable, count: number, multiple: boolean): WriteFunctionCode {
  const single = count === 1 && !multiple
  if (table === 'coils') {
    return single ? 5 : 15
  }
  return single ? 6 : 16
}

/** Converts valid input into the write; throws on invalid input. */
export function toWriteTarget(form: WriteFormValues): WriteTarget {
  const start = resolvedStart(form)
  const parsed = parseWriteValues(form.table, form.values)
  if (start === undefined || 'error' in parsed || Object.keys(validateWrite(form)).length > 0) {
    throw new Error('toWriteTarget: invalid form values')
  }
  return {
    functionCode: functionCodeFor(form.table, countOf(parsed.values), form.multiple),
    address: start.address,
    values: parsed.values,
  }
}

export function tableOfWrite(fc: WriteFunctionCode): WriteTable {
  return fc === 5 || fc === 15 ? 'coils' : 'holdingRegisters'
}
