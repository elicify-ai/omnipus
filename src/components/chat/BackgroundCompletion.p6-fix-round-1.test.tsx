// Oracles: FIX-ROUND-1.md B1 and pta T2 / CHECK A2. Real store/reducer,
// history loader, MessageItem and ActivityBar; HTTP/time are process edges.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, render, screen } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { useChatStore, getMessages } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { useJudgeActivityStore } from '@/store/judgeActivity'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { queryClient } from '@/lib/queryClient'
import type { ReplayErrorFrame } from '@/lib/api/generated/asyncapi-types'
import { seedCanonicalSession } from '../../../tests/unit/fixtures/canonical-session'
import { entry, page } from '../../../tests/chat-history-paging/fixtures'
import { MessageItem } from './MessageItem'
import { ActivityBar } from './ActivityBar'
import { expectErrorLines } from '@/test/errorLine'

vi.mock('@/lib/api', async (original) => ({
  ...await original<typeof import('@/lib/api')>(),
  fetchAgents: vi.fn().mockResolvedValue([]),
  fetchWorkspaces: vi.fn().mockResolvedValue([]),
}))
vi.mock('@tanstack/react-router', async (original) => ({
  ...await original<typeof import('@tanstack/react-router')>(),
  useNavigate: () => vi.fn(),
}))

const SID = 'p6-r1-live-error-session'
const ID = 'async-tool-result-p6-r1-exit-7'
const STAMP = '2026-12-05T12:00:00.000Z'
const TEXT = 'Background session p6-r1-child finished (exit code 7).'

function Rows() {
  const bucket = useChatStore((state) => state.sessionsById[SID])
  return <>{bucket && getMessages(bucket).map((message) => <MessageItem key={message.id} message={message} />)}</>
}
function messages() {
  const bucket = useChatStore.getState().sessionsById[SID]
  return bucket ? getMessages(bucket) : []
}
function reset() {
  queryClient.clear()
  act(() => {
    useChatStore.setState(useChatStore.getInitialState(), true)
    useSessionStore.setState(useSessionStore.getInitialState(), true)
    useWorkspacesStore.setState(useWorkspacesStore.getInitialState(), true)
    useJudgeActivityStore.getState().reset()
  })
}
beforeEach(reset)
afterEach(() => { cleanup(); reset(); vi.unstubAllGlobals(); vi.useRealTimers() })

describe('T-B1 live error completion rendering and durable identity', () => {
  it('renders a live replay_error once and keeps one copy after replay and saved-history reload', async () => {
    act(() => { useSessionStore.getState().setActiveSession(SID, 'mia') })
    seedCanonicalSession(SID, 'mia', 'p6-r1-workspace')
    const frame: ReplayErrorFrame = {
      type: 'replay_error', session_id: SID, entry_id: ID,
      timestamp: STAMP, agent_id: 'mia', kind: 'error', message: TEXT,
      // No LLM-error payload: this is a command's saved error, not the
      // foreground model turn failing. B1 uses the already-defined frame.
    }
    act(() => { useChatStore.getState().handleFrame(frame) })
    const view = render(<QueryClientProvider client={queryClient}><Rows /></QueryClientProvider>)
    expect(messages()).toHaveLength(1)
    expect(messages()[0], 'B1: the live row carries the saved entry identity').toMatchObject({ content: TEXT, status: 'error', errorEntryId: ID })
    expect(screen.getAllByText(TEXT)).toHaveLength(1)
    expectErrorLines(document.body, TEXT) // §11.1: the hidden prefix and icon replace the "Error" word

    act(() => { useChatStore.getState().handleFrame(frame) })
    expect(messages(), 'same durable entry replayed over the socket is idempotent').toHaveLength(1)
    expect(screen.getAllByText(TEXT)).toHaveLength(1)

    const saved = entry(1, { id: ID, type: 'system', role: 'system', status: 'error', agent_id: 'mia', content: TEXT, timestamp: STAMP })
    const fetchPage = vi.fn(async (input: RequestInfo | URL) => {
      const url = new URL(input instanceof Request ? input.url : String(input), 'http://localhost')
      if (url.pathname !== `/api/v1/sessions/${SID}/messages`) throw new Error(`Unexpected request: ${url.pathname}`)
      return new Response(JSON.stringify(page([saved], { sessionId: SID })), { status: 200, headers: { 'Content-Type': 'application/json' } })
    })
    vi.stubGlobal('fetch', fetchPage)
    await act(async () => { await useChatStore.getState().loadLatestHistory(SID) })
    expect(fetchPage, 'instrument: a real history request was made').toHaveBeenCalledTimes(1)
    expect(messages().filter((message) => message.content === TEXT), 'reload cannot add a second error copy').toHaveLength(1)
    expect(messages().find((message) => message.content === TEXT), 'B1: REST reload must preserve the live error presentation and saved entry identity').toMatchObject({ status: 'error', errorEntryId: ID })
    expect(screen.getAllByText(TEXT)).toHaveLength(1)
    expectErrorLines(document.body, TEXT)
    view.unmount()
  })
})

describe('pta T2 / CHECK A2: full five-minute finished window', () => {
  it('keeps the closed Commands pill at 299 seconds and removes it after five minutes', () => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date(STAMP))
    act(() => {
      useSessionStore.setState({ activeAgentId: null })
      useChatStore.setState({ messages: [], toolCalls: {
        done: { id: 'p6-r1-retention-result', call_id: 'p6-r1-retention-result', tool: 'bash', params: { command: 'sleep 1', run_in_background: true }, status: 'success', result: JSON.stringify({ sessionId: 'p6-r1-retention', status: 'done' }) },
      } })
    })
    const view = render(<QueryClientProvider client={queryClient}><ActivityBar /></QueryClientProvider>)
    expect(screen.getByTestId('activity-pill-commands')).toHaveTextContent('1 finished')
    // Literal product window, not an imported production constant. Never
    // open the panel: an open-panel hold is a different documented condition.
    act(() => { vi.advanceTimersByTime(299_000) })
    expect(screen.getByTestId('activity-pill-commands'), 'A2: a one-minute mutant must fail here').toHaveTextContent('1 finished')
    act(() => { vi.advanceTimersByTime(2_000) })
    expect(screen.queryByTestId('activity-pill-commands'), 'five minutes have now expired').not.toBeInTheDocument()
    view.unmount()
  })
})
