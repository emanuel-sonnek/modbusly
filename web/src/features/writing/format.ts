// How written values are shown: coils as ON/OFF with their bit, registers
// as unsigned decimal with their hexadecimal raw value (workflows §3,
// review W4).
import type { WriteValues } from '@/api/writes'
import { formatHex } from '@/lib/notation'

export function formatWriteValue(value: boolean | number): string {
  if (typeof value === 'boolean') {
    return value ? 'ON (1)' : 'OFF (0)'
  }
  return `${String(value)} (${formatHex(value)})`
}

export function valuesOf(values: WriteValues): (boolean | number)[] {
  return values.kind === 'coils' ? values.coils : values.registers
}

/** "ON, OFF, ON" or "1000, 2000"; long lists end with the number of values: "1, 2, 3, … (40 values)". */
export function summarizeValues(values: WriteValues, max = 8): string {
  const list = valuesOf(values).map((v) => (typeof v === 'boolean' ? (v ? 'ON' : 'OFF') : String(v)))
  if (list.length <= max) {
    return list.join(', ')
  }
  return `${list.slice(0, max).join(', ')}, … (${String(list.length)} values)`
}
