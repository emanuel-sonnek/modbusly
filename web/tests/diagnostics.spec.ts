import { createServer, type Server, type Socket } from 'node:net'
import type { Locator, Page } from '@playwright/test'
import { avoidedTerms, connect, expect, hasHorizontalScroll, seriousViolations, setTheme, split, test } from './fixtures'

// Unit 1 of the PyModbus test server (internal/interop/pymodbus/server.py)
// and its identification objects, an independent copy of IDENTITY there.
const REFERENCE_UNIT = '1'
const IDENTITY: Record<number, string> = {
  0x00: 'Modbusly interop',
  0x01: 'PYMODBUS-FIXTURE',
  0x02: '3.16.1',
  0x03: 'https://github.com/emanuel-sonnek/modbusly',
  0x04: 'PyModbus test server',
  0x05: 'interop fixture',
  0x06: 'Modbusly docs/testing.md',
  0x80: 'A'.repeat(120),
  0x81: 'B'.repeat(120),
  0x82: 'C'.repeat(120),
}

/** Lower-case hexadecimal as the page shows ADUs: "00 07 00 00 …". */
const spaced = (b: Buffer) => (b.toString('hex').match(/../g) ?? []).join(' ')
const objectId = (id: number) => `0x${id.toString(16).toUpperCase().padStart(2, '0')}`

interface Exchange {
  request: Buffer
  response: Buffer | null
}

interface RecordingDevice {
  port: string
  /** Every request as it arrived and the response as it was written, byte for byte. */
  exchanges: Exchange[]
  drop: () => void
  server: Server
}

/**
 * A TCP listener standing in for a device, written independently of
 * Modbusly: it answers Read Holding Registers (APP §6.3) with value =
 * address below address 100 and exception 02 from there, answers 0x2B
 * with exception 01 (no device identification), and records every frame.
 */
async function recordingDevice(): Promise<RecordingDevice> {
  const sockets = new Set<Socket>()
  const exchanges: Exchange[] = []
  const server = createServer((socket) => {
    sockets.add(socket)
    let buffer = Buffer.alloc(0)
    socket.on('data', (chunk) => {
      buffer = Buffer.concat([buffer, chunk])
      // MBAP header: transaction, protocol, length, unit (TCP §3.1.3).
      while (buffer.length >= 7 && buffer.length >= 6 + buffer.readUInt16BE(4)) {
        const frame = Buffer.from(buffer.subarray(0, 6 + buffer.readUInt16BE(4)))
        buffer = buffer.subarray(frame.length)
        const fc = frame[7] ?? 0
        let pdu: Buffer
        if (fc === 0x03 && frame.readUInt16BE(8) < 100) {
          const address = frame.readUInt16BE(8)
          const quantity = frame.readUInt16BE(10)
          pdu = Buffer.alloc(2 + 2 * quantity)
          pdu[0] = 0x03
          pdu[1] = 2 * quantity
          for (let i = 0; i < quantity; i++) {
            pdu.writeUInt16BE((address + i) & 0xffff, 2 + 2 * i)
          }
        } else {
          pdu = Buffer.from([fc | 0x80, fc === 0x03 ? 0x02 : 0x01])
        }
        const mbap = Buffer.alloc(7)
        frame.copy(mbap, 0, 0, 4)
        mbap.writeUInt16BE(pdu.length + 1, 4)
        mbap[6] = frame[6] ?? 0
        const response = Buffer.concat([mbap, pdu])
        exchanges.push({ request: frame, response })
        socket.write(response)
      }
    })
    socket.on('close', () => sockets.delete(socket))
  })
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve))
  const address = server.address()
  if (address === null || typeof address === 'string') {
    throw new Error('no port')
  }
  return {
    port: String(address.port),
    exchanges,
    server,
    drop: () => {
      for (const s of sockets) {
        s.destroy()
      }
    },
  }
}

function main(page: Page): Locator {
  return page.getByRole('main')
}

function devid(page: Page): Locator {
  return page.getByRole('region', { name: 'Device identification' })
}

function inspector(page: Page, entry: number | RegExp): Locator {
  return page.getByRole('region', { name: typeof entry === 'number' ? `Frame inspector: entry #${String(entry)}` : entry })
}

async function openDiagnostics(page: Page) {
  await main(page).getByRole('navigation', { name: 'Connection views' }).getByRole('link', { name: 'Diagnostics' }).click()
  await expect(main(page).getByRole('heading', { level: 2, name: 'Diagnostics' })).toBeFocused()
}

/** The body rows of the history table, newest first, as text per cell. */
async function historyRows(page: Page): Promise<string[][]> {
  return page
    .getByRole('region', { name: 'History entries' })
    .locator('tbody tr')
    .evaluateAll((rows) => rows.map((r) => Array.from(r.querySelectorAll('th, td'), (c) => c.textContent)))
}

