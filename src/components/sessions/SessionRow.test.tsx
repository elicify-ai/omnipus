// The status badge colour on a session row. "Interrupted is not Failed" was
// pinned by the deleted Sidebar.lifecycle-labels tests; it lives here now.

import { describe, it, expect, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import type { Session } from '@/lib/api'
import { SessionRow } from './SessionRow'

function renderRow(overrides: Partial<Session>, lifecycleReadFailed?: boolean) {
  const session = {
    id: 'row-1', type: 'chat', agent_id: 'ava', title: 'A chat', status: 'active',
    created_at: '2026-10-10T00:00:00Z', updated_at: '2026-10-10T00:00:00Z', channel: 'webchat', partitions: [],
    stats: { tokens_in: 0, tokens_out: 0, tokens_total: 0, cost: 0, tool_calls: 0, message_count: 0 },
    ...overrides,
  } as Session
  render(
    <SessionRow
      session={session} isActive={false} isHighlighted={false} onSelect={vi.fn()} onRename={vi.fn()}
      onDelete={vi.fn()} deleting={false} onEditingChange={vi.fn()} lifecycleReadFailed={lifecycleReadFailed}
    />,
  )
  return screen.queryByTestId('session-status-row-1') as HTMLElement
}

describe('SessionRow status badge', () => {
  // Founder ruling (supersedes the earlier warning tone): Interrupted is a normal
  // outcome, e.g. the user pressed Stop, so it is neutral grey - never warning or error.
  it('draws Interrupted in the neutral grey tone, not warning and not the error colour Failed uses', () => {
    const badge = renderRow({ lifecycle_state: 'interrupted' })
    expect(badge).toHaveTextContent('Interrupted')
    expect(badge.className).toContain('--color-muted')
    expect(badge.className).not.toContain('--color-warning')
    expect(badge.className).not.toContain('--color-error')
  })

  it('draws Failed in the error colour', () => {
    const badge = renderRow({ lifecycle_state: 'failed' })
    expect(badge).toHaveTextContent('Failed')
    expect(badge.className).toContain('--color-error')
  })

  it('shows the stop cause on a stopped row', () => {
    const badge = renderRow({ lifecycle_state: 'stopped', stop_note: { at: '2026-10-10T00:00:00Z', by: 'human:u1', seq: 1, cause: 'cascade' } })
    expect(badge).toHaveTextContent('Stopped · cascade')
  })

  // #2060 (F34): no lifecycle record is normal; only a real read failure is Unavailable.
  it('reads No activity yet, in the neutral grey tone, for a session that never ran (no record, no messages)', () => {
    const badge = renderRow({ message_count: 0 })
    expect(badge).toHaveTextContent('No activity yet')
    expect(badge.textContent).not.toMatch(/unavailable|working|waiting|done|failed|interrupted|stopped/i)
    expect(badge.className).toContain('--color-muted')
  })

  it('draws no status badge for a session that ran but whose record is gone, and keeps its kind badge', () => {
    expect(renderRow({ message_count: 5 })).toBeNull()
    expect(screen.getByTestId('session-kind-row-1')).toHaveTextContent('Chat')
  })

  it('reads Unavailable only when the lifecycle read really failed', () => {
    const badge = renderRow({ message_count: 5 }, true)
    expect(badge).toHaveTextContent('Unavailable')
  })
})
