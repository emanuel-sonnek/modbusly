import { createServer, type Server, type Socket } from 'node:net'
import type { Locator, Page } from '@playwright/test'
import { avoidedTerms, connect, expect, hasHorizontalScroll, seriousViolations, setTheme, split, test } from './fixtures'

// Units of the PyModbus test server (internal/interop/pymodbus/server.py):
// unit 1 holds the fixture values at every address, unit 2 holds them
// inverted at addresses 0–1023 only.
const REFERENCE_UNIT = '1'
const SMALL_UNIT = '2'

// Fixture values as functions of the address: an independent copy of
// server.py, so that a value shown for the wrong address fails the test.
const holdingRegister = (a: number) => (a * 7919 + 0x1234) % 0x10000
const inputRegister = (a: number) => (a * 40503 + 0xbeef) % 0x10000
const coil = (a: number) => a % 3 === 0 || a % 7 === 2
const discreteInput = (a: number) => a % 5 === 1 || a % 11 === 4

const hex = (v: number) => `0x${v.toString(16).toUpperCase().padStart(4, '0')}`

function panel(page: Page): Locator {
  return page.getByRole('region', { name: 'Read values' })
}

/** The cells of every body row of the values table, as text. */
async function tableRows(page: Page): Promise<string[][]> {
  return page
    .getByRole('region', { name: 'Values', exact: true })
    .locator('tbody tr')
    .evaluateAll((rows) => rows.map((r) => Array.from(r.querySelectorAll('th, td'), (c) => c.textContent)))
}

/** Runs read() and returns the JSON body of the API's answer to it. */
async function readAndCapture(page: Page, read: () => Promise<void>): Promise<Record<string, unknown>> {
  const response = page.waitForResponse((r) => r.request().method() === 'POST' && r.url().endsWith('/read'))
  await read()
  return (await (await response).json()) as Record<string, unknown>
}

/** A TCP listener standing in for a device: answers Read Holding Registers (APP §6.3) with value = address, and can drop its connections. */
async function stubDevice(options: { silent: boolean }): Promise<{ port: string; drop: () => void; server: Server }> {
  const sockets = new Set<Socket>()
  const server = createServer((socket) => {
    sockets.add(socket)
    let buffer = Buffer.alloc(0)
    socket.on('data', (chunk) => {
      buffer = Buffer.concat([buffer, chunk])
      // MBAP header: transaction, protocol, length, unit (TCP §3.1.3).
      while (buffer.length >= 7 && buffer.length >= 6 + buffer.readUInt16BE(4)) {
        const frame = buffer.subarray(0, 6 + buffer.readUInt16BE(4))
        buffer = buffer.subarray(frame.length)
        if (options.silent || frame[7] !== 0x03) {
          continue
        }
        const address = frame.readUInt16BE(8)
        const quantity = frame.readUInt16BE(10)
        const pdu = Buffer.alloc(2 + 2 * quantity)
        pdu[0] = 0x03
        pdu[1] = 2 * quantity
        for (let i = 0; i < quantity; i++) {
          pdu.writeUInt16BE((address + i) & 0xffff, 2 + 2 * i)
        }
        const mbap = Buffer.alloc(7)
        frame.copy(mbap, 0, 0, 4)
        mbap.writeUInt16BE(pdu.length + 1, 4)
        mbap[6] = frame[6] ?? 0
        socket.write(Buffer.concat([mbap, pdu]))
      }
    })
  })
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve))
  const address = server.address()
  if (address === null || typeof address === 'string') {
    throw new Error('no port')
  }
  return {
    port: String(address.port),
    server,
    drop: () => {
      for (const s of sockets) {
        s.destroy()
      }
    },
  }
}

