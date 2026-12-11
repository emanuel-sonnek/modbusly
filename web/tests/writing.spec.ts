import { createConnection, createServer, type Server, type Socket } from 'node:net'
import type { Locator, Page } from '@playwright/test'
import { avoidedTerms, connect, expect, hasHorizontalScroll, seriousViolations, setTheme, split, test } from './fixtures'

// Units of the PyModbus test server (internal/interop/pymodbus/server.py):
// unit 1 holds read-only holding registers, unit 2 has addresses 0–1023 and
// answers a request starting at 900 + code with that exception code, unit
// 3 is writable.
const REFERENCE_UNIT = '1'
const SMALL_UNIT = '2'
const SCRATCH_UNIT = '3'

const holdingRegister = (a: number) => (a * 7919 + 0x1234) % 0x10000
const hex = (v: number) => `0x${v.toString(16).toUpperCase().padStart(4, '0')}`

function panel(page: Page): Locator {
  return page.getByRole('region', { name: 'Write values' })
}

function review(page: Page): Locator {
  return page.getByRole('alertdialog', { name: 'Review write' })
}

/** Counts the write requests the page sends to the API. */
function countWrites(page: Page): { readonly count: number } {
  const counter = { count: 0 }
  page.on('request', (req) => {
    if (req.method() === 'POST' && req.url().endsWith('/write')) {
      counter.count++
    }
  })
  return counter
}

async function enableWrites(page: Page) {
  await page.getByRole('button', { name: 'Enable writes…' }).click()
  await page.getByRole('alertdialog', { name: 'Enable writes?' }).getByRole('button', { name: 'Enable writes' }).click()
  await expect(panel(page).getByRole('textbox', { name: 'Values' })).toBeVisible()
}

async function fillWrite(page: Page, start: string, values: string) {
  await panel(page).getByRole('textbox', { name: 'Start' }).fill(start)
  await panel(page).getByRole('textbox', { name: 'Values' }).fill(values)
}

/** A value for a write test that differs from what the device holds, so that a successful write is visible. */
function freshValue(current: number): number {
  const v = (Date.now() % 0xfffe) + 1
  return v === current ? v + 1 : v
}

/**
 * Reads holding registers with a Modbus TCP request built here (TCP §3.1.3,
 * APP §6.3), independent of Modbusly, to verify on the device what a write
 * changed.
 */
async function readHoldingRegisters(address: string, unit: number, start: number, quantity: number): Promise<number[]> {
  const { host, port } = split(address)
  const request = Buffer.alloc(12)
  request.writeUInt16BE(0x4d42, 0)
  request.writeUInt16BE(0, 2)
  request.writeUInt16BE(6, 4)
  request[6] = unit
  request[7] = 0x03
  request.writeUInt16BE(start, 8)
  request.writeUInt16BE(quantity, 10)
  const response = await new Promise<Buffer>((resolve, reject) => {
    const socket = createConnection({ host, port: Number(port) }, () => socket.write(request))
    let buffer = Buffer.alloc(0)
    socket.setTimeout(2000, () => {
      socket.destroy(new Error('no response'))
    })
    socket.on('data', (chunk) => {
      buffer = Buffer.concat([buffer, chunk])
      if (buffer.length >= 6 && buffer.length >= 6 + buffer.readUInt16BE(4)) {
        socket.end()
        resolve(buffer)
      }
    })
    socket.on('error', reject)
  })
  if (response[7] !== 0x03 || response[8] !== 2 * quantity) {
    throw new Error(`unexpected response ${response.toString('hex')}`)
  }
  return Array.from({ length: quantity }, (_, i) => response.readUInt16BE(9 + 2 * i))
}

interface Frame {
  functionCode: number
  address: number
}

/**
 * A TCP listener standing in for a device with holding registers and coils
 * (all 0 at first). It records every request ADU it receives, so that tests
 * can count what reached the device (criteria S1, S5), and can stay silent
 * on writes or drop the connection when a write arrives. A silent write is
 * still applied, as when a device's acknowledgement is lost.
 */
