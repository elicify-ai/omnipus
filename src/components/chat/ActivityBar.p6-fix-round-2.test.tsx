// Oracles: FIX-ROUND-2.md R2; independent CHECK R2-1.
// Real rejected-result hook, Commands entry, panel and getSpanStatusDot render.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { useChatStore } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { useJudgeActivityStore } from '@/store/judgeActivity'
import { useUiStore } from '@/store/ui'
import { queryClient } from '@/lib/queryClient'
import { finishedObservedWithinRetention } from '@/hooks/useRunningActivity'
import { ActivityBar } from './ActivityBar'

vi.mock('@/lib/api', async (original) => ({ ...await original<typeof import('@/lib/api')>(), fetchAgents: vi.fn().mockResolvedValue([]) }))
vi.mock('@tanstack/react-router', async (original) => ({ ...await original<typeof import('@tanstack/react-router')>(), useNavigate: () => vi.fn() }))
const T = Date.parse('2026-12-05T12:00:00.000Z')
function mountUnknown(key: string) {
  act(() => { useChatStore.setState({ toolCalls: { rejected: {
    id: `${key}-call`, call_id: `${key}-call`, tool: 'bash', status: 'success',
    params: { action: 'poll', session_id: key },
    result: JSON.stringify({ sessionId: key, status: 'done', startedAt: 0 }),
  } } }) })
  render(<QueryClientProvider client={queryClient}><ActivityBar /></QueryClientProvider>)
}
beforeEach(() => {
  vi.useFakeTimers()
  vi.setSystemTime(T)
  queryClient.clear()
  act(() => {
    useChatStore.setState(useChatStore.getInitialState(), true)
    useSessionStore.setState(useSessionStore.getInitialState(), true)
    useJudgeActivityStore.getState().reset()
    useUiStore.setState({ toasts: [] })
  })
})
afterEach(() => { cleanup(); queryClient.clear(); vi.useRealTimers() })

describe('R2: unreadable status is unresolved, not completed', () => {
  it('never counts or stamps an unknown bash command as finished', () => {
    const key = 'p6-r2-unknown-not-finished'
    mountUnknown(key)
    expect.soft(screen.getByTestId('activity-pill-commands'), 'R2: unknown must not assert completion').not.toHaveTextContent(/\d+ finished/)
    expect.soft(screen.getByTestId('activity-pill-commands'), 'R2: honest unresolved-status entry label').toHaveTextContent(/unknown/i)
    expect.soft(finishedObservedWithinRetention(key, T), 'R2: unknown has no finish-observation stamp').toBe(false)
    expect.soft(useUiStore.getState().toasts).toEqual([])
  })

  it('keeps the closed Commands entry reachable beyond five minutes', () => {
    const key = 'p6-r2-unknown-keeps-entry'
    mountUnknown(key)
    expect(screen.getByTestId('activity-pill-commands'), 'instrument: entry exists before retention boundary').toBeInTheDocument()
    // Never open the panel before crossing the boundary; its open-panel hold
    // must not be what keeps this unresolved command reachable.
    act(() => { vi.advanceTimersByTime(301_000) })
    const pill = screen.queryByTestId('activity-pill-commands')
    expect(pill, 'R2: an unknown row does not expire as a successful finish').toBeInTheDocument()
    fireEvent.click(pill!)
    expect(screen.getByTestId('activity-row')).toHaveAttribute('data-status', 'unknown')
    expect(within(screen.getByTestId('activity-row')).getByText('unknown', { exact: true })).toBeInTheDocument()
  })

  it('CHECK R2-1: the real opened command row renders unknown, never failed or running', () => {
    mountUnknown('p6-r2-unknown-rendered-dot')
    fireEvent.click(screen.getByTestId('activity-pill-commands'))
    const row = screen.getByTestId('activity-row')
    expect(row).toHaveAttribute('data-status', 'unknown')
    expect(within(row).getByText('unknown', { exact: true }), 'CHECK R2-1: observes getSpanStatusDot unknown LABEL, not only hook status').toBeInTheDocument()
    expect(within(row).queryByText('failed', { exact: true })).not.toBeInTheDocument()
    expect(within(row).queryByText('running', { exact: true })).not.toBeInTheDocument()
    const indicators = Array.from(row.querySelectorAll('span[aria-hidden="true"]'))
    expect(indicators.filter((dot) => dot.classList.contains('bg-[var(--color-muted)]')), 'CHECK R2-1: unresolved status uses a neutral dot, not the failure dot').toHaveLength(1)
    expect(indicators.some((dot) => dot.classList.contains('bg-[var(--color-error)]'))).toBe(false)
  })
})