test.describe('Diagnostics against PyModbus', () => {
  test('Diagnostics - device identification reads the objects the device holds, in read-only mode', async ({ app, modbusServer }) => {
    const { host, port } = split(modbusServer)
    await connect(app, host, port, REFERENCE_UNIT)

    await test.step('Reach the Diagnostics view with the keyboard', async () => {
      await main(app).getByRole('link', { name: 'Diagnostics' }).focus()
      await app.keyboard.press('Enter')
      await expect(main(app).getByRole('heading', { level: 2, name: 'Diagnostics' })).toBeFocused()
      await expect(app.getByRole('main').getByText('Read-only').first()).toBeVisible()
    })

    await test.step('Basic objects: vendor name, product code and revision as the device sent them', async () => {
      await devid(app).getByRole('button', { name: 'Read identification' }).click()
      const objects = devid(app).getByRole('region', { name: 'Identification objects' })
      await expect(objects.locator('tbody tr')).toHaveCount(3)
      for (const id of [0x00, 0x01, 0x02]) {
        await expect(objects.getByRole('row', { name: new RegExp(`^${objectId(id)}`) })).toContainText(IDENTITY[id] ?? '')
      }
      await expect(devid(app).getByText(/^Conformity level/)).toBeVisible()
    })

    await test.step('Extended objects include the private ones, which take several transactions', async () => {
      await devid(app).getByRole('radio', { name: 'Extended' }).check()
      await devid(app).getByRole('button', { name: 'Read identification' }).click()
      const objects = devid(app).getByRole('region', { name: 'Identification objects' })
      await expect(objects.locator('tbody tr')).toHaveCount(10)
      await expect(objects.getByRole('row', { name: /^0x82/ })).toContainText(IDENTITY[0x82] ?? '')
      await devid(app).getByRole('link', { name: /^Inspect the frames/ }).click()
      await expect(inspector(app, /^Frame inspector/).getByRole('heading', { level: 4, name: /^Transaction 3/ })).toBeVisible()
      await expect(inspector(app, /^Frame inspector/).getByRole('table', { name: /Response ADU/ })).toHaveCount(0)
      await expect(inspector(app, /^Frame inspector/).getByText('Frames were not recorded')).toBeVisible()
    })

    await test.step('One object by individual access, and an object the device does not have', async () => {
      await devid(app).getByRole('radio', { name: 'One object' }).check()
      await devid(app).getByRole('textbox', { name: 'Object ID' }).fill('0x81')
      await devid(app).getByRole('button', { name: 'Read identification' }).click()
      await expect(devid(app).getByRole('region', { name: 'Identification objects' }).locator('tbody tr')).toHaveCount(1)
      await expect(devid(app).getByRole('row', { name: /^0x81/ })).toContainText(IDENTITY[0x81] ?? '')

      await devid(app).getByRole('textbox', { name: 'Object ID' }).fill('0x90')
      await devid(app).getByRole('button', { name: 'Read identification' }).click()
      await expect(devid(app).getByText('The device has no object 0x90 (exception 02)')).toBeVisible()
    })

    await test.step('The history lists each access as a read with its result', async () => {
      const rows = await historyRows(app)
      expect(rows.slice(0, 4).map((r) => [r[2], r[3], r[4]])).toEqual([
        ['FC 2B / 0E Read Device Identification', 'object 0x90', 'Exception 02: Illegal Data Address'],
        ['FC 2B / 0E Read Device Identification', 'object 0x81', 'OK'],
        ['FC 2B / 0E Read Device Identification', 'extended objects', 'OK'],
        ['FC 2B / 0E Read Device Identification', 'basic objects', 'OK'],
      ])
      expect(rows.at(-1)?.slice(2, 5)).toEqual(['Connect', '—', 'Connected'])
    })
  })
})

