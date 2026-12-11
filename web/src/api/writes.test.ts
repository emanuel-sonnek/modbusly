import { describe, expect, it } from 'vitest'
import { setWriteMode } from '@/api/connections'
import { newRequestId, parseWriteResult, writeValues, type WriteRequest } from '@/api/writes'
import { connection, installFakeBackend, writeException, writeResponse, writeTimeout, type WriteBody } from '@/test/fake-backend'

const registers: WriteRequest = { requestId: 'r1', functionCode: 16, address: 10, values: { kind: 'registers', registers: [0, 65535] } }
const coil: WriteRequest = { requestId: 'r2', functionCode: 5, address: 3, values: { kind: 'coils', coils: [true] } }

function body(req: WriteRequest): WriteBody {
  const values = req.values.kind === 'coils' ? { coils: req.values.coils } : { registers: req.values.registers }
  return { requestId: req.requestId, functionCode: req.functionCode, address: req.address, ...values }
}

describe('writeValues', () => {
  it('posts the write with its request identifier and the values under the key of their data table', async () => {
    const backend = installFakeBackend()
    const c = connection({ writeMode: 'enabled' })
    backend.connections.push(c)

    const result = await writeValues(c.id, coil)

    expect(backend.actions()).toEqual([
      {
        method: 'POST',
        path: `/connections/${c.id}/write`,
        body: { requestId: 'r2', functionCode: 5, address: 3, coils: [true] },
        contentType: 'application/json',
      },
    ])
    expect(result).toMatchObject({ outcome: 'confirmed', error: null, replayed: false, request: coil })
  })

  it('rejects with the problem when the API refuses the write before sending it', async () => {
    const backend = installFakeBackend()
    const c = connection({ writeMode: 'readOnly' })
    backend.connections.push(c)

    await expect(writeValues(c.id, registers)).rejects.toMatchObject({ status: 409, code: 'write_mode_read_only' })
  })
})

describe('setWriteMode', () => {
  it('patches the write mode and returns the connection', async () => {
    const backend = installFakeBackend()
    const c = connection()
    backend.connections.push(c)

    const updated = await setWriteMode(c.id, 'enabled')

    expect(backend.actions()).toEqual([
      { method: 'PATCH', path: `/connections/${c.id}`, body: { writeMode: 'enabled' }, contentType: 'application/json' },
    ])
    expect(updated.writeMode).toBe('enabled')
  })
})

describe('parseWriteResult', () => {
  it.each([
    ['confirmed', writeResponse(body(registers))],
    ['rejected', writeException(body(registers), 2, 'Illegal Data Address')],
    ['accepted', writeException(body(registers), 5, 'Acknowledge')],
    ['unknown', writeTimeout(body(registers))],
  ])('returns the outcome %s with its error and transaction', (outcome, answer) => {
    const result = parseWriteResult(answer, registers)
    expect(result.outcome).toBe(outcome)
    expect(result.error === null).toBe(outcome === 'confirmed')
    expect(result.transaction.sent).toBe(true)
  })

  it('returns notSent for a write that was not sent', () => {
    const answer = writeResponse(body(coil), 'notSent', { code: 'not_connected', message: 'not connected', sent: false }, {
      sent: false,
      request: null,
      response: null,
      sentAt: null,
      receivedAt: null,
      roundTripMicros: null,
      responseFunctionCode: null,
    })
    expect(parseWriteResult(answer, coil)).toMatchObject({ outcome: 'notSent', error: { code: 'not_connected', sent: false } })
  })

  it.each<[string, Record<string, unknown>, RegExp]>([
    ['another request identifier', { requestId: 'other' }, /another "requestId"/],
    ['another address', { address: 11 }, /"address" is 11, but 10 was sent/],
    ['another function code', { functionCode: 6 }, /"functionCode"/],
    ['other values than sent', { registers: [0, 65534] }, /"registers" differs/],
    ['fewer values than sent', { registers: [0] }, /"registers" differs/],
    ['no values', { registers: undefined }, /"registers" differs/],
    ['coils in the answer to a register write', { coils: [true] }, /"coils" in the answer/],
    ['an unknown outcome name', { outcome: 'ok' }, /unknown outcome "ok"/],
    ['confirmed with an error', { error: { code: 'timeout', message: 'x', sent: true } }, /confirmed with an error/],
    ['confirmed without a response', { transaction: { ...writeResponse(body(registers)).transaction, receivedAt: null } }, /confirmed without a response/],
    ['no transaction', { transaction: undefined }, /transaction: not a JSON object/],
    ['no replayed flag', { replayed: undefined }, /"replayed" is not a boolean/],
    ['no history entry', { historyId: undefined }, /"historyId" is not a number/],
  ])('rejects an answer with %s, so that it never counts as an acknowledgement', (_, change, message) => {
    expect(() => parseWriteResult({ ...writeResponse(body(registers)), ...change }, registers)).toThrow(message)
  })

  it('rejects a rejection without an error and a notSent outcome for a write that was sent', () => {
    expect(() => parseWriteResult({ ...writeException(body(registers), 2, 'x'), error: null }, registers)).toThrow(/rejected without an error/)
    expect(() =>
      parseWriteResult(writeResponse(body(registers), 'notSent', { code: 'timeout', message: 'x', sent: true }), registers),
    ).toThrow(/notSent for a write that was sent/)
  })
})

describe('newRequestId', () => {
  it('returns 32 hexadecimal digits, different each time', () => {
    const ids = new Set(Array.from({ length: 100 }, newRequestId))
    expect(ids.size).toBe(100)
    for (const id of ids) {
      expect(id).toMatch(/^[0-9a-f]{32}$/)
    }
  })
})
