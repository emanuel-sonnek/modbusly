// Writes of coils and holding registers (docs/api.md, "POST
// /api/v1/connections/{id}/write"). The answer is narrowed from unknown and
// checked against the request before it reaches components: an outcome is
// shown only if the API echoes exactly the write that was asked for, and
// only a consistent `confirmed` answer counts as an acknowledgement.
import { request } from '@/api/client'
import { boolean, number, record, string } from '@/api/parse'
import { parseDeviations, parseError, parseTransaction, type Deviation, type ModbusError, type Transaction } from '@/api/transactions'

/** Write Single Coil, Write Single Register, Write Multiple Coils, Write Multiple Registers (APP §6.5, §6.6, §6.11, §6.12). */
export type WriteFunctionCode = 5 | 6 | 15 | 16

export type WriteValues = { kind: 'coils'; coils: boolean[] } | { kind: 'registers'; registers: number[] }

export interface WriteRequest {
  /** Identifies one user action; a repeated submission with it is never sent twice (ADR 0003). */
  requestId: string
  functionCode: WriteFunctionCode
  /** Zero-based PDU address 0–65535 (APP §4.4). */
  address: number
  values: WriteValues
}

/** The five write outcomes (GLOSSARY.md, docs/compliance.md §7). */
export type WriteOutcome = 'confirmed' | 'notSent' | 'rejected' | 'accepted' | 'unknown'

export interface WriteResult {
  request: WriteRequest
  /** When Modbusly started the write (RFC 3339). */
  at: string
  outcome: WriteOutcome
  /** The recorded result of an earlier submission with the same request identifier; nothing was sent now. */
  replayed: boolean
  /** Null exactly when the outcome is confirmed. */
  error: ModbusError | null
  transaction: Transaction
  deviations: Deviation[]
  /** The write's entry in the connection's operation history; a replay has that of the write it repeats. */
  historyId: number
}

const outcomes: readonly WriteOutcome[] = ['confirmed', 'notSent', 'rejected', 'accepted', 'unknown']

export function isCoilFunction(fc: WriteFunctionCode): boolean {
  return fc === 5 || fc === 15
}

export function countOf(values: WriteValues): number {
  return values.kind === 'coils' ? values.coils.length : values.registers.length
}

/**
 * A new request identifier: 32 hexadecimal digits from 128 random bits.
 * crypto.randomUUID would need a secure context, which a page served over
 * plain HTTP to another machine (--allow-remote) is not.
 */
export function newRequestId(): string {
  const bytes = crypto.getRandomValues(new Uint8Array(16))
  return Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('')
}

/**
 * Sends one write. Resolves with its outcome once the device answered or
 * Modbusly gave up; rejects with ApiError when the API refused the write
 * before sending it, and with BackendUnreachableError or TypeError when the
 * outcome cannot be known from the answer.
 */
export function writeValues(connectionId: string, req: WriteRequest): Promise<WriteResult> {
  const body = {
    requestId: req.requestId,
    functionCode: req.functionCode,
    address: req.address,
    ...(req.values.kind === 'coils' ? { coils: req.values.coils } : { registers: req.values.registers }),
  }
  return request(`/connections/${encodeURIComponent(connectionId)}/write`, { method: 'POST', body }).then((answer) =>
    parseWriteResult(answer, req),
  )
}

export function parseWriteResult(body: unknown, req: WriteRequest): WriteResult {
  const r = record(body, 'write result')
  if (string(r, 'requestId') !== req.requestId) {
    throw new TypeError('write result: another "requestId" than sent')
  }
  for (const key of ['functionCode', 'address'] as const) {
    if (number(r, key) !== req[key]) {
      throw new TypeError(`write result: "${key}" is ${String(r[key])}, but ${String(req[key])} was sent`)
    }
  }
  checkEcho(r, req.values)

  const outcome = r.outcome
  if (typeof outcome !== 'string' || !(outcomes as readonly string[]).includes(outcome)) {
    throw new TypeError(`write result: unknown outcome ${JSON.stringify(outcome)}`)
  }
  const error = r.error === null ? null : parseError(r.error, 'write error')
  // Only a confirmed outcome comes without an error, and a write reported
  // as not sent must not have been sent: anything else is a contradiction,
  // and a contradictory answer is no acknowledgement.
  if ((outcome === 'confirmed') !== (error === null)) {
    throw new TypeError(`write result: outcome ${outcome} ${error === null ? 'without' : 'with'} an error`)
  }
  if (outcome === 'notSent' && error?.sent === true) {
    throw new TypeError('write result: outcome notSent for a write that was sent')
  }
  const transaction = parseTransaction(r.transaction)
  if (outcome === 'confirmed' && (!transaction.sent || transaction.receivedAt === null)) {
    throw new TypeError('write result: outcome confirmed without a response')
  }
  return {
    request: req,
    at: string(r, 'at'),
    outcome: outcome as WriteOutcome,
    replayed: boolean(r, 'replayed'),
    error,
    transaction,
    deviations: parseDeviations(r.deviations),
    historyId: number(r, 'historyId'),
  }
}

/** The API echoes the values of the write; they must be the values sent. */
function checkEcho(r: Record<string, unknown>, values: WriteValues) {
  const key = values.kind
  const other = key === 'coils' ? 'registers' : 'coils'
  if (r[other] !== undefined) {
    throw new TypeError(`write result: "${other}" in the answer to a write of ${key}`)
  }
  const sent: readonly unknown[] = values.kind === 'coils' ? values.coils : values.registers
  const echo = r[key]
  if (!Array.isArray(echo) || echo.length !== sent.length || echo.some((v, i) => v !== sent[i])) {
    throw new TypeError(`write result: "${key}" differs from the values sent`)
  }
}
