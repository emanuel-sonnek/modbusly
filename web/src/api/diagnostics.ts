// Diagnostics (docs/api.md): the operation history of a connection with its
// annotated frames, and device identification (0x2B / 0x0E, APP §6.21).
// Answers are narrowed from unknown before they reach components; the
// frames are annotated by the backend, the page never decodes bytes.
import { request } from '@/api/client'
import { boolean, number, record, string } from '@/api/parse'
import { parseDeviations, parseError, parseTransaction, type Deviation, type ModbusError, type Transaction } from '@/api/transactions'

export type OperationKind = 'read' | 'write' | 'deviceIdentification' | 'connect' | 'reconnect' | 'connectionLost' | 'settingsChanged'

const kinds: readonly OperationKind[] = ['read', 'write', 'deviceIdentification', 'connect', 'reconnect', 'connectionLost', 'settingsChanged']

/** One field of a frame: its bytes, name, meaning and specification section. */
export interface FrameField {
  offset: number
  length: number
  name: string
  value: string
  spec: string
  /** How the field departs from the specification or the request; null if it does not. */
  problem: string | null
}

/** One transaction of an operation; frames only while protocol tracing was on. */
export interface HistoryTransaction {
  sent: boolean
  transactionId: number | null
  unitId: number | null
  sentAt: string | null
  receivedAt: string | null
  roundTripMicros: number | null
  /** ADU, MBAP header included, as lower-case hexadecimal; null if not recorded or not sent. */
  request: string | null
  response: string | null
  deviations: Deviation[]
  /** Annotated fields; only in the answer for one entry. */
  requestFields: FrameField[] | null
  responseFields: FrameField[] | null
}

export interface HistoryEntry {
  /** Sequence number of the entry on its connection, from 1, never reused. */
  id: number
  kind: OperationKind
  at: string
  durationMicros: number
  functionCode: number | null
  functionName: string | null
  address: number | null
  quantity: number | null
  readDeviceIdCode: number | null
  objectId: number | null
  /** The write outcome of a write. */
  outcome: string | null
  error: ModbusError | null
  traced: boolean
  omittedTransactions: number
  transactions: HistoryTransaction[]
  /** What a settingsChanged entry changed; null for other kinds. */
  settingsChange: SettingsChange | null
}

/** Where a connection's requests go. */
export interface Endpoint {
  host: string
  port: number
  unitId: number
}

export interface SettingsChange {
  from: Endpoint
  to: Endpoint
  /** Writes were enabled and the endpoint changed, so the write mode returned to read-only. */
  writeModeReset: boolean
}

export interface History {
  trace: boolean
  size: number
  dropped: number
  /** Oldest first. */
  entries: HistoryEntry[]
}

export function getHistory(connectionId: string): Promise<History> {
  return request(`/connections/${encodeURIComponent(connectionId)}/history`).then(parseHistory)
}

/** One entry with its frames annotated field by field. */
export function getHistoryEntry(connectionId: string, entryId: number): Promise<HistoryEntry> {
  return request(`/connections/${encodeURIComponent(connectionId)}/history/${String(entryId)}`).then((body) => {
    const e = parseEntry(body)
    if (e.id !== entryId) {
      throw new TypeError(`history entry: "id" is ${String(e.id)}, but ${String(entryId)} was requested`)
    }
    return e
  })
}

export function clearHistory(connectionId: string): Promise<void> {
  return request(`/connections/${encodeURIComponent(connectionId)}/history`, { method: 'DELETE' }).then(() => undefined)
}

export function parseHistory(body: unknown): History {
  const h = record(body, 'history')
  if (!Array.isArray(h.entries)) {
    throw new TypeError('history: "entries" is not an array')
  }
  return {
    trace: boolean(h, 'trace'),
    size: number(h, 'size'),
    dropped: number(h, 'dropped'),
    entries: h.entries.map(parseEntry),
  }
}

function parseEntry(value: unknown): HistoryEntry {
  const e = record(value, 'history entry')
  const kind = e.kind
  if (typeof kind !== 'string' || !(kinds as readonly string[]).includes(kind)) {
    throw new TypeError(`history entry: unknown kind ${JSON.stringify(kind)}`)
  }
  if (!Array.isArray(e.transactions)) {
    throw new TypeError('history entry: "transactions" is not an array')
  }
  return {
    id: number(e, 'id'),
    kind: kind as OperationKind,
    at: string(e, 'at'),
    durationMicros: number(e, 'durationMicros'),
    functionCode: nullable(e, 'functionCode', number),
    functionName: nullable(e, 'functionName', string),
    address: nullable(e, 'address', number),
    quantity: nullable(e, 'quantity', number),
    readDeviceIdCode: nullable(e, 'readDeviceIdCode', number),
    objectId: nullable(e, 'objectId', number),
    outcome: nullable(e, 'outcome', string),
    error: e.error === null ? null : parseError(e.error, 'history error'),
    traced: boolean(e, 'traced'),
    omittedTransactions: number(e, 'omittedTransactions'),
    transactions: e.transactions.map(parseHistoryTransaction),
    settingsChange: e.settingsChange === null || e.settingsChange === undefined ? null : parseSettingsChange(e.settingsChange),
  }
}

