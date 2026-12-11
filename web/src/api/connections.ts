// Connections and server status (docs/api.md, "Endpoints"). Responses are
// narrowed from unknown before they reach components.
import { request } from '@/api/client'
import { parseSavedRead, type SavedRead } from '@/api/devices'
import { boolean, nullableString, number, record, string } from '@/api/parse'

export type ConnectionState = 'disconnected' | 'connecting' | 'connected' | 'lost'
export type WriteMode = 'readOnly' | 'enabled'

export interface Connection {
  id: string
  /** The name the user gave the connection, if any. */
  name: string | null
  /** The device the settings were copied from, if any; a reference only, the settings are a copy. */
  deviceId: string | null
  host: string
  port: number
  unitId: number
  connectTimeoutMs: number
  responseTimeoutMs: number
  /** The connection's own saved reads, kept by Modbusly in memory until the connection is saved as a device. */
  reads: SavedRead[]
  writeMode: WriteMode
  /** Protocol tracing: while on, the operation history keeps the frames of each operation. */
  trace: boolean
  state: ConnectionState
  /** True after the first valid Modbus response on the current TCP connection. */
  responding: boolean
  lastError: string | null
  discardedResponses: number
  createdAt: string
}

export interface ServerStatus {
  version: string
  /** True when Modbusly listens on a non-loopback address (--allow-remote). */
  exposed: boolean
  maxConnections: number
}

export interface NewConnection {
  /** Optional; omitted or empty means the connection is shown as host:port. */
  name?: string
  /** Optional; must name an existing device. */
  deviceId?: string
  host: string
  port: number
  unitId: number
  connectTimeoutMs: number
  responseTimeoutMs: number
}

/** Settings this session connected with recently; kept in Modbusly's memory only (docs/api.md). */
export interface RecentConnection {
  name: string | null
  deviceId: string | null
  host: string
  port: number
  unitId: number
  connectTimeoutMs: number
  responseTimeoutMs: number
  usedAt: string
}

export function getStatus(): Promise<ServerStatus> {
  return request('/status').then(parseStatus)
}

export function listConnections(): Promise<Connection[]> {
  return request('/connections').then((body) => {
    const list = record(body, 'connections list').connections
    if (!Array.isArray(list)) {
      throw new TypeError('connections list: "connections" is not an array')
    }
    return list.map(parseConnection)
  })
}

/** Creates a connection and connects it; resolves once the attempt ended. */
export function createConnection(settings: NewConnection): Promise<Connection> {
  return request('/connections', { method: 'POST', body: settings }).then(parseConnection)
}

export function reconnect(id: string): Promise<Connection> {
  return request(`/connections/${encodeURIComponent(id)}/reconnect`, { method: 'POST' }).then(parseConnection)
}

/** Changes the write mode; enabling sends nothing to the device, and writes already running are not affected. */
export function setWriteMode(id: string, writeMode: WriteMode): Promise<Connection> {
  return request(`/connections/${encodeURIComponent(id)}`, { method: 'PATCH', body: { writeMode } }).then(parseConnection)
}

/** Switches protocol tracing; this sends nothing to the device. */
export function setTrace(id: string, trace: boolean): Promise<Connection> {
  return request(`/connections/${encodeURIComponent(id)}`, { method: 'PATCH', body: { trace } }).then(parseConnection)
}

/**
 * Changes the settings of an open connection. Anything but the name
 * reconnects with the new settings; nothing queued is sent again, and a
 * new host, port or unit identifier returns the write mode to read-only.
 */
