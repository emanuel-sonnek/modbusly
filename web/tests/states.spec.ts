import type { Locator, Page } from '@playwright/test'
import { connect, expect, hasHorizontalScroll, seriousViolations, test } from './fixtures'
import { startDevice } from './device-stub'

// Accessibility of the states a view passes through (criteria A1, A5):
// progress, refusals, dialogs and Modbusly itself not answering. The views
// at rest are checked in the other specs. The theme follows the system
// preference by default (T1), so it is switched by emulating the
// preference: that works while a modal dialog makes the rest of the page
// inert.

function readPanel(page: Page): Locator {
  return page.getByRole('region', { name: 'Read values' })
}

function writePanel(page: Page): Locator {
  return page.getByRole('region', { name: 'Write values' })
}

/** No serious or critical axe violation in either theme, and no horizontal scroll at 320 CSS px (A1, A5). */
async function expectAccessible(page: Page, state: string) {
  for (const scheme of ['light', 'dark'] as const) {
    await page.emulateMedia({ colorScheme: scheme })
    await expect(page.locator('html')).toHaveClass(scheme === 'dark' ? /\bdark\b/ : /^(?!.*\bdark\b)/)
    expect(await seriousViolations(page), `${state}, ${scheme} theme`).toEqual([])
  }
  const size = page.viewportSize()
  await page.setViewportSize({ width: 320, height: 800 })
  expect(await hasHorizontalScroll(page), `${state}: horizontal scroll at 320 px`).toBe(false)
  if (size !== null) {
    await page.setViewportSize(size)
  }
  await page.emulateMedia({ colorScheme: 'light' })
}

test.describe('Accessibility of transient states', () => {
  test('States - a read in progress and a read refused with an exception pass axe and reflow', async ({ app }) => {
    // Exception 02 for anything at address 2000 or above (APP §7).
    const device = await startDevice({ exception: (r) => (r.address >= 2000 ? 0x02 : undefined) })
    try {
      // A response timeout long enough that no held response times out during the checks.
      await connect(app, '127.0.0.1', device.port, '1', '30')

      await test.step('A read in progress', async () => {
        device.hold()
        await readPanel(app).getByRole('button', { name: 'Read', exact: true }).click()
        await expect(readPanel(app).getByRole('button', { name: 'Reading…' })).toBeDisabled()
        await expectAccessible(app, 'read in progress')
        device.release()
        await expect(readPanel(app).getByRole('table')).toBeVisible()
      })

      await test.step('A read refused with an exception', async () => {
        await readPanel(app).getByRole('textbox', { name: 'Start' }).fill('2000')
        await readPanel(app).getByRole('button', { name: 'Read', exact: true }).click()
        await expect(readPanel(app).getByText('Exception 02: Illegal Data Address')).toBeVisible()
        await expectAccessible(app, 'read exception')
      })
    } finally {
      device.close()
    }
  })

  test('States - the Enable writes dialog, a write in progress and a write refused with an exception pass axe and reflow', async ({ app }) => {
    // Exception 02 for anything at address 2000 or above (APP §7).
    const device = await startDevice({ exception: (r) => (r.address >= 2000 ? 0x02 : undefined) })
    try {
      // A response timeout long enough that no held response times out during the checks.
      await connect(app, '127.0.0.1', device.port, '1', '30')

      await test.step('The Enable writes dialog', async () => {
        await app.getByRole('button', { name: 'Enable writes…' }).click()
        const dialog = app.getByRole('alertdialog', { name: 'Enable writes?' })
        await expect(dialog.getByRole('button', { name: 'Cancel' })).toBeFocused()
        await expectAccessible(app, 'Enable writes dialog')
        await dialog.getByRole('button', { name: 'Enable writes' }).click()
        await expect(writePanel(app).getByRole('textbox', { name: 'Values' })).toBeVisible()
      })

      await test.step('A write in progress', async () => {
        await writePanel(app).getByRole('textbox', { name: 'Start' }).fill('3')
        await writePanel(app).getByRole('textbox', { name: 'Values' }).fill('7')
        await writePanel(app).getByRole('button', { name: 'Review write…' }).click()
        device.hold()
        const review = app.getByRole('alertdialog', { name: 'Review write' })
        await review.getByRole('button', { name: 'Write' }).click()
        await expect(review.getByRole('button', { name: 'Writing…' })).toBeVisible()
        await expectAccessible(app, 'write in progress')
        device.release()
        await expect(writePanel(app).getByText('Confirmed: the device acknowledged the write.')).toBeVisible()
      })

      await test.step('A write refused with an exception', async () => {
        await writePanel(app).getByRole('textbox', { name: 'Start' }).fill('2001')
        await writePanel(app).getByRole('button', { name: 'Review write…' }).click()
        await app.getByRole('alertdialog', { name: 'Review write' }).getByRole('button', { name: 'Write' }).click()
        await expect(writePanel(app).getByText('Rejected: the device refused the write. Nothing was changed.')).toBeVisible()
        await expectAccessible(app, 'rejected write')
      })
    } finally {
      device.close()
    }
  })

  test('States - the save device dialog and the device delete dialog pass axe and reflow', async ({ app }) => {
    await app.goto('/connections/new')
    await app.getByRole('textbox', { name: /^Name/ }).fill('To be deleted')
    await app.getByRole('textbox', { name: /^Host/ }).fill('192.0.2.1')
    await app.getByRole('button', { name: 'Save device…' }).click()
    const save = app.getByRole('dialog', { name: 'Save as a device' })
    await expect(save.getByRole('textbox', { name: /^Device name/ })).toBeFocused()
    await expectAccessible(app, 'save device dialog')
    await save.getByRole('button', { name: 'Save device' }).click()
    await expect(app.getByText('Saved the new device To be deleted.')).toBeVisible()
    await app.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Devices' }).click()
    await app.getByRole('main').getByRole('link', { name: 'To be deleted' }).click()

    await app.getByRole('button', { name: 'Delete…' }).click()
    const dialog = app.getByRole('alertdialog', { name: 'Delete this device?' })
    await expect(dialog.getByRole('button', { name: 'Cancel' })).toBeFocused()
    await expectAccessible(app, 'device delete dialog')
  })
})

