// Notifications spec §11.1, announcement rule of 25 Dec 2026: the hidden
// announcement of an open red line is an alert, every other line's is a
// status; the visible line has no role; a live line is announced exactly
// once, never on reload (history) and never again when it settles.
import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import { SystemLine } from './SystemLine'
import type { SystemLineContent, SystemLineType } from '@/lib/system-line-adapter'

function line(line_type: SystemLineType): SystemLineContent {
  return { line_id: `announce-${line_type}`, line_type, text: 'Could not restore your last conversation.', min_level: 'normal' }
}

function regions(container: HTMLElement) {
  return {
    alerts: Array.from(container.querySelectorAll('[role="alert"]')),
    statuses: Array.from(container.querySelectorAll('[role="status"]')),
  }
}

afterEach(() => cleanup())

describe('SystemLine announcement role', () => {
  it('announces an open red line once as an alert, and the visible line has no role', () => {
    const { container } = render(<SystemLine line={line('error')} provenance="live" testId="announce-line" />)
    const { alerts, statuses } = regions(container)
    expect(alerts).toHaveLength(1)
    expect(statuses).toHaveLength(0)
    expect(alerts[0]).toHaveTextContent('Error: Could not restore your last conversation.')
    expect(alerts[0]).toHaveAttribute('aria-live', 'assertive')
    expect(screen.getByTestId('announce-line')).not.toHaveAttribute('role')
  })

  it.each(['warning', 'needs_you', 'info', 'resolved'] as const)('announces a %s line once as a status', (type) => {
    const { container } = render(<SystemLine line={line(type)} provenance="live" testId="announce-line" />)
    const { alerts, statuses } = regions(container)
    expect(alerts).toHaveLength(0)
    expect(statuses).toHaveLength(1)
    expect(statuses[0]).toHaveAttribute('aria-live', 'polite')
    expect(screen.getByTestId('announce-line')).not.toHaveAttribute('role')
  })

  it('announces nothing for a red line drawn from history (reload)', () => {
    const { container } = render(<SystemLine line={line('error')} provenance="history" />)
    const { alerts, statuses } = regions(container)
    expect(alerts).toHaveLength(0)
    expect(statuses).toHaveLength(0)
  })

  it('keeps the one alert unchanged when the line re-renders and when it settles', () => {
    const { container, rerender } = render(<SystemLine line={line('error')} provenance="live" />)
    const before = regions(container).alerts[0]
    rerender(<SystemLine line={{ ...line('error'), text: 'Changed text.' }} provenance="live" />)
    rerender(<SystemLine line={line('error')} provenance="live" settled />)
    const { alerts, statuses } = regions(container)
    expect(alerts).toHaveLength(1)
    expect(statuses).toHaveLength(0)
    expect(alerts[0]).toBe(before)
    expect(alerts[0]).toHaveTextContent('Error: Could not restore your last conversation.')
  })
})
