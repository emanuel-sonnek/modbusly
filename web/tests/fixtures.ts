import AxeBuilder from '@axe-core/playwright'
import { expect, test as base, type Locator, type Page } from '@playwright/test'

interface Fixtures {
  /** A page with a session: the launch link was opened in its context. */
  app: Page
  /** host:port of the PyModbus test server started by scripts/e2e.sh. */
  modbusServer: string
  /** Fails the test on CSP violations, uncaught page errors and requests to other origins. */
  pageProblems: string[]
}

export const test = base.extend<Fixtures>({
  pageProblems: [
    async ({ page, baseURL }, use) => {
      const problems: string[] = []
      // The page talks only to the Modbusly that served it (connect-src
      // 'self'); a request anywhere else would leak data or depend on a
      // third party.
      const origin = new URL(baseURL ?? 'http://127.0.0.1').origin
      page.on('request', (req) => {
        const url = new URL(req.url())
        if ((url.protocol === 'http:' || url.protocol === 'https:') && url.origin !== origin) {
          problems.push(`request to another origin: ${req.method()} ${url.origin}${url.pathname}`)
        }
      })
      page.on('console', (msg) => {
        // Chromium: "Refused to … violates the following Content Security
        // Policy directive"; Firefox: "Content-Security-Policy: …".
        if (/Content[- ]Security[- ]Policy/i.test(msg.text())) {
          problems.push(`CSP: ${msg.text()}`)
        }
      })
      page.on('pageerror', (err) => {
        problems.push(`page error: ${err.message}`)
      })
      await use(problems)
      expect(problems, 'the page logged CSP violations or errors').toEqual([])
    },
    { auto: true },
  ],

  app: async ({ page }, use) => {
    const token = process.env.MODBUSLY_E2E_TOKEN ?? ''
    await page.goto(`/session?token=${encodeURIComponent(token)}`)
    // The exchange redirects to / with 303, so the token leaves the address bar.
    await expect(page).toHaveURL('/')
    await expect(page.getByRole('heading', { level: 1, name: 'Welcome to Modbusly' })).toBeVisible()
    await use(page)
    // Delete the devices the test saved and end the session, so
    // that its connections close and the next test starts with none of
    // either. Devices belong to the machine, not to the session.
    const origin = new URL(page.url()).origin
    const list = (await (await page.request.get('/api/v1/devices')).json()) as { devices: { id: string }[] }
    for (const p of list.devices) {
      await page.request.delete(`/api/v1/devices/${p.id}`, { headers: { Origin: origin } })
    }
    await page.request.delete('/api/v1/session', { headers: { Origin: origin } })
  },

  // eslint-disable-next-line no-empty-pattern -- Playwright fixtures take their dependencies as an object pattern
  modbusServer: async ({}, use) => {
    const address = process.env.MODBUSLY_E2E_MODBUS
    if (address === undefined || address === '') {
      throw new Error('MODBUSLY_E2E_MODBUS is not set; run the tests with scripts/e2e.sh')
    }
    await use(address)
  },
})

export { expect }

/** Words the UI must not use (criterion T3, GLOSSARY.md "Avoided terms"). */
export const avoidedTerms = /\b(slaves?|masters?|offsets?|tags?|opcodes?|telegrams?|packets?|register numbers?|PLC|profiles?)\b/i

/**
 * Criterion A1: no serious or critical axe violation. Returns a readable
 * list instead of the raw result, so that a failure names rule and target.
 */
export async function seriousViolations(page: Page): Promise<string[]> {
  await animationsSettled(page)
  const result = await new AxeBuilder({ page }).analyze()
  return result.violations
    .filter((v) => v.impact === 'serious' || v.impact === 'critical')
    .map((v) => `${v.id} (${String(v.impact)}): ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`)
}

/**
 * Waits until every finite CSS animation and transition on the page has
 * finished. axe computes contrast from the colours and opacity it sees at
 * that moment, so a menu that is still fading in or out, or a button whose
 * colours are still moving to the new theme, reads as a contrast failure
 * that no user would see once the motion ends. Endless animations, such as
 * spinners, are left out: they never finish.
 */
export async function animationsSettled(page: Page) {
  await page.evaluate(async () => {
    // An animation that ends can start another (a menu unmounts and the
    // trigger's colours move), so look again until none is left.
    for (let round = 0; round < 10; round++) {
      const running = document
        .getAnimations()
        // A paused or idle animation never finishes, so only running ones are awaited.
        .filter((a) => a.playState === 'running' && a.effect?.getComputedTiming().endTime !== Infinity)
      if (running.length === 0) {
        return
      }
      await Promise.allSettled(running.map((a) => a.finished))
      await new Promise((resolve) => requestAnimationFrame(resolve))
    }
  })
}

/** Criterion A5: the page itself never scrolls horizontally. */
export async function hasHorizontalScroll(page: Page): Promise<boolean> {
  return page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth)
}

export async function setTheme(page: Page, theme: 'Light' | 'Dark' | 'System') {
  await page.getByRole('button', { name: /^Theme: / }).click()
  await page.getByRole('menuitemradio', { name: theme }).click()
  // The menu closes with a short fade; checks that follow see the page without it.
  await expect(page.getByRole('menu')).toBeHidden()
}

/**
 * Presses Tab until target has focus, as a keyboard user would reach it;
 * fails if it is not reached within max presses.
 */
export async function tabTo(page: Page, target: Locator, max = 40) {
  for (let i = 0; i < max; i++) {
    if (await target.evaluate((el) => el === document.activeElement)) {
      return
    }
    await page.keyboard.press('Tab')
  }
  throw new Error(`not reached with ${String(max)} presses of Tab: ${target.toString()}`)
}

/** Splits "host:port" as the test server address is given. */
export function split(address: string): { host: string; port: string } {
  const i = address.lastIndexOf(':')
  return { host: address.slice(0, i), port: address.slice(i + 1) }
}

/** The device file of the Modbusly the tests run against (playwright.config.ts). */
export function deviceFile(): string {
  const dir = process.env.MODBUSLY_E2E_CONFIG_DIR
  if (dir === undefined || dir === '') {
    throw new Error('MODBUSLY_E2E_CONFIG_DIR is not set; run the tests with scripts/e2e.sh')
  }
  return `${dir}/devices.json`
}

/** Opens a connection through the form and waits until it is connected. */
export async function connect(page: Page, host: string, port: string, unitId: string, responseTimeout?: string) {
  await page.goto('/connections/new')
  await page.getByRole('textbox', { name: /^Host/ }).fill(host)
  await page.getByRole('textbox', { name: /^Port/ }).fill(port)
  await page.getByRole('textbox', { name: /^Unit identifier/ }).fill(unitId)
  if (responseTimeout !== undefined) {
    await page.getByRole('button', { name: 'Advanced: timeouts' }).click()
    await page.getByRole('textbox', { name: /^Response timeout/ }).fill(responseTimeout)
  }
  await page.getByRole('button', { name: 'Connect' }).click()
  await expect(page.getByRole('main').getByText('Connected, no response yet')).toBeVisible()
}
