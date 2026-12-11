// Narrowing of JSON answers of the API: each helper returns the value with
// its expected type or throws a TypeError naming the field, so that an
// unexpected answer is reported instead of rendered.

export function record(value: unknown, what: string): Record<string, unknown> {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) {
    throw new TypeError(`${what}: not a JSON object`)
  }
  return value as Record<string, unknown>
}

export function string(o: Record<string, unknown>, key: string): string {
  const v = o[key]
  if (typeof v !== 'string') {
    throw new TypeError(`"${key}" is not a string`)
  }
  return v
}

export function number(o: Record<string, unknown>, key: string): number {
  const v = o[key]
  if (typeof v !== 'number' || !Number.isFinite(v)) {
    throw new TypeError(`"${key}" is not a number`)
  }
  return v
}

export function boolean(o: Record<string, unknown>, key: string): boolean {
  const v = o[key]
  if (typeof v !== 'boolean') {
    throw new TypeError(`"${key}" is not a boolean`)
  }
  return v
}

export function nullableString(o: Record<string, unknown>, key: string): string | null {
  const v = o[key]
  if (v !== null && typeof v !== 'string') {
    throw new TypeError(`"${key}" is neither a string nor null`)
  }
  return v
}
