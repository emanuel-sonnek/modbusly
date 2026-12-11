// HTTP client for the Modbusly API (docs/api.md). The only module that
// calls fetch. Requests are same-origin: the browser sends the session
// cookie and, on POST, PUT, PATCH and DELETE, the Origin header the API
// requires.

/** An RFC 9457 problem response, or another non-2xx answer of the API. */
export class ApiError extends Error {
  readonly status: number
  /** Stable machine-readable code, for example `invalid_field`. */
  readonly code: string
  /** The request field the problem concerns, if any. */
  readonly field: string | undefined

  constructor(status: number, code: string, detail: string, field?: string) {
    super(detail)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.field = field
  }
}

/** The request never got an HTTP answer: Modbusly is not running or not reachable. */
export class BackendUnreachableError extends Error {
  constructor(cause: unknown) {
    super('Modbusly did not answer', { cause })
    this.name = 'BackendUnreachableError'
  }
}

/** Reports whether err means that the browser has no valid session. */
export function isSessionMissing(err: unknown): boolean {
  return err instanceof ApiError && err.status === 401
}

interface RequestOptions {
  method?: 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE'
  body?: unknown
  /** Aborts the request; the promise then rejects with the signal's reason, not BackendUnreachableError. */
  signal?: AbortSignal
}

/**
 * Sends a request to `/api/v1{path}` and returns the parsed JSON body, or
 * undefined for 204. Throws ApiError for answers other than 2xx and
 * BackendUnreachableError when no answer arrives.
 */
export async function request(path: string, options: RequestOptions = {}): Promise<unknown> {
  const headers: Record<string, string> = { Accept: 'application/json' }
  const init: RequestInit = { method: options.method ?? 'GET', credentials: 'same-origin', headers, signal: options.signal }
  if (options.body !== undefined) {
    headers['Content-Type'] = 'application/json'
    init.body = JSON.stringify(options.body)
  }

  let response: Response
  try {
    response = await fetch(`/api/v1${path}`, init)
  } catch (err) {
    if (options.signal?.aborted) {
      throw options.signal.reason
    }
    throw new BackendUnreachableError(err)
  }

  if (response.status === 204) {
    return undefined
  }
  const body = await readJSON(response)
  if (!response.ok) {
    throw problem(response.status, body)
  }
  return body
}

async function readJSON(response: Response): Promise<unknown> {
  const text = await response.text()
  if (text === '') {
    return undefined
  }
  try {
    return JSON.parse(text) as unknown
  } catch {
    // A proxy or another server answered; report it as a problem without
    // a code instead of failing on the body.
    return undefined
  }
}

function problem(status: number, body: unknown): ApiError {
  if (typeof body === 'object' && body !== null) {
    const p = body as Record<string, unknown>
    const code = typeof p.code === 'string' ? p.code : 'unknown'
    const detail = typeof p.detail === 'string' ? p.detail : `HTTP ${String(status)}`
    const field = typeof p.field === 'string' ? p.field : undefined
    return new ApiError(status, code, detail, field)
  }
  return new ApiError(status, 'unknown', `HTTP ${String(status)}`)
}
