import { describe, expect, it } from 'vitest'
import { defaultValues, formValuesOf, normalizeHost, toRequest, validate, validateField, validateName } from '@/lib/connection-settings'

describe('validateField host', () => {
  it.each([
    '192.168.0.10',
    '0.0.0.0',
    '255.255.255.255',
    '::1',
    '[::1]',
    'fd00::10',
    'fe80::1%eth0',
    '::ffff:192.0.2.1',
    'plc-line-1',
    'meter_hall.local',
    'meter.example.',
    ' 10.0.0.15 ',
  ])('accepts %j', (host) => {
    expect(validateField('host', host)).toBeUndefined()
  })

  it('asks for a host when the field is empty', () => {
    expect(validateField('host', '  ')).toBe('Enter the IP address or host name of the device.')
  })

  it.each([
    ['an octet above 255', '192.168.0.256'],
    ['three octets', '192.168.0'],
    ['a leading zero, which Go refuses', '010.0.0.1'],
    ['an invalid IPv6 address', 'fd00::10::1'],
    ['an empty zone', 'fe80::1%'],
    ['a space', 'plc line'],
    ['a label starting with a hyphen', '-plc.local'],
    ['a label ending with a hyphen', 'plc-.local'],
    ['an empty label', 'plc..local'],
    ['a URL', 'http://192.0.2.1'],
    ['a port', '192.0.2.1:502'],
    ['a label of 64 characters', `${'a'.repeat(64)}.local`],
  ])('refuses %s', (_, host) => {
    expect(validateField('host', host)).toMatch(/^Enter an IPv4 address/)
  })

  it('refuses names longer than 253 characters, as the backend does', () => {
    const name = Array.from({ length: 5 }, () => 'a'.repeat(50)).join('.') + '.abc'
    expect(name.length).toBe(258)
    expect(validateField('host', name)).toMatch(/^Enter an IPv4 address/)
  })
})

describe('validateField numbers', () => {
  it.each([
    ['port', '1', true],
    ['port', '65535', true],
    ['port', '0', false],
    ['port', '65536', false],
    ['port', '50.2', false],
    ['port', '', false],
    ['unitId', '0', true],
    ['unitId', '255', true],
    ['unitId', '256', false],
    ['unitId', '-1', false],
    ['connectTimeout', '0.1', true],
    ['connectTimeout', '60', true],
    ['connectTimeout', '0,5', true],
    ['connectTimeout', '.5', true],
    ['connectTimeout', '0.09', false],
    ['connectTimeout', '60.001', false],
    ['responseTimeout', '2s', false],
    ['responseTimeout', '', false],
  ] as const)('%s %j is valid: %s', (field, value, valid) => {
    expect(validateField(field, value) === undefined).toBe(valid)
  })
})

describe('validate', () => {
  it('reports only the host for the defaults, since it has none', () => {
    expect(validate(defaultValues)).toEqual({ host: 'Enter the IP address or host name of the device.' })
  })
})

describe('toRequest', () => {
  it('converts the input into the API request with milliseconds', () => {
    expect(
      toRequest({ name: '', host: ' [fd00::10] ', port: '1502', unitId: '1', connectTimeout: '0,5', responseTimeout: '10' }),
    ).toEqual({ host: 'fd00::10', port: 1502, unitId: 1, connectTimeoutMs: 500, responseTimeoutMs: 10000 })
  })

  it('sends a name trimmed, and none when it is empty', () => {
    expect(toRequest({ ...defaultValues, name: '  Boiler room  ', host: 'plc' }).name).toBe('Boiler room')
    expect(toRequest({ ...defaultValues, name: '   ', host: 'plc' })).not.toHaveProperty('name')
  })

  it('throws on invalid input instead of sending it', () => {
    expect(() => toRequest(defaultValues)).toThrow('invalid form values')
  })
})

describe('validateName', () => {
  it.each([
    ['', false, undefined],
    ['', true, 'Enter a name.'],
    ['   ', true, 'Enter a name.'],
    ['Boiler room meter', true, undefined],
    ['ä'.repeat(64), true, undefined],
    ['🔥'.repeat(64), true, undefined],
    ['a'.repeat(65), false, 'Use at most 64 characters.'],
    ['line\nbreak', false, 'Remove control and formatting characters such as line breaks.'],
    ['right\u202eleft', false, 'Remove control and formatting characters such as line breaks.'],
  ] as const)('%j (required: %s) gives %j', (value, required, error) => {
    expect(validateName(value, required)).toBe(error)
  })
})

describe('formValuesOf', () => {
  it('gives the form input back for settings, timeouts in seconds', () => {
    expect(formValuesOf({ name: null, host: 'plc', port: 1502, unitId: 3, connectTimeoutMs: 500, responseTimeoutMs: 2000 })).toEqual({
      name: '',
      host: 'plc',
      port: '1502',
      unitId: '3',
      connectTimeout: '0.5',
      responseTimeout: '2',
    })
  })
})

describe('normalizeHost', () => {
  it('removes surrounding whitespace and IPv6 brackets', () => {
    expect(normalizeHost('  [::1]  ')).toBe('::1')
    expect(normalizeHost('plc')).toBe('plc')
  })
})
