import { createServer, type Server, type Socket } from 'node:net'
import type { Page } from '@playwright/test'
import { avoidedTerms, connect, expect, hasHorizontalScroll, seriousViolations, setTheme, split, tabTo, test } from './fixtures'

interface StubOptions {
  /** How long the device takes to answer each request. */
  delayMs?: number
  /** Never answer. */
  silent?: boolean
  /** Close the connection when this request arrives (1-based). */
  dropAt?: number
}

/**
 * A Modbus TCP stub on a free loopback port that answers Read Holding
 * Registers (APP §6.3) with the number of the request in every register,
 * after delayMs. It records when each request arrived and how many were
 * outstanding at once, so that tests can see exactly what reached the
 * device.
 */
async function stubDevice(options: StubOptions = {}) {
  const arrivals: number[] = []
  let outstanding = 0
  let mostAtOnce = 0
  const sockets = new Set<Socket>()
  const server: Server = createServer((socket) => {
    sockets.add(socket)
    let buffer = Buffer.alloc(0)
    socket.on('error', () => undefined)
    socket.on('data', (chunk) => {
      buffer = Buffer.concat([buffer, chunk])
      while (buffer.length >= 7 && buffer.length >= 6 + buffer.readUInt16BE(4)) {
        const frame = buffer.subarray(0, 6 + buffer.readUInt16BE(4))
        buffer = buffer.subarray(frame.length)
        arrivals.push(Date.now())
        const n = arrivals.length
        if (options.dropAt === n) {
          socket.destroy()
          return
        }
        if (options.silent === true) {
          continue
        }
        outstanding += 1
        mostAtOnce = Math.max(mostAtOnce, outstanding)
        const quantity = frame.readUInt16BE(10)
        const pdu = Buffer.alloc(2 + 2 * quantity)
        pdu[0] = 0x03
        pdu[1] = 2 * quantity
        for (let i = 0; i < quantity; i++) {
          pdu.writeUInt16BE(n, 2 + 2 * i)
        }
        const mbap = Buffer.alloc(7)
        frame.copy(mbap, 0, 0, 4)
        mbap.writeUInt16BE(pdu.length + 1, 4)
        mbap[6] = frame[6] ?? 0
        setTimeout(() => {
          outstanding -= 1
          if (!socket.destroyed) {
            socket.write(Buffer.concat([mbap, pdu]))
          }
        }, options.delayMs ?? 0)
      }
    })
  })
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve))
  const bound = server.address()
  if (bound === null || typeof bound === 'string') {
    throw new Error('no port')
  }
  return {
    port: String(bound.port),
    requests: () => arrivals.length,
    arrivals,
    mostAtOnce: () => mostAtOnce,
    close: () => {
      for (const s of sockets) {
        s.destroy()
      }
      server.close()
    },
  }
}

function read(page: Page) {
  return page.getByRole('region', { name: 'Read values' })
}

async function startPolling(page: Page, every: string) {
  await read(page).getByRole('combobox', { name: 'Poll every' }).selectOption({ label: every })
  await read(page).getByRole('button', { name: 'Start polling' }).click()
  await expect(read(page).getByRole('button', { name: 'Stop polling' })).toBeVisible()
}

/** Waits long enough for several more cycles to have been due. */
async function waitCycles(page: Page, ms: number) {
  // A fixed wait is the point here: the test checks that nothing happens.
  await page.waitForTimeout(ms)
}

test.describe('Polling against PyModbus', () => {
  test('Polling - starts with one press, updates the values as live, and is never announced', async ({ app, modbusServer }) => {
    const { host, port } = split(modbusServer)
    await connect(app, host, port, '1')
    await read(app).getByRole('button', { name: 'Start polling' }).click()
    await expect(read(app).getByText(/^Live/)).toBeVisible()
    await expect(read(app).getByText(/^Live: polling every 1 s\. Last update at/)).toBeVisible()
    const status = read(app).getByRole('status')
    await expect(status).toHaveText('Polling holding registers at addresses 0–9 (#1–#10) every 1 s. Updates are not announced.')
    await waitCycles(app, 2500)
    await expect(status).toHaveText('Polling holding registers at addresses 0–9 (#1–#10) every 1 s. Updates are not announced.')
    await expect(read(app).getByRole('textbox', { name: 'Start' })).toBeDisabled()

    await test.step('Accessibility while polling (A1, A5, A7, T3)', async () => {
      for (const theme of ['Light', 'Dark'] as const) {
        await setTheme(app, theme)
        expect(await seriousViolations(app), theme).toEqual([])
      }
      expect(await app.getByRole('main').innerText()).not.toMatch(avoidedTerms)
      for (const width of [320, 640]) {
        await app.setViewportSize({ width, height: 800 })
        expect(await hasHorizontalScroll(app), `${String(width)} px`).toBe(false)
      }
      await app.setViewportSize({ width: 1280, height: 800 })
      await app.emulateMedia({ reducedMotion: 'reduce' })
      await waitCycles(app, 1200)
      // With reduced motion nothing animates, also while values change.
      expect(await app.evaluate(() => document.getAnimations().filter((a) => a.playState === 'running').length)).toBe(0)
    })

    await read(app).getByRole('button', { name: 'Stop polling' }).click()
    await expect(status).toHaveText('Polling stopped. The values below are the last ones read.')
  })

  test('Polling - choose the interval, start and stop with the keyboard only; focus stays on the control', async ({ app, modbusServer }) => {
    const { host, port } = split(modbusServer)
    await connect(app, host, port, '1')
    const interval = read(app).getByRole('combobox', { name: 'Poll every' })
    const status = read(app).getByRole('status')

    await tabTo(app, interval)
    await app.keyboard.press('ArrowDown')
    await expect(interval).toHaveValue('2000')
    await app.keyboard.press('Tab')
    await expect(read(app).getByRole('button', { name: 'Save read…' })).toBeFocused()
    await app.keyboard.press('Tab')
    await expect(read(app).getByRole('button', { name: 'Start polling' })).toBeFocused()
    await app.keyboard.press('Enter')

    await expect(read(app).getByRole('button', { name: 'Stop polling' })).toBeFocused()
    await expect(status).toHaveText('Polling holding registers at addresses 0–9 (#1–#10) every 2 s. Updates are not announced.')
    await expect(read(app).getByText(/^Live: polling every 2 s\./)).toBeVisible()
    await expect(interval).toBeDisabled()

    await app.keyboard.press('Enter')
    await expect(read(app).getByRole('button', { name: 'Start polling' })).toBeFocused()
    await expect(status).toHaveText('Polling stopped. The values below are the last ones read.')
    await expect(interval).toBeEnabled()
  })
})

