import type { Locator, Page } from '@playwright/test'
import { connect, expect, test } from './fixtures'
import { initialRegister, startDevice } from './device-stub'

// The page reports a result only after the backend confirmed it: values
// only after the device answered, a write as confirmed only after the
// device acknowledged it, and a connection, a write mode, a saved device
// or a disconnect only after Modbusly answered. The device stand-in holds
// its responses until the test releases them; for the backend, the
// browser's request is held before it reaches the real Modbusly.

function readPanel(page: Page): Locator {
  return page.getByRole('region', { name: 'Read values' })
}

function writePanel(page: Page): Locator {
  return page.getByRole('region', { name: 'Write values' })
}

const confirmedText = 'Confirmed: the device acknowledged the write.'

/** Response timeout in seconds: long enough that no held response times out while a test inspects the page. */
const heldResponseTimeout = '30'

/**
 * Holds the page's requests with the method and path until release()
 * is called, then lets them through to the backend unchanged. `arrived`
 * resolves when the first one was held.
 */
async function holdRequest(page: Page, method: string, path: RegExp) {
  let release!: () => void
  const released = new Promise<void>((resolve) => {
    release = resolve
  })
  let arrive!: () => void
  const arrived = new Promise<void>((resolve) => {
    arrive = resolve
  })
  await page.route(
    (url) => path.test(url.pathname),
    async (route) => {
      if (route.request().method() !== method) {
        await route.fallback()
        return
      }
      arrive()
      await released
      await route.continue()
    },
  )
  return { arrived, release }
}

/** Waits until the page's periodic refresh of the connection list was answered, so that a test checks state after it. */
async function connectionListRefreshed(page: Page) {
  await page.waitForResponse((r) => r.request().method() === 'GET' && new URL(r.url()).pathname === '/api/v1/connections')
}

async function enableWrites(page: Page) {
  await page.getByRole('button', { name: 'Enable writes…' }).click()
  await page.getByRole('alertdialog', { name: 'Enable writes?' }).getByRole('button', { name: 'Enable writes' }).click()
  await expect(writePanel(page).getByRole('textbox', { name: 'Values' })).toBeVisible()
}

test.describe('No success before the device answered', () => {
  test('Confirmation - values appear only once the device answered the read', async ({ app }) => {
    const device = await startDevice({ hold: true })
    try {
      await connect(app, '127.0.0.1', device.port, '1', heldResponseTimeout)
      await readPanel(app).getByRole('textbox', { name: 'Start' }).fill('10')
      await readPanel(app).getByRole('textbox', { name: 'Quantity' }).fill('2')

      await readPanel(app).getByRole('button', { name: 'Read', exact: true }).click()

      await test.step('While the response is held: progress, no values', async () => {
        await expect.poll(() => device.requests()).toEqual([{ functionCode: 0x03, address: 10 }])
        await expect(readPanel(app).getByRole('button', { name: 'Reading…' })).toBeDisabled()
        await expect(readPanel(app).getByText('Waiting for the device…')).toBeVisible()
        await expect(readPanel(app).getByRole('table')).toHaveCount(0)
        await expect(app.getByRole('main').getByText('Connected, no response yet')).toBeVisible()
      })

      await test.step('After the device answered: the values it sent', async () => {
        device.release()
        const rows = readPanel(app).getByRole('table').locator('tbody tr')
        await expect(rows).toHaveCount(2)
        await expect(rows.nth(0)).toContainText(String(initialRegister(10)))
        await expect(rows.nth(1)).toContainText(String(initialRegister(11)))
        await expect(app.getByRole('main').getByText('Responding', { exact: true })).toBeVisible()
        expect(device.requests()).toHaveLength(1)
      })
    } finally {
      device.close()
    }
  })

  test('Confirmation - a write is confirmed only once the device acknowledged it', async ({ app }) => {
    const device = await startDevice()
    try {
      await connect(app, '127.0.0.1', device.port, '1', heldResponseTimeout)
      await enableWrites(app)
      await writePanel(app).getByRole('textbox', { name: 'Start' }).fill('5')
      await writePanel(app).getByRole('textbox', { name: 'Values' }).fill('4660')
      await writePanel(app).getByRole('button', { name: 'Review write…' }).click()
      const review = app.getByRole('alertdialog', { name: 'Review write' })
      // Hold the acknowledgement from now on; enabling writes sent nothing.
      expect(device.requests()).toEqual([])
      device.hold()

      await review.getByRole('button', { name: 'Write' }).click()

      await test.step('While the acknowledgement is held: writing, never confirmed', async () => {
        await expect.poll(() => device.writes()).toEqual([{ functionCode: 0x06, address: 5 }])
        await expect(review.getByRole('button', { name: 'Writing…' })).toBeVisible()
        await expect(review.getByRole('status')).toContainText('Writing…')
        await expect(app.getByText(confirmedText)).toHaveCount(0)
        await expect(writePanel(app).getByText(/Confirmed|Rejected|Accepted/)).toHaveCount(0)
      })

      await test.step('After the acknowledgement: confirmed, sent once', async () => {
        device.release()
        await expect(writePanel(app).getByText(confirmedText)).toBeVisible()
        await expect(review).toHaveCount(0)
        expect(device.writes()).toHaveLength(1)
        expect(device.register(5)).toBe(4660)
      })
    } finally {
      device.close()
    }
  })

  test('Confirmation - an acknowledgement lost between Modbusly and the page is an unknown outcome, never success', async ({ app }) => {
    const device = await startDevice()
    try {
      await connect(app, '127.0.0.1', device.port, '1', heldResponseTimeout)
      await enableWrites(app)
      await writePanel(app).getByRole('textbox', { name: 'Start' }).fill('6')
      await writePanel(app).getByRole('textbox', { name: 'Values' }).fill('321')
      await writePanel(app).getByRole('button', { name: 'Review write…' }).click()
      // Modbusly writes and answers, but its answer never reaches the page.
      await app.route('**/api/v1/connections/*/write', async (route) => {
        await route.fetch()
        await route.abort('connectionreset')
      })

      await app.getByRole('alertdialog', { name: 'Review write' }).getByRole('button', { name: 'Write' }).click()

      const alert = writePanel(app).getByRole('alert')
      await expect(alert).toHaveAccessibleName('Outcome unknown: the device may or may not have applied this write.')
      await expect(alert).toContainText('Modbusly did not answer, so whether it sent the write is unknown.')
      await expect(app.getByText(confirmedText)).toHaveCount(0)
      expect(device.writes()).toEqual([{ functionCode: 0x06, address: 6 }])

      await app.unroute('**/api/v1/connections/*/write')
      await alert.getByRole('button', { name: 'Read current value' }).click()
      await expect(alert.getByRole('paragraph').filter({ hasText: /the device holds the written value\.$/ })).toBeVisible()
      // Reading back never repeats the write.
      expect(device.writes()).toHaveLength(1)
    } finally {
      device.close()
    }
  })
})

