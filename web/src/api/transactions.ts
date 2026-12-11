// Parts that reads and writes share in their answers (docs/api.md, "Modbus
// errors" and the read and write endpoints): the transaction as it happened
// on the wire, the Modbus error and deviations from the specification. Each
// is narrowed from unknown before it reaches components.
import { boolean, number, record, string } from '@/api/parse'

/** The `error` of a transaction (docs/api.md, "Modbus errors"). */
export interface ModbusError {
  /** `exception`, `protocol_error`, `timeout`, `not_connected`, `connection_lost`, `closed`, `cancelled` or `transport_error`. */
  code: string
  message: string
  /** Whether the request may have reached the device. */
  sent: boolean
  exceptionCode: number | null
  exceptionName: string | null
  /** The rule a protocol error violates, for example "APP §6.3". */
  spec: string | null
}

/** The transaction as it happened on the wire; fields of what did not happen are null. */
export interface Transaction {
  sent: boolean
  transactionId: number | null
  unitId: number | null
  /** Request ADU, MBAP header included, as lower-case hexadecimal. */
  request: string | null
  response: string | null
  sentAt: string | null
  receivedAt: string | null
  roundTripMicros: number | null
  responseFunctionCode: number | null
}

/** A departure from the specification that still allowed decoding. */
export interface Deviation {
  field: string
  detail: string
  spec: string
}

/** Narrows an `error` object; `what` names it in the message, for example "read error". */
export function parseError(value: unknown, what: string): ModbusError {
  const e = record(value, what)
  return {
    code: string(e, 'code'),
    message: string(e, 'message'),
    sent: boolean(e, 'sent'),
    exceptionCode: e.exceptionCode === undefined ? null : number(e, 'exceptionCode'),
    exceptionName: e.exceptionName === undefined ? null : string(e, 'exceptionName'),
    spec: e.spec === undefined ? null : string(e, 'spec'),
  }
}

export function parseTransaction(value: unknown): Transaction {
  const t = record(value, 'transaction')
  return {
    sent: boolean(t, 'sent'),
    transactionId: nullable(t, 'transactionId', number),
    unitId: nullable(t, 'unitId', number),
    request: nullable(t, 'request', string),
    response: nullable(t, 'response', string),
    sentAt: nullable(t, 'sentAt', string),
    receivedAt: nullable(t, 'receivedAt', string),
    roundTripMicros: nullable(t, 'roundTripMicros', number),
    responseFunctionCode: nullable(t, 'responseFunctionCode', number),
  }
}

export function parseDeviations(value: unknown): Deviation[] {
  if (!Array.isArray(value)) {
    throw new TypeError('"deviations" is not an array')
  }
  return value.map((d) => {
    const o = record(d, 'deviation')
    return { field: string(o, 'field'), detail: string(o, 'detail'), spec: string(o, 'spec') }
  })
}

function nullable<T>(o: Record<string, unknown>, key: string, parse: (o: Record<string, unknown>, key: string) => T): T | null {
  return o[key] === null ? null : parse(o, key)
}
