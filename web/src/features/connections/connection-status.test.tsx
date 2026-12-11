import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import type { ConnectionState } from '@/api/connections'
import { ConnectionStatus, WriteModeStatus } from '@/features/connections/connection-status'

// Criterion T2: status is icon plus text; S8: Connected and Responding are
// distinguishable, and Responding needs a valid Modbus response.
describe('ConnectionStatus', () => {
  it.each([
    ['connecting', false, 'Connecting…', 'lucide-loader'],
    ['connected', false, 'Connected, no response yet', 'lucide-plug'],
    ['connected', true, 'Responding', 'lucide-circle-check'],
    ['lost', false, 'Connection lost', 'lucide-unplug'],
    ['disconnected', false, 'Disconnected', 'lucide-unplug'],
  ] as const)('shows %s (responding %s) as icon and text %j', (state, responding, text, iconClass) => {
    const { container } = render(<ConnectionStatus connection={{ state, responding }} />)

    expect(screen.getByText(text)).toBeInTheDocument()
    const icon = container.querySelector('svg')
    expect(icon).toHaveAttribute('aria-hidden', 'true')
    expect(icon?.getAttribute('class')).toContain(iconClass)
  })

  it('never shows Responding for a TCP connection without a Modbus response', () => {
    render(<ConnectionStatus connection={{ state: 'connected', responding: false }} />)

    expect(screen.queryByText('Responding')).not.toBeInTheDocument()
  })

  it('shows Responding only while connected', () => {
    render(<ConnectionStatus connection={{ state: 'lost', responding: true }} />)

    expect(screen.getByText('Connection lost')).toBeInTheDocument()
  })

  it('uses the short labels in compact form', () => {
    render(<ConnectionStatus connection={{ state: 'connected', responding: false }} compact />)

    expect(screen.getByText('Connected')).toBeInTheDocument()
  })

  it('fails loudly on a state it does not know', () => {
    expect(() => render(<ConnectionStatus connection={{ state: 'paused' as ConnectionState, responding: false }} />)).toThrow(
      'unknown connection state paused',
    )
  })
})

describe('WriteModeStatus', () => {
  it.each([
    ['readOnly', 'Read-only', 'lucide-lock'],
    ['enabled', 'Writes enabled', 'lucide-lock-open'],
  ] as const)('shows %s as icon and text %j', (mode, text, iconClass) => {
    const { container } = render(<WriteModeStatus mode={mode} />)

    expect(screen.getByText(text)).toBeInTheDocument()
    expect(container.querySelector('svg')?.getAttribute('class')).toContain(iconClass)
  })
})
