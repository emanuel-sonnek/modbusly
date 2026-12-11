// State rules and validation of the reading form (docs/ux/workflows.md §2).
// The limits mirror the backend (internal/session, internal/modbus): the
// quantity per function code (APP §6.1–§6.4) and a range that ends at
// address 65535 at the latest (docs/compliance.md §2.1, "Address range").
import type { ReadRequest } from '@/api/reads'
import {
  MAX_ADDRESS,
  parseStart,
  resolveStart,
  tableInfo,
  type DataTable,
  type ReadAs,
  type ResolvedStart,
} from '@/lib/notation'

/** The form's input, kept as typed so that errors never clear it. */
export interface ReadFormValues {
  table: DataTable
  start: string
  quantity: string
  /** How an ambiguous start such as 40001 is read. */
  readAs: ReadAs
}

export const defaultReadValues: ReadFormValues = {
  table: 'holdingRegisters',
  start: '0',
  quantity: '10',
  readAs: 'reference',
}

/** The data table changed because a legacy reference was typed; `from` is restored if the user reads it as an address. */
export interface TableSwitch {
  from: DataTable
  to: DataTable
  reference: string
}

export type ReadField = 'start' | 'quantity'
export type ReadErrors = Partial<Record<ReadField, string>>

/**
 * Applies a new start. A legacy reference whose leading digit names another
 * data table switches the table (workflows §2), and the switch is returned
 * so that the form can say so.
 */
export function changeStart(values: ReadFormValues, start: string): { values: ReadFormValues; switched: TableSwitch | null } {
  return switchToReference({ ...values, start, readAs: 'reference' })
}

/** Applies the user's choice for an ambiguous start. */
export function changeReadAs(
  values: ReadFormValues,
  readAs: ReadAs,
  switched: TableSwitch | null,
): { values: ReadFormValues; switched: TableSwitch | null } {
  if (readAs === 'address') {
    return { values: { ...values, readAs, table: switched?.from ?? values.table }, switched: null }
  }
  return switchToReference({ ...values, readAs })
}

function switchToReference(values: ReadFormValues): { values: ReadFormValues; switched: TableSwitch | null } {
  const reference = resolveStart(parseStart(values.start), values.readAs)?.reference
  if (reference === undefined || reference.table === values.table) {
    return { values, switched: null }
  }
  return {
    values: { ...values, table: reference.table },
    switched: { from: values.table, to: reference.table, reference: reference.text },
  }
}

export function resolvedStart(values: ReadFormValues): ResolvedStart | undefined {
  return resolveStart(parseStart(values.start), values.readAs)
}

export function validateRead(values: ReadFormValues): ReadErrors {
  const errors: ReadErrors = {}
  const start = resolvedStart(values)
  const info = tableInfo[values.table]
  if (start === undefined) {
    errors.start =
      values.start.trim() === ''
        ? 'Enter where to start: an address such as 0, a number such as #1, or a legacy reference such as 40001.'
        : 'Enter an address from 0 to 65535, a number from #1 to #65536, or a legacy reference such as 40001 or 400001.'
  } else if (start.reference !== undefined && start.reference.table !== values.table) {
    const named = tableInfo[start.reference.table]
    errors.start = `${start.reference.text} is a legacy reference to ${named.plural}, but ${info.label} is selected. Choose ${named.label}, or enter an address or number.`
  }

  const quantity = /^\s*\d{1,5}\s*$/.test(values.quantity) ? Number(values.quantity) : undefined
  if (quantity === undefined || quantity < 1 || quantity > info.maxQuantity) {
    errors.quantity = `Enter a whole number from 1 to ${String(info.maxQuantity)}: one request reads at most ${String(info.maxQuantity)} ${info.plural}.`
  } else if (errors.start === undefined && start !== undefined && start.address + quantity - 1 > MAX_ADDRESS) {
    const fit = MAX_ADDRESS - start.address + 1
    const items = fit === 1 ? `${info.singular} fits` : `${info.plural} fit`
    errors.quantity = `From address ${String(start.address)}, at most ${String(fit)} ${items}: the last address is 65535.`
  }
  return errors
}

/** Converts valid values into the request; throws on invalid input. */
export function toReadRequest(values: ReadFormValues): ReadRequest {
  const start = resolvedStart(values)
  if (start === undefined || Object.keys(validateRead(values)).length > 0) {
    throw new Error('toReadRequest: invalid form values')
  }
  return { functionCode: tableInfo[values.table].functionCode, address: start.address, quantity: Number(values.quantity) }
}
