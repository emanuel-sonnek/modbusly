import { describe, expect, it } from 'vitest'
import { connectionPath, diagnosticsPath, parseRoute, devicePath } from '@/lib/router'

const id = '0123456789abcdef0123456789abcdef'

describe('parseRoute', () => {
  it.each<[string, ReturnType<typeof parseRoute>]>([
    ['/', { name: 'start' }],
    ['/connections/new', { name: 'newConnection' }],
    [`/connections/${id}`, { name: 'connection', id, view: 'data' }],
    [`/connections/${id}/diagnostics`, { name: 'connection', id, view: 'diagnostics', entry: null }],
    [`/connections/${id}/diagnostics/42`, { name: 'connection', id, view: 'diagnostics', entry: 42 }],
    ['/devices', { name: 'devices' }],
    [`/devices/${id}`, { name: 'device', id }],
  ])('reads %s', (path, route) => {
    expect(parseRoute(path)).toEqual(route)
  })

  it.each([
    `/connections/${id}/diagnostics/0`,
    `/connections/${id}/diagnostics/07`,
    `/connections/${id}/diagnostics/x`,
    `/connections/${id}/diagnostics/1234567890123456`,
    `/connections/${id}/journal`,
    `/connections/${id.toUpperCase()}`,
    `/devices/${id.toUpperCase()}`,
    '/devices/../connections/new',
    `/devices/${id}/reads`,
    '/devices/new',
    '/profiles',
    `/profiles/${id}`,
  ])('does not know %s', (path) => {
    expect(parseRoute(path)).toEqual({ name: 'notFound' })
  })

  it('builds the paths it reads', () => {
    expect(parseRoute(connectionPath(id))).toMatchObject({ view: 'data' })
    expect(parseRoute(diagnosticsPath(id))).toMatchObject({ view: 'diagnostics', entry: null })
    expect(parseRoute(diagnosticsPath(id, 7))).toMatchObject({ view: 'diagnostics', entry: 7 })
    expect(parseRoute(devicePath(id))).toEqual({ name: 'device', id })
  })
})
