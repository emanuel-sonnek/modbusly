import { describe, expect, it } from 'vitest'
import { ApiError, BackendUnreachableError } from '@/api/client'
import { parseWriteResult, type WriteRequest } from '@/api/writes'
import { explainWriteFailure, explainWriteResult } from '@/features/writing/write-outcome'
import { writeException, writeResponse, writeTimeout, type WriteBody } from '@/test/fake-backend'

const ctx = { unitId: 1, responseTimeoutMs: 2000 }
const single: WriteRequest = { requestId: 'a', functionCode: 6, address: 100, values: { kind: 'registers', registers: [7] } }
const multiple: WriteRequest = { requestId: 'b', functionCode: 15, address: 0, values: { kind: 'coils', coils: [true, false] } }

function body(req: WriteRequest): WriteBody {
  const values = req.values.kind === 'coils' ? { coils: req.values.coils } : { registers: req.values.registers }
  return { requestId: req.requestId, functionCode: req.functionCode, address: req.address, ...values }
}

function explain(answer: unknown, req = single) {
  return explainWriteResult(parseWriteResult(answer, req), ctx)
}

function sentError(code: string, extra: Record<string, unknown> = {}) {
  return writeResponse(body(single), 'unknown', { code, message: code, sent: true, ...extra })
}

describe('explainWriteResult', () => {
  it('confirmed: an acknowledgement, with reading back as the next step', () => {
    const e = explain(writeResponse(body(single)))
    expect(e).toMatchObject({ outcome: 'confirmed', title: 'Confirmed: the device acknowledged the write.', actions: [{ kind: 'readBack' }] })
  })

  it('accepted (exception 05): not finished, read later, no automatic retry', () => {
    const e = explain(writeException(body(single), 5, 'Acknowledge'))
    expect(e.outcome).toBe('accepted')
    expect(e.title).toBe('Accepted: the device accepted the write but has not finished processing it.')
    expect(e.advice).toMatch(/does not ask again on its own/)
    expect(e.actions).toEqual([{ kind: 'readBack' }])
  })

  it.each([
    [0x01, 'Illegal Function', /does not support Write Single Register\. Many devices that lack it accept Write Multiple Registers/, 'useMultiple'],
    [0x02, 'Illegal Data Address', /no data at this address/, 'edit'],
    [0x03, 'Illegal Data Value', /does not accept these values/, 'edit'],
    [0x06, 'Server Device Busy', /busy/, 'writeAgain'],
  ])('rejected with exception %i: says nothing was changed, why, and what to do', (code, name, cause, action) => {
    const e = explain(writeException(body(single), code, name))
    expect(e.outcome).toBe('rejected')
    expect(e.title).toBe('Rejected: the device refused the write. Nothing was changed.')
    expect(e.cause).toMatch(cause)
    expect(e.actions[0]?.kind).toBe(action)
  })

  it('rejected with exception 01 for Write Multiple: edit, since there is no alternative function', () => {
    const e = explain(writeException(body(multiple), 1, 'Illegal Function'), multiple)
    expect(e.cause).toBe('The device does not support Write Multiple Coils.')
    expect(e.actions).toEqual([{ kind: 'edit', field: 'values' }])
  })

  it('rejected with exception 02: points at the start field', () => {
    expect(explain(writeException(body(single), 2, 'Illegal Data Address')).actions).toEqual([{ kind: 'edit', field: 'start' }])
  })

  it('rejected with exception 0A: names the unit identifier', () => {
    expect(explain(writeException(body(single), 0x0a, 'Gateway Path Unavailable')).cause).toMatch(/unit identifier 1/)
  })

  it.each([
    ['a timeout', writeTimeout(body(single)), /^No response within 2 s\./],
    ['a lost connection', sentError('connection_lost'), /^The connection was lost after the write was sent\./],
    ['a closed connection', sentError('closed'), /^The connection was closed after the write was sent\./],
    ['a cancelled request', sentError('cancelled'), /^The page stopped waiting/],
    ['a protocol error', sentError('protocol_error', { spec: 'APP §6.6' }), /does not match the write \(APP §6\.6\)/],
    ['a transport error', sentError('transport_error'), /after it may have been sent/],
    ['exception 04', writeException(body(single), 4, 'Server Device Failure'), /internal failure.*exception 04/],
    ['exception 08', writeException(body(single), 8, 'Memory Parity Error'), /memory parity error.*exception 08/],
    ['exception 0B', writeException(body(single), 0x0b, 'Gateway Target Device Failed to Respond'), /exception 0B.*Unit identifier 1/],
    ['an undefined exception code', writeException(body(single), 0x07, 'unknown exception code'), /exception 07, which does not say/],
  ])('unknown after %s: never success or failure, with read-back, write again and dismiss (criterion S4)', (_, answer, cause) => {
    const e = explain(answer)
    expect(e.outcome).toBe('unknown')
    expect(e.title).toBe('Outcome unknown: the device may or may not have applied this write.')
    expect(e.cause).toMatch(cause)
    expect(e.advice).toBe('Read the current values before writing again: writing again may apply the change twice.')
    expect(e.actions.map((a) => a.kind)).toEqual(['readBack', 'writeAgain', 'dismiss'])
  })

  it('not sent because the connection is not open: says the device was not changed, and how to recover', () => {
    const e = explain(writeResponse(body(single), 'notSent', { code: 'not_connected', message: 'x', sent: false }))
    expect(e).toMatchObject({ outcome: 'notSent', title: 'Nothing was sent: the device was not changed.', actions: [] })
    expect(e.cause).toMatch(/Use Reconnect/)
  })
})

describe('explainWriteFailure', () => {
  it.each([
    [new ApiError(409, 'write_mode_read_only', 'x'), /Writes are off for this connection/],
    [new ApiError(404, 'connection_not_found', 'x'), /no longer exists/],
    [new ApiError(401, 'session_required', 'x'), /no session/],
    [new ApiError(503, 'shutting_down', 'x'), /shutting down/],
    [new ApiError(400, 'invalid_field', 'must be 0 to 65535', 'address'), /^Modbusly refused the write: must be 0 to 65535$/],
    [new ApiError(409, 'write_in_progress', 'still running'), /refused the write: still running/],
  ])('a refusal before sending (%s) is "not sent"', (err, cause) => {
    const e = explainWriteFailure(err)
    expect(e.outcome).toBe('notSent')
    expect(e.cause).toMatch(cause)
  })

  // explainWriteFailure takes any thrown value; typed as unknown so that the
  // plain errors below are not inferred as BackendUnreachableError.
  it.each<[string, unknown, RegExp]>([
    ['Modbusly not answering', new BackendUnreachableError(new Error('down')), /Modbusly did not answer/],
    ['an internal error', new ApiError(500, 'internal_error', 'x'), /internal error/],
    ['an answer the page cannot interpret', new TypeError('write result: unknown outcome'), /cannot interpret, so it is no acknowledgement/],
    ['anything else', new Error('x'), /may or may not have been sent/],
  ])('%s after the write was handed over is an unknown outcome, never success', (_, err, cause) => {
    const e = explainWriteFailure(err)
    expect(e.outcome).toBe('unknown')
    expect(e.cause).toMatch(cause)
  })
})
