import { describe, expect, it, vi } from 'vitest'
import { ApiError, BackendUnreachableError, isSessionMissing } from '@/api/client'
import { createConnection, deleteConnection, getStatus, listConnections, parseConnection, reconnect } from '@/api/connections'
import { connection, installFakeBackend, json, problem } from '@/test/fake-backend'

describe('API client', () => {
  it('posts a new connection as JSON to /api/v1/connections', async () => {
    const backend = installFakeBackend()

    const c = await createConnection({ host: 'plc', port: 502, unitId: 1, connectTimeoutMs: 3000, responseTimeoutMs: 2000 })

    expect(backend.requests).toEqual([
      {
        method: 'POST',
        path: '/connections',
        contentType: 'application/json',
        body: { host: 'plc', port: 502, unitId: 1, connectTimeoutMs: 3000, responseTimeoutMs: 2000 },
      },
    ])
    expect(c.host).toBe('plc')
  })

  it('sends GET requests without a body or content type', async () => {
    const backend = installFakeBackend()
    backend.connections.push(connection())

    await expect(listConnections()).resolves.toHaveLength(1)
    expect(backend.requests[0]).toEqual({ method: 'GET', path: '/connections', body: undefined, contentType: null })
  })

  it('reconnects and deletes by ID', async () => {
    const backend = installFakeBackend()
    const c = connection({ state: 'lost', lastError: 'closed by the server: EOF' })
    backend.connections.push(c)

    await expect(reconnect(c.id)).resolves.toMatchObject({ state: 'connected' })
    await expect(deleteConnection(c.id)).resolves.toBeUndefined()
    expect(backend.requests.map((r) => `${r.method} ${r.path}`)).toEqual([
      `POST /connections/${c.id}/reconnect`,
      `DELETE /connections/${c.id}`,
    ])
  })

  it('turns a problem response into an ApiError with code and field', async () => {
    const backend = installFakeBackend()
    backend.override('POST /connections', () => problem(400, 'invalid_field', 'must be from 1 to 65535', 'port'))

    const err: unknown = await createConnection({ host: 'plc', port: 502, unitId: 1, connectTimeoutMs: 0, responseTimeoutMs: 0 }).catch(
      (e: unknown) => e,
    )

    expect(err).toBeInstanceOf(ApiError)
    expect(err).toMatchObject({ status: 400, code: 'invalid_field', field: 'port', message: 'must be from 1 to 65535' })
  })

  it('recognises a missing session by status 401', async () => {
    const backend = installFakeBackend()
    backend.override('GET /status', () => problem(401, 'session_required', 'no valid session'))

    const err: unknown = await getStatus().catch((e: unknown) => e)

    expect(isSessionMissing(err)).toBe(true)
  })

  it('reports a non-JSON error answer without failing on its body', async () => {
    const backend = installFakeBackend()
    backend.override('GET /status', () => new Response('<html>Bad Gateway</html>', { status: 502 }))

    await expect(getStatus()).rejects.toMatchObject({ status: 502, code: 'unknown', message: 'HTTP 502' })
  })

  it('reports a request that got no answer as BackendUnreachableError', async () => {
    vi.stubGlobal('fetch', () => Promise.reject(new TypeError('Failed to fetch')))

    await expect(getStatus()).rejects.toBeInstanceOf(BackendUnreachableError)
  })

  it('reads exposure, version and the connection limit from the status', async () => {
    const backend = installFakeBackend()
    backend.exposed = true

    await expect(getStatus()).resolves.toEqual({ version: 'test', exposed: true, maxConnections: 16 })
  })

  it('accepts a connection list response with json()', async () => {
    const backend = installFakeBackend()
    backend.override('GET /connections', () => json(200, { connections: 'nope' }))

    await expect(listConnections()).rejects.toThrow('"connections" is not an array')
  })
})

describe('parseConnection', () => {
  it('returns a valid connection unchanged', () => {
    const c = connection({ state: 'lost', lastError: 'closed by the server: EOF', responding: true })

    expect(parseConnection(JSON.parse(JSON.stringify(c)))).toEqual(c)
  })

  it.each([
    ['an unknown state', { state: 'paused' }, 'unknown state'],
    ['an unknown write mode', { writeMode: 'yes' }, 'unknown write mode'],
    ['a numeric lastError', { lastError: 5 }, '"lastError"'],
    ['a string port', { port: '502' }, '"port" is not a number'],
    ['a missing ID', { id: undefined }, '"id" is not a string'],
  ])('rejects %s', (_, overrides, message) => {
    expect(() => parseConnection({ ...connection(), ...overrides })).toThrow(message)
  })

  it('rejects anything that is not an object', () => {
    expect(() => parseConnection([])).toThrow('not a JSON object')
    expect(() => parseConnection(null)).toThrow('not a JSON object')
  })
})
