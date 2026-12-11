import { readFileSync, statSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { createServer, type Server, type Socket } from 'node:net'
import type { Page } from '@playwright/test'
import { avoidedTerms, connect, expect, hasHorizontalScroll, deviceFile, seriousViolations, setTheme, split, tabTo, test } from './fixtures'

/** Saves the new connection form's settings as a device named name; the device's form opens. */
async function saveFromForm(page: Page, name: string, host: string, port: string, unitId: string) {
  await page.goto('/connections/new')
  await page.getByRole('textbox', { name: /^Name/ }).fill(name)
  await page.getByRole('textbox', { name: /^Host/ }).fill(host)
  await page.getByRole('textbox', { name: /^Port/ }).fill(port)
  await page.getByRole('textbox', { name: /^Unit identifier/ }).fill(unitId)
  await page.getByRole('button', { name: 'Save device…' }).click()
  const dialog = page.getByRole('dialog', { name: 'Save as a device' })
  await expect(dialog.getByRole('textbox', { name: /^Device name/ })).toHaveValue(name)
  await dialog.getByRole('button', { name: 'Save device' }).click()
  await expect(page.getByText(`Saved the new device ${name}.`)).toBeVisible()
  await expect(page.getByRole('heading', { level: 1, name })).toBeVisible()
}

/** A TCP listener that counts the Modbus requests it receives and answers none. */
async function silentListener() {
  let requests = 0
  const sockets = new Set<Socket>()
  const server: Server = createServer((socket) => {
    sockets.add(socket)
    socket.on('data', () => {
      requests += 1
    })
  })
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve))
  const bound = server.address()
  if (bound === null || typeof bound === 'string') {
    throw new Error('no port')
  }
  return {
    port: String(bound.port),
    requests: () => requests,
    close: () => {
      for (const s of sockets) {
        s.destroy()
      }
      server.close()
    },
  }
}

