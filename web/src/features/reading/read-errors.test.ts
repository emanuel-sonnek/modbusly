import { describe, expect, it } from 'vitest'
import type { ModbusError } from '@/api/transactions'
import { explainReadError, type ReadContext } from '@/features/reading/read-errors'
import { exceptionLabel } from '@/lib/exceptions'

const ctx: ReadContext = {
  address: 100,
  enteredAsAddress: true,
  functionName: 'Read Holding Registers',
  unitId: 255,
  responseTimeoutMs: 2000,
}

function exception(code: number, name: string | null = null): ModbusError {
  return { code: 'exception', message: '…', sent: true, exceptionCode: code, exceptionName: name, spec: null }
}

function failure(code: string): ModbusError {
  return { code, message: '…', sent: code !== 'not_connected', exceptionCode: null, exceptionName: null, spec: null }
}

describe('explainReadError: exception responses (APP §7, workflows §5)', () => {
  it.each([
    [0x01, 'The device does not support this function.', 'chooseTable'],
    [0x03, 'The device rejected the request’s values.', 'readFewer'],
    [0x04, 'The device reported an internal failure.', 'readAgain'],
    [0x05, 'The device accepted the request and is still processing it.', 'readAgain'],
    [0x06, 'The device is busy.', 'readAgain'],
    [0x0a, 'The gateway could not reach the target device.', 'readAgain'],
    [0x0b, 'The target device behind the gateway did not answer.', 'readAgain'],
    [0x08, 'The device refused the read with exception 08.', 'readAgain'],
    [0x42, 'The device refused the read with exception 42.', 'readAgain'],
  ])('explains exception %i', (code, title, action) => {
    const e = explainReadError(exception(code), ctx)
    expect(e.title).toBe(title)
    expect(e.action).toBe(action)
  })

  it('names the function the device does not support', () => {
    expect(explainReadError(exception(0x01), ctx).cause).toContain('Read Holding Registers is not among it')
  })

  it('suggests the previous address for exception 02 when an address was entered', () => {
    const e = explainReadError(exception(0x02), ctx)
    expect(e.title).toBe('The device has no data at this address range.')
    expect(e.cause).toContain('lists address 99 as number #100')
    expect(e.action).toBe('tryPreviousAddress')
  })

  it.each([
    ['a number or legacy reference was entered', { enteredAsAddress: false, address: 100 }],
    ['the address is already 0', { enteredAsAddress: true, address: 0 }],
  ])('suggests reading fewer for exception 02 when %s', (_, overrides) => {
    expect(explainReadError(exception(0x02), { ...ctx, ...overrides }).action).toBe('readFewer')
  })

  it('names the unit identifier for gateway exceptions', () => {
    expect(explainReadError(exception(0x0b), { ...ctx, unitId: 7 }).cause).toContain('unit identifier 7')
  })
})

describe('explainReadError: other errors (docs/api.md, "Modbus errors")', () => {
  it.each([
    ['timeout', 'The device did not answer within 2 s.', 'readAgain'],
    ['not_connected', 'Nothing was sent: the connection is not open.', 'reconnect'],
    ['connection_lost', 'The connection was lost while waiting for the answer.', 'reconnect'],
    ['closed', 'The connection was closed before the answer arrived.', null],
    ['cancelled', 'The read was cancelled before the answer arrived.', 'readAgain'],
    ['protocol_error', 'The device sent a response Modbusly cannot interpret.', 'readAgain'],
    ['transport_error', 'The read failed.', 'readAgain'],
    ['something_new', 'The read failed.', 'readAgain'],
  ])('explains %s', (code, title, action) => {
    const e = explainReadError(failure(code), ctx)
    expect(e.title).toBe(title)
    expect(e.action).toBe(action)
  })

  it('names the response timeout of the connection and the unit identifier as a cause', () => {
    const e = explainReadError(failure('timeout'), { ...ctx, responseTimeoutMs: 500, unitId: 1 })
    expect(e.title).toBe('The device did not answer within 0.5 s.')
    expect(e.cause).toMatch(/^The unit identifier 1 may be wrong/)
  })
})

describe('exceptionLabel', () => {
  it('shows the code as two hexadecimal digits with the name the API reports', () => {
    expect(exceptionLabel(exception(0x02, 'Illegal Data Address'))).toBe('Exception 02: Illegal Data Address')
    expect(exceptionLabel(exception(0x0b, 'Gateway Target Device Failed to Respond'))).toBe(
      'Exception 0B: Gateway Target Device Failed to Respond',
    )
    expect(exceptionLabel(exception(0x42))).toBe('Exception 42')
  })

  it('is absent for errors other than exceptions', () => {
    expect(exceptionLabel(failure('timeout'))).toBeNull()
  })
})
