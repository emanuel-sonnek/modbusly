import { screen, waitFor, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import type { Connection } from '@/api/connections'
import {
  connection,
  installFakeBackend,
  json,
  problem,
  readResponse,
  registerAt,
  writeException,
  writeResponse,
  writeTimeout,
  type FakeBackend,
  type WriteBody,
} from '@/test/fake-backend'
import { avoidedTerms, renderApp } from '@/test/render-app'

type User = ReturnType<typeof renderApp>['user']

function panel() {
  return within(screen.getByRole('region', { name: 'Write values' }))
}

function startField() {
  return panel().getByRole('textbox', { name: 'Start' })
}

function valuesField() {
  return panel().getByRole('textbox', { name: 'Values' })
}

function review() {
  return within(screen.getByRole('alertdialog', { name: 'Review write' }))
}

function writes(backend: FakeBackend): WriteBody[] {
  return backend
    .actions()
    .filter((r) => r.method === 'POST' && r.path.endsWith('/write'))
    .map((r) => r.body as WriteBody)
}

async function openConnection(overrides: Partial<Connection> = {}) {
  const backend = installFakeBackend()
  const c = connection({ writeMode: 'enabled', ...overrides })
  backend.connections.push(c)
  const app = renderApp(`/connections/${c.id}`)
  await screen.findByRole('region', { name: 'Write values' })
  return { backend, c, ...app }
}

/** Fills the form and opens the review. */
async function reviewWrite(user: User, start: string, values: string) {
  await user.clear(startField())
  await user.type(startField(), start)
  await user.clear(valuesField())
  await user.type(valuesField(), values)
  await user.click(panel().getByRole('button', { name: 'Review write…' }))
  return review()
}

/** The rows of the review's table of changes, header row first. */
function changeRows(): string[][] {
  return within(review().getByRole('table'))
    .getAllByRole('row')
    .map((row) => Array.from(row.querySelectorAll('th, td'), (cell) => cell.textContent))
}

describe('Write mode', () => {
  it('starts read-only: no write form, and the header offers Enable writes…', async () => {
    const backend = installFakeBackend()
    const c = connection()
    backend.connections.push(c)
    renderApp(`/connections/${c.id}`)

    await screen.findByRole('region', { name: 'Write values' })
    expect(panel().getByText(/Writes are off for this connection/)).toBeInTheDocument()
    expect(panel().queryByRole('textbox')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Enable writes…' })).toBeInTheDocument()
  })

  it('asks for confirmation with focus on Cancel; Cancel and Escape change nothing', async () => {
    const { backend, user } = await openConnection({ writeMode: 'readOnly' })
    const enable = screen.getByRole('button', { name: 'Enable writes…' })

    await user.click(enable)
    const dialog = screen.getByRole('alertdialog', { name: 'Enable writes?' })
    expect(within(dialog).getByRole('button', { name: 'Cancel' })).toHaveFocus()
    expect(dialog).toHaveAccessibleDescription(/Writes change the device’s behaviour\..*Enabling them sends nothing/)

    await user.keyboard('{Enter}')
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    expect(enable).toHaveFocus()

    await user.click(enable)
    await user.keyboard('{Escape}')
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    expect(backend.actions()).toEqual([])
  })

  it('enables writes on confirmation, shows the warning badge and the form, and turns them off again', async () => {
    const { backend, c, user } = await openConnection({ writeMode: 'readOnly' })

    await user.click(screen.getByRole('button', { name: 'Enable writes…' }))
    await user.click(screen.getByRole('button', { name: 'Enable writes' }))

    expect(await screen.findByText('Writes enabled for 192.0.2.10:502.')).toHaveAttribute('role', 'status')
    expect(within(screen.getByRole('main')).getAllByText('Writes enabled').length).toBeGreaterThan(0)
    expect(await panel().findByRole('textbox', { name: 'Values' })).toBeInTheDocument()
    const toggle = screen.getByRole('button', { name: 'Turn off writes' })
    expect(toggle).toHaveFocus()

    await user.click(toggle)
    await waitFor(() => {
      expect(panel().queryByRole('textbox', { name: 'Values' })).not.toBeInTheDocument()
    })
    expect(backend.actions()).toEqual([
      expect.objectContaining({ method: 'PATCH', path: `/connections/${c.id}`, body: { writeMode: 'enabled' } }),
      expect.objectContaining({ method: 'PATCH', path: `/connections/${c.id}`, body: { writeMode: 'readOnly' } }),
    ])
    expect(writes(backend)).toEqual([])
  })
})

describe('Writing: review', () => {
  it('names the connection by its name, if it has one', async () => {
    const { user } = await openConnection({ unitId: 1, name: 'Boiler room meter' })
    const dialog = await reviewWrite(user, '10', '1000')
    expect(dialog.getByText('Boiler room meter,')).toBeInTheDocument()
    expect(dialog.getByText('192.0.2.10:502')).toBeInTheDocument()
  })

  it('shows connection, unit identifier, target, function code, current and new value, with focus on Cancel (S2, S3)', async () => {
    const { backend, user } = await openConnection({ unitId: 1 })

    const dialog = await reviewWrite(user, '10', '1000')

    expect(dialog.getByRole('button', { name: 'Cancel' })).toHaveFocus()
    expect(dialog.getByText('192.0.2.10:502')).toBeInTheDocument()
    expect(dialog.getByText(/, unit identifier 1/)).toBeInTheDocument()
    expect(dialog.getByText('Holding register at address 10 (#11)')).toBeInTheDocument()
    expect(dialog.getByText('FC 06 Write Single Register')).toBeInTheDocument()
    expect(dialog.getByText('Not read. Read these holding registers first to compare.')).toBeInTheDocument()
    expect(changeRows()).toEqual([
      ['Address', 'Number', 'Current', 'New'],
      ['10', '#11', 'not read', '1000 (0x03E8)'],
    ])
    expect(screen.getByRole('alertdialog', { name: 'Review write' })).toHaveAccessibleDescription('This changes the device’s behaviour.')
    expect(writes(backend)).toEqual([])
  })

  it('compares with the values of the latest read and gives their age', async () => {
    const { user } = await openConnection()
    const read = within(screen.getByRole('region', { name: 'Read values' }))
    await user.click(read.getByRole('button', { name: 'Read' }))
    await read.findByText('Read 10 holding registers.')

    await reviewWrite(user, '2', `${String(registerAt(2))} 7`)

    // The fixture's response time is fixed, so its age depends on the clock.
    expect(review().getByText(/^From the read at .* \((just now|\d+ (s|min|h) ago)\)\./)).toBeInTheDocument()
    expect(review().getByText(/1 of the 2 values read will change\./)).toBeInTheDocument()
    expect(changeRows().slice(1)).toEqual([
      ['2', '#3', `${String(registerAt(2))} (0x${registerAt(2).toString(16).toUpperCase().padStart(4, '0')})`, `${String(registerAt(2))} (0x${registerAt(2).toString(16).toUpperCase().padStart(4, '0')}) (no change)`],
      ['3', '#4', `${String(registerAt(3))} (0x${registerAt(3).toString(16).toUpperCase().padStart(4, '0')})`, '7 (0x0007)'],
    ])
    expect(review().getByText('This write changes 2 holding registers at once.')).toBeInTheDocument()
  })

  it('warns that unit identifier 0 is a broadcast', async () => {
    const { user } = await openConnection({ unitId: 0 })
    await reviewWrite(user, '0', '1')
    expect(review().getByText(/Unit identifier 0 is a broadcast/)).toBeInTheDocument()
  })

  it('shows coils as ON and OFF with their bit, and sends them with Write Multiple Coils', async () => {
    const { backend, user } = await openConnection()
    await user.click(panel().getByRole('radio', { name: 'Coils' }))

    await reviewWrite(user, '#1', 'on 0 1')
    expect(review().getByText('FC 0F Write Multiple Coils')).toBeInTheDocument()
    expect(changeRows().slice(1).map((r) => r[3])).toEqual(['ON (1)', 'OFF (0)', 'ON (1)'])

    await user.click(review().getByRole('button', { name: 'Write' }))
    await screen.findByText('Confirmed: the device acknowledged the write.')
    expect(writes(backend)).toEqual([{ requestId: expect.stringMatching(/^[0-9a-f]{32}$/) as string, functionCode: 15, address: 0, coils: [true, false, true] }])
  })
})

describe('Writing: nothing is sent without an explicit Write', () => {
  it('Cancel, Escape and Enter right after opening close the review and send nothing (S3)', async () => {
    const { backend, user } = await openConnection()
    const reviewButton = () => panel().getByRole('button', { name: 'Review write…' })

    await reviewWrite(user, '0', '5')
    await user.click(review().getByRole('button', { name: 'Cancel' }))
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    expect(reviewButton()).toHaveFocus()
    expect(await panel().findByText('Write cancelled. Nothing was sent.')).toHaveAttribute('role', 'status')

    await user.click(reviewButton())
    await user.keyboard('{Escape}')
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()

    await user.click(reviewButton())
    await user.keyboard('{Enter}')
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()

    expect(writes(backend)).toEqual([])
    expect(valuesField()).toHaveValue('5')
  })

  it.each([
    ['0', '', 'values', 'Enter the value to write: 0 to 65535, or hexadecimal such as 0x00FF.'],
    ['0', '1 70000', 'values', 'Value 2, "70000", is not a register value: enter 0 to 65535, or hexadecimal from 0x0000 to 0xFFFF.'],
    ['65535', '1 2', 'values', 'From address 65535, at most 1 holding register fits: the last address is 65535.'],
    ['x', '1', 'start', 'Enter an address from 0 to 65535, a number from #1 to #65536, or a legacy reference such as 40001 or 400001.'],
    ['30001', '1', 'start', '30001 is a legacy reference to input registers, which cannot be written. Only coils and holding registers can be written.'],
  ])('start "%s", values "%s": shows the error on the %s field, focuses it, opens no review and sends nothing', async (start, values, field, error) => {
    const { backend, user } = await openConnection()

    await user.clear(startField())
    await user.type(startField(), start)
    if (values !== '') {
      await user.type(valuesField(), values)
    }
    await user.click(panel().getByRole('button', { name: 'Review write…' }))

    const input = field === 'start' ? startField() : valuesField()
    expect(input).toHaveFocus()
    expect(input).toHaveAccessibleDescription(expect.stringContaining(error) as string)
    expect(input).toBeInvalid()
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    expect(writes(backend)).toEqual([])
  })

  it('keeps the input after a validation error, so that one correction is enough', async () => {
    const { backend, user } = await openConnection()

    await user.clear(startField())
    await user.type(startField(), '65535')
    await user.type(valuesField(), '1 2 3')
    await user.click(panel().getByRole('button', { name: 'Review write…' }))
    expect(valuesField()).toHaveValue('1 2 3')

    await user.clear(startField())
    await user.type(startField(), '100{Enter}')
    expect(review().getByText('Holding registers at addresses 100–102 (#101–#103)')).toBeInTheDocument()
    expect(writes(backend)).toEqual([])
  })

  it('cannot open a review without an open connection', async () => {
    await openConnection({ state: 'lost', lastError: 'connection reset by peer' })
    expect(panel().getByRole('button', { name: 'Review write…' })).toBeDisabled()
    expect(panel().getByRole('button', { name: 'Review write…' })).toHaveAccessibleDescription(
      'Writing needs an open connection. Use Reconnect at the top of the page.',
    )
  })
})

describe('Writing: exactly one request per write action (S5)', () => {
  it('sends one write for a double click on Write, and confirms only after the acknowledgement', async () => {
    const { backend, user } = await openConnection()

    await reviewWrite(user, '10', '1000')
    await user.dblClick(review().getByRole('button', { name: 'Write' }))

    expect(await screen.findByText('Confirmed: the device acknowledged the write.')).toBeInTheDocument()
    expect(writes(backend)).toHaveLength(1)
    expect(writes(backend)[0]).toEqual({ requestId: expect.any(String) as string, functionCode: 6, address: 10, registers: [1000] })
  })

  it('keeps the review open and ignores Write, Enter, Cancel and Escape while the write is sent', async () => {
    const { backend, user } = await openConnection()
    let answer: () => void = () => undefined
    backend.write = (req) =>
      new Promise((resolve) => {
        answer = () => {
          resolve(writeResponse(req))
        }
      })

    await reviewWrite(user, '10', '1000')
    const write = review().getByRole('button', { name: 'Write' })
    await user.click(write)

    expect(await review().findByText(/Writing… Waiting up to 2 s for the device\. The write cannot be cancelled now\./)).toHaveAttribute('role', 'status')
    expect(review().getByRole('button', { name: 'Writing…' })).toHaveAttribute('aria-disabled', 'true')
    expect(screen.queryByText(/Confirmed/)).not.toBeInTheDocument()

    await user.click(review().getByRole('button', { name: 'Writing…' }))
    await user.keyboard('{Enter}{Enter}{Escape}')
    await user.click(review().getByRole('button', { name: 'Cancel' }))
    expect(screen.getByRole('alertdialog', { name: 'Review write' })).toBeInTheDocument()

    answer()
    expect(await screen.findByText('Confirmed: the device acknowledged the write.')).toBeInTheDocument()
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    expect(writes(backend)).toHaveLength(1)
    expect(panel().getByRole('button', { name: 'Review write…' })).toHaveFocus()
  })

  it('uses a new request identifier for each review', async () => {
    const { backend, user } = await openConnection()
    await reviewWrite(user, '0', '1')
    await user.click(review().getByRole('button', { name: 'Write' }))
    await screen.findByText('Confirmed: the device acknowledged the write.')
    await user.click(panel().getByRole('button', { name: 'Review write…' }))
    await user.click(review().getByRole('button', { name: 'Write' }))
    await waitFor(() => {
      expect(writes(backend)).toHaveLength(2)
    })
    expect(writes(backend)[0]?.requestId).not.toBe(writes(backend)[1]?.requestId)
  })
})

describe('Writing: outcomes', () => {
  it('confirmed: says so politely, names target and values, and marks overlapping read values stale', async () => {
    const { user } = await openConnection()
    const read = within(screen.getByRole('region', { name: 'Read values' }))
    await user.click(read.getByRole('button', { name: 'Read' }))
    await read.findByText('Read 10 holding registers.')

    await reviewWrite(user, '3', '42')
    await user.click(review().getByRole('button', { name: 'Write' }))

    expect(await panel().findByText('Write confirmed: holding register at address 3 (#4) set to 42.')).toHaveAttribute('role', 'status')
    expect(panel().getByText('Confirmed: the device acknowledged the write.')).toBeInTheDocument()
    expect(panel().queryByRole('alert')).not.toBeInTheDocument()
    expect(read.getByText(/Stale: a write to these addresses followed this read\./)).toBeInTheDocument()
  })

  it('rejected: says nothing was changed, names the exception, and Edit and try again keeps the input', async () => {
    const { backend, user } = await openConnection()
    backend.write = (req) => writeException(req, 2, 'Illegal Data Address')

    await reviewWrite(user, '5000', '1')
    await user.click(review().getByRole('button', { name: 'Write' }))

    expect(await panel().findByText('Rejected: the device refused the write. Nothing was changed.')).toBeInTheDocument()
    expect(panel().getByText('Exception 02: Illegal Data Address')).toBeInTheDocument()
    expect(panel().getByText('Write rejected with Exception 02: Illegal Data Address. Nothing was changed.')).toHaveAttribute('role', 'status')
    await user.click(panel().getByRole('button', { name: 'Edit and try again' }))
    expect(startField()).toHaveFocus()
    expect(startField()).toHaveValue('5000')
    expect(valuesField()).toHaveValue('1')
  })

  it('accepted (exception 05): says the device has not finished, and offers reading later', async () => {
    const { backend, user } = await openConnection()
    backend.write = (req) => writeException(req, 5, 'Acknowledge')

    await reviewWrite(user, '0', '1')
    await user.click(review().getByRole('button', { name: 'Write' }))

    expect(await panel().findByText('Accepted: the device accepted the write but has not finished processing it.')).toBeInTheDocument()
    expect(panel().getByRole('button', { name: 'Read current value' })).toBeInTheDocument()
    expect(panel().queryByRole('button', { name: 'Write again…' })).not.toBeInTheDocument()
  })

  it('unknown after a timeout: an assertive alert, read-back resolves what the device holds, write again warns (S4, A3)', async () => {
    const { backend, user } = await openConnection()
    backend.write = (req) => writeTimeout(req)
    backend.read = (req) => ({ ...readResponse(req), registers: [1000] })

    await reviewWrite(user, '10', '1000')
    await user.click(review().getByRole('button', { name: 'Write' }))

    const alert = await panel().findByRole('alert')
    expect(alert).toHaveAccessibleName('Outcome unknown: the device may or may not have applied this write.')
    expect(within(alert).getByText(/No response within 2 s\./)).toBeInTheDocument()
    expect(within(alert).queryByText(/Confirmed|Rejected/)).not.toBeInTheDocument()

    await user.click(within(alert).getByRole('button', { name: 'Read current value' }))
    expect(await within(alert).findByText(/^Read back at .*: the device holds the written value\.$/)).toBeInTheDocument()
    const readBack = backend.actions().filter((r) => r.path.endsWith('/read'))
    expect(readBack.map((r) => r.body)).toEqual([{ functionCode: 3, address: 10, quantity: 1 }])

    await user.click(within(alert).getByRole('button', { name: 'Write again…' }))
    expect(review().getByText('Writing again may apply the change twice: the outcome of the earlier write is unknown.')).toBeInTheDocument()
    await user.click(review().getByRole('button', { name: 'Cancel' }))
    expect(writes(backend)).toHaveLength(1)

    await user.click(within(panel().getByRole('alert')).getByRole('button', { name: 'Dismiss' }))
    expect(panel().queryByRole('alert')).not.toBeInTheDocument()
    expect(panel().getByRole('button', { name: 'Review write…' })).toHaveFocus()
  })

  it('a read-back that differs from what was written lists the differences', async () => {
    const { backend, user } = await openConnection()
    backend.write = (req) => writeTimeout(req)
    backend.read = (req) => ({ ...readResponse(req), registers: [1000, 4] })

    await reviewWrite(user, '10', '1000 2000')
    await user.click(review().getByRole('button', { name: 'Write' }))
    await user.click(await panel().findByRole('button', { name: 'Read current values' }))

    const alert = panel().getByRole('alert')
    expect(await within(alert).findByText(/^Read back at .*: 1 of 2 values differs from what was written\.$/)).toBeInTheDocument()
    expect(panel().getByText('address 11 (#12): 4 (0x0004), written 2000 (0x07D0)')).toBeInTheDocument()
  })

  it.each([
    ['Modbusly does not answer', 'unreachable', /Modbusly did not answer, so whether it sent the write is unknown\./],
    ['the answer cannot be interpreted', 'garbled', /cannot interpret, so it is no acknowledgement/],
    ['Modbusly reports an internal error', 'internal', /internal error/],
  ])('unknown when %s: never reported as success', async (_, kind, cause) => {
    const { backend, c, user } = await openConnection()
    backend.override(`POST /connections/${c.id}/write`, (req) => {
      if (kind === 'unreachable') {
        throw new TypeError('Failed to fetch')
      }
      if (kind === 'internal') {
        return json(500, { code: 'internal_error', detail: 'an internal error occurred' })
      }
      // A "confirmed" answer for other values than sent is no acknowledgement.
      return json(200, writeResponse({ ...(req.body as WriteBody), registers: [1] }))
    })

    await reviewWrite(user, '10', '1000')
    await user.click(review().getByRole('button', { name: 'Write' }))

    const alert = await panel().findByRole('alert')
    expect(alert).toHaveAccessibleName('Outcome unknown: the device may or may not have applied this write.')
    expect(within(alert).getByText(cause)).toBeInTheDocument()
    expect(screen.queryByText(/Confirmed/)).not.toBeInTheDocument()
  })

  it('not sent when writes were turned off elsewhere: says the device was not changed', async () => {
    const { backend, c, user } = await openConnection()
    await reviewWrite(user, '0', '1')
    backend.connections[0] = { ...c, writeMode: 'readOnly' }

    await user.click(review().getByRole('button', { name: 'Write' }))

    expect(await panel().findByText('Nothing was sent: the device was not changed.')).toBeInTheDocument()
    expect(panel().getByText('Reason:').parentElement).toHaveTextContent(
      'Reason: Writes are off for this connection. They may have been turned off in another tab.',
    )
    expect(panel().queryByRole('alert')).not.toBeInTheDocument()
  })

  it('not sent when Modbusly refuses a value: the reason shows on its field, and the input stays', async () => {
    const { backend, c, user } = await openConnection()
    backend.override(`POST /connections/${c.id}/write`, () => problem(400, 'invalid_field', 'a list of integers from 0 to 65535', 'registers'))

    await reviewWrite(user, '10', '1000')
    await user.click(review().getByRole('button', { name: 'Write' }))

    expect(await panel().findByText('Nothing was sent: the device was not changed.')).toBeInTheDocument()
    expect(valuesField()).toHaveAccessibleDescription(expect.stringContaining('Modbusly refused this value: a list of integers from 0 to 65535') as string)
    expect(valuesField()).toHaveValue('1000')
  })

  it('offers Write Multiple after exception 01 for a single value, through a new review', async () => {
    const { backend, user } = await openConnection()
    backend.write = (req) => (req.functionCode === 6 ? writeException(req, 1, 'Illegal Function') : writeResponse(req))

    await reviewWrite(user, '10', '1000')
    await user.click(review().getByRole('button', { name: 'Write' }))
    await user.click(await panel().findByRole('button', { name: 'Use Write Multiple…' }))

    expect(review().getByText('FC 10 Write Multiple Registers')).toBeInTheDocument()
    expect(review().getByRole('button', { name: 'Cancel' })).toHaveFocus()
    await user.click(review().getByRole('button', { name: 'Write' }))
    await screen.findByText('Confirmed: the device acknowledged the write.')
    expect(writes(backend).map((w) => w.functionCode)).toEqual([6, 16])
    expect(panel().getByRole('checkbox', { name: 'Use Write Multiple Registers for a single value' })).toBeChecked()
  })

  it('uses none of the avoided terms of the glossary (T3)', async () => {
    const { backend, user } = await openConnection()
    backend.write = (req) => writeTimeout(req)
    await reviewWrite(user, '0', '1 2')
    expect(screen.getByRole('alertdialog').textContent).not.toMatch(avoidedTerms)
    await user.click(review().getByRole('button', { name: 'Write' }))
    await panel().findByRole('alert')
    expect(document.body.textContent).not.toMatch(avoidedTerms)
  })
})
