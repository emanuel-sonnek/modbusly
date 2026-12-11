// Validation of connection settings as the new connection form and the
// device editor take them (docs/ux/workflows.md §1, §4). It
// mirrors the backend rules (internal/session, internal/device,
// internal/modbus/client) so that mistakes show while typing; the backend
// validates again and its answer is shown on the field as well.
import type { NewConnection } from '@/api/connections'

/** The form's raw input, kept as typed so that errors never clear it. */
export interface FormValues {
  /** Optional in the connection form, required for a device. */
  name: string
  host: string
  port: string
  unitId: string
  /** Seconds. */
  connectTimeout: string
  /** Seconds. */
  responseTimeout: string
}

export type FieldName = keyof FormValues
export type FieldErrors = Partial<Record<FieldName, string>>

/** Defaults of the API: port 502, unit 255 (TCP §4.4.1.2), timeouts 3 s and 2 s. */
export const defaultValues: FormValues = {
  name: '',
  host: '',
  port: '502',
  unitId: '255',
  connectTimeout: '3',
  responseTimeout: '2',
}

export const fieldOrder: readonly FieldName[] = ['name', 'host', 'port', 'unitId', 'connectTimeout', 'responseTimeout']

/** The API field that carries each form field. */
export const apiField: Record<string, FieldName> = {
  name: 'name',
  host: 'host',
  port: 'port',
  unitId: 'unitId',
  connectTimeoutMs: 'connectTimeout',
  responseTimeoutMs: 'responseTimeout',
}

/** The most characters of a connection or device name and of a saved read's label (internal/session, internal/device). */
export const MAX_NAME_LENGTH = 64

/**
 * Checks a name: at most 64 characters, no control or formatting characters
 * (which could hide or reorder what the name shows); empty only if optional.
 */
export function validateName(value: string, required: boolean): string | undefined {
  const name = value.trim()
  if (name === '') {
    return required ? 'Enter a name.' : undefined
  }
  if (Array.from(name).length > MAX_NAME_LENGTH) {
    return `Use at most ${String(MAX_NAME_LENGTH)} characters.`
  }
  if (/[\p{Cc}\p{Cf}]/u.test(name)) {
    return 'Remove control and formatting characters such as line breaks.'
  }
  return undefined
}

export function validateField(name: FieldName, value: string): string | undefined {
  switch (name) {
    case 'name':
      return validateName(value, false)
    case 'host':
      return validateHost(value)
    case 'port':
      return integerIn(value, 1, 65535) === undefined ? 'Enter a whole number from 1 to 65535.' : undefined
    case 'unitId':
      return integerIn(value, 0, 255) === undefined ? 'Enter a whole number from 0 to 255.' : undefined
    case 'connectTimeout':
    case 'responseTimeout':
      return timeoutMs(value) === undefined ? 'Enter a number of seconds from 0.1 to 60.' : undefined
  }
}

export function validate(values: FormValues): FieldErrors {
  const errors: FieldErrors = {}
  for (const name of fieldOrder) {
    const error = validateField(name, values[name])
    if (error !== undefined) {
      errors[name] = error
    }
  }
  return errors
}

/** Converts valid values into the request body; throws on invalid input. */
export function toRequest(values: FormValues): NewConnection {
  const port = integerIn(values.port, 1, 65535)
  const unitId = integerIn(values.unitId, 0, 255)
  const connectTimeoutMs = timeoutMs(values.connectTimeout)
  const responseTimeoutMs = timeoutMs(values.responseTimeout)
  if (validateHost(values.host) !== undefined || port === undefined || unitId === undefined || connectTimeoutMs === undefined || responseTimeoutMs === undefined) {
    throw new Error('toRequest: invalid form values')
  }
  const name = values.name.trim()
  return {
    ...(name === '' ? {} : { name }),
    host: normalizeHost(values.host),
    port,
    unitId,
    connectTimeoutMs,
    responseTimeoutMs,
  }
}

/** The form input that gives settings back, for example to connect again. */
export function formValuesOf(
  s: Pick<NewConnection, 'host' | 'port' | 'unitId' | 'connectTimeoutMs' | 'responseTimeoutMs'> & { name?: string | null },
): FormValues {
  return {
    name: s.name ?? '',
    host: s.host,
    port: String(s.port),
    unitId: String(s.unitId),
    connectTimeout: String(s.connectTimeoutMs / 1000),
    responseTimeout: String(s.responseTimeoutMs / 1000),
  }
}

/** Trims the input and removes the brackets of an IPv6 address such as [::1]. */
export function normalizeHost(value: string): string {
  const v = value.trim()
  return v.startsWith('[') && v.endsWith(']') ? v.slice(1, -1) : v
}

function validateHost(value: string): string | undefined {
  const host = normalizeHost(value)
  if (host === '') {
    return 'Enter the IP address or host name of the device.'
  }
  const valid = host.includes(':') ? isIPv6(host) : looksLikeIPv4(host) ? isIPv4(host) : isHostName(host)
  return valid ? undefined : 'Enter an IPv4 address such as 192.168.0.10, an IPv6 address such as fd00::10, or a host name.'
}

function looksLikeIPv4(host: string): boolean {
  return /^[\d.]+$/.test(host)
}

// Dotted decimal without leading zeros, as Go's netip.ParseAddr accepts it.
function isIPv4(host: string): boolean {
  const parts = host.split('.')
  return parts.length === 4 && parts.every((p) => /^(0|[1-9]\d{0,2})$/.test(p) && Number(p) <= 255)
}

// An IPv6 address, optionally with a zone such as fe80::1%eth0.
function isIPv6(host: string): boolean {
  const [address = '', zone, ...rest] = host.split('%')
  if (rest.length > 0 || (zone !== undefined && !/^[\w.-]+$/.test(zone))) {
    return false
  }
  if (!/^[\da-fA-F:.]+$/.test(address)) {
    return false
  }
  try {
    // The URL parser implements the IPv6 address syntax of RFC 4291.
    new URL(`http://[${address}]/`)
    return true
  } catch {
    return false
  }
}

// Labels of 1–63 letters, digits, hyphens and underscores that neither
// start nor end with a hyphen, at most 253 characters, optional final dot:
// the rule of internal/modbus/client (RFC 1123 §2.1).
function isHostName(host: string): boolean {
  const name = host.endsWith('.') ? host.slice(0, -1) : host
  if (name.length === 0 || name.length > 253) {
    return false
  }
  return name.split('.').every((label) => /^[\w-]{1,63}$/.test(label) && !label.startsWith('-') && !label.endsWith('-'))
}

function integerIn(value: string, min: number, max: number): number | undefined {
  const v = value.trim()
  if (!/^\d{1,6}$/.test(v)) {
    return undefined
  }
  const n = Number(v)
  return n >= min && n <= max ? n : undefined
}

// Seconds with a decimal point or comma, 0.1–60, as whole milliseconds.
function timeoutMs(value: string): number | undefined {
  const v = value.trim().replace(',', '.')
  if (!/^\d{1,2}(\.\d{1,3})?$|^\.\d{1,3}$/.test(v)) {
    return undefined
  }
  const ms = Math.round(Number(v) * 1000)
  return ms >= 100 && ms <= 60000 ? ms : undefined
}
