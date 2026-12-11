import { describe, expect, it } from 'vitest'
import { explainConnectFailure, explainLoss, formatAddress } from '@/features/connections/connection-errors'

const endpoint = { host: '192.0.2.10', port: 502, connectTimeoutMs: 3000 }

// lastError texts as internal/modbus/client reports them on Linux, macOS
// and Windows.
describe('explainConnectFailure', () => {
  it.each([
    ['client: connect to 192.0.2.10:502: dial tcp 192.0.2.10:502: connect: connection refused', 'checkPort', /refused the connection/],
    ['dial tcp 192.0.2.10:502: connectex: No connection could be made because the target machine actively refused it.', 'checkPort', /refused/],
    ['client: connect to plc:502: dial tcp: lookup plc: no such host', 'editHost', /could not be found/],
    ['client: connect to plc:502: dial tcp: lookup plc on 127.0.0.53:53: server misbehaving', 'editHost', /could not be found/],
    ['client: connect to 192.0.2.10:502: dial tcp 192.0.2.10:502: connect: network is unreachable', 'editHost', /could not be reached/],
    ['client: connect to 192.0.2.10:502: dial tcp 192.0.2.10:502: connect: no route to host', 'editHost', /could not be reached/],
    ['client: connect to 192.0.2.10:502: client: connect timeout after 3s: dial tcp 192.0.2.10:502: i/o timeout', 'tryAgain', /^No answer from 192\.0\.2\.10:502 within 3 s\.$/],
    ['something unexpected', 'tryAgain', /^Could not connect to 192\.0\.2\.10:502\.$/],
  ])('classifies %j', (lastError, action, title) => {
    const e = explainConnectFailure(lastError, endpoint)
    expect(e.action).toBe(action)
    expect(e.title).toMatch(title)
    expect(e.cause).not.toBe('')
  })

  it('treats a missing error text as unknown', () => {
    expect(explainConnectFailure(null, endpoint).action).toBe('tryAgain')
  })
})

describe('explainLoss', () => {
  it.each([
    ['closed by the server: mbap: read MBAP header: EOF', /closed the connection/],
    ['read tcp 127.0.0.1:4000->127.0.0.1:502: read: connection reset by peer', /closed the connection/],
    ['modbus protocol error: protocol identifier: 1, want 0 (TCP §3.1.3)', /not Modbus TCP/],
    ['frame incomplete 2s after its first byte: i/o timeout', /not Modbus TCP/],
    [null, /interrupted/],
  ])('explains %j', (lastError, title) => {
    const e = explainLoss(lastError)
    expect(e.title).toMatch(title)
    expect(e.action).toBe('reconnect')
  })
})

describe('formatAddress', () => {
  it('puts IPv6 addresses in brackets', () => {
    expect(formatAddress({ host: 'fd00::10', port: 502 })).toBe('[fd00::10]:502')
    expect(formatAddress({ host: 'plc', port: 1502 })).toBe('plc:1502')
  })
})