test.describe('Reading against PyModbus', () => {
  test('Reading - J1: ten holding registers from 40001 with the keyboard only, as the API returned them', async ({ app, modbusServer }) => {
    const { host, port } = split(modbusServer)
    await connect(app, host, port, REFERENCE_UNIT)

    await test.step('Reach the start field with the keyboard and see the conversion before reading', async () => {
      await expect(app.getByRole('heading', { level: 1 })).toBeFocused()
      // The header of a connection without a device, in visual order.
      for (const name of ['Save…', 'Disconnect', 'Edit settings…', 'Enable writes…']) {
        await app.keyboard.press('Tab')
        await expect(app.getByRole('button', { name, exact: true })).toBeFocused()
      }
      for (const name of ['Data', 'Diagnostics']) {
        await app.keyboard.press('Tab')
        await expect(app.getByRole('navigation', { name: 'Connection views' }).getByRole('link', { name })).toBeFocused()
      }
      await app.keyboard.press('Tab')
      await expect(panel(app).getByRole('radio', { name: 'Holding registers' })).toBeFocused()
      await app.keyboard.press('Tab')
      await expect(panel(app).getByRole('textbox', { name: 'Start' })).toBeFocused()
      await app.keyboard.press('ControlOrMeta+a')
      await app.keyboard.type('40001')
      await expect(panel(app).getByText('→ legacy reference 40001: holding register at address 0 (#1)')).toBeVisible()
      await expect(panel(app).getByText('FC 03 Read Holding Registers, holding registers at addresses 0–9 (#1–#10), 1 request')).toBeVisible()
    })

    const body = await test.step('Read with Enter', async () =>
      readAndCapture(app, async () => {
        await app.keyboard.press('Enter')
      }),
    )

    await test.step('The table shows exactly the values of the API response, which are the fixture values', async () => {
      await expect(panel(app).getByText('Read 10 holding registers.')).toBeAttached()
      expect(body).toMatchObject({ functionCode: 3, address: 0, quantity: 10, error: null })
      const registers = body.registers as number[]
      expect(registers).toEqual(Array.from({ length: 10 }, (_, a) => holdingRegister(a)))
      expect(await tableRows(app)).toEqual(registers.map((v, a) => [String(a), `#${String(a + 1)}`, String(v), hex(v)]))
      await expect(app.getByRole('main').getByText('Responding', { exact: true })).toBeVisible()
      await expect(panel(app).getByText(/^Read at .+\(just now\)\. A snapshot: read again to update\.$/)).toBeVisible()
    })

    await test.step('The technical details show the transaction the API reported', async () => {
      await panel(app).getByText('Technical details').click()
      const transaction = body.transaction as { request: string; response: string; transactionId: number }
      await expect(panel(app).getByText(transaction.request.match(/../g)?.join(' ') ?? '')).toBeVisible()
      await expect(panel(app).getByText(transaction.response.match(/../g)?.join(' ') ?? '')).toBeVisible()
    })
  })

  test('Reading - legacy references switch the data table; bits show ON/OFF and registers up to 125 per request', async ({ app, modbusServer }) => {
    const { host, port } = split(modbusServer)
    await connect(app, host, port, REFERENCE_UNIT)
    const start = panel(app).getByRole('textbox', { name: 'Start' })
    const quantity = panel(app).getByRole('textbox', { name: 'Quantity' })

    await test.step('00001 reads coils from address 0', async () => {
      await start.fill('00001')
      await expect(panel(app).getByRole('radio', { name: 'Coils' })).toBeChecked()
      await expect(panel(app).getByText(/Data table switched to Coils: the legacy reference 00001 starts with 0\./)).toBeVisible()
      await quantity.fill('40')
      const body = await readAndCapture(app, () => panel(app).getByRole('button', { name: 'Read', exact: true }).click())
      const bits = body.bits as boolean[]
      expect(bits).toEqual(Array.from({ length: 40 }, (_, a) => coil(a)))
      expect(await tableRows(app)).toEqual(bits.map((b, a) => [String(a), `#${String(a + 1)}`, b ? 'ON' : 'OFF', b ? '1' : '0']))
    })

    await test.step('#11 reads discrete inputs from address 10', async () => {
      await panel(app).getByRole('radio', { name: 'Discrete inputs' }).click()
      await start.fill('#11')
      const body = await readAndCapture(app, () => panel(app).getByRole('button', { name: 'Read', exact: true }).click())
      expect(body).toMatchObject({ functionCode: 2, address: 10, quantity: 40 })
      const bits = body.bits as boolean[]
      expect(bits).toEqual(Array.from({ length: 40 }, (_, i) => discreteInput(10 + i)))
      expect((await tableRows(app)).map((r) => r[2])).toEqual(bits.map((b) => (b ? 'ON' : 'OFF')))
    })

    await test.step('300001 reads 125 input registers from address 0', async () => {
      await start.fill('300001')
      await expect(panel(app).getByRole('radio', { name: 'Input registers' })).toBeChecked()
      await quantity.fill('125')
      const body = await readAndCapture(app, () => panel(app).getByRole('button', { name: 'Read', exact: true }).click())
      const registers = body.registers as number[]
      expect(registers).toEqual(Array.from({ length: 125 }, (_, a) => inputRegister(a)))
      expect(await tableRows(app)).toEqual(registers.map((v, a) => [String(a), `#${String(a + 1)}`, String(v), hex(v)]))
    })
  })

  test('Reading - an exception response is explained, and the previous address is one click away', async ({ app, modbusServer }) => {
    const { host, port } = split(modbusServer)
    await connect(app, host, port, SMALL_UNIT)
    await panel(app).getByRole('textbox', { name: 'Start' }).fill('1024')
    await panel(app).getByRole('textbox', { name: 'Quantity' }).fill('1')

    const failed = await readAndCapture(app, () => panel(app).getByRole('button', { name: 'Read', exact: true }).click())

    expect(failed).toMatchObject({ error: { code: 'exception', exceptionCode: 2, exceptionName: 'Illegal Data Address' } })
    await expect(panel(app).getByText('The device has no data at this address range.', { exact: true })).toBeVisible()
    await expect(panel(app).getByText('Exception 02: Illegal Data Address')).toBeVisible()
    await panel(app).getByText('Technical details').click()
    const response = (failed.transaction as { response: string }).response
    await expect(panel(app).getByText(response.match(/../g)?.join(' ') ?? '')).toBeVisible()
    for (const theme of ['Light', 'Dark'] as const) {
      await setTheme(app, theme)
      expect(await seriousViolations(app), `${theme} theme`).toEqual([])
    }

    const body = await readAndCapture(app, () => panel(app).getByRole('button', { name: 'Try address 1023' }).click())

    expect(body).toMatchObject({ functionCode: 3, address: 1023, quantity: 1, error: null })
    expect(body.registers).toEqual([holdingRegister(1023) ^ 0xffff])
    expect(await tableRows(app)).toEqual([['1023', '#1024', String(holdingRegister(1023) ^ 0xffff), hex(holdingRegister(1023) ^ 0xffff)]])
    await expect(panel(app).getByText('The device has no data at this address range.', { exact: true })).toHaveCount(0)
  })

  test('Reading - invalid input is reported on its field and nothing is sent', async ({ app, modbusServer }) => {
    const { host, port } = split(modbusServer)
    await connect(app, host, port, REFERENCE_UNIT)
    const reads: string[] = []
    app.on('request', (req) => {
      if (req.url().endsWith('/read')) {
        reads.push(req.url())
      }
    })

    await panel(app).getByRole('textbox', { name: 'Start' }).fill('65535')
    await panel(app).getByRole('textbox', { name: 'Quantity' }).fill('2')
    await panel(app).getByRole('button', { name: 'Read', exact: true }).click()

    const quantity = panel(app).getByRole('textbox', { name: 'Quantity' })
    await expect(quantity).toBeFocused()
    await expect(quantity).toHaveAttribute('aria-invalid', 'true')
    await expect(panel(app).getByText('From address 65535, at most 1 holding register fits: the last address is 65535.')).toBeVisible()
    expect(await seriousViolations(app)).toEqual([])
    expect(reads).toEqual([])
  })
})

