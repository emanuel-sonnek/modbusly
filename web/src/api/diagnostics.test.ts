import { describe, expect, it } from 'vitest'
import { getHistoryEntry, parseDeviceIdentification, parseHistory, readDeviceIdentification } from '@/api/diagnostics'
import { connection, deviceIdentificationResponse, historyEntry, installFakeBackend, json } from '@/test/fake-backend'

const basic = { readDeviceIdCode: 1 } as const

describe('parseHistory', () => {
  it('returns the entries with their transactions', () => {
    const fields = [{ offset: 0, length: 2, name: 'Transaction identifier', value: '0x0007', spec: 'TCP §3.1.3', problem: null }]
    const entry = historyEntry({ traced: true })
    entry.transactions[0] = { ...entry.transactions[0], request: '000700000006ff0300000001', requestFields: fields } as never
    const h = parseHistory({ trace: true, size: 200, dropped: 3, entries: [entry] })
    expect(h).toMatchObject({ trace: true, size: 200, dropped: 3 })
    expect(h.entries[0]).toMatchObject({
      id: 2,
      kind: 'read',
      functionCode: 3,
      functionName: 'Read Holding Registers',
      transactions: [{ transactionId: 7, request: '000700000006ff0300000001', response: null, requestFields: fields, responseFields: null }],
    })
  })

  it.each<[string, Record<string, unknown>, RegExp]>([
    ['an unknown kind', { kind: 'poll' }, /unknown kind "poll"/],
    ['no transactions', { transactions: null }, /"transactions" is not an array/],
    ['a frame that is not hexadecimal', { transactions: [{ ...historyEntry().transactions[0], request: '<b>' }] }, /not lower-case hexadecimal/],
    ['an error that is no object', { error: 'timeout' }, /history error: not a JSON object/],
    ['no function code field', { functionCode: undefined }, /"functionCode" is not a number/],
  ])('rejects an entry with %s', (_, change, message) => {
    expect(() => parseHistory({ trace: false, size: 200, dropped: 0, entries: [{ ...historyEntry(), ...change }] })).toThrow(message)
  })
})

describe('getHistoryEntry', () => {
  it('rejects an answer for another entry than requested', async () => {
    const backend = installFakeBackend()
    const c = connection()
    backend.connections.push(c)
    backend.override(`GET /connections/${c.id}/history/5`, () => json(200, historyEntry({ id: 6 })))
    await expect(getHistoryEntry(c.id, 5)).rejects.toThrow(/"id" is 6, but 5 was requested/)
  })
})

describe('device identification', () => {
  it('posts the access and returns the objects', async () => {
    const backend = installFakeBackend()
    const c = connection()
    backend.connections.push(c)
    const result = await readDeviceIdentification(c.id, basic)
    expect(backend.actions()).toEqual([
      { method: 'POST', path: `/connections/${c.id}/device-identification`, body: basic, contentType: 'application/json' },
    ])
    expect(result).toMatchObject({
      status: 'ok',
      conformity: { level: 0x81, category: 'basic', individualAccess: true },
      objects: [{ id: 0, text: 'Example vendor' }, { id: 1 }, { id: 2, hex: '0102', text: null }],
      historyId: 4,
    })
  })

  it('returns the error of an exception response', () => {
    const body = { ...deviceIdentificationResponse(basic), conformity: null, objects: null, error: { code: 'exception', message: 'x', sent: true, exceptionCode: 1, exceptionName: 'Illegal Function' } }
    expect(parseDeviceIdentification(body, basic)).toMatchObject({ status: 'error', error: { exceptionCode: 1 } })
  })

  it.each<[string, Record<string, unknown>, RegExp]>([
    ['another access', { readDeviceIdCode: 2 }, /answer is for another request/],
    ['an object for a stream access', { objectId: 3 }, /answer is for another request/],
    ['objects together with an error', { error: { code: 'timeout', message: 'x', sent: true } }, /objects together with an error/],
    ['a value that is not hexadecimal', { objects: [{ id: 0, name: 'VendorName', category: 'basic', hex: 'zz', text: null }] }, /not lower-case hexadecimal/],
    ['no conformity level', { conformity: null }, /conformity: not a JSON object/],
  ])('rejects an answer with %s', (_, change, message) => {
    expect(() => parseDeviceIdentification({ ...deviceIdentificationResponse(basic), ...change }, basic)).toThrow(message)
  })
})
