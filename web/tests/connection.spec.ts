import { createServer, type Server, type Socket } from 'node:net'
import { connect, expect, hasHorizontalScroll, seriousViolations, setTheme, test } from './fixtures'

function split(address: string): { host: string; port: string } {
  const i = address.lastIndexOf(':')
  return { host: address.slice(0, i), port: address.slice(i + 1) }
}

/** A port on 127.0.0.1 with nothing listening: bound once, then released. */
async function closedPort(): Promise<number> {
  const server = createServer()
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve))
  const address = server.address()
  await new Promise<void>((resolve) => {
    server.close(() => {
      resolve()
    })
  })
  if (address === null || typeof address === 'string') {
    throw new Error('no port')
  }
  return address.port
}

/** A TCP listener that accepts connections and can drop them, standing in for a device that restarts. */
async function droppingServer(): Promise<{ port: number; drop: () => void; server: Server }> {
  const sockets = new Set<Socket>()
  const server = createServer((socket) => {
    sockets.add(socket)
  })
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve))
  const address = server.address()
  if (address === null || typeof address === 'string') {
    throw new Error('no port')
  }
  return {
    port: address.port,
    server,
    drop: () => {
      for (const s of sockets) {
        s.destroy()
      }
    },
  }
}

test.describe('Connection workflow against PyModbus', () => {
  test('Connection - connect and disconnect with the keyboard only', async ({ app, modbusServer }) => {
    const { host, port } = split(modbusServer)

    await test.step('Open the form from the start screen', async () => {
      await app.getByRole('main').getByRole('link', { name: 'New connection' }).focus()
      await app.keyboard.press('Enter')
      await expect(app.getByRole('textbox', { name: /^Host/ })).toBeFocused()
    })

    await test.step('Fill in host, port and unit identifier and connect with Enter', async () => {
      await app.keyboard.type(host)
      await app.keyboard.press('Tab')
      await expect(app.getByRole('textbox', { name: /^Port/ })).toBeFocused()
      await app.keyboard.press('ControlOrMeta+a')
      await app.keyboard.type(port)
      await app.keyboard.press('Tab')
      await expect(app.getByRole('textbox', { name: /^Unit identifier/ })).toBeFocused()
      await app.keyboard.press('ControlOrMeta+a')
      await app.keyboard.type('1')
      await app.keyboard.press('Enter')
    })

    await test.step('The connection opens: connected, but no Modbus response yet', async () => {
      const heading = app.getByRole('heading', { level: 1, name: `${host}:${port}` })
      await expect(heading).toBeFocused()
      const main = app.getByRole('main')
      await expect(main.getByText('Connected, no response yet')).toBeVisible()
      await expect(main.getByText('Unit identifier 1', { exact: true })).toBeVisible()
      await expect(main.getByText('Read-only').first()).toBeVisible()
      const entry = app.getByRole('navigation', { name: 'Main' }).locator('a[aria-current=page]')
      await expect(entry).toContainText(`${host}:${port}`)
      await expect(entry).toContainText('Connected')
      await expect(app).toHaveTitle(`${host}:${port} – Modbusly`)
    })

    await test.step('Disconnect, then offer to connect again with the same settings', async () => {
      await app.getByRole('button', { name: 'Disconnect' }).focus()
      await app.keyboard.press('Enter')
      await expect(app.getByRole('heading', { level: 1, name: 'Welcome to Modbusly' })).toBeFocused()
      await expect(app.getByText(`Disconnected from ${host}:${port}, unit 1.`)).toBeVisible()
      await expect(app.getByRole('navigation', { name: 'Main' })).toContainText('None open')

      await app.getByRole('button', { name: 'Connect again…' }).click()
      await expect(app.getByRole('textbox', { name: /^Host/ })).toHaveValue(host)
      await expect(app.getByRole('textbox', { name: /^Port/ })).toHaveValue(port)
      await app.getByRole('button', { name: 'Connect' }).click()
      await expect(app.getByRole('main').getByText('Connected, no response yet')).toBeVisible()
    })
  })

  test('Connection - the connection view passes axe in both themes and reflows', async ({ app, modbusServer }) => {
    const { host, port } = split(modbusServer)
    await app.goto('/connections/new')
    await app.getByRole('textbox', { name: /^Host/ }).fill(host)
    await app.getByRole('textbox', { name: /^Port/ }).fill(port)
    await app.getByRole('button', { name: 'Connect' }).click()
    await expect(app.getByRole('main').getByText('Connected, no response yet')).toBeVisible()

    for (const theme of ['Light', 'Dark'] as const) {
      await setTheme(app, theme)
      expect(await seriousViolations(app), `${theme} theme`).toEqual([])
    }
    for (const width of [320, 640]) {
      await app.setViewportSize({ width, height: 800 })
      expect(await hasHorizontalScroll(app), `horizontal scroll at ${String(width)} px`).toBe(false)
    }
  })
})