test.describe('Reading: timeouts and connection loss', () => {
  test('Reading - a device that does not answer shows progress, then a timeout with its likely cause', async ({ app }) => {
    const device = await stubDevice({ silent: true })
    try {
      await connect(app, '127.0.0.1', device.port, '255', '0.5')

      await panel(app).getByRole('button', { name: 'Read', exact: true }).click()

      await expect(panel(app).getByRole('button', { name: 'Reading…' })).toBeDisabled()
      await expect(panel(app).getByRole('status')).toContainText('Waiting up to 0.5 s for the device.')
      await expect(panel(app).getByText('The device did not answer within 0.5 s.', { exact: true })).toBeVisible()
      await expect(panel(app).getByText(/The unit identifier 255 may be wrong/)).toBeVisible()
      await expect(panel(app).getByRole('button', { name: 'Read again' })).toBeEnabled()
      expect(await seriousViolations(app)).toEqual([])
    } finally {
      device.drop()
      device.server.close()
    }
  })

  test('Reading - values read before the connection was lost are marked stale', async ({ app }) => {
    const device = await stubDevice({ silent: false })
    try {
      await connect(app, '127.0.0.1', device.port, '255')
      await panel(app).getByRole('textbox', { name: 'Start' }).fill('100')
      await panel(app).getByRole('textbox', { name: 'Quantity' }).fill('3')
      await panel(app).getByRole('button', { name: 'Read', exact: true }).click()
      await expect(panel(app).getByText(/A snapshot: read again to update\./)).toBeVisible()
      expect((await tableRows(app)).map((r) => r[2])).toEqual(['100', '101', '102'])

      device.drop()

      await expect(panel(app).getByText(/^Stale: read before the connection was lost\./)).toBeVisible()
      await expect(panel(app).getByRole('button', { name: 'Read', exact: true })).toBeDisabled()
      expect((await tableRows(app)).map((r) => r[2])).toEqual(['100', '101', '102'])
      expect(await seriousViolations(app)).toEqual([])

      await app.getByRole('button', { name: 'Reconnect' }).click()
      await expect(panel(app).getByRole('button', { name: 'Read', exact: true })).toBeEnabled()
      await expect(panel(app).getByText(/^Stale: read before the connection was lost\./)).toBeVisible()
      await panel(app).getByRole('button', { name: 'Read', exact: true }).click()
      await expect(panel(app).getByText(/A snapshot: read again to update\./)).toBeVisible()
    } finally {
      device.drop()
      device.server.close()
    }
  })
})

