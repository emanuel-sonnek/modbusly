import { randomBytes } from 'node:crypto'
import { mkdtempSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { defineConfig, devices } from '@playwright/test'

// End-to-end tests against the real binary (docs/testing.md). Run them with
// scripts/e2e.sh, which builds nothing itself: it needs bin/modbusly built
// with the embedded web interface, starts the PyModbus test server and runs
// Playwright in its pinned container.

const port = Number(process.env.MODBUSLY_E2E_PORT ?? '17602')
const binary = process.env.MODBUSLY_BIN ?? '../bin/modbusly'
// A fresh launch token per run. Set before the workers start, so that they
// inherit it from the environment instead of generating their own.
process.env.MODBUSLY_E2E_TOKEN ??= randomBytes(32).toString('base64url')
// A fresh configuration directory per run, so that devices saved by
// the tests never touch the user's own device file.
process.env.MODBUSLY_E2E_CONFIG_DIR ??= mkdtempSync(join(tmpdir(), 'modbusly-e2e-'))
const configDir = process.env.MODBUSLY_E2E_CONFIG_DIR

export default defineConfig({
  testDir: './tests',
  outputDir: './test-results',
  // One backend for all tests; each test has its own browser context and
  // therefore its own session, and the backend allows 8 sessions at once.
  workers: 1,
  fullyParallel: false,
  forbidOnly: process.env.CI !== undefined,
  retries: 0,
  reporter: [['list']],
  use: {
    baseURL: `http://127.0.0.1:${String(port)}`,
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
  },
  projects: [
    { name: 'chromium', use: { ...devices['Desktop Chrome'] } },
    { name: 'firefox', use: { ...devices['Desktop Firefox'] } },
  ],
  webServer: {
    command: `${binary} --listen 127.0.0.1:${String(port)} --no-browser --config-dir ${configDir}`,
    url: `http://127.0.0.1:${String(port)}/`,
    env: { MODBUSLY_TOKEN: process.env.MODBUSLY_E2E_TOKEN },
    reuseExistingServer: false,
    stdout: 'ignore',
    stderr: 'pipe',
    timeout: 10_000,
  },
})
