import { avoidedTerms, expect, hasHorizontalScroll, seriousViolations, setTheme, test } from './fixtures'

test.describe('Shell - session', () => {
  test('Shell - without the launch link the page explains how to get in', async ({ page }) => {
    await page.goto('/connections/new')

    await expect(page.getByRole('heading', { level: 1, name: 'Open Modbusly with its launch link' })).toBeVisible()
    await expect(page.getByRole('navigation')).toHaveCount(0)
    await expect(page.getByRole('textbox')).toHaveCount(0)
    expect(await seriousViolations(page)).toEqual([])
  })

  test('Shell - the launch link starts a session and leaves the address bar', async ({ app }) => {
    await expect(app).toHaveURL('/')
    await expect(app.getByRole('contentinfo')).toContainText('Local only')
    await expect(app.getByRole('contentinfo')).toContainText(/Version \S+/)
  })
})

test.describe('Shell - keyboard', () => {
  test('Shell - the skip link is the first tab stop and moves to the main content', async ({ app }) => {
    await app.keyboard.press('Tab')
    const skip = app.getByRole('link', { name: 'Skip to main content' })
    await expect(skip).toBeFocused()
    await expect(skip).toBeVisible()

    await app.keyboard.press('Enter')
    await expect(app).toHaveURL('/#main')
    await expect(app.getByRole('main')).toBeFocused()
  })

  test('Shell - the theme menu works with the keyboard and its choice survives a reload (T1)', async ({ app }) => {
    const button = app.getByRole('button', { name: 'Theme: System' })
    await button.focus()
    await app.keyboard.press('Enter')
    await expect(app.getByRole('menuitemradio', { name: 'System' })).toBeFocused()
    await app.keyboard.press('ArrowDown')
    await expect(app.getByRole('menuitemradio', { name: 'Light' })).toBeFocused()
    await app.keyboard.press('ArrowDown')
    await expect(app.getByRole('menuitemradio', { name: 'Dark' })).toBeFocused()
    await app.keyboard.press('Enter')

    await expect(app.locator('html')).toHaveClass(/dark/)
    await expect(app.getByRole('button', { name: 'Theme: Dark' })).toBeFocused()

    await app.reload()
    await expect(app.locator('html')).toHaveClass(/dark/)
    await expect(app.getByRole('button', { name: 'Theme: Dark' })).toBeVisible()
  })

  test('Shell - the open theme menu says the theme is stored in this browser, passes axe and reflows at 320 px', async ({ app }) => {
    await test.step('The note is shown and describes the menu', async () => {
      await app.getByRole('button', { name: 'Theme: System' }).click()
      const menu = app.getByRole('menu')
      await expect(menu.getByText('Stored in this browser only.')).toBeVisible()
      await expect(menu).toHaveAccessibleDescription('Stored in this browser only.')
    })

    await test.step('The open menu passes axe in both themes', async () => {
      // Through the system preference: choosing a theme would close the menu.
      for (const scheme of ['light', 'dark'] as const) {
        await app.emulateMedia({ colorScheme: scheme })
        await expect(app.locator('html')).toHaveClass(scheme === 'dark' ? /\bdark\b/ : /^(?!.*\bdark\b)/)
        expect(await seriousViolations(app), `open theme menu, ${scheme} theme`).toEqual([])
      }
    })

    await test.step('The open menu fits at 320 CSS px', async () => {
      await app.setViewportSize({ width: 320, height: 800 })
      await expect(app.getByRole('menu').getByText('Stored in this browser only.')).toBeInViewport({ ratio: 1 })
      expect(await hasHorizontalScroll(app)).toBe(false)
    })
  })

  test('Shell - the theme follows the system by default (T1)', async ({ app }) => {
    await app.emulateMedia({ colorScheme: 'dark' })
    await expect(app.locator('html')).toHaveClass(/dark/)
    await app.emulateMedia({ colorScheme: 'light' })
    await expect(app.locator('html')).not.toHaveClass(/dark/)
  })
})

const views = [
  { name: 'start', path: '/', heading: 'Welcome to Modbusly' },
  { name: 'new connection', path: '/connections/new', heading: 'New connection' },
  { name: 'not found', path: '/nowhere', heading: 'Page not found' },
] as const

test.describe('Shell - accessibility of every view (A1, A5, T3)', () => {
  for (const view of views) {
    for (const theme of ['Light', 'Dark'] as const) {
      test(`Shell - ${view.name} view in ${theme.toLowerCase()} theme has no serious axe violations`, async ({ app }) => {
        await setTheme(app, theme)
        await app.goto(view.path)
        await expect(app.getByRole('heading', { level: 1, name: view.heading })).toBeVisible()

        expect(await seriousViolations(app)).toEqual([])
      })
    }

    test(`Shell - ${view.name} view reflows at 320 px and 200 % zoom`, async ({ app }) => {
      await app.goto(view.path)
      await expect(app.getByRole('heading', { level: 1, name: view.heading })).toBeVisible()
      // 320 CSS px (WCAG 1.4.10), and 1280 px at 200 % zoom = 640 CSS px.
      for (const width of [320, 640]) {
        await app.setViewportSize({ width, height: 800 })
        expect(await hasHorizontalScroll(app), `horizontal scroll at ${String(width)} px`).toBe(false)
      }
      await expect(app.getByRole('button', { name: 'Menu' })).toBeVisible()
    })

    test(`Shell - ${view.name} view uses none of the avoided terms`, async ({ app }) => {
      await app.goto(view.path)
      await expect(app.getByRole('heading', { level: 1, name: view.heading })).toBeVisible()
      expect(await app.locator('body').innerText()).not.toMatch(avoidedTerms)
    })
  }

  test('Shell - the menu opens the navigation on a narrow screen', async ({ app }) => {
    await app.setViewportSize({ width: 320, height: 800 })
    await expect(app.getByRole('navigation', { name: 'Main' })).toBeHidden()

    await app.getByRole('button', { name: 'Menu' }).click()
    await app.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'New connection' }).click()

    await expect(app.getByRole('heading', { level: 1, name: 'New connection' })).toBeVisible()
    await expect(app.getByRole('navigation', { name: 'Main' })).toBeHidden()
    expect(await hasHorizontalScroll(app)).toBe(false)
  })
})

test.describe('Shell - motion', () => {
  // A pressed button moves down 1 px, except with reduced motion
  // (docs/ux/design-system.md, Motion).
  for (const reducedMotion of ['no-preference', 'reduce'] as const) {
    test(`Shell - a pressed button ${reducedMotion === 'reduce' ? 'stays in place with' : 'moves down without'} reduced motion`, async ({ app }) => {
      await app.emulateMedia({ reducedMotion })
      const button = app.getByRole('main').getByRole('link', { name: 'New connection' })
      const box = await button.boundingBox()
      expect(box).not.toBeNull()
      if (!box) return
      await app.mouse.move(box.x + box.width / 2, box.y + box.height / 2)
      await app.mouse.down()
      // The translate transitions, so wait for its end while the button is held.
      await expect
        .poll(() => button.evaluate((el) => getComputedStyle(el).translate))
        .toBe(reducedMotion === 'reduce' ? 'none' : '0px 1px')
      await app.mouse.up()
    })
  }
})