test.describe('Devices against PyModbus', () => {
  test('Devices - save, add a saved read offline, connect in two interactions from the start screen, and read', async ({ app, modbusServer }) => {
    const { host, port } = split(modbusServer)

    await test.step('Save the settings from the new connection form; only the device file is written, privately', async () => {
      await saveFromForm(app, 'PyModbus unit 1', host, port, '1')
      const file = readFileSync(deviceFile(), 'utf8')
      const saved = JSON.parse(file) as { schemaVersion: number; devices: { name: string; host: string; port: number; unitId: number; reads: unknown[] }[] }
      expect(saved.schemaVersion).toBe(1)
      expect(saved.devices).toEqual([expect.objectContaining({ name: 'PyModbus unit 1', host, port: Number(port), unitId: 1, reads: [] })])
      expect(file).not.toContain(process.env.MODBUSLY_E2E_TOKEN ?? 'token')
      expect(file).not.toMatch(/writeMode|session/i)
      expect(statSync(deviceFile()).mode & 0o777).toBe(0o600)
      expect(statSync(dirname(deviceFile())).mode & 0o077).toBe(0)
    })

    await test.step('Add a saved read in the device editor, without a connection', async () => {
      await app.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Devices' }).click()
      await app.getByRole('main').getByRole('link', { name: 'PyModbus unit 1' }).click()
      await expect(app.getByRole('heading', { level: 1, name: 'PyModbus unit 1' })).toBeVisible()
      await app.getByRole('button', { name: 'Add saved read' }).click()
      await expect(app.getByRole('textbox', { name: 'Label of saved read 1' })).toBeFocused()
      await app.keyboard.type('Device name')
      await app.getByRole('textbox', { name: 'Start address of saved read 1' }).fill('52')
      await app.getByRole('textbox', { name: 'Quantity of saved read 1' }).fill('10')
      await app.getByRole('button', { name: 'Save', exact: true }).click()
      await expect(app.getByRole('status').filter({ hasText: 'Saved the device PyModbus unit 1.' })).toBeVisible()
      await app.reload()
      await expect(app.getByRole('textbox', { name: 'Label of saved read 1' })).toHaveValue('Device name')
      await app.goto('/devices')
      await expect(app.getByRole('main').getByText(/, 1 saved read$/)).toBeVisible()
      const saved = JSON.parse(readFileSync(deviceFile(), 'utf8')) as { devices: { reads: unknown[] }[] }
      expect(saved.devices[0]?.reads).toEqual([{ label: 'Device name', table: 'holdingRegisters', address: 52, quantity: 10 }])
    })

    await test.step('Connect with the device: Connect… opens its form, then Enter (E2)', async () => {
      await app.goto('/')
      await app.getByRole('button', { name: 'Connect… with PyModbus unit 1' }).click()
      await expect(app).toHaveURL(/\/devices\/[0-9a-f]{32}$/)
      await expect(app.getByRole('button', { name: 'Connect', exact: true })).toBeFocused()
      await app.keyboard.press('Enter')
      await expect(app.getByRole('main').getByText('Connected, no response yet')).toBeVisible()
      await expect(app.getByRole('heading', { level: 1, name: 'PyModbus unit 1' })).toBeVisible()
      // A device never enables writes.
      await expect(app.getByRole('button', { name: 'Enable writes…' })).toBeVisible()
    })

    await test.step('Read: the values table has no Name column', async () => {
      const read = app.getByRole('region', { name: 'Read values' })
      await read.getByRole('button', { name: 'Read', exact: true }).click()
      const table = app.getByRole('region', { name: 'Values' }).getByRole('table')
      await expect(table.getByRole('columnheader', { name: 'Decimal (unsigned)' })).toBeVisible()
      await expect(table.getByRole('columnheader', { name: 'Name' })).toHaveCount(0)
    })
  })

  test('Devices - collect saved reads on a new connection, save it as a device, then run a read from the device', async ({ app, modbusServer }) => {
    const { host, port } = split(modbusServer)
    const read = app.getByRole('region', { name: 'Read values' })
    const saved = app.getByRole('region', { name: 'Saved reads' })

    await test.step('Two saved reads on a new connection: kept in memory, nothing on disk', async () => {
      await connect(app, host, port, '1')
      for (const [start, quantity, label] of [['0', '4', 'First four'], ['10', '2', 'Two more']] as const) {
        await read.getByRole('textbox', { name: 'Start' }).fill(start)
        await read.getByRole('textbox', { name: 'Quantity' }).fill(quantity)
        await read.getByRole('button', { name: 'Save read…' }).click()
        const dialog = app.getByRole('dialog', { name: 'Save this read' })
        await expect(dialog.getByRole('textbox', { name: /^Label/ })).toBeFocused()
        // The suggested label is selected: typing replaces it.
        await app.keyboard.type(label)
        await app.keyboard.press('Enter')
        await expect(dialog).toHaveCount(0)
        await expect(saved.getByRole('button', { name: new RegExp(`^Read ${label}`) })).toBeVisible()
      }
      await expect(saved.getByText('Kept with this connection until you save it as a device.')).toBeVisible()
      let file = ''
      try {
        file = readFileSync(deviceFile(), 'utf8')
      } catch {
        // No file: nothing was written at all.
      }
      expect(file).not.toContain('First four')
    })

    await test.step('Run one of them: one read of its range', async () => {
      await saved.getByRole('button', { name: /^Read First four/ }).click()
      const table = app.getByRole('region', { name: 'Values' }).getByRole('table')
      // A header row and four values.
      await expect(table.getByRole('row')).toHaveCount(5)
    })

    await test.step('Save the connection with its reads as a device', async () => {
      await app.getByRole('button', { name: 'Save…' }).click()
      const dialog = app.getByRole('dialog', { name: 'Save as a device' })
      await expect(dialog.getByRole('textbox', { name: /^Device name/ })).toHaveValue(`${host}:${port}`)
      await dialog.getByRole('textbox', { name: /^Device name/ }).fill('PyModbus saved reads')
      await expect(dialog).toContainText(`Stored on the computer that runs Modbusly, in ${resolve(deviceFile())}, not in this browser.`)
      await dialog.getByRole('button', { name: 'Save device' }).click()
      await expect(dialog).toHaveCount(0)
      await expect(saved.getByText('Saved in the device PyModbus saved reads.')).toBeVisible()
      await expect(app.getByRole('button', { name: 'Save…' })).toHaveCount(0)
      const file = JSON.parse(readFileSync(deviceFile(), 'utf8')) as { devices: { name: string; host: string; reads: unknown[] }[] }
      expect(file.devices).toEqual([
        expect.objectContaining({
          name: 'PyModbus saved reads',
          host,
          reads: [
            { label: 'First four', table: 'holdingRegisters', address: 0, quantity: 4 },
            { label: 'Two more', table: 'holdingRegisters', address: 10, quantity: 2 },
          ],
        }),
      ])
      // Saved: disconnecting asks nothing.
      await app.getByRole('button', { name: 'Disconnect' }).click()
      await expect(app.getByRole('heading', { level: 1, name: 'Welcome to Modbusly' })).toBeVisible()
    })

    await test.step('Connect with the device and run a saved read', async () => {
      await app.getByRole('button', { name: 'Connect… with PyModbus saved reads' }).click()
      await app.keyboard.press('Enter')
      await expect(app.getByRole('main').getByText('Connected, no response yet')).toBeVisible()
      await saved.getByRole('button', { name: /^Read Two more/ }).click()
      const table = app.getByRole('region', { name: 'Values' }).getByRole('table')
      await expect(table.getByRole('row')).toHaveCount(3)
      await expect(read.getByRole('textbox', { name: 'Quantity' })).toHaveValue('2')
    })
  })

  test('Devices - disconnecting with saved reads that are not saved asks first', async ({ app, modbusServer }) => {
    const { host, port } = split(modbusServer)
    await connect(app, host, port, '1')
    const read = app.getByRole('region', { name: 'Read values' })
    await read.getByRole('button', { name: 'Save read…' }).click()
    await app.keyboard.press('Enter')
    await app.getByRole('button', { name: 'Disconnect' }).click()
    const confirm = app.getByRole('alertdialog', { name: 'Disconnect without saving?' })
    await expect(confirm.getByRole('button', { name: 'Cancel' })).toBeFocused()
    expect(await seriousViolations(app)).toEqual([])
    await app.keyboard.press('Enter')
    await expect(confirm).toHaveCount(0)
    await expect(app.getByRole('main').getByText('Connected, no response yet')).toBeVisible()
    await app.getByRole('button', { name: 'Disconnect' }).click()
    await confirm.getByRole('button', { name: 'Disconnect without saving' }).click()
    await expect(app.getByRole('heading', { level: 1, name: 'Welcome to Modbusly' })).toBeVisible()
  })

  test('Devices - recent connections are offered after connecting, kept in memory only, and can be cleared', async ({ app }) => {
    const device = await silentListener()
    try {
      await connect(app, '127.0.0.1', device.port, '7')
      await app.getByRole('button', { name: 'Disconnect' }).click()
      await app.goto('/')
      const recent = app.getByRole('region', { name: 'Recent connections' })
      const entry = recent.getByRole('button', { name: `Connect… to 127.0.0.1:${device.port}, unit 7` })
      await expect(entry).toBeVisible()

      // Recent connections are never written to the device file.
      let file = ''
      try {
        file = readFileSync(deviceFile(), 'utf8')
      } catch {
        // No file yet: nothing was written at all.
      }
      expect(file).not.toContain(device.port)

      await entry.click()
      await expect(app.getByRole('textbox', { name: /^Port/ })).toHaveValue(device.port)
      await expect(app.getByRole('button', { name: 'Connect', exact: true })).toBeFocused()

      await app.goto('/')
      await recent.getByRole('button', { name: 'Clear recent connections' }).click()
      await expect(recent.getByText('None in this session yet.')).toBeVisible()
      // Nothing of this reached the device: Modbus has no handshake.
      expect(device.requests()).toBe(0)
    } finally {
      device.close()
    }
  })
})

