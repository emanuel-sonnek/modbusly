// The device editor's input and its validation (docs/ux/workflows.md §4).
// Settings follow the connection form's rules; a device needs a name, and
// its saved reads need unique labels and a range one read request can
// cover (APP §6.1–§6.4). The backend validates again (internal/device)
// and its answer is shown on the field or row.
import { MAX_READS, type Device, type DeviceDraft, type DeviceTable, type SavedRead } from '@/api/devices'
import {
  defaultValues,
  fieldOrder,
  formValuesOf,
  toRequest,
  validate,
  validateName,
  type FieldErrors,
  type FormValues,
} from '@/lib/connection-settings'
import { MAX_ADDRESS, tableInfo } from '@/lib/notation'

/** One saved read as typed; key is local and stable, so that rows keep their state when others are removed. */
export interface ReadRow {
  key: string
  label: string
  table: DeviceTable
  address: string
  quantity: string
}

export interface DeviceFormValues {
  settings: FormValues
  reads: ReadRow[]
}

export type ReadField = 'label' | 'table' | 'address' | 'quantity'
export type ReadErrors = Partial<Record<ReadField, string>>

/** The fields of a saved read in the order the editor shows them. */
export const readFieldOrder: readonly ReadField[] = ['label', 'table', 'address', 'quantity']

export interface DeviceErrors {
  settings: FieldErrors
  /** Errors per row, by the row's key. */
  reads: Record<string, ReadErrors>
  /** A problem with the list itself, such as too many saved reads. */
  list?: string
}

let rowSequence = 0

export function newReadRow(read?: SavedRead): ReadRow {
  rowSequence += 1
  return {
    key: `read-${String(rowSequence)}`,
    label: read?.label ?? '',
    table: read?.table ?? 'holdingRegisters',
    address: read === undefined ? '0' : String(read.address),
    quantity: read === undefined ? '10' : String(read.quantity),
  }
}

export function emptyDeviceForm(): DeviceFormValues {
  return { settings: { ...defaultValues }, reads: [] }
}

export function deviceFormOf(d: Device): DeviceFormValues {
  return { settings: formValuesOf(d), reads: d.reads.map(newReadRow) }
}

function parseWhole(value: string): number | undefined {
  const v = value.trim()
  return /^\d{1,5}$/.test(v) ? Number(v) : undefined
}

/** Checks one saved read; label uniqueness is checked by validateDevice. */
function validateReadRow(row: ReadRow): ReadErrors {
  const errors: ReadErrors = {}
  const label = row.label.trim() === '' ? 'Enter a label.' : validateName(row.label, true)
  if (label !== undefined) {
    errors.label = label
  }
  const info = tableInfo[row.table]
  const address = parseWhole(row.address)
  if (address === undefined || address > MAX_ADDRESS) {
    errors.address = 'Enter an address from 0 to 65535.'
  }
  const quantity = parseWhole(row.quantity)
  if (quantity === undefined || quantity < 1 || quantity > info.maxQuantity) {
    errors.quantity = `Enter a whole number from 1 to ${String(info.maxQuantity)}: one request reads at most ${String(info.maxQuantity)} ${info.plural}.`
  } else if (errors.address === undefined && address !== undefined && address + quantity - 1 > MAX_ADDRESS) {
    // APP §4.4: the range ends at address 65535 at the latest.
    const fit = MAX_ADDRESS - address + 1
    const items = fit === 1 ? `${info.singular} fits` : `${info.plural} fit`
    errors.quantity = `From address ${String(address)}, at most ${String(fit)} ${items}: the last address is 65535.`
  }
  return errors
}

export function validateDevice(values: DeviceFormValues): DeviceErrors {
  const settings = validate(values.settings)
  const nameError = validateName(values.settings.name, true)
  if (nameError !== undefined) {
    settings.name = nameError
  } else {
    delete settings.name
  }

  const reads: Record<string, ReadErrors> = {}
  const labels = new Map<string, number>()
  values.reads.forEach((row, i) => {
    const errors = validateReadRow(row)
    if (errors.label === undefined) {
      const key = row.label.trim().toLowerCase()
      const first = labels.get(key)
      if (first !== undefined) {
        errors.label = `Saved read ${String(first + 1)} has this label already.`
      } else {
        labels.set(key, i)
      }
    }
    if (Object.keys(errors).length > 0) {
      reads[row.key] = errors
    }
  })
  const result: DeviceErrors = { settings, reads }
  if (values.reads.length > MAX_READS) {
    result.list = `A device holds at most ${String(MAX_READS)} saved reads.`
  }
  return result
}

export function hasErrors(e: DeviceErrors): boolean {
  return Object.keys(e.settings).length > 0 || Object.keys(e.reads).length > 0 || e.list !== undefined
}

/** A field of the editor: a setting, or a field of one saved read. */
export type FieldLocation = { kind: 'setting'; field: keyof FormValues } | { kind: 'read'; key: string; field: ReadField }

/** The invalid fields in the order the editor shows them, for the error summary and focus. */
export function errorOrder(values: DeviceFormValues, e: DeviceErrors): (FieldLocation & { index?: number })[] {
  const out: (FieldLocation & { index?: number })[] = []
  for (const field of fieldOrder) {
    if (e.settings[field] !== undefined) {
      out.push({ kind: 'setting', field })
    }
  }
  values.reads.forEach((row, index) => {
    for (const field of readFieldOrder) {
      if (e.reads[row.key]?.[field] !== undefined) {
        out.push({ kind: 'read', key: row.key, index, field })
      }
    }
  })
  return out
}

/** Converts valid input into what the API saves; throws on invalid input. */
export function toDraft(values: DeviceFormValues): DeviceDraft {
  if (hasErrors(validateDevice(values))) {
    throw new Error('toDraft: invalid device')
  }
  const settings = toRequest(values.settings)
  return {
    name: values.settings.name.trim(),
    host: settings.host,
    port: settings.port,
    unitId: settings.unitId,
    connectTimeoutMs: settings.connectTimeoutMs,
    responseTimeoutMs: settings.responseTimeoutMs,
    reads: values.reads.map((row) => ({
      label: row.label.trim(),
      table: row.table,
      address: Number(row.address.trim()),
      quantity: Number(row.quantity.trim()),
    })),
  }
}

/**
 * Where a field path of the API ("name", "reads[3].quantity") belongs in
 * the form, or null if the form has no such field.
 */
export function locateApiField(values: DeviceFormValues, field: string): FieldLocation | null {
  const read = /^reads\[(\d+)\]\.(label|table|address|quantity)$/.exec(field)
  if (read?.[1] !== undefined && read[2] !== undefined) {
    const row = values.reads[Number(read[1])]
    return row === undefined ? null : { kind: 'read', key: row.key, field: read[2] as ReadField }
  }
  const settings: Record<string, keyof FormValues> = {
    name: 'name',
    host: 'host',
    port: 'port',
    unitId: 'unitId',
    connectTimeoutMs: 'connectTimeout',
    responseTimeoutMs: 'responseTimeout',
  }
  const s = settings[field]
  return s === undefined ? null : { kind: 'setting', field: s }
}
