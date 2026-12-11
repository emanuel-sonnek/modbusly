// History entries in words: what the operation was, what it concerned and
// how it ended. Each result has a short label for the table and an
// explanation in plain language; the precise code, message and rule stay
// available in the frame inspector (workflows §5: errors understandable
// without hiding the protocol detail).
import type { Endpoint, HistoryEntry } from '@/api/diagnostics'
import type { ModbusError } from '@/api/transactions'
import { exceptionLabel, exceptionMeaning } from '@/lib/exceptions'
import { formatFunctionCode } from '@/lib/notation'

/** How a result is shown: icon and colour of the status language (design-system.md). */
export type Severity = 'ok' | 'info' | 'warning' | 'error'

export interface ResultSummary {
  severity: Severity
  /** "OK", "Exception 02: Illegal Data Address", "Timeout". */
  label: string
  /** What it means, in plain language. */
  explanation: string
}

const accessNames: Record<number, string> = {
  1: 'basic objects',
  2: 'regular objects',
  3: 'extended objects',
}

/** "FC 03 Read Holding Registers", "FC 2B / 0E Read Device Identification", "Connect". */
export function operationLabel(e: HistoryEntry): string {
  switch (e.kind) {
    case 'connect':
      return 'Connect'
    case 'reconnect':
      return 'Reconnect'
    case 'connectionLost':
      return 'Connection lost'
    case 'settingsChanged':
      return 'Settings changed'
    case 'deviceIdentification':
      return 'FC 2B / 0E Read Device Identification'
    case 'read':
    case 'write':
      return `${formatFunctionCode(e.functionCode ?? 0)} ${e.functionName ?? ''}`.trim()
  }
}

/** "address 0, quantity 10", "address 4, 2 values", "basic objects", "object 0x80". */
export function targetLabel(e: HistoryEntry): string {
  switch (e.kind) {
    case 'read':
      return `address ${String(e.address)}, quantity ${String(e.quantity)}`
    case 'write':
      return `address ${String(e.address)}, ${String(e.quantity)} ${e.quantity === 1 ? 'value' : 'values'}`
    case 'deviceIdentification':
      return e.readDeviceIdCode === 4 ? `object ${formatObjectId(e.objectId ?? 0)}` : (accessNames[e.readDeviceIdCode ?? 0] ?? '—')
    case 'connect':
    case 'reconnect':
    case 'connectionLost':
      return '—'
    case 'settingsChanged': {
      const c = e.settingsChange
      if (c === null) {
        return '—'
      }
      const from = formatEndpoint(c.from)
      const to = formatEndpoint(c.to)
      return from === to ? `${to}, new timeouts` : `${from} → ${to}`
    }
  }
}

/** "192.0.2.10:502, unit 1"; an IPv6 address in brackets. */
function formatEndpoint(e: Endpoint): string {
  const host = e.host.includes(':') ? `[${e.host}]` : e.host
  return `${host}:${String(e.port)}, unit ${String(e.unitId)}`
}

/** "0x80": object IDs as two hexadecimal digits, as APP §6.21 lists them. */
export function formatObjectId(id: number): string {
  return `0x${id.toString(16).toUpperCase().padStart(2, '0')}`
}

/** A write outcome (GLOSSARY.md); anything else counts as unknown. */
function outcomeSummary(outcome: string | null): ResultSummary {
  switch (outcome) {
    case 'confirmed':
      return { severity: 'ok', label: 'Confirmed', explanation: 'The device acknowledged the write.' }
    case 'rejected':
      return { severity: 'error', label: 'Rejected', explanation: 'The device refused the write; nothing was changed.' }
    case 'accepted':
      return { severity: 'info', label: 'Accepted', explanation: 'The device accepted the write but has not confirmed that it finished.' }
    case 'notSent':
      return { severity: 'error', label: 'Not sent', explanation: 'Nothing was sent; the device cannot have changed.' }
    default:
      return {
        severity: 'warning',
        label: 'Outcome unknown',
        explanation: 'The device may or may not have applied the write. Read the current values before writing again.',
      }
  }
}

