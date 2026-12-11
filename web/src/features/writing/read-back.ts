// Reading back written values on the user's request: what the device holds
// now, compared with what was written. A read-back is a separate read
// (APP §6.1, §6.3) and says nothing about whether the earlier write was
// applied if the device already held these values.
import type { ReadResult } from '@/api/reads'
import type { WriteRequest } from '@/api/writes'
import { valuesOf } from '@/features/writing/format'
import { formatTime } from '@/lib/time'

export interface Mismatch {
  address: number
  written: boolean | number
  read: boolean | number
}

export type ReadBack =
  | { attemptId: number; status: 'pending' }
  | { attemptId: number; status: 'done'; at: string; count: number; mismatches: Mismatch[] }
  | { attemptId: number; status: 'failed'; text: string }

export function compareReadBack(
  attemptId: number,
  req: WriteRequest,
  result: Extract<ReadResult, { status: 'ok' }>,
): Extract<ReadBack, { status: 'done' }> {
  const written = valuesOf(req.values)
  const read: (boolean | number)[] = result.values.kind === 'bits' ? result.values.bits : result.values.registers
  const mismatches = written.flatMap((w, i) => {
    const r = read[i]
    return r === undefined || r === w ? [] : [{ address: req.address + i, written: w, read: r }]
  })
  return {
    attemptId,
    status: 'done',
    at: result.transaction.receivedAt ?? new Date().toISOString(),
    count: written.length,
    mismatches,
  }
}

export function readBackSummary(r: Extract<ReadBack, { status: 'done' }>): string {
  const at = formatTime(r.at)
  if (r.mismatches.length === 0) {
    return `Read back at ${at}: the device holds the written ${r.count === 1 ? 'value' : 'values'}.`
  }
  const n = r.mismatches.length
  const differ = `${r.count === 1 ? 'value' : 'values'} ${n === 1 ? 'differs' : 'differ'}`
  return `Read back at ${at}: ${String(n)} of ${String(r.count)} ${differ} from what was written.`
}

/** Why a read-back without an exception failed, after "Reading back failed:". */
export function readFailure(code: string, responseTimeoutMs: number): string {
  switch (code) {
    case 'timeout':
      return `no response within ${String(responseTimeoutMs / 1000)} s.`
    case 'not_connected':
      return 'the connection is not open; nothing was sent.'
    case 'connection_lost':
      return 'the connection was lost while waiting for the answer.'
    default:
      return `the read ended with ${code}.`
  }
}