async function stubDevice(onWrite: 'answer' | 'silent' | 'drop') {
  const frames: Frame[] = []
  const registers = new Map<number, number>()
  const coils = new Map<number, boolean>()
  const sockets = new Set<Socket>()
  const server: Server = createServer((socket) => {
    sockets.add(socket)
    let buffer = Buffer.alloc(0)
    socket.on('data', (chunk) => {
      buffer = Buffer.concat([buffer, chunk])
      while (buffer.length >= 7 && buffer.length >= 6 + buffer.readUInt16BE(4)) {
        const frame = buffer.subarray(0, 6 + buffer.readUInt16BE(4))
        buffer = buffer.subarray(frame.length)
        const fc = frame[7] ?? 0
        const address = frame.readUInt16BE(8)
        frames.push({ functionCode: fc, address })
        const write = [0x05, 0x06, 0x0f, 0x10].includes(fc)
        if (write) {
          apply(frame, registers, coils)
          if (onWrite === 'drop') {
            socket.destroy()
            return
          }
          if (onWrite === 'silent') {
            continue
          }
        }
        const pdu = answer(frame, registers, coils)
        const mbap = Buffer.alloc(7)
        frame.copy(mbap, 0, 0, 4)
        mbap.writeUInt16BE(pdu.length + 1, 4)
        mbap[6] = frame[6] ?? 0
        socket.write(Buffer.concat([mbap, pdu]))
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
    frames,
    writes: () => frames.filter((f) => [0x05, 0x06, 0x0f, 0x10].includes(f.functionCode)),
    close: () => {
      for (const s of sockets) {
        s.destroy()
      }
      server.close()
    },
  }
}

// Applies Write Single Coil, Write Single Register, Write Multiple Coils and
// Write Multiple Registers (APP §6.5, §6.6, §6.11, §6.12).
function apply(frame: Buffer, registers: Map<number, number>, coils: Map<number, boolean>) {
  const fc = frame[7]
  const address = frame.readUInt16BE(8)
  if (fc === 0x05) {
    coils.set(address, frame.readUInt16BE(10) === 0xff00)
  } else if (fc === 0x06) {
    registers.set(address, frame.readUInt16BE(10))
  } else if (fc === 0x0f) {
    const quantity = frame.readUInt16BE(10)
    for (let i = 0; i < quantity; i++) {
      coils.set(address + i, ((frame[13 + (i >> 3)] ?? 0) >> (i & 7)) % 2 === 1)
    }
  } else if (fc === 0x10) {
    const quantity = frame.readUInt16BE(10)
    for (let i = 0; i < quantity; i++) {
      registers.set(address + i, frame.readUInt16BE(13 + 2 * i))
    }
  }
}

// The response PDU: the echo for single writes, address and quantity for
// multiple writes, values for reads of holding registers and coils.
function answer(frame: Buffer, registers: Map<number, number>, coils: Map<number, boolean>): Buffer {
  const fc = frame[7] ?? 0
  const address = frame.readUInt16BE(8)
  const quantity = frame.readUInt16BE(10)
  if (fc === 0x05 || fc === 0x06 || fc === 0x0f || fc === 0x10) {
    return frame.subarray(7, 12)
  }
  if (fc === 0x03) {
    const pdu = Buffer.alloc(2 + 2 * quantity)
    pdu[0] = 0x03
    pdu[1] = 2 * quantity
    for (let i = 0; i < quantity; i++) {
      pdu.writeUInt16BE(registers.get(address + i) ?? 0, 2 + 2 * i)
    }
    return pdu
  }
  if (fc === 0x01) {
    const bytes = Math.ceil(quantity / 8)
    const pdu = Buffer.alloc(2 + bytes)
    pdu[0] = 0x01
    pdu[1] = bytes
    for (let i = 0; i < quantity; i++) {
      if (coils.get(address + i) === true) {
        pdu[2 + (i >> 3)] = (pdu[2 + (i >> 3)] ?? 0) | (1 << (i & 7))
      }
    }
    return pdu
  }
  return Buffer.from([fc | 0x80, 0x01])
}

/** Whether focus is inside the open dialog or has left the page for the browser's own controls. */
async function focusInDialogOrOutsidePage(page: Page): Promise<boolean> {
  return page.evaluate(() => {
    const active = document.activeElement
    return active === null || active === document.body || active.closest('dialog[open]') !== null
  })
}

test.describe('Writing against PyModbus', () => {
  test('Writing - J2 with the keyboard only: enable writes, review, write a holding register, confirmed on the device', async ({ app, modbusServer }) => {
    const { host, port } = split(modbusServer)
    const address = 300 + (Date.now() % 1000)
    const [before = 0] = await readHoldingRegisters(modbusServer, 3, address, 1)
    const value = freshValue(before)
    const writes = countWrites(app)
    await connect(app, host, port, SCRATCH_UNIT)

    await test.step('Enable writes with the keyboard: focus starts on Cancel, Enter there changes nothing', async () => {
      await expect(app.getByRole('heading', { level: 1 })).toBeFocused()
      // The header of a connection without a device, in visual order.
      for (const name of ['Save…', 'Disconnect', 'Edit settings…', 'Enable writes…']) {
        await app.keyboard.press('Tab')
        await expect(app.getByRole('button', { name, exact: true })).toBeFocused()
      }
      await app.keyboard.press('Enter')
      const dialog = app.getByRole('alertdialog', { name: 'Enable writes?' })
      await expect(dialog.getByRole('button', { name: 'Cancel' })).toBeFocused()
      await app.keyboard.press('Enter')
      await expect(dialog).toHaveCount(0)
      await expect(app.getByRole('button', { name: 'Enable writes…' })).toBeFocused()
      await app.keyboard.press('Enter')
      await app.keyboard.press('Tab')
      await expect(dialog.getByRole('button', { name: 'Enable writes' })).toBeFocused()
      await app.keyboard.press('Enter')
      await expect(app.getByRole('button', { name: 'Turn off writes' })).toBeFocused()
      await expect(app.getByRole('main').getByText('Writes enabled').first()).toBeVisible()
    })

    await test.step('Reach the write form with Tab, past the view navigation and the read form', async () => {
      const views = app.getByRole('navigation', { name: 'Connection views' })
      for (const name of ['Data', 'Diagnostics']) {
        await app.keyboard.press('Tab')
        await expect(views.getByRole('link', { name })).toBeFocused()
      }
      const read = app.getByRole('region', { name: 'Read values' })
      const stops = [
        ['radio', 'Holding registers'],
        ['textbox', 'Start'],
        ['textbox', 'Quantity'],
        ['button', 'Read'],
        ['combobox', 'Poll every'],
        ['button', 'Save read…'],
        ['button', 'Start polling'],
      ] as const
      for (const [role, name] of stops) {
        await app.keyboard.press('Tab')
        await expect(read.getByRole(role, { name, exact: true })).toBeFocused()
      }
      await app.keyboard.press('Tab')
      await expect(panel(app).getByRole('radio', { name: 'Holding registers' })).toBeFocused()
      await app.keyboard.press('Tab')
      await expect(panel(app).getByRole('textbox', { name: 'Start' })).toBeFocused()
      await app.keyboard.press('ControlOrMeta+a')
      await app.keyboard.type(`#${String(address + 1)}`)
      await expect(panel(app).getByText(`→ number #${String(address + 1)}: holding register at address ${String(address)} (#${String(address + 1)})`)).toBeVisible()
      await app.keyboard.press('Tab')
      await expect(panel(app).getByRole('textbox', { name: 'Values' })).toBeFocused()
      await app.keyboard.type(hex(value))
      await expect(panel(app).getByText(`FC 06 Write Single Register, holding register at address ${String(address)} (#${String(address + 1)}), 1 value`)).toBeVisible()
    })

    await test.step('Enter opens the review with focus on Cancel; Enter right away closes it and sends nothing (S3)', async () => {
      await app.keyboard.press('Enter')
      await expect(review(app).getByRole('button', { name: 'Cancel' })).toBeFocused()
      await expect(review(app).getByText(`${host}:${port}`)).toBeVisible()
      await expect(review(app).getByText('FC 06 Write Single Register')).toBeVisible()
      await expect(review(app).getByRole('row', { name: new RegExp(`^${String(address)} #${String(address + 1)} not read ${String(value)} \\(${hex(value)}\\)$`) })).toBeVisible()
      await app.keyboard.press('Enter')
      await expect(review(app)).toHaveCount(0)
      await expect(panel(app).getByRole('button', { name: 'Review write…' })).toBeFocused()
      expect(writes.count).toBe(0)
    })

    await test.step('Focus stays in the review: the page behind it is inert', async () => {
      await app.keyboard.press('Enter')
      for (let i = 0; i < 12; i++) {
        await app.keyboard.press('Shift+Tab')
        expect(await focusInDialogOrOutsidePage(app), `after ${String(i + 1)} × Shift+Tab`).toBe(true)
      }
      await review(app).getByRole('button', { name: 'Cancel' }).focus()
    })

    await test.step('Tab to Write and press Enter: one request, confirmed', async () => {
      await app.keyboard.press('Tab')
      await expect(review(app).getByRole('button', { name: 'Write' })).toBeFocused()
      await app.keyboard.press('Enter')
      await expect(panel(app).getByText('Confirmed: the device acknowledged the write.')).toBeVisible()
      await expect(panel(app).getByRole('button', { name: 'Review write…' })).toBeFocused()
      expect(writes.count).toBe(1)
    })

    await test.step('The device holds the value, read by Modbusly and independently', async () => {
      expect(await readHoldingRegisters(modbusServer, 3, address, 1)).toEqual([value])
      await panel(app).getByRole('button', { name: 'Read current value' }).click()
      await expect(panel(app).getByRole('paragraph').filter({ hasText: /^Read back at .*: the device holds the written value\.$/ })).toBeVisible()
    })
  })

  test('Writing - several coils with Write Multiple Coils, as reviewed', async ({ app, modbusServer }) => {
    const { host, port } = split(modbusServer)
    await connect(app, host, port, SCRATCH_UNIT)
    await enableWrites(app)
    const address = 500 + (Date.now() % 1000)
    const states = Date.now() % 2 === 0 ? ['ON', 'OFF', 'ON', 'ON'] : ['OFF', 'ON', 'OFF', 'OFF']

    await panel(app).getByRole('radio', { name: 'Coils' }).click()
    await fillWrite(app, String(address), states.join(', '))
    await panel(app).getByRole('button', { name: 'Review write…' }).click()
    await expect(review(app).getByText('FC 0F Write Multiple Coils')).toBeVisible()
    await expect(review(app).getByText('This write changes 4 coils at once.')).toBeVisible()
    const response = app.waitForResponse((r) => r.url().endsWith('/write'))
    await review(app).getByRole('button', { name: 'Write' }).click()
    expect(await (await response).json()).toMatchObject({ outcome: 'confirmed', functionCode: 15, address, coils: states.map((s) => s === 'ON') })

    await panel(app).getByRole('button', { name: 'Read current values' }).click()
    await expect(panel(app).getByRole('paragraph').filter({ hasText: /^Read back at .*: the device holds the written values\.$/ })).toBeVisible()
  })

  test('Writing - the device refuses a write: rejected, nothing changed, the input kept', async ({ app, modbusServer }) => {
    const { host, port } = split(modbusServer)
    await connect(app, host, port, REFERENCE_UNIT)
    await enableWrites(app)

    // Unit 1's holding registers are read-only; PyModbus answers exception 02.
    await fillWrite(app, '100', '1')
    await panel(app).getByRole('button', { name: 'Review write…' }).click()
    await review(app).getByRole('button', { name: 'Write' }).click()

    await expect(panel(app).getByText('Rejected: the device refused the write. Nothing was changed.')).toBeVisible()
    await expect(panel(app).getByText('Exception 02: Illegal Data Address', { exact: true })).toBeVisible()
    expect(await readHoldingRegisters(modbusServer, 1, 100, 1)).toEqual([holdingRegister(100)])
    await panel(app).getByRole('button', { name: 'Edit and try again' }).click()
    await expect(panel(app).getByRole('textbox', { name: 'Start' })).toBeFocused()
    await expect(panel(app).getByRole('textbox', { name: 'Start' })).toHaveValue('100')
    await expect(panel(app).getByRole('textbox', { name: 'Values' })).toHaveValue('1')
  })

  test('Writing - exception 05 is accepted and exception 04 unknown, each explained', async ({ app, modbusServer }) => {
    const { host, port } = split(modbusServer)
    await connect(app, host, port, SMALL_UNIT)
    await enableWrites(app)

    await test.step('Exception 05: accepted, still processing', async () => {
      await fillWrite(app, '905', '1')
      await panel(app).getByRole('button', { name: 'Review write…' }).click()
      await review(app).getByRole('button', { name: 'Write' }).click()
      await expect(panel(app).getByText('Accepted: the device accepted the write but has not finished processing it.')).toBeVisible()
      await expect(panel(app).getByText('Exception 05: Acknowledge', { exact: true })).toBeVisible()
    })

    await test.step('Exception 04: outcome unknown, as an assertive alert', async () => {
      await fillWrite(app, '904', '1')
      await panel(app).getByRole('button', { name: 'Review write…' }).click()
      await review(app).getByRole('button', { name: 'Write' }).click()
      const alert = panel(app).getByRole('alert')
      await expect(alert).toHaveAccessibleName('Outcome unknown: the device may or may not have applied this write.')
      await expect(alert.getByText('Exception 04: Server Device Failure')).toBeVisible()
      await expect(alert.getByText(/internal failure while handling the write/)).toBeVisible()
      await expect(panel(app).getByText(/Confirmed|Rejected/)).toHaveCount(0)
    })

    await test.step('Write again… reopens the review with a warning', async () => {
      await panel(app).getByRole('button', { name: 'Write again…' }).click()
      await expect(review(app).getByText('Writing again may apply the change twice: the outcome of the earlier write is unknown.')).toBeVisible()
      await app.keyboard.press('Escape')
      await expect(review(app)).toHaveCount(0)
    })
  })
})

test.describe('Writing: nothing reaches the device without an explicit write', () => {
  test('Writing - enabling writes, invalid input, Cancel and Escape send nothing; a double click sends exactly one request (S1, S5)', async ({ app }) => {
    const device = await stubDevice('answer')
    try {
      const writes = countWrites(app)
      await connect(app, '127.0.0.1', device.port, '255')

      await test.step('Enabling writes sends nothing to the device', async () => {
        await enableWrites(app)
        expect(device.frames).toEqual([])
      })

      await test.step('Invalid input opens no review and sends nothing', async () => {
        await fillWrite(app, '65535', '1 2')
        await panel(app).getByRole('button', { name: 'Review write…' }).click()
        const values = panel(app).getByRole('textbox', { name: 'Values' })
        await expect(values).toBeFocused()
        await expect(values).toHaveAttribute('aria-invalid', 'true')
        await expect(panel(app).getByText('From address 65535, at most 1 holding register fits: the last address is 65535.')).toBeVisible()
        await expect(review(app)).toHaveCount(0)
        await fillWrite(app, '10', 'x')
        await panel(app).getByRole('button', { name: 'Review write…' }).click()
        await expect(panel(app).getByText('"x" is not a register value: enter 0 to 65535, or hexadecimal from 0x0000 to 0xFFFF.')).toBeVisible()
        await expect(review(app)).toHaveCount(0)
      })

      await test.step('Cancel and Escape close the review and send nothing', async () => {
        await fillWrite(app, '10', '1234')
        await panel(app).getByRole('button', { name: 'Review write…' }).click()
        await review(app).getByRole('button', { name: 'Cancel' }).click()
        await expect(review(app)).toHaveCount(0)
        await panel(app).getByRole('button', { name: 'Review write…' }).click()
        await expect(review(app)).toBeVisible()
        await app.keyboard.press('Escape')
        await expect(review(app)).toHaveCount(0)
        expect(writes.count).toBe(0)
        expect(device.frames).toEqual([])
      })

      await test.step('A double click on Write sends one request ADU', async () => {
        await panel(app).getByRole('button', { name: 'Review write…' }).click()
        await review(app).getByRole('button', { name: 'Write' }).dblclick()
        await expect(panel(app).getByText('Confirmed: the device acknowledged the write.')).toBeVisible()
        expect(writes.count).toBe(1)
        expect(device.writes()).toEqual([{ functionCode: 0x06, address: 10 }])
      })
    } finally {
      device.close()
    }
  })
})

test.describe('Writing: uncertain outcomes', () => {
  test('Writing - no answer in time: outcome unknown after exactly one request, and a read-back shows what the device holds', async ({ app }) => {
    const device = await stubDevice('silent')
    try {
      await connect(app, '127.0.0.1', device.port, '255', '0.5')
      await enableWrites(app)
      await fillWrite(app, '20', '777')
      await panel(app).getByRole('button', { name: 'Review write…' }).click()
      await review(app).getByRole('button', { name: 'Write' }).click()

      await expect(review(app).getByRole('status')).toContainText('Writing… Waiting up to 0.5 s for the device. The write cannot be cancelled now.')
      const alert = panel(app).getByRole('alert')
      await expect(alert).toHaveAccessibleName('Outcome unknown: the device may or may not have applied this write.')
      await expect(alert.getByText(/No response within 0\.5 s\./)).toBeVisible()
      expect(device.writes()).toEqual([{ functionCode: 0x06, address: 20 }])

      await alert.getByRole('button', { name: 'Read current value' }).click()
      await expect(alert.getByRole('paragraph').filter({ hasText: /^Read back at .*: the device holds the written value\.$/ })).toBeVisible()
      // The backend never repeats a write on its own (ADR 0003).
      expect(device.writes()).toHaveLength(1)
      for (const theme of ['Light', 'Dark'] as const) {
        await setTheme(app, theme)
        expect(await seriousViolations(app), `${theme} theme`).toEqual([])
      }
    } finally {
      device.close()
    }
  })

  test('Writing - the connection is lost after the write was sent: outcome unknown, never success', async ({ app }) => {
    const device = await stubDevice('drop')
    try {
      await connect(app, '127.0.0.1', device.port, '255')
      await enableWrites(app)
      await fillWrite(app, '30', '1')
      await panel(app).getByRole('button', { name: 'Review write…' }).click()
      await review(app).getByRole('button', { name: 'Write' }).click()

      const alert = panel(app).getByRole('alert')
      await expect(alert).toHaveAccessibleName('Outcome unknown: the device may or may not have applied this write.')
      await expect(alert.getByText('The connection was lost after the write was sent.')).toBeVisible()
      await expect(app.getByRole('main').getByText('Connection lost', { exact: true })).toBeVisible()
      await expect(alert.getByRole('button', { name: 'Read current value' })).toBeDisabled()
      await expect(alert.getByText('Reading and writing need an open connection. Use Reconnect at the top of the page.')).toBeVisible()
      expect(device.writes()).toEqual([{ functionCode: 0x06, address: 30 }])
    } finally {
      device.close()
    }
  })
})

test.describe('Writing: accessibility and layout', () => {
  test('Writing - write panel and review pass axe in both themes, use the glossary terms and reflow at 320 px', async ({ app }) => {
    const device = await stubDevice('answer')
    try {
      await connect(app, '127.0.0.1', device.port, '0')
      await enableWrites(app)
      await fillWrite(app, '0', Array.from({ length: 40 }, (_, i) => String(i)).join(' '))
      for (const theme of ['Light', 'Dark'] as const) {
        await setTheme(app, theme)
        expect(await seriousViolations(app), `${theme} theme, form`).toEqual([])
        await panel(app).getByRole('button', { name: 'Review write…' }).click()
        await expect(review(app).getByText(/Unit identifier 0 is a broadcast/)).toBeVisible()
        expect(await seriousViolations(app), `${theme} theme, review`).toEqual([])
        expect(await review(app).textContent()).not.toMatch(avoidedTerms)
        for (const width of [320, 640]) {
          await app.setViewportSize({ width, height: 700 })
          expect(await hasHorizontalScroll(app), `horizontal scroll at ${String(width)} px`).toBe(false)
          // The dialog scrolls within the viewport when its content is taller.
          await review(app).getByRole('button', { name: 'Write' }).scrollIntoViewIfNeeded()
          await expect(review(app).getByRole('button', { name: 'Write' })).toBeInViewport()
        }
        await app.setViewportSize({ width: 1280, height: 720 })
        await review(app).getByRole('button', { name: 'Cancel' }).click()
      }
      expect(device.frames).toEqual([])
      expect(await app.locator('body').textContent()).not.toMatch(avoidedTerms)
    } finally {
      device.close()
    }
  })
})
