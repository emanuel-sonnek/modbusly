import { describe, expect, it } from 'vitest'
import { parseHistory, type HistoryEntry } from '@/api/diagnostics'
import { operationLabel, parseObjectId, resultSummary, targetLabel } from '@/features/diagnostics/describe'
import { historyEntry } from '@/test/fake-backend'

function entry(overrides: Record<string, unknown> = {}): HistoryEntry {
  const e = parseHistory({ trace: false, size: 200, dropped: 0, entries: [historyEntry(overrides)] }).entries[0]
  if (e === undefined) {
    throw new Error('no entry')
  }
  return e
}

const settingsChanged = { kind: 'settingsChanged', functionCode: null, functionName: null, address: null, quantity: null, transactions: [] }

describe('settings changes', () => {
  it('says that writes were turned off when the endpoint changed', () => {
    const e = entry({ ...settingsChanged, settingsChange: { from: { host: 'a', port: 502, unitId: 1 }, to: { host: 'a', port: 502, unitId: 2 }, writeModeReset: true } })
    expect(resultSummary(e)).toEqual({
      severity: 'ok',
      label: 'Connected',
      explanation: 'The TCP connection was established with the new settings. Writes were turned off: the connection is read-only again.',
    })
  })

  it('shows a failed attempt with the new settings as a connection error', () => {
    const e = entry({ ...settingsChanged, error: { code: 'connect_failed', message: 'connection refused', sent: false } })
    expect(resultSummary(e).label).toBe('Connection failed')
  })
})

const exception02 = { code: 'exception', message: 'modbus exception 0x02', sent: true, exceptionCode: 2, exceptionName: 'Illegal Data Address' }

describe('history entries in words', () => {
  it.each<[string, Record<string, unknown>, string, string]>([
    ['a read', {}, 'FC 03 Read Holding Registers', 'address 0, quantity 1'],
    ['a write of two values', { kind: 'write', functionCode: 16, functionName: 'Write Multiple Registers', address: 10, quantity: 2, outcome: 'confirmed' }, 'FC 10 Write Multiple Registers', 'address 10, 2 values'],
    ['a stream access', { kind: 'deviceIdentification', functionCode: 43, readDeviceIdCode: 2, address: null, quantity: null }, 'FC 2B / 0E Read Device Identification', 'regular objects'],
    ['an individual access', { kind: 'deviceIdentification', functionCode: 43, readDeviceIdCode: 4, objectId: 128, address: null, quantity: null }, 'FC 2B / 0E Read Device Identification', 'object 0x80'],
    ['a connection loss', { kind: 'connectionLost', functionCode: null, functionName: null, address: null, quantity: null, transactions: [] }, 'Connection lost', '—'],
    [
      'a change of the unit identifier',
      { ...settingsChanged, settingsChange: { from: { host: 'fd00::10', port: 502, unitId: 1 }, to: { host: 'fd00::10', port: 502, unitId: 7 }, writeModeReset: true } },
      'Settings changed',
      '[fd00::10]:502, unit 1 → [fd00::10]:502, unit 7',
    ],
    [
      'a change of the timeouts',
      { ...settingsChanged, settingsChange: { from: { host: '192.0.2.10', port: 502, unitId: 1 }, to: { host: '192.0.2.10', port: 502, unitId: 1 }, writeModeReset: false } },
      'Settings changed',
      '192.0.2.10:502, unit 1, new timeouts',
    ],
  ])('names %s and its target', (_, overrides, operation, target) => {
    const e = entry(overrides)
    expect(operationLabel(e)).toBe(operation)
    expect(targetLabel(e)).toBe(target)
  })

  it.each<[string, Record<string, unknown>, string, string]>([
    ['a successful read', {}, 'ok', 'OK'],
    ['an exception response with its code and name', { error: exception02 }, 'error', 'Exception 02: Illegal Data Address'],
    ['a timeout', { error: { code: 'timeout', message: 'x', sent: true } }, 'error', 'Timeout'],
    ['an unsent read', { error: { code: 'not_connected', message: 'x', sent: false } }, 'error', 'Not connected'],
    ['an unknown write outcome with its cause', { kind: 'write', outcome: 'unknown', error: { code: 'timeout', message: 'x', sent: true } }, 'warning', 'Outcome unknown: Timeout'],
    ['a rejected write', { kind: 'write', outcome: 'rejected', error: exception02 }, 'error', 'Rejected: Exception 02: Illegal Data Address'],
    ['a device without identification', { kind: 'deviceIdentification', error: { ...exception02, exceptionCode: 1, exceptionName: 'Illegal Function' } }, 'info', 'Exception 01: Illegal Function'],
    ['a refused connection attempt', { kind: 'connect', error: { code: 'connect_failed', message: 'connection refused', sent: false } }, 'error', 'Connection failed'],
    ['a successful reconnect', { kind: 'reconnect' }, 'ok', 'Connected'],
  ])('summarises %s', (_, overrides, severity, label) => {
    expect(resultSummary(entry(overrides))).toMatchObject({ severity, label })
  })

  it('explains an exception in plain language, keeping the code in the label', () => {
    expect(resultSummary(entry({ error: exception02 })).explanation).toBe('The device has no data at this address range.')
  })
})

describe('parseObjectId', () => {
  it.each([
    ['0', 0],
    ['255', 255],
    ['0x80', 128],
    ['0XfF', 255],
    [' 7 ', 7],
  ])('accepts %s', (input, id) => {
    expect(parseObjectId(input)).toEqual({ id })
  })

  it.each(['256', '-1', '0x100', '', 'abc', '1.5'])('refuses %j', (input) => {
    expect(parseObjectId(input)).toHaveProperty('error')
  })
})