test.describe('Reading: accessibility and layout', () => {
  test('Reading - the reading view passes axe in both themes, uses the glossary terms and reflows', async ({ app, modbusServer }) => {
    const { host, port } = split(modbusServer)
    await connect(app, host, port, REFERENCE_UNIT)
    await panel(app).getByRole('textbox', { name: 'Start' }).fill('40001')
    await expect(panel(app).getByRole('radiogroup', { name: '40001 can be read two ways:' })).toBeVisible()
    await panel(app).getByRole('textbox', { name: 'Quantity' }).fill('125')
    await panel(app).getByRole('button', { name: 'Read', exact: true }).click()
    await expect(panel(app).getByText('Read 125 holding registers.')).toBeAttached()

    for (const theme of ['Light', 'Dark'] as const) {
      await setTheme(app, theme)
      expect(await seriousViolations(app), `${theme} theme`).toEqual([])
    }
    expect(await app.locator('body').textContent()).not.toMatch(avoidedTerms)
    for (const width of [320, 640]) {
      await app.setViewportSize({ width, height: 800 })
      expect(await hasHorizontalScroll(app), `horizontal scroll at ${String(width)} px`).toBe(false)
    }
    // The table scrolls within its own region, which the keyboard reaches.
    const region = app.getByRole('region', { name: 'Values', exact: true })
    await region.focus()
    await expect(region).toBeFocused()
    await app.keyboard.press('End')
    await expect(region.getByRole('rowheader', { name: '124' })).toBeInViewport()
  })
})