test.describe('No success before Modbusly answered', () => {
  test('Confirmation - connecting shows progress until Modbusly reports the connection open', async ({ app }) => {
    const device = await startDevice()
    try {
      const held = await holdRequest(app, 'POST', /^\/api\/v1\/connections$/)
      await app.goto('/connections/new')
      await app.getByRole('textbox', { name: /^Host/ }).fill('127.0.0.1')
      await app.getByRole('textbox', { name: /^Port/ }).fill(device.port)
      await app.getByRole('button', { name: 'Connect' }).click()

      await held.arrived
      await expect(app.getByRole('button', { name: 'Connecting…' })).toBeVisible()
      await expect(app.getByRole('main').getByText(/^Connected/)).toHaveCount(0)
      await expect(app).toHaveURL('/connections/new')
      expect(device.connections()).toBe(0)

      held.release()
      await expect(app.getByRole('main').getByText('Connected, no response yet')).toBeVisible()
      expect(device.connections()).toBe(1)
      expect(device.requests()).toEqual([])
    } finally {
      device.close()
    }
  })

  test('Confirmation - the write mode, a saved device and a disconnect change only after Modbusly answered', async ({ app }) => {
    const device = await startDevice()
    try {
      await test.step('Save device: Saving… until the device was stored', async () => {
        const held = await holdRequest(app, 'POST', /^\/api\/v1\/devices$/)
        await app.goto('/connections/new')
        await app.getByRole('textbox', { name: /^Name/ }).fill('Held device')
        await app.getByRole('textbox', { name: /^Host/ }).fill('127.0.0.1')
        await app.getByRole('textbox', { name: /^Port/ }).fill(device.port)
        await app.getByRole('button', { name: 'Save device…' }).click()
        const dialog = app.getByRole('dialog', { name: 'Save as a device' })
        await dialog.getByRole('button', { name: 'Save device' }).click()
        await held.arrived
        await expect(dialog.getByRole('button', { name: 'Saving…' })).toBeVisible()
        await expect(app.getByText(/Saved the new device/)).toHaveCount(0)
        held.release()
        await expect(app.getByText('Saved the new device Held device.')).toBeVisible()
        await expect(app.getByRole('heading', { level: 1, name: 'Held device' })).toBeVisible()
        await app.unrouteAll({ behavior: 'wait' })
      })

      await test.step('Connect', async () => {
        await app.getByRole('button', { name: 'Connect', exact: true }).click()
        await expect(app.getByRole('main').getByText('Connected, no response yet')).toBeVisible()
      })

      await test.step('Enable writes: still read-only until Modbusly switched the mode, also after a list refresh', async () => {
        const held = await holdRequest(app, 'PATCH', /^\/api\/v1\/connections\/[0-9a-f]+$/)
        await app.getByRole('button', { name: 'Enable writes…' }).click()
        await app.getByRole('alertdialog', { name: 'Enable writes?' }).getByRole('button', { name: 'Enable writes' }).click()
        await held.arrived
        await connectionListRefreshed(app)
        const header = app.getByRole('main').locator('header')
        await expect(header.getByText('Read-only', { exact: true })).toBeVisible()
        await expect(header.getByText('Writes enabled', { exact: true })).toHaveCount(0)
        await expect(writePanel(app).getByRole('textbox', { name: 'Values' })).toHaveCount(0)
        held.release()
        await expect(header.getByText('Writes enabled', { exact: true })).toBeVisible()
        await expect(writePanel(app).getByRole('textbox', { name: 'Values' })).toBeVisible()
        await app.unrouteAll({ behavior: 'wait' })
      })

      await test.step('Disconnect: the connection stays shown until Modbusly closed it', async () => {
        const held = await holdRequest(app, 'DELETE', /^\/api\/v1\/connections\/[0-9a-f]+$/)
        await app.getByRole('button', { name: 'Disconnect' }).click()
        await held.arrived
        await expect(app.getByRole('heading', { level: 1, name: 'Held device' })).toBeVisible()
        await expect(app.getByRole('button', { name: 'Disconnect' })).toBeDisabled()
        await expect(app.getByText(/^Disconnected from/)).toHaveCount(0)
        held.release()
        await expect(app.getByText(`Disconnected from 127.0.0.1:${device.port}, unit 255.`)).toBeVisible()
        await app.unrouteAll({ behavior: 'wait' })
      })

      // None of this sent a Modbus request.
      expect(device.requests()).toEqual([])
    } finally {
      device.close()
    }
  })
})
