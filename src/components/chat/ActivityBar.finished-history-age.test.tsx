// Oracle: FIX-ROUND-1.md, Added 12:45Z, B7 / T-B7. Saved completion age,
// not page-open time, controls the five-minute finished window. Real history
// loader, stores, hook and ActivityBar; only HTTP and the clock are replaced.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, render, screen } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { getMessages, useChatStore } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { useJudgeActivityStore } from '@/store/judgeActivity'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { useUiStore } from '@/store/ui'
import { queryClient } from '@/lib/queryClient'
import { entry, page } from '../../../tests/chat-history-paging/fixtures'
import { seedCanonicalSession } from '../../../tests/unit/fixtures/canonical-session'
import { ActivityBar } from './ActivityBar'

vi.mock('@/lib/api', async (original) => ({
  ...await original<typeof import('@/lib/api')>(),
  fetchAgents: vi.fn().mockResolvedValue([]),
  fetchWorkspaces: vi.fn().mockResolvedValue([]),
}))
vi.mock('@tanstack/react-router', async (original) => ({
  ...await original<typeof import('@tanstack/react-router')>(),
  useNavigate: () => vi.fn(),
}))

const T = Date.parse('2026-12-05T12:00:00.000Z')

function reset() {
  queryClient.clear()
  act(() => {
    useChatStore.setState(useChatStore.getInitialState(), true)
    useSessionStore.setState(useSessionStore.getInitialState(), true)
    useWorkspacesStore.setState(useWorkspacesStore.getInitialState(), true)
    useUiStore.setState(useUiStore.getInitialState(), true)
    useJudgeActivityStore.getState().reset()
  })
}

beforeEach(() => {
  vi.useFakeTimers()
  vi.setSystemTime(T)
  reset()
})
afterEach(() => {
  cleanup()
  reset()
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

async function loadSavedFinish(ageMs: number) {
  const sid = `p6-b7-saved-chat-${ageMs}`
  const child = `p6-b7-child-${ageMs}`
  const launchId = `${child}-launch`
  const finishId = `${child}-finish`
  const startedAt = (T - 3_600_000) / 1000
  const launchResult = { text: JSON.stringify({ sessionId: child, status: 'running', startedAt }) }
  const finishResult = { text: JSON.stringify({ sessionId: child, status: 'done', exitCode: 0, startedAt }) }
  const rows = [
    entry(1, {
      id: launchId, type: 'tool_call', role: 'assistant', content: '',
      timestamp: new Date(T - 3_600_000).toISOString(),
      tool_calls: [{ id: launchId, tool: 'bash', status: 'success', content_state: 'full', parameters: { command: 'echo done', run_in_background: true }, result: launchResult }],
    }),
    entry(2, {
      id: finishId, type: 'tool_call', role: 'assistant', content: '',
      // B7's anchor is THIS message's saved timestamp. Neither the older
      // launch/start nor the newer narration below may replace it.
      timestamp: new Date(T - ageMs).toISOString(),
      tool_calls: [{ id: finishId, tool: 'bash', status: 'success', content_state: 'full', parameters: { action: 'poll', session_id: child }, result: finishResult }],
    }),
    entry(3, { role: 'assistant', content: 'Saved completion summary.', timestamp: new Date(T - 1_000).toISOString() }),
  ]
  act(() => { useSessionStore.getState().setActiveSession(sid, 'mia') })
  seedCanonicalSession(sid, 'mia', 'p6-b7-workspace')
  const fetchHistory = vi.fn(async (input: RequestInfo | URL) => {
    const url = new URL(input instanceof Request ? input.url : String(input), 'http://localhost')
    if (url.pathname !== `/api/v1/sessions/${sid}/messages`) throw new Error(`Unexpected request: ${url.pathname}`)
    return new Response(JSON.stringify(page(rows, { sessionId: sid })), { status: 200, headers: { 'Content-Type': 'application/json' } })
  })
  vi.stubGlobal('fetch', fetchHistory)
  await act(async () => { await useChatStore.getState().loadLatestHistory(sid) })
  expect(fetchHistory, 'instrument: real saved-history loading must issue a request').toHaveBeenCalledTimes(1)
  const bucket = useChatStore.getState().sessionsById[sid]
  expect(bucket, 'instrument: the addressed saved chat exists').toBeDefined()
  const calls = getMessages(bucket!).flatMap((message) => message.tool_calls ?? [])
  expect(calls.find((call) => call.id === launchId)?.result, 'instrument: running launch was really loaded').toEqual(launchResult)
  expect(calls.find((call) => call.id === finishId)?.result, 'instrument: finishing result was really loaded; empty history is not expiry').toEqual(finishResult)
  await act(async () => { render(<QueryClientProvider client={queryClient}><ActivityBar /></QueryClientProvider>) })
}

describe('T-B7: finished history expires from the saved finishing-result message', () => {
  it('does not revive a finished pill when the loaded finishing result was saved ten minutes ago', async () => {
    await loadSavedFinish(600_000) // B7: ten minutes is already outside five minutes.
    expect(screen.queryByTestId('activity-pill-commands'), 'B7: a ten-minute-old completion must not gain five new minutes when its chat opens').not.toBeInTheDocument()
  })

  it('keeps a one-minute-old saved finish only for its remaining four minutes', async () => {
    await loadSavedFinish(60_000) // B7: one minute used, about four minutes remain.
    expect(screen.getByTestId('activity-pill-commands'), 'B7: a recent saved finish is still visible on load').toHaveTextContent('1 finished')
    // Literal product arithmetic, not the production retention constant.
    // Keep the panel CLOSED: its open-panel hold is a separate condition.
    act(() => { vi.advanceTimersByTime(239_000) })
    expect(screen.getByTestId('activity-pill-commands'), 'B7: saved age is 60+239 = 299 seconds, still inside five minutes').toHaveTextContent('1 finished')
    act(() => { vi.advanceTimersByTime(2_000) })
    expect(screen.queryByTestId('activity-pill-commands'), 'B7: saved age is 60+241 = 301 seconds; expiry must not restart from page load').not.toBeInTheDocument()
  })
})