test.describe('Connection errors', () => {
  test('Connection - a refused connection is explained and Check port focuses the port', async ({ app }) => {
    const port = await closedPort()
    await app.goto('/connections/new')
    await app.getByRole('textbox', { name: /^Host/ }).fill('127.0.0.1')
    await app.getByRole('textbox', { name: /^Port/ }).fill(String(port))

    await app.getByRole('button', { name: 'Connect' }).click()

    await expect(app.getByText(`The device at 127.0.0.1:${String(port)} refused the connection.`)).toBeVisible()
    await expect(app.getByRole('textbox', { name: /^Host/ })).toHaveValue('127.0.0.1')
    expect(await seriousViolations(app)).toEqual([])
    await app.getByRole('button', { name: 'Check port' }).click()
    await expect(app.getByRole('textbox', { name: /^Port/ })).toBeFocused()
    // The failed attempt does not stay behind as a connection.
    await expect(app.getByRole('navigation', { name: 'Main' })).toContainText('None open')
  })

  test('Connection - invalid input is reported before anything is sent', async ({ app }) => {
    const posts: string[] = []
    app.on('request', (req) => {
      if (req.method() === 'POST') {
        posts.push(req.url())
      }
    })
    await app.goto('/connections/new')
    await app.getByRole('textbox', { name: /^Host/ }).fill('192.168.0.256')
    await app.getByRole('textbox', { name: /^Unit identifier/ }).fill('300')

    await app.getByRole('button', { name: 'Connect' }).click()

    await expect(app.locator('[data-slot=alert]', { hasText: 'Check 2 fields' })).toBeFocused()
    await expect(app.getByRole('textbox', { name: /^Host/ })).toHaveAttribute('aria-invalid', 'true')
    expect(await seriousViolations(app)).toEqual([])
    expect(posts).toEqual([])
  })

  test('Connection - a dropped connection shows as lost and can be reconnected', async ({ app }) => {
    const device = await droppingServer()
    try {
      await app.goto('/connections/new')
      await app.getByRole('textbox', { name: /^Host/ }).fill('127.0.0.1')
      await app.getByRole('textbox', { name: /^Port/ }).fill(String(device.port))
      await app.getByRole('button', { name: 'Connect' }).click()
      await expect(app.getByRole('main').getByText('Connected, no response yet')).toBeVisible()

      device.drop()

      const alert = app.getByRole('main').getByRole('alert')
      await expect(alert).toContainText('Connection lost: The device closed the connection.')
      await expect(app.getByRole('navigation', { name: 'Main' })).toContainText('Lost')
      expect(await seriousViolations(app)).toEqual([])

      await app.getByRole('button', { name: 'Reconnect' }).click()
      await expect(app.getByRole('main').getByText('Connected, no response yet')).toBeVisible()
      await expect(alert).toHaveCount(0)
    } finally {
      device.drop()
      device.server.close()
    }
  })
})

test.describe('Connection settings', () => {
  test('Connection - edit the settings of an open connection: a new unit identifier keeps the connection and turns writes off', async ({ app, modbusServer }) => {
    const { host, port } = split(modbusServer)
    await connect(app, host, port, '1')
    const url = app.url()

    await test.step('Enable writes', async () => {
      await app.getByRole('button', { name: 'Enable writes…' }).click()
      await app.getByRole('alertdialog', { name: 'Enable writes?' }).getByRole('button', { name: 'Enable writes' }).click()
      await expect(app.getByRole('main').locator('header').getByText('Writes enabled', { exact: true })).toBeVisible()
    })

    await test.step('Edit settings: unit identifier 2 and a name', async () => {
      await app.getByRole('button', { name: 'Edit settings…' }).click()
      const dialog = app.getByRole('dialog', { name: 'Edit connection settings' })
      await expect(dialog.getByRole('textbox', { name: /^Host/ })).toBeFocused()
      await expect(dialog.getByText(/A new host, port or unit identifier turns them off/)).toBeVisible()
      expect(await seriousViolations(app)).toEqual([])
      await dialog.getByRole('textbox', { name: /^Name/ }).fill('PyModbus unit 2')
      await dialog.getByRole('textbox', { name: /^Unit identifier/ }).fill('2')
      await dialog.getByRole('button', { name: 'Apply' }).click()
      await expect(dialog).toHaveCount(0)
    })

    await test.step('Same connection, new settings, read-only, and the change in the history', async () => {
      await expect(app).toHaveURL(url)
      await expect(app.getByRole('heading', { level: 1, name: 'PyModbus unit 2' })).toBeVisible()
      await expect(app.getByRole('main').getByText(/, unit identifier 2$/).first()).toBeVisible()
      const header = app.getByRole('main').locator('header')
      await expect(header.getByText('Read-only', { exact: true })).toBeVisible()
      await expect(app.getByRole('button', { name: 'Enable writes…' })).toBeVisible()
      await app.getByRole('link', { name: 'Diagnostics' }).click()
      await expect(app.getByRole('main').getByText('Settings changed')).toBeVisible()
    })
  })
})