function parseSettingsChange(value: unknown): SettingsChange {
  const c = record(value, 'settings change')
  return { from: parseEndpoint(c.from), to: parseEndpoint(c.to), writeModeReset: boolean(c, 'writeModeReset') }
}

function parseEndpoint(value: unknown): Endpoint {
  const e = record(value, 'endpoint')
  return { host: string(e, 'host'), port: number(e, 'port'), unitId: number(e, 'unitId') }
}

function parseHistoryTransaction(value: unknown): HistoryTransaction {
  const t = record(value, 'history transaction')
  return {
    sent: boolean(t, 'sent'),
    transactionId: nullable(t, 'transactionId', number),
    unitId: nullable(t, 'unitId', number),
    sentAt: nullable(t, 'sentAt', string),
    receivedAt: nullable(t, 'receivedAt', string),
    roundTripMicros: nullable(t, 'roundTripMicros', number),
    request: nullable(t, 'request', hexString),
    response: nullable(t, 'response', hexString),
    deviations: parseDeviations(t.deviations),
    requestFields: t.requestFields === undefined ? null : parseFields(t.requestFields),
    responseFields: t.responseFields === undefined ? null : parseFields(t.responseFields),
  }
}

function parseFields(value: unknown): FrameField[] {
  if (!Array.isArray(value)) {
    throw new TypeError('frame fields: not an array')
  }
  return value.map((v) => {
    const f = record(v, 'frame field')
    return {
      offset: number(f, 'offset'),
      length: number(f, 'length'),
      name: string(f, 'name'),
      value: string(f, 'value'),
      spec: string(f, 'spec'),
      problem: nullable(f, 'problem', string),
    }
  })
}

/** Read Device ID codes (APP §6.21): 1 basic, 2 regular, 3 extended (stream access), 4 one object. */
export type ReadDeviceIdCode = 1 | 2 | 3 | 4

export interface DeviceIdentificationRequest {
  readDeviceIdCode: ReadDeviceIdCode
  /** Only for code 4. */
  objectId?: number
}

export interface DeviceObject {
  id: number
  /** APP §6.21 name, "reserved" or "private". */
  name: string
  category: string
  hex: string
  /** The value as text if every byte is printable ASCII; null otherwise. */
  text: string | null
}

export interface Conformity {
  level: number
  category: string
  individualAccess: boolean
}

interface DeviceIdentificationOutcome {
  request: DeviceIdentificationRequest
  transactions: Transaction[]
  deviations: Deviation[]
  historyId: number
}

export type DeviceIdentification =
  | (DeviceIdentificationOutcome & { status: 'ok'; conformity: Conformity; objects: DeviceObject[] })
  | (DeviceIdentificationOutcome & { status: 'error'; error: ModbusError })

/** Reads the device identification; a read, so it needs no write mode. */
export function readDeviceIdentification(connectionId: string, req: DeviceIdentificationRequest): Promise<DeviceIdentification> {
  return request(`/connections/${encodeURIComponent(connectionId)}/device-identification`, { method: 'POST', body: req }).then(
    (body) => parseDeviceIdentification(body, req),
  )
}

export function parseDeviceIdentification(body: unknown, req: DeviceIdentificationRequest): DeviceIdentification {
  const d = record(body, 'device identification')
  if (number(d, 'readDeviceIdCode') !== req.readDeviceIdCode || nullable(d, 'objectId', number) !== (req.objectId ?? null)) {
    throw new TypeError('device identification: the answer is for another request')
  }
  if (!Array.isArray(d.transactions)) {
    throw new TypeError('device identification: "transactions" is not an array')
  }
  const outcome: DeviceIdentificationOutcome = {
    request: req,
    transactions: d.transactions.map(parseTransaction),
    deviations: parseDeviations(d.deviations),
    historyId: number(d, 'historyId'),
  }
  if (d.error !== null) {
    if (d.objects !== null || d.conformity !== null) {
      throw new TypeError('device identification: objects together with an error')
    }
    return { ...outcome, status: 'error', error: parseError(d.error, 'device identification error') }
  }
  const c = record(d.conformity, 'conformity')
  if (!Array.isArray(d.objects)) {
    throw new TypeError('device identification: "objects" is not an array')
  }
  return {
    ...outcome,
    status: 'ok',
    conformity: { level: number(c, 'level'), category: string(c, 'category'), individualAccess: boolean(c, 'individualAccess') },
    objects: d.objects.map((v) => {
      const o = record(v, 'device object')
      return {
        id: number(o, 'id'),
        name: string(o, 'name'),
        category: string(o, 'category'),
        hex: hexString(o, 'hex'),
        text: nullable(o, 'text', string),
      }
    }),
  }
}

function hexString(o: Record<string, unknown>, key: string): string {
  const v = string(o, key)
  if (!/^(?:[0-9a-f]{2})*$/.test(v)) {
    throw new TypeError(`"${key}" is not lower-case hexadecimal`)
  }
  return v
}

function nullable<T>(o: Record<string, unknown>, key: string, parse: (o: Record<string, unknown>, key: string) => T): T | null {
  return o[key] === null ? null : parse(o, key)
}