test.describe('Devices with the keyboard', () => {
  test('Devices - create a device with a saved read, connect with it, then delete it after confirmation, with the keyboard only', async ({ app, modbusServer }) => {
    const { host, port } = split(modbusServer)
    await test.step('Open the new connection form from the device list', async () => {
      await app.goto('/devices')
      await tabTo(app, app.getByRole('main').getByRole('link', { name: 'New device' }))
      await app.keyboard.press('Enter')
      await expect(app.getByRole('textbox', { name: /^Host/ })).toBeFocused()
    })

    await test.step('Fill in the settings, save the device, and add a saved read', async () => {
      await app.keyboard.press('Shift+Tab')
      await expect(app.getByRole('textbox', { name: /^Name/ })).toBeFocused()
      await app.keyboard.type('Keyboard device')
      await app.keyboard.press('Tab')
      await expect(app.getByRole('textbox', { name: /^Host/ })).toBeFocused()
      await app.keyboard.type(host)
      await app.keyboard.press('Tab')
      await expect(app.getByRole('textbox', { name: /^Port/ })).toBeFocused()
      await app.keyboard.press('ControlOrMeta+a')
      await app.keyboard.type(port)
      await app.keyboard.press('Tab')
      await app.keyboard.press('ControlOrMeta+a')
      await app.keyboard.type('1')
      await tabTo(app, app.getByRole('button', { name: 'Save device…' }))
      await app.keyboard.press('Enter')
      // The dialog opens with the form's name selected in Device name; Enter saves it.
      await expect(app.getByRole('dialog', { name: 'Save as a device' }).getByRole('textbox', { name: /^Device name/ })).toBeFocused()
      await app.keyboard.press('Enter')
      await expect(app.locator('[data-slot="alert"]', { hasText: 'Saved the new device Keyboard device.' })).toBeFocused()
      await tabTo(app, app.getByRole('button', { name: 'Add saved read' }))
      await app.keyboard.press('Enter')
      await expect(app.getByRole('textbox', { name: 'Label of saved read 1' })).toBeFocused()
      await app.keyboard.type('Setpoints')
      await app.keyboard.press('Tab')
      await expect(app.getByRole('combobox', { name: 'Data table of saved read 1' })).toBeFocused()
      await app.keyboard.press('Tab')
      await expect(app.getByRole('textbox', { name: 'Start address of saved read 1' })).toBeFocused()
      await app.keyboard.press('ControlOrMeta+a')
      await app.keyboard.type('7')
      await app.keyboard.press('Tab')
      await expect(app.getByRole('textbox', { name: 'Quantity of saved read 1' })).toBeFocused()
      await app.keyboard.press('ControlOrMeta+a')
      await app.keyboard.type('2')
    })

    await test.step('Save with the Save button (Enter in a field connects)', async () => {
      await tabTo(app, app.getByRole('button', { name: 'Save', exact: true }))
      await app.keyboard.press('Enter')
      await expect(app.getByRole('status').filter({ hasText: 'Saved the device Keyboard device.' })).toBeVisible()
      expect(JSON.parse(readFileSync(deviceFile(), 'utf8'))).toMatchObject({ devices: [{ name: 'Keyboard device', reads: [{ label: 'Setpoints', address: 7, quantity: 2 }] }] })
    })

    await test.step('Connect with the device from the start screen (E2), then disconnect', async () => {
      // As after typing the address: focus starts at the top of the page.
      await app.goto('/')
      await tabTo(app, app.getByRole('button', { name: 'Connect… with Keyboard device' }))
      await app.keyboard.press('Enter')
      await expect(app.getByRole('button', { name: 'Connect', exact: true })).toBeFocused()
      await app.keyboard.press('Enter')
      await expect(app.getByRole('heading', { level: 1, name: 'Keyboard device' })).toBeFocused()
      await expect(app.getByRole('main').getByText('Connected, no response yet')).toBeVisible()
      await tabTo(app, app.getByRole('button', { name: 'Disconnect' }))
      await app.keyboard.press('Enter')
      await expect(app.getByRole('heading', { level: 1, name: 'Welcome to Modbusly' })).toBeFocused()
    })

    await test.step('Cancel in the delete dialog keeps the device; Delete device removes it', async () => {
      await tabTo(app, app.getByRole('main').getByRole('link', { name: 'Keyboard device' }))
      await app.keyboard.press('Enter')
      await expect(app.getByRole('heading', { level: 1, name: 'Keyboard device' })).toBeVisible()
      const remove = app.getByRole('button', { name: 'Delete…' })
      await tabTo(app, remove)
      await app.keyboard.press('Enter')
      const dialog = app.getByRole('alertdialog', { name: 'Delete this device?' })
      await expect(dialog.getByRole('button', { name: 'Cancel' })).toBeFocused()
      await app.keyboard.press('Enter')
      await expect(dialog).toHaveCount(0)
      await expect(remove).toBeFocused()
      expect(JSON.parse(readFileSync(deviceFile(), 'utf8'))).toMatchObject({ devices: [{ name: 'Keyboard device' }] })

      await app.keyboard.press('Enter')
      await expect(dialog.getByRole('button', { name: 'Cancel' })).toBeFocused()
      await app.keyboard.press('Tab')
      await expect(dialog.getByRole('button', { name: 'Delete device' })).toBeFocused()
      await app.keyboard.press('Enter')
      await expect(app.getByRole('status').filter({ hasText: 'Deleted the device Keyboard device.' })).toBeVisible()
      expect(JSON.parse(readFileSync(deviceFile(), 'utf8'))).toMatchObject({ devices: [] })
    })
  })
})