test.describe('Diagnostics: frames on the wire', () => {
  test('Diagnostics - the frames shown are the bytes the device received and sent', async ({ app }) => {
    const device = await recordingDevice()
    try {
      await connect(app, '127.0.0.1', device.port, '7')
      await openDiagnostics(app)

      await test.step('Switching on tracing sends nothing to the device', async () => {
        const box = main(app).getByRole('checkbox', { name: 'Record frames (protocol tracing)' })
        await expect(box).not.toBeChecked()
        await box.check()
        await expect(box).toBeChecked()
        expect(device.exchanges).toHaveLength(0)
      })

      await test.step('Read on the Data view: values, then an exception', async () => {
        await main(app).getByRole('link', { name: 'Data', exact: true }).click()
        const read = app.getByRole('region', { name: 'Read values' })
        await read.getByRole('textbox', { name: 'Start' }).fill('5')
        await read.getByRole('textbox', { name: 'Quantity' }).fill('3')
        await read.getByRole('button', { name: 'Read', exact: true }).click()
        await expect(read.getByText('Read 3 holding registers.')).toBeAttached()
        await read.getByRole('textbox', { name: 'Start' }).fill('200')
        await read.getByRole('button', { name: 'Read', exact: true }).click()
        await expect(read.getByText('Exception 02: Illegal Data Address').first()).toBeVisible()
        expect(device.exchanges).toHaveLength(2)
      })

      await test.step('From the failed read, its frames are one interaction away (E4)', async () => {
        await app.getByRole('region', { name: 'Read values' }).getByRole('link', { name: 'Show in diagnostics: entry #3' }).click()
        await expect(app).toHaveURL(/\/diagnostics\/3$/)
        const view = inspector(app, 3)
        await expect(view.getByRole('heading', { level: 3 })).toBeFocused()
        const exchange = device.exchanges[1]
        if (exchange?.response == null) {
          throw new Error('the device recorded no exchange')
        }
        await expect(view.getByText(spaced(exchange.request), { exact: true })).toBeVisible()
        await expect(view.getByText(spaced(exchange.response), { exact: true })).toBeVisible()
        await expect(view.getByRole('table', { name: /Response ADU/ }).getByRole('row', { name: /Exception code/ })).toContainText(
          '0x02: Illegal Data Address',
        )
        await expect(view.getByText('The device has no data at this address range.')).toBeVisible()
      })

      await test.step('The successful read shows every field of its frames with the bytes the device saw', async () => {
        await main(app).getByRole('link', { name: 'Inspect: entry #2' }).click()
        const view = inspector(app, 2)
        const exchange = device.exchanges[0]
        if (exchange?.response == null) {
          throw new Error('the device recorded no exchange')
        }
        await expect(view.getByText(spaced(exchange.request), { exact: true })).toBeVisible()
        await expect(view.getByText(spaced(exchange.response), { exact: true })).toBeVisible()
        const request = view.getByRole('table', { name: /Request ADU/ })
        await expect(request.getByRole('row', { name: /Starting address/ })).toContainText('00 05')
        await expect(request.getByRole('row', { name: /Starting address/ })).toContainText('5 (0x0005)')
        await expect(request.getByRole('row', { name: /Unit identifier/ })).toContainText('7 (0x07)')
        const response = view.getByRole('table', { name: /Response ADU/ })
        await expect(response.getByRole('row', { name: /Register at address 7/ })).toContainText('00 07')
        await expect(response.getByRole('row', { name: /Byte count/ })).toContainText('APP §6.3')
      })

      // Looking at diagnostics sent nothing more; the device only ever saw reads.
      expect(device.exchanges.map((x) => x.request[7])).toEqual([0x03, 0x03])
    } finally {
      device.server.close()
      device.drop()
    }
  })

  test('Diagnostics - a device without identification and a lost connection appear in the history', async ({ app }) => {
    const device = await recordingDevice()
    try {
      await connect(app, '127.0.0.1', device.port, '255')
      await openDiagnostics(app)
      await devid(app).getByRole('button', { name: 'Read identification' }).click()
      await expect(devid(app).getByText('Not supported by this device (exception 01)')).toBeVisible()
      expect(device.exchanges.map((x) => x.request.subarray(7).toString('hex'))).toEqual(['2b0e0100'])

      device.drop()
      await expect(main(app).getByRole('alert').filter({ hasText: 'Connection lost' })).toBeVisible()
      await expect
        .poll(async () => (await historyRows(app)).map((r) => [r[2], r[4]]))
        .toEqual([
          ['Connection lost', 'Connection lost'],
          ['FC 2B / 0E Read Device Identification', 'Exception 01: Illegal Function'],
          ['Connect', 'Connected'],
        ])
      await main(app).getByRole('link', { name: 'Inspect: entry #3' }).click()
      await expect(inspector(app, 3).getByText('Connection events have no Modbus frames: only the TCP connection changed.')).toBeVisible()
      await expect(inspector(app, 3).getByText(/closed by the server/)).toBeVisible()
    } finally {
      device.server.close()
      device.drop()
    }
  })
})

test.describe('Diagnostics: accessibility and layout', () => {
  test('Diagnostics - the view passes axe in both themes, uses the glossary terms and reflows', async ({ app, modbusServer }) => {
    const { host, port } = split(modbusServer)
    await connect(app, host, port, REFERENCE_UNIT)
    await openDiagnostics(app)
    await main(app).getByRole('checkbox', { name: 'Record frames (protocol tracing)' }).check()
    await devid(app).getByRole('radio', { name: 'Regular' }).check()
    await devid(app).getByRole('button', { name: 'Read identification' }).click()
    await expect(devid(app).getByRole('region', { name: 'Identification objects' }).locator('tbody tr')).toHaveCount(7)
    await devid(app).getByRole('link', { name: /^Inspect the frames/ }).click()
    await expect(inspector(app, 2).getByRole('table', { name: /Response ADU/ })).toBeVisible()

    for (const theme of ['Light', 'Dark'] as const) {
      await setTheme(app, theme)
      expect(await seriousViolations(app), `${theme} theme`).toEqual([])
    }
    expect(await app.locator('body').textContent()).not.toMatch(avoidedTerms)
    for (const width of [320, 640]) {
      await app.setViewportSize({ width, height: 800 })
      expect(await hasHorizontalScroll(app), `horizontal scroll at ${String(width)} px`).toBe(false)
    }
    // The field tables scroll within their own regions, which the keyboard reaches.
    const region = inspector(app, 2).getByRole('region', { name: 'Response fields' })
    await region.focus()
    await expect(region).toBeFocused()
  })
})
