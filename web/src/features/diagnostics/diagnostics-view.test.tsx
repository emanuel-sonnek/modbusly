import { screen, waitFor, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import {
  connection,
  deviceIdentificationResponse,
  historyEntry,
  installFakeBackend,
  json,
  problem,
  transaction,
  type FakeBackend,
} from '@/test/fake-backend'
import { avoidedTerms, renderApp } from '@/test/render-app'

function main() {
  return within(screen.getByRole('main'))
}

const exception02 = {
  code: 'exception',
  message: 'modbus transaction 0x0007 (sent): modbus exception 0x02 (Illegal Data Address) for function code 0x03',
  sent: true,
  exceptionCode: 2,
  exceptionName: 'Illegal Data Address',
}

/** A traced read with exception 02, its frames annotated as the backend does. */
function tracedException() {
  const e = historyEntry({ id: 5, error: exception02, traced: true })
  const tx = e.transactions[0]
  return {
    ...e,
    transactions: [
      {
        ...tx,
        request: '000700000006ff0300630002',
        response: '000700000003ff8302',
        requestFields: [
          { offset: 0, length: 2, name: 'Transaction identifier', value: '0x0007', spec: 'TCP §3.1.3', problem: null },
          { offset: 2, length: 2, name: 'Protocol identifier', value: '0 (Modbus)', spec: 'TCP §3.1.3', problem: null },
          { offset: 4, length: 2, name: 'Length', value: '6 bytes follow (unit identifier and PDU)', spec: 'TCP §3.1.3', problem: null },
          { offset: 6, length: 1, name: 'Unit identifier', value: '255 (0xFF)', spec: 'TCP §3.1.3', problem: null },
          { offset: 7, length: 1, name: 'Function code', value: '0x03: Read Holding Registers', spec: 'APP §6.3', problem: null },
          { offset: 8, length: 2, name: 'Starting address', value: '99 (0x0063)', spec: 'APP §6.3', problem: null },
          { offset: 10, length: 2, name: 'Quantity of registers', value: '2', spec: 'APP §6.3', problem: null },
        ],
        responseFields: [
          { offset: 0, length: 2, name: 'Transaction identifier', value: '0x0007', spec: 'TCP §3.1.3', problem: null },
          { offset: 2, length: 2, name: 'Protocol identifier', value: '0 (Modbus)', spec: 'TCP §3.1.3', problem: null },
          { offset: 4, length: 2, name: 'Length', value: '3 bytes follow (unit identifier and PDU)', spec: 'TCP §3.1.3', problem: null },
          { offset: 6, length: 1, name: 'Unit identifier', value: '1 (0x01)', spec: 'TCP §3.1.3', problem: 'differs from the request’s 255 (0xFF)' },
          { offset: 7, length: 1, name: 'Function code', value: '0x83: exception response to 0x03: Read Holding Registers', spec: 'APP §7', problem: null },
          { offset: 8, length: 1, name: 'Exception code', value: '0x02: Illegal Data Address', spec: 'APP §7', problem: null },
        ],
      },
    ],
  }
}

function setup(path: (id: string) => string, configure: (b: FakeBackend) => void = () => undefined) {
  const backend = installFakeBackend()
  const c = connection()
  backend.connections.push(c)
  configure(backend)
  const rendered = renderApp(path(c.id))
  return { backend, c, ...rendered }
}

describe('Diagnostics view', () => {
  it('is a separate view of the connection, reached from its navigation', async () => {
    const { user, c } = setup((id) => `/connections/${id}`)
    const nav = await main().findByRole('navigation', { name: 'Connection views' })
    expect(within(nav).getByRole('link', { name: 'Data' })).toHaveAttribute('aria-current', 'page')
    expect(main().queryByRole('heading', { name: 'Diagnostics' })).not.toBeInTheDocument()

    await user.click(within(nav).getByRole('link', { name: 'Diagnostics' }))

    expect(window.location.pathname).toBe(`/connections/${c.id}/diagnostics`)
    expect(await main().findByRole('heading', { level: 2, name: 'Diagnostics' })).toHaveFocus()
    expect(within(nav).getByRole('link', { name: 'Diagnostics' })).toHaveAttribute('aria-current', 'page')
    expect(main().queryByRole('region', { name: 'Read values' })).not.toBeInTheDocument()
    expect(document.title).toBe('Diagnostics – 192.0.2.10:502 – Modbusly')
  })

  it('keeps the connection marked as the current page in the sidebar', async () => {
    const { c } = setup((id) => `/connections/${id}/diagnostics`)
    const sidebar = screen.getByRole('navigation', { name: 'Main' })
    const current = await within(sidebar).findByRole('link', { current: 'page' })
    expect(current).toHaveAttribute('href', `/connections/${c.id}`)
  })

  it('keeps the values of the Data view while diagnostics are shown', async () => {
    const { user, c } = setup((id) => `/connections/${id}`)
    await user.click(await main().findByRole('button', { name: 'Read' }))
    expect(await main().findByRole('region', { name: 'Values' })).toBeInTheDocument()

    await user.click(main().getByRole('link', { name: 'Diagnostics' }))
    await main().findByRole('heading', { name: 'Diagnostics' })
    await user.click(main().getByRole('link', { name: 'Data' }))

    expect(window.location.pathname).toBe(`/connections/${c.id}`)
    expect(main().getByRole('region', { name: 'Values' })).toBeInTheDocument()
  })

  it('lists the history newest first with operation, target, result and timing', async () => {
    setup(
      (id) => `/connections/${id}/diagnostics`,
      (b) => {
        b.history = [
          historyEntry({ id: 1, kind: 'connect', functionCode: null, functionName: null, address: null, quantity: null, transactions: [] }),
          historyEntry({ id: 2 }),
          historyEntry({ id: 3, error: exception02 }),
        ]
      },
    )
    const table = await main().findByRole('table', { name: /Operations on this connection/ })
    const rows = within(table).getAllByRole('row').slice(1)
    expect(rows.map((r) => within(r).getByRole('rowheader').textContent)).toEqual(['#3', '#2', '#1'])
    expect(rows[0]).toHaveTextContent('FC 03 Read Holding Registers')
    expect(rows[0]).toHaveTextContent('address 0, quantity 1')
    expect(rows[0]).toHaveTextContent('Exception 02: Illegal Data Address')
    expect(rows[0]).toHaveTextContent('4.2 ms')
    expect(rows[2]).toHaveTextContent('Connect')
    expect(rows[2]).toHaveTextContent('Connected')
    expect(main().getByRole('region', { name: 'History entries' })).toHaveAttribute('tabindex', '0')
  })

  it('switches protocol tracing without sending anything to the device', async () => {
    const { user, backend, c } = setup((id) => `/connections/${id}/diagnostics`)
    const box = await main().findByRole('checkbox', { name: 'Record frames (protocol tracing)' })
    expect(box).not.toBeChecked()
    expect(box).toHaveAccessibleDescription(/Off by default/)

    await user.click(box)

    // Checked at once, also while the change is still on its way.
    expect(box).toBeChecked()
    await waitFor(() => {
      expect(box).toBeEnabled()
    })
    expect(box).toBeChecked()
    expect(backend.actions()).toContainEqual({ method: 'PATCH', path: `/connections/${c.id}`, body: { trace: true }, contentType: 'application/json' })
    expect(backend.actions().filter((r) => r.method === 'POST')).toEqual([])
    expect(main().getAllByRole('status').some((s) => s.textContent === 'Recording frames.')).toBe(true)
  })

  it('shows the state that still holds when switching tracing fails', async () => {
    const { user } = setup(
      (id) => `/connections/${id}/diagnostics`,
      (b) => {
        b.override(`PATCH /connections/${b.connections[0]?.id ?? ''}`, () => problem(503, 'shutting_down', 'Modbusly is shutting down'))
      },
    )
    const box = await main().findByRole('checkbox', { name: 'Record frames (protocol tracing)' })
    await user.click(box)

    expect(await main().findByRole('alert')).toHaveTextContent('Switching protocol tracing failed.Modbusly is shutting down')
    expect(box).not.toBeChecked()
  })

  it('shows an entry field by field, with the error precisely and in plain language', async () => {
    const { user, c } = setup(
      (id) => `/connections/${id}/diagnostics`,
      (b) => {
        b.history = [tracedException()]
      },
    )
    await user.click(await main().findByRole('link', { name: 'Inspect: entry #5' }))

    expect(window.location.pathname).toBe(`/connections/${c.id}/diagnostics/5`)
    const inspector = within(await main().findByRole('region', { name: 'Frame inspector: entry #5' }))
    expect(inspector.getByRole('heading', { name: 'Frame inspector: entry #5' })).toHaveFocus()
    expect(await inspector.findByText('The device has no data at this address range.')).toBeInTheDocument()
    expect(inspector.getByText('0x02 Illegal Data Address (APP §7)')).toBeInTheDocument()
    expect(inspector.getByText(exception02.message)).toBeInTheDocument()

    const request = within(inspector.getByRole('table', { name: /Request ADU field by field/ }))
    const start = request.getByRole('rowheader', { name: 'Starting address' }).closest('tr')
    expect(start).toHaveTextContent('00 63')
    expect(start).toHaveTextContent('99 (0x0063)')
    expect(start).toHaveTextContent('APP §6.3')
    expect(inspector.getByText('00 07 00 00 00 06 ff 03 00 63 00 02')).toBeInTheDocument()

    const response = within(inspector.getByRole('table', { name: /Response ADU field by field/ }))
    expect(response.getByRole('rowheader', { name: 'Unit identifier' }).closest('tr')).toHaveTextContent(
      'Problem: differs from the request’s 255 (0xFF)',
    )
    expect(response.getByRole('rowheader', { name: 'Exception code' }).closest('tr')).toHaveTextContent('0x02: Illegal Data Address')
    expect(main().getByRole('link', { name: 'Shown below: entry #5' })).toHaveAttribute('aria-current', 'true')
  })

  it('says that frames were not recorded while tracing was off', async () => {
    setup(
      (id) => `/connections/${id}/diagnostics/2`,
      (b) => {
        b.history = [historyEntry({ id: 2 })]
      },
    )
    expect(await main().findByText('Frames were not recorded')).toBeInTheDocument()
    expect(main().queryByRole('table', { name: /Request ADU/ })).not.toBeInTheDocument()
    expect(main().getByText('Round trip', { selector: 'dt' }).nextElementSibling).toHaveTextContent('4.2 ms')
  })

  it('explains an entry that is no longer in the history', async () => {
    setup((id) => `/connections/${id}/diagnostics/9`)
    expect(await main().findByText('Entry #9 is no longer in the history.')).toBeInTheDocument()
  })

  it('clears the history and leaves the inspector', async () => {
    const { user, backend, c } = setup(
      (id) => `/connections/${id}/diagnostics/2`,
      (b) => {
        b.history = [historyEntry({ id: 2 })]
      },
    )
    await main().findByText('Frames were not recorded')
    await user.click(main().getByRole('button', { name: 'Clear history' }))

    expect(await main().findByText(/No operations yet/)).toBeInTheDocument()
    expect(window.location.pathname).toBe(`/connections/${c.id}/diagnostics`)
    expect(backend.actions()).toContainEqual({ method: 'DELETE', path: `/connections/${c.id}/history`, body: undefined, contentType: null })
  })

  it('reads the device identification in read-only mode and lists its objects', async () => {
    const { user, backend, c } = setup((id) => `/connections/${id}/diagnostics`)
    const panel = within(await main().findByRole('region', { name: 'Device identification' }))
    expect(main().getAllByText('Read-only').length).toBeGreaterThan(0)

    await user.click(panel.getByRole('button', { name: 'Read identification' }))

    const objects = within(await panel.findByRole('region', { name: 'Identification objects' }))
    expect(objects.getByRole('rowheader', { name: '0x00' }).closest('tr')).toHaveTextContent('VendorNamebasicExample vendor')
    expect(objects.getByRole('rowheader', { name: '0x02' }).closest('tr')).toHaveTextContent('01 02 (not text)')
    expect(panel.getByText(/Conformity level/).parentElement).toHaveTextContent('0x81: basic identification, stream and individual access.')
    expect(panel.getByRole('link', { name: 'Inspect the frames (entry #4)' })).toHaveAttribute('href', `/connections/${c.id}/diagnostics/4`)
    expect(backend.actions().filter((r) => r.method === 'POST')).toEqual([
      { method: 'POST', path: `/connections/${c.id}/device-identification`, body: { readDeviceIdCode: 1 }, contentType: 'application/json' },
    ])
    expect(document.body.textContent).not.toMatch(avoidedTerms)
  })

  it('reads one object and refuses an object ID out of range without sending', async () => {
    const { user, backend, c } = setup((id) => `/connections/${id}/diagnostics`)
    const panel = within(await main().findByRole('region', { name: 'Device identification' }))
    await user.click(panel.getByRole('radio', { name: 'One object' }))
    const field = panel.getByRole('textbox', { name: 'Object ID' })
    await user.clear(field)
    await user.type(field, '300')
    await user.click(panel.getByRole('button', { name: 'Read identification' }))

    expect(field).toHaveFocus()
    expect(field).toHaveAccessibleDescription(/Enter an object ID from 0 to 255/)
    expect(backend.actions().filter((r) => r.method === 'POST')).toEqual([])

    await user.clear(field)
    await user.type(field, '0x80')
    await user.click(panel.getByRole('button', { name: 'Read identification' }))
    await waitFor(() => {
      expect(backend.actions().filter((r) => r.method === 'POST')).toEqual([
        {
          method: 'POST',
          path: `/connections/${c.id}/device-identification`,
          body: { readDeviceIdCode: 4, objectId: 128 },
          contentType: 'application/json',
        },
      ])
    })
  })

  it('shows a device without identification as not supported, not as a failure', async () => {
    const { user } = setup(
      (id) => `/connections/${id}/diagnostics`,
      (b) => {
        b.deviceIdentification = (req) => ({
          ...deviceIdentificationResponse(req),
          conformity: null,
          objects: null,
          error: { ...exception02, exceptionCode: 1, exceptionName: 'Illegal Function' },
        })
      },
    )
    const panel = within(await main().findByRole('region', { name: 'Device identification' }))
    await user.click(panel.getByRole('button', { name: 'Read identification' }))
    expect(await panel.findByText('Not supported by this device (exception 01)')).toBeInTheDocument()
  })

  it('explains a timeout of the identification with its cause', async () => {
    const { user } = setup(
      (id) => `/connections/${id}/diagnostics`,
      (b) => {
        b.deviceIdentification = (req) => ({
          ...deviceIdentificationResponse(req),
          conformity: null,
          objects: null,
          error: { code: 'timeout', message: 'modbus transaction 0x0007 (sent): response timeout', sent: true },
        })
      },
    )
    const panel = within(await main().findByRole('region', { name: 'Device identification' }))
    await user.click(panel.getByRole('button', { name: 'Read identification' }))
    expect(await panel.findByText('Timeout')).toBeInTheDocument()
    expect(panel.getByText(/No response arrived within the response timeout/)).toBeInTheDocument()
    expect(panel.getByText('modbus transaction 0x0007 (sent): response timeout')).toBeInTheDocument()
  })

  it('needs an open connection to read the identification', async () => {
    const backend = installFakeBackend()
    const c = connection({ state: 'lost', lastError: 'closed by the server: EOF' })
    backend.connections.push(c)
    renderApp(`/connections/${c.id}/diagnostics`)
    const panel = within(await main().findByRole('region', { name: 'Device identification' }))
    const button = panel.getByRole('button', { name: 'Read identification' })
    expect(button).toBeDisabled()
    expect(button).toHaveAccessibleDescription(/needs an open connection/)
  })

  it('reports a history that cannot be interpreted instead of rendering it', async () => {
    setup(
      (id) => `/connections/${id}/diagnostics`,
      (b) => {
        b.override(`GET /connections/${b.connections[0]?.id ?? ''}/history`, () => json(200, { entries: 'none' }))
      },
    )
    expect(await main().findByText('The history could not be loaded.')).toBeInTheDocument()
  })

  it('links a failed read to its entry in one interaction (E4)', async () => {
    const { user, c } = setup(
      (id) => `/connections/${id}`,
      (b) => {
        b.read = (req) => ({ ...req, error: exception02, transaction: transaction({ responseFunctionCode: 0x83 }), deviations: [], historyId: 5 })
        b.history = [tracedException()]
      },
    )
    await user.click(await main().findByRole('button', { name: 'Read' }))
    await user.click(await main().findByRole('link', { name: 'Show in diagnostics: entry #5' }))

    expect(window.location.pathname).toBe(`/connections/${c.id}/diagnostics/5`)
    expect(await main().findByRole('table', { name: /Request ADU field by field/ })).toBeInTheDocument()
  })
})