test.describe('Polling: load on the device', () => {
  test('Polling - a slow device gets one request at a time; skipped cycles are shown; Stop ends the traffic', async ({ app }) => {
    const device = await stubDevice({ delayMs: 1200 })
    try {
      await connect(app, '127.0.0.1', device.port, '1')
      await startPolling(app, '0.5 s')
      await expect.poll(() => device.requests(), { timeout: 10_000 }).toBeGreaterThanOrEqual(4)
      expect(device.mostAtOnce()).toBe(1)
      // Each request after the first arrived only after the previous answer (1.2 s).
      for (let i = 1; i < device.arrivals.length; i++) {
        expect((device.arrivals[i] ?? 0) - (device.arrivals[i - 1] ?? 0)).toBeGreaterThanOrEqual(1100)
      }
      await expect(read(app).getByText(/cycles? skipped: the device answered more slowly than the interval/)).toBeVisible()

      await read(app).getByRole('button', { name: 'Stop polling' }).click()
      // The request in flight may still be answered; nothing new is sent.
      await waitCycles(app, 1500)
      const after = device.requests()
      await waitCycles(app, 2000)
      expect(device.requests()).toBe(after)
    } finally {
      device.close()
    }
  })

  test('Polling - closing the tab stops it: no request reaches the device afterwards', async ({ app }) => {
    const device = await stubDevice()
    try {
      await connect(app, '127.0.0.1', device.port, '1')
      const url = app.url()
      // A second tab of the same session polls; the test closes it.
      const tab = await app.context().newPage()
      await tab.goto(url)
      await startPolling(tab, '0.5 s')
      await expect.poll(() => device.requests(), { timeout: 10_000 }).toBeGreaterThanOrEqual(3)
      await tab.close()
      await waitCycles(app, 500)
      const after = device.requests()
      await waitCycles(app, 2500)
      expect(device.requests()).toBe(after)
    } finally {
      device.close()
    }
  })

  test('Polling - leaving the connection page stops it', async ({ app }) => {
    const device = await stubDevice()
    try {
      await connect(app, '127.0.0.1', device.port, '1')
      await startPolling(app, '0.5 s')
      await expect.poll(() => device.requests(), { timeout: 10_000 }).toBeGreaterThanOrEqual(2)
      await app.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Start' }).click()
      await waitCycles(app, 500)
      const after = device.requests()
      await waitCycles(app, 2000)
      expect(device.requests()).toBe(after)
    } finally {
      device.close()
    }
  })
})

test.describe('Polling: failures', () => {
  test('Polling - a lost connection stops it and marks the values stale; nothing is sent again', async ({ app }) => {
    const device = await stubDevice({ dropAt: 3 })
    try {
      await connect(app, '127.0.0.1', device.port, '1')
      await startPolling(app, '0.5 s')
      await expect(read(app).getByText('Polling stopped: the connection is not open.').last()).toBeVisible({ timeout: 10_000 })
      await expect(read(app).getByText(/^Stale: read before the connection was lost/)).toBeVisible()
      await expect(app.getByRole('alert').filter({ hasText: /^Connection lost/ })).toBeVisible()
      await waitCycles(app, 1500)
      expect(device.requests()).toBe(3)
      await expect(read(app).getByRole('button', { name: 'Start polling' })).toBeDisabled()
    } finally {
      device.close()
    }
  })

  test('Polling - a device that does not answer: three timeouts, then it stops', async ({ app }) => {
    const device = await stubDevice({ silent: true })
    try {
      await connect(app, '127.0.0.1', device.port, '1', '0.3')
      await startPolling(app, '0.5 s')
      await expect(read(app).getByText('Polling stopped after 3 failed reads in a row.', { exact: true })).toBeVisible({ timeout: 10_000 })
      await waitCycles(app, 1500)
      expect(device.requests()).toBe(3)
      await expect(read(app).getByText(/Timeout|did not answer/).first()).toBeVisible()
    } finally {
      device.close()
    }
  })
})
