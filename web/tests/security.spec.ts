import { createServer, type Server } from 'node:http'
import type { Page } from '@playwright/test'
import { connect, expect, test } from './fixtures'
import { startDevice } from './device-stub'

// Browser-to-backend security as the browser enforces it (docs/security.md,
// "Browser-facing protections"). The backend's checks are tested request by
// request in internal/access and internal/httpapi; these tests show that a
// real browser keeps the session cookie away from scripts and that a page
// of another origin, even on the same host, cannot use the session.

/**
 * A web server on another loopback port: an origin that differs from
 * Modbusly's only in the port, so that the browser treats it as the same
 * site and sends SameSite=Strict cookies along. It serves an empty page.
 */
async function otherOrigin(): Promise<{ origin: string; close: () => void }> {
  const server: Server = createServer((_, res) => {
    res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' })
    res.end('<!doctype html><html lang="en"><head><title>Another page</title></head><body><h1>Another page</h1></body></html>')
  })
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve))
  const bound = server.address()
  if (bound === null || typeof bound === 'string') {
    throw new Error('no port')
  }
  return {
    origin: `http://127.0.0.1:${String(bound.port)}`,
    close: () => {
      server.closeAllConnections()
      server.close()
    },
  }
}

async function connectionIds(page: Page): Promise<string[]> {
  const body = (await (await page.request.get('/api/v1/connections')).json()) as { connections: { id: string }[] }
  return body.connections.map((c) => c.id)
}

test.describe('Session in the browser', () => {
  test('Security - the session cookie is HttpOnly, SameSite=Strict and host-only; scripts see no secret', async ({ app }) => {
    const cookies = await app.context().cookies()
    expect(cookies.map((c) => c.name)).toEqual(['modbusly_session'])
    const [session] = cookies
    expect(session).toMatchObject({ httpOnly: true, sameSite: 'Strict', path: '/', domain: '127.0.0.1', secure: false, expires: -1 })

    const visible = await app.evaluate(() => ({
      cookie: document.cookie,
      local: Object.keys(window.localStorage),
      session: Object.keys(window.sessionStorage),
      url: window.location.href,
    }))
    expect(visible.cookie).toBe('')
    // Only the theme, once chosen, is kept in the browser.
    expect(visible.local.filter((k) => k !== 'modbusly.theme')).toEqual([])
    expect(visible.session).toEqual([])
    expect(visible.url).not.toContain('token')
  })

  test('Security - a wrong launch token starts no session', async ({ browser, baseURL }) => {
    const context = await browser.newContext({ baseURL })
    try {
      const page = await context.newPage()
      const response = page.waitForResponse((r) => new URL(r.url()).pathname === '/session')
      // Firefox rejects the navigation itself, as the refusal has no body.
      await page.goto('/session?token=not-the-launch-token-but-long-enough-to-look-like-one').catch(() => null)
      expect((await response).status()).toBe(403)
      expect(await context.cookies()).toEqual([])
      const next = await context.newPage()
      await next.goto('/')
      await expect(next.getByRole('heading', { level: 1, name: 'Open Modbusly with its launch link' })).toBeVisible()
      expect((await next.request.get('/api/v1/connections')).status()).toBe(401)
    } finally {
      await context.close()
    }
  })

  test('Security - after the session ended the API refuses the page, which asks for the launch link', async ({ app }) => {
    const origin = new URL(app.url()).origin
    expect((await app.request.delete('/api/v1/session', { headers: { Origin: origin } })).status()).toBe(204)

    expect((await app.request.get('/api/v1/connections')).status()).toBe(401)
    await app.reload()
    await expect(app.getByRole('heading', { level: 1, name: 'Open Modbusly with its launch link' })).toBeVisible()
    await expect(app.getByRole('navigation', { name: 'Main' })).toHaveCount(0)

    // The launch link starts a new session.
    await app.goto(`/session?token=${encodeURIComponent(process.env.MODBUSLY_E2E_TOKEN ?? '')}`)
    await expect(app.getByRole('heading', { level: 1, name: 'Welcome to Modbusly' })).toBeVisible()
  })

  test('Security - the page and the API answers carry the security headers', async ({ app }) => {
    const status = app.waitForResponse((r) => new URL(r.url()).pathname === '/api/v1/status')
    const document = await app.reload()
    const page = document?.headers() ?? {}
    const csp = page['content-security-policy'] ?? ''
    for (const directive of ["default-src 'self'", "script-src 'self'", "connect-src 'self'", "frame-ancestors 'none'", "form-action 'self'"]) {
      expect(csp).toContain(directive)
    }
    expect(page).toMatchObject({
      'x-content-type-options': 'nosniff',
      'referrer-policy': 'no-referrer',
      'cross-origin-opener-policy': 'same-origin',
      'cross-origin-resource-policy': 'same-origin',
    })

    const api = (await status).headers()
    expect(api).toMatchObject({ 'cache-control': 'no-store', 'x-content-type-options': 'nosniff' })
    expect(api['content-type']).toMatch(/^application\/json/)
    expect(Object.keys(api).filter((h) => h.startsWith('access-control-'))).toEqual([])
  })
})