/** How the entry ended. */
export function resultSummary(e: HistoryEntry): ResultSummary {
  if (e.kind === 'write') {
    const outcome = outcomeSummary(e.outcome)
    if (e.error === null) {
      return outcome
    }
    const cause = errorSummary(e.error, e.kind)
    return { ...outcome, label: `${outcome.label}: ${cause.label}`, explanation: `${outcome.explanation} ${cause.explanation}` }
  }
  if (e.error !== null) {
    return errorSummary(e.error, e.kind)
  }
  switch (e.kind) {
    case 'connect':
    case 'reconnect':
      return { severity: 'ok', label: 'Connected', explanation: 'The TCP connection was established.' }
    case 'settingsChanged':
      return {
        severity: 'ok',
        label: 'Connected',
        explanation: `The TCP connection was established with the new settings.${e.settingsChange?.writeModeReset === true ? ' Writes were turned off: the connection is read-only again.' : ''}`,
      }
    default:
      return { severity: 'ok', label: 'OK', explanation: 'The device answered.' }
  }
}

/** The error of an entry as a short label and its meaning. */
export function errorSummary(error: ModbusError, kind: HistoryEntry['kind']): ResultSummary {
  const exception = exceptionLabel(error)
  if (exception !== null && error.exceptionCode !== null) {
    if (kind === 'deviceIdentification' && error.exceptionCode === 0x01) {
      return { severity: 'info', label: exception, explanation: 'This device does not support device identification.' }
    }
    return { severity: 'error', label: exception, explanation: exceptionMeaning(error.exceptionCode) }
  }
  switch (error.code) {
    case 'timeout':
      return {
        severity: 'error',
        label: 'Timeout',
        explanation: 'No response arrived within the response timeout. Wrong unit identifier, a busy device or a timeout that is too short are likely causes.',
      }
    case 'not_connected':
      return { severity: 'error', label: 'Not connected', explanation: 'The connection was not open; nothing was sent.' }
    case 'connection_lost':
      return {
        severity: 'error',
        label: 'Connection lost',
        explanation: 'The connection ended without being closed here: by the device, the network, or a frame Modbusly could not read.',
      }
    case 'closed':
      return { severity: 'error', label: 'Closed', explanation: 'The connection was closed while this was running.' }
    case 'cancelled':
      return { severity: 'error', label: 'Cancelled', explanation: 'The page stopped waiting before the device answered.' }
    case 'protocol_error':
      return {
        severity: 'error',
        label: 'Protocol error',
        explanation: `The response breaks a rule of the specification${error.spec === null ? '' : ` (${error.spec})`}, so Modbusly did not use it.`,
      }
    case 'connect_timeout':
      return { severity: 'error', label: 'Connect timeout', explanation: 'The device did not accept the TCP connection within the connect timeout.' }
    case 'connect_failed':
      return { severity: 'error', label: 'Connection failed', explanation: 'The TCP connection could not be established.' }
    default:
      return { severity: 'error', label: 'Transport error', explanation: 'The transaction failed; the message says why.' }
  }
}

/** The round trip of the entry's last transaction, in microseconds, or null. */
export function lastRoundTrip(e: HistoryEntry): number | null {
  return e.transactions.at(-1)?.roundTripMicros ?? null
}

/**
 * Parses an object ID as typed: decimal 0–255 or hexadecimal 0x00–0xFF.
 * Returns the ID, or the error to show on the field.
 */
export function parseObjectId(input: string): { id: number } | { error: string } {
  const s = input.trim()
  const hex = /^0x([0-9a-f]{1,2})$/i.exec(s)
  if (hex?.[1] !== undefined) {
    return { id: Number.parseInt(hex[1], 16) }
  }
  if (/^\d{1,3}$/.test(s) && Number(s) <= 255) {
    return { id: Number(s) }
  }
  return { error: 'Enter an object ID from 0 to 255, or 0x00 to 0xFF.' }
}