test.describe('Devices: where they are stored', () => {
  test('Devices - the list names the device file Modbusly uses, before and after a save', async ({ app, modbusServer }) => {
    const { host, port } = split(modbusServer)
    const line = app.getByRole('main').getByText(/^Stored in/)

    await test.step('The path is shown before the first save', async () => {
      await app.goto('/devices')
      await expect(line).toHaveText(`Stored in ${resolve(deviceFile())} on the computer that runs Modbusly.`)
    })

    await test.step('The file at that path holds the saved device', async () => {
      await saveFromForm(app, 'Stored where shown', host, port, '1')
      await app.goto('/devices')
      const shown = (await line.locator('.font-mono').innerText()).trim()
      const saved = JSON.parse(readFileSync(shown, 'utf8')) as { devices: { name: string }[] }
      expect(saved.devices.map((d) => d.name)).toContain('Stored where shown')
    })
  })
})

test.describe('Devices: accessibility and layout', () => {
  test('Devices - list, editor and start screen pass axe in both themes, use the glossary terms and reflow at 320 px', async ({ app, modbusServer }) => {
    const { host, port } = split(modbusServer)
    await saveFromForm(app, 'Layout check', host, port, '1')
    await app.goto('/devices')
    await app.getByRole('main').getByRole('link', { name: 'Layout check' }).click()
    for (let i = 0; i < 3; i++) {
      await app.getByRole('button', { name: 'Add saved read' }).click()
      await app.keyboard.type(`Saved read with a rather long label number ${String(i + 1)}`)
      await app.getByRole('textbox', { name: `Quantity of saved read ${String(i + 1)}` }).fill('')
    }
    await app.getByRole('button', { name: 'Save', exact: true }).click()
    // Saving with empty quantities shows the summary; that view is checked too.
    await expect(app.locator('[data-slot="alert"]', { hasText: 'Check 3 fields' })).toBeFocused()

    async function check(view: string) {
      for (const theme of ['Light', 'Dark'] as const) {
        await setTheme(app, theme)
        expect(await seriousViolations(app), `${view} in ${theme}`).toEqual([])
      }
      expect(await app.getByRole('main').innerText()).not.toMatch(avoidedTerms)
      for (const width of [320, 640]) {
        await app.setViewportSize({ width, height: 800 })
        expect(await hasHorizontalScroll(app), `${view} at ${String(width)} px`).toBe(false)
      }
      await app.setViewportSize({ width: 1280, height: 800 })
    }

    await check('device form with errors')
    await app.goto('/devices')
    await expect(app.getByRole('main').getByRole('link', { name: 'Layout check' })).toBeVisible()
    await check('device list')
    await app.goto('/')
    await expect(app.getByRole('main').getByRole('link', { name: 'Layout check' })).toBeVisible()
    await check('start screen')
  })
})