test.describe('Requests from another origin', () => {
  test('Security - a page on another local port cannot connect, write, read or frame Modbusly, although the browser sends the cookie', async ({ app }) => {
    const device = await startDevice()
    const other = await otherOrigin()
    try {
      const appOrigin = new URL(app.url()).origin
      await connect(app, '127.0.0.1', device.port, '1')
      await app.getByRole('button', { name: 'Enable writes…' }).click()
      await app.getByRole('alertdialog', { name: 'Enable writes?' }).getByRole('button', { name: 'Enable writes' }).click()
      await expect(app.getByRole('main').locator('header').getByText('Writes enabled', { exact: true })).toBeVisible()
      const ids = await connectionIds(app)
      expect(ids).toHaveLength(1)
      const id = ids[0] ?? ''
      expect(device.connections()).toBe(1)

      // Same browser context, so the other page has the session cookie at hand.
      const attacker = await app.context().newPage()
      await attacker.goto(other.origin)

      const outcomes = await attacker.evaluate(
        async ({ api, device, connection }) => {
          const attempt = async (f: () => Promise<Response>) => {
            try {
              const r = await f()
              return r.type === 'opaque' ? 'opaque' : `read ${String(r.status)}`
            } catch {
              return 'blocked'
            }
          }
          const open = JSON.stringify({ host: '127.0.0.1', port: Number(device), unitId: 1 })
          const write = JSON.stringify({ requestId: 'a'.repeat(32), functionCode: 6, address: 9, registers: [666] })
          return {
            connectJSON: await attempt(() =>
              fetch(`${api}/connections`, { method: 'POST', credentials: 'include', headers: { 'Content-Type': 'application/json' }, body: open }),
            ),
            connectSimple: await attempt(() => fetch(`${api}/connections`, { method: 'POST', mode: 'no-cors', credentials: 'include', body: open })),
            writeSimple: await attempt(() =>
              fetch(`${api}/connections/${connection}/write`, { method: 'POST', mode: 'no-cors', credentials: 'include', body: write }),
            ),
            list: await attempt(() => fetch(`${api}/connections`, { credentials: 'include' })),
          }
        },
        { api: `${appOrigin}/api/v1`, device: device.port, connection: id },
      )

      await test.step('The browser lets the other page read no answer', () => {
        // JSON needs a preflight, which fails without CORS headers; the
        // simple requests are sent, but Cross-Origin-Resource-Policy keeps
        // even their opaque answers from the other page.
        expect(outcomes).toEqual({ connectJSON: 'blocked', connectSimple: 'blocked', writeSimple: 'blocked', list: 'blocked' })
      })

      await test.step('A form posted from the other page, with the cookie, is refused with 403', async () => {
        const response = attacker.waitForResponse((r) => r.url() === `${appOrigin}/api/v1/connections`)
        await attacker.evaluate((action) => {
          const form = document.createElement('form')
          form.method = 'POST'
          form.action = action
          form.enctype = 'text/plain'
          const field = document.createElement('input')
          field.name = '{"host":"127.0.0.1","port":1,"x":"'
          field.value = '"}'
          form.append(field)
          document.body.append(form)
          form.submit()
        }, `${appOrigin}/api/v1/connections`)
        const answer = await response
        expect(answer.status()).toBe(403)
        expect((await answer.request().allHeaders()).cookie).toMatch(/(^|; )modbusly_session=/)
      })

      await test.step('The UI cannot be framed by the other page', async () => {
        // A fresh page: the form post above navigated the other one away.
        const framing = await app.context().newPage()
        await framing.goto(other.origin)
        const violation = framing.waitForEvent('console', (msg) => msg.text().includes('frame-ancestors'))
        await framing.evaluate((src) => {
          const frame = document.createElement('iframe')
          frame.title = 'Modbusly'
          frame.src = src
          document.body.append(frame)
        }, `${appOrigin}/`)
        // The browser reports the violation when it refuses to render the frame.
        await violation
        await framing.close()
      })

      await test.step('Modbusly refused all of it: nothing reached the device and no connection was added', async () => {
        expect(await connectionIds(app)).toEqual([id])
        expect(device.connections()).toBe(1)
        expect(device.requests()).toEqual([])
      })
      await attacker.close()
    } finally {
      other.close()
      device.close()
    }
  })
})
