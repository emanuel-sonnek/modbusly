// The values the page knows from the latest successful read of a
// connection. Reading shows them; the write review compares them with the
// new values. They are a snapshot of what the device held when they were
// read, never a live view (docs/ux/README.md, principle 2).
import type { ReadResult } from '@/api/reads'
import { tableOf, type DataTable } from '@/lib/notation'

export interface ValuesSnapshot {
  /** Sequence number of the read that produced them (nextSequence). */
  attempt: number
  result: Extract<ReadResult, { status: 'ok' }>
  /** When the device's response arrived (RFC 3339, Modbusly's clock). */
  receivedAt: string
  /** When the page stored them (Date.now()), for the age a poll promises; independent of Modbusly's clock. */
  storedAt: number
  /** The connection was lost or closed after these values were read. */
  lostSince: boolean
  /** A write that may have changed some of these values followed the read. */
  writtenSince: boolean
}

let sequence = 0

/** A number greater than any returned before, so that the page can order its reads and writes. */
export function nextSequence(): number {
  return ++sequence
}

/** A snapshot of the values of a successful read. */
export function snapshotOf(attempt: number, result: Extract<ReadResult, { status: 'ok' }>): ValuesSnapshot {
  return {
    attempt,
    result,
    receivedAt: result.transaction.receivedAt ?? new Date().toISOString(),
    storedAt: Date.now(),
    lostSince: false,
    writtenSince: false,
  }
}

export function snapshotTable(s: ValuesSnapshot): DataTable {
  return tableOf(s.result.request.functionCode)
}

/** The value the snapshot holds for address in table, or undefined if it does not cover it. */
export function valueAt(s: ValuesSnapshot | null, table: DataTable, address: number): boolean | number | undefined {
  if (s === null || snapshotTable(s) !== table) {
    return undefined
  }
  const i = address - s.result.request.address
  const v = s.result.values
  return v.kind === 'bits' ? v.bits[i] : v.registers[i]
}

/** Whether count items of table from address include at least one item of the snapshot. */
export function overlaps(s: ValuesSnapshot, table: DataTable, address: number, count: number): boolean {
  const req = s.result.request
  return snapshotTable(s) === table && address < req.address + req.quantity && req.address < address + count
}
