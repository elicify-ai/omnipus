import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'
import { activeWorkspacesQueryOptions } from '@/lib/workspaceQueries'
import { useChatStore } from '@/store/chat'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useSessionStore } from '@/store/session'
import { entry, expectValidPage, page, pos } from '../../../tests/chat-history-paging/fixtures'
import { VirtualizedMessageList } from './ChatMessageList'

const SID = 'session-step-elapsed-2313'
const TURN = 'turn-step-elapsed-2313'
const REPLY = 'reply-step-elapsed-2313'
const SIZE = { limit: 20, min_rows: 1 }
const ELAPSED = /\b\d+(?:[.,]\d+)?\s*(?:ms|milliseconds?|s|seconds?|m|minutes?|h|hours?)\b/i

function savedCall(rank: number, tool: string, duration_ms: number) {
  return entry(rank, {
    id: `source-${tool}`, type: 'tool_call', role: 'assistant', turn_id: TURN, content: '',
    tool_calls: [{ id: `call-${tool}`, tool, status: 'success', content_state: 'full',
      parameters: {}, result: { text: 'Completed' }, duration_ms }],
  })
}

function SavedThread() {
  const messages = useChatStore(state => state.messages)
  return <VirtualizedMessageList messages={messages} liteMode={false} agentName="Mia" />
}

afterEach(() => {
  cleanup()
  useChatStore.getState().releaseSessionHistory(SID)
  useChatStore.setState(useChatStore.getInitialState(), true)
  useSessionStore.setState(useSessionStore.getInitialState(), true)
  useChatPreferencesStore.setState(useChatPreferencesStore.getInitialState(), true)
  vi.unstubAllGlobals()
})

// AC-9: legacy duration_ms is not enough to recover an actual invocation's
// start. The transcript entry timestamp is not a substitute for started_at.
// Follow-up once saved ToolCall + the adapter preserve started_at: prove
// 100–140 and 120–180 ms renders 80 ms (not 100 ms); run the partial-page
// case with those same trusted samples to isolate unknown group coverage.
it.each([
  { situation: 'actual execution starts are unknown in complete saved history', earlier: false },
  { situation: 'saved history also leaves the preceding group boundary unresolved', earlier: true },
])('omits exact Normal Step elapsed when $situation', async ({ earlier }) => {
  const usage = savedCall(2, 'get_usage', 40)
  const recall = savedCall(3, 'recall_memory', 60)
  const answer = entry(4, { id: REPLY, role: 'assistant', turn_id: TURN, content: 'The context check is complete.' })
  const padding = earlier ? Array.from({ length: SIZE.limit - 3 }, (_, i) => entry(5 + i)) : []
  const positions = [pos(2), pos(3), pos(4), ...padding.map((_, i) => pos(5 + i))]
  const latest = page([usage, recall, answer, ...padding], { sessionId: SID, earlier, info: SIZE })
  expectValidPage(latest, positions, positions.length)

  // Stub only HTTP; keep generated validation, history folding, and the
  // Normal Step renderer real. Do not supply the unloaded earlier page.
  const read = vi.fn(async (input: string) => {
    const url = new URL(input, window.location.origin)
    expect(url.pathname).toBe(`/api/v1/sessions/${SID}/messages`)
    expect(url.searchParams.has('before')).toBe(false)
    return new Response(JSON.stringify(latest), { headers: { 'Content-Type': 'application/json' } })
  })
  vi.stubGlobal('fetch', read)
  vi.stubGlobal('ResizeObserver', undefined)
  useSessionStore.getState().setActiveSession(SID, 'mia')
  useChatPreferencesStore.setState({ detailLevel: 'normal' })
  await useChatStore.getState().loadLatestHistory(SID, SIZE)
  expect(read).toHaveBeenCalledTimes(1)
  const history = useChatStore.getState().history
  expect(history.olderBoundary).toBe(pos(2))
  expect(history.hasEarlier).toBe(earlier)

  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  for (const key of [['agents'], activeWorkspacesQueryOptions.queryKey, ['skills'], ['commands', 'web']]) {
    client.setQueryData(key, [])
  }
  render(<QueryClientProvider client={client}><SavedThread /></QueryClientProvider>)

  const article = await screen.findByTestId('assistant-message')
  expect(article).toHaveAttribute('data-message-id', REPLY)
  const reply = within(article)
  const step = reply.getByRole('button', { name: /^step\b/i, expanded: false })
  expect(reply.queryByText(ELAPSED)).not.toBeInTheDocument()
  await userEvent.setup().click(step)
  expect(step).toHaveAttribute('aria-expanded', 'true')
  expect(reply.getByText(/^get token usage$/i)).toBeVisible()
  expect(reply.getByText(/^recall memory$/i)).toBeVisible()
  expect(step).not.toHaveTextContent(ELAPSED)
})
