// Oracle: notifications spec §11.2, row "Delegation line", and §11.1 (#1604,
// 25 Dec 2026): the line is drawn by SystemLine; its type comes from the
// event kind — stopped, refused and a failed background command are a
// warning; finished and a finished background command are resolved; every
// other kind (cancelled and a stopped command included: stopped on purpose)
// is information. A line reports one event, so it never shows progress, and
// it is never announced. "[open]" is the line's one link-style action.
import { describe, expect, it, vi } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { DelegationEvent, DelegationEventKind } from '@/lib/delegationEvents.types'
import { DelegationEventLine } from './DelegationEventLine'

const mockNavigate = vi.fn()

vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => mockNavigate,
}))

function event(kind: DelegationEventKind, overrides: Partial<DelegationEvent> = {}): DelegationEvent {
  return { id: `${kind}:sl`, kind, sessionId: 'parent', at: 1, agentName: 'Ray', title: 'check the numbers', ...overrides }
}

const EXPECTED: ReadonlyArray<[DelegationEventKind, 'warning' | 'resolved' | 'info', string, string]> = [
  ['stopped', 'warning', 'Warning', 'Warning:'],
  ['refused', 'warning', 'Warning', 'Warning:'],
  ['bash_failed', 'warning', 'Warning', 'Warning:'],
  ['finished', 'resolved', 'Check', 'Resolved:'],
  ['bash_finished', 'resolved', 'Check', 'Resolved:'],
  ['cancelled', 'info', 'Info', 'Info:'],
  ['bash_stopped', 'info', 'Info', 'Info:'],
  ['delegated', 'info', 'Info', 'Info:'],
  ['started', 'info', 'Info', 'Info:'],
]

describe('the delegation line is a system line (§11.2)', () => {
  it.each(EXPECTED)('%s → %s line with the %s sign and its hidden prefix', (kind, lineType, icon, prefix) => {
    render(<DelegationEventLine event={event(kind)} />)
    const line = screen.getByTestId('delegation-event-line')
    expect(line).toHaveAttribute('data-line-type', lineType)
    expect(line).toHaveAttribute('data-event-kind', kind)
    expect(line).toHaveAttribute('data-event-id', `${kind}:sl`)
    expect(line.querySelector('[data-phosphor-icon]')).toHaveAttribute('data-phosphor-icon', icon)
    expect(within(line).getByText(prefix, { exact: true })).toHaveClass('sr-only')
    expect(line, 'one event per line: never in progress').not.toHaveAttribute('data-in-progress')
    const root = line.closest('[data-testid="system-line-root"]')!
    expect(root.querySelector('[role="status"], [role="alert"], [aria-live]'), 'never announced').toBeNull()
  })

  it('"[open]" is a link-style button on the line and opens the helper chat', async () => {
    mockNavigate.mockClear()
    render(<DelegationEventLine event={event('finished', { childSessionId: 'child-sl' })} />)
    const open = within(screen.getByTestId('delegation-event-line')).getByRole('button', { name: '[open]' })
    expect(open).toHaveAttribute('data-testid', 'delegation-event-open')
    await userEvent.setup().click(open)
    expect(mockNavigate).toHaveBeenCalledExactlyOnceWith({ to: '/sessions/$sessionId', params: { sessionId: 'child-sl' } })
  })

  it('CONTROL: a line without a helper chat has no action', () => {
    render(<DelegationEventLine event={event('refused', { reason: 'depth limit', agentName: undefined, title: undefined })} />)
    expect(within(screen.getByTestId('delegation-event-line')).queryByRole('button')).toBeNull()
  })
})