test.describe('Modbusly unreachable', () => {
  test('States - when Modbusly stops answering, the page says so, claims no new values and recovers when it answers again', async ({ app }) => {
    const device = await startDevice()
    try {
      await connect(app, '127.0.0.1', device.port, '1')
      await readPanel(app).getByRole('button', { name: 'Read', exact: true }).click()
      await expect(readPanel(app).getByText(/A snapshot: read again to update\./)).toBeVisible()

      // Every API request now fails as if Modbusly had stopped.
      await app.route('**/api/v1/**', (route) => route.abort('connectionrefused'))

      await test.step('A read says that Modbusly did not answer and marks the earlier values stale', async () => {
        await readPanel(app).getByRole('button', { name: 'Read', exact: true }).click()
        await expect(readPanel(app).getByText('Modbusly did not answer.', { exact: true })).toBeVisible()
        await expect(readPanel(app).getByText(/^Stale: the latest read failed\./)).toBeVisible()
        expect(device.requests()).toHaveLength(1)
      })

      await test.step('The periodic refresh shows the banner', async () => {
        const banner = app.getByRole('alert').filter({ hasText: 'Lost contact with Modbusly. Is it still running?' })
        await expect(banner).toBeVisible()
        await expectAccessible(app, 'Modbusly unreachable')
      })

      await test.step('Once Modbusly answers again, the banner goes and reading works', async () => {
        await app.unroute('**/api/v1/**')
        // The next periodic refresh or Retry, whichever comes first, removes
        // it; Retry itself is covered by App.test.tsx.
        await expect(app.getByText('Lost contact with Modbusly. Is it still running?')).toHaveCount(0)
        await readPanel(app).getByRole('button', { name: 'Read', exact: true }).click()
        await expect(readPanel(app).getByText(/A snapshot: read again to update\./)).toBeVisible()
        expect(device.requests()).toHaveLength(2)
      })
    } finally {
      device.close()
    }
  })
})