export function updateSettings(id: string, settings: Omit<NewConnection, 'deviceId'>): Promise<Connection> {
  return request(`/connections/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    body: {
      name: settings.name ?? '',
      host: settings.host,
      port: settings.port,
      unitId: settings.unitId,
      connectTimeoutMs: settings.connectTimeoutMs,
      responseTimeoutMs: settings.responseTimeoutMs,
    },
  }).then(parseConnection)
}

/** Replaces the connection's own saved reads, kept by Modbusly in memory only; sends nothing to the device. */
export function setReads(id: string, reads: SavedRead[]): Promise<Connection> {
  return request(`/connections/${encodeURIComponent(id)}`, { method: 'PATCH', body: { reads } }).then(parseConnection)
}

/**
 * Refers the connection to the device its settings and reads were just
 * saved in, names it as the device, and clears its own reads, which the
 * device now holds; one request, so that all change together. A name
 * change alone does not reconnect.
 */
export function linkToDevice(id: string, deviceId: string, name: string): Promise<Connection> {
  return request(`/connections/${encodeURIComponent(id)}`, { method: 'PATCH', body: { deviceId, reads: [], name } }).then(parseConnection)
}

/** Closes the connection and discards it, together with its journal and history. */
export function deleteConnection(id: string): Promise<void> {
  return request(`/connections/${encodeURIComponent(id)}`, { method: 'DELETE' }).then(() => undefined)
}

/** The recent connections of this session, newest first. */
export function listRecentConnections(): Promise<RecentConnection[]> {
  return request('/recent-connections').then((body) => {
    const list = record(body, 'recent connections').recent
    if (!Array.isArray(list)) {
      throw new TypeError('recent connections: "recent" is not an array')
    }
    return list.map((item: unknown) => {
      const r = record(item, 'recent connection')
      return {
        name: nullableString(r, 'name'),
        deviceId: nullableString(r, 'deviceId'),
        host: string(r, 'host'),
        port: number(r, 'port'),
        unitId: number(r, 'unitId'),
        connectTimeoutMs: number(r, 'connectTimeoutMs'),
        responseTimeoutMs: number(r, 'responseTimeoutMs'),
        usedAt: string(r, 'usedAt'),
      }
    })
  })
}

/** Forgets the recent connections of this session; open connections stay. */
export function clearRecentConnections(): Promise<void> {
  return request('/recent-connections', { method: 'DELETE' }).then(() => undefined)
}

const states: readonly ConnectionState[] = ['disconnected', 'connecting', 'connected', 'lost']

export function parseConnection(body: unknown): Connection {
  const c = record(body, 'connection')
  const state = c.state
  if (typeof state !== 'string' || !(states as readonly string[]).includes(state)) {
    throw new TypeError(`connection: unknown state ${JSON.stringify(state)}`)
  }
  const writeMode = c.writeMode
  if (writeMode !== 'readOnly' && writeMode !== 'enabled') {
    throw new TypeError(`connection: unknown write mode ${JSON.stringify(writeMode)}`)
  }
  const lastError = c.lastError
  if (lastError !== null && typeof lastError !== 'string') {
    throw new TypeError('connection: "lastError" is neither a string nor null')
  }
  if (!Array.isArray(c.reads)) {
    throw new TypeError('connection: "reads" is not an array')
  }
  return {
    id: string(c, 'id'),
    name: nullableString(c, 'name'),
    deviceId: nullableString(c, 'deviceId'),
    host: string(c, 'host'),
    port: number(c, 'port'),
    unitId: number(c, 'unitId'),
    connectTimeoutMs: number(c, 'connectTimeoutMs'),
    responseTimeoutMs: number(c, 'responseTimeoutMs'),
    reads: c.reads.map(parseSavedRead),
    writeMode,
    trace: boolean(c, 'trace'),
    state: state as ConnectionState,
    responding: boolean(c, 'responding'),
    lastError,
    discardedResponses: number(c, 'discardedResponses'),
    createdAt: string(c, 'createdAt'),
  }
}

function parseStatus(body: unknown): ServerStatus {
  const s = record(body, 'status')
  return {
    version: string(s, 'version'),
    exposed: boolean(s, 'exposed'),
    maxConnections: number(record(s.limits, 'status limits'), 'maxConnections'),
  }
}
