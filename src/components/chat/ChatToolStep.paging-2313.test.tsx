import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'
import { activeWorkspacesQueryOptions } from '@/lib/workspaceQueries'
import { useChatStore } from '@/store/chat'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useSessionStore } from '@/store/session'
import { entry, expectValidPage, page, pos } from '../../../tests/chat-history-paging/fixtures'
import { VirtualizedMessageList } from './ChatMessageList'

const SID = 'session-step-paging-2313'
const TURN = 'turn-step-paging-2313'
const REPLY = 'reply-step-paging-2313'
const OLDER = 'older-usage-call'
const NEWER = 'newer-memory-call'
const SIZE = { limit: 20, min_rows: 1 }
const STEP = 'Step · Recall memory'
const USAGE = /^get token usage$/i
const RECALL = /^recall memory$/i

function savedCall(rank: number, id: string, tool: string) {
  return entry(rank, {
    id: `source-${id}`, type: 'tool_call', role: 'assistant', turn_id: TURN, content: '',
    tool_calls: [{ id, tool, status: 'success', content_state: 'full', parameters: {}, result: { text: 'Completed' } }],
  })
}

function SavedThread() {
  const messages = useChatStore((state) => state.messages)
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

it('preserves the expanded, focused Normal Step when saved history prepends an adjacent call to the same reply', async () => {
  const oldSource = savedCall(1, OLDER, 'get_usage')
  const newSource = savedCall(2, NEWER, 'recall_memory')
  const answer = entry(3, { id: REPLY, role: 'assistant', turn_id: TURN, content: 'The context check is complete.' })
  // Trailing prose gives the folded reply a stable server ID. The two call
  // records are adjacent; the padding comes after the reply and fills the
  // legal latest-page row target without affecting the boundary under test.
  const padding = Array.from({ length: SIZE.limit - 2 }, (_, i) => entry(4 + i))
  const latest = page([newSource, answer, ...padding], { sessionId: SID, earlier: true, info: SIZE })
  const older = page([oldSource], { sessionId: SID, later: true, info: { ...SIZE, mode: 'older' } })
  expectValidPage(latest, [pos(2), pos(3), ...padding.map((_, i) => pos(4 + i))], SIZE.limit)
  expectValidPage(older, [pos(1)], 1)

  // Stub HTTP only. Keep the REST adapter, history fold, list keys, and
  // reply/Step renderers real so neither reply survival nor grouping is given.
  const read = vi.fn(async (input: string) => {
    const url = new URL(input, window.location.origin)
    expect(url.pathname).toBe(`/api/v1/sessions/${SID}/messages`)
    const before = url.searchParams.get('before')
    if (before !== null) expect(before).toBe(pos(2))
    return new Response(JSON.stringify(before === null ? latest : older), {
      headers: { 'Content-Type': 'application/json' },
    })
  })
  vi.stubGlobal('fetch', read)
  vi.stubGlobal('ResizeObserver', undefined) // Use the product's non-virtualized fallback.
  useSessionStore.getState().setActiveSession(SID, 'mia')
  useChatPreferencesStore.setState({ detailLevel: 'normal' })
  await useChatStore.getState().loadLatestHistory(SID, SIZE)
  expect(useChatStore.getState().history.olderBoundary).toBe(pos(2))

  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  for (const key of [['agents'], activeWorkspacesQueryOptions.queryKey, ['skills'], ['commands', 'web']]) {
    client.setQueryData(key, [])
  }
  render(<QueryClientProvider client={client}><SavedThread /></QueryClientProvider>)

  const article = await screen.findByTestId('assistant-message')
  expect(article).toHaveAttribute('data-message-id', REPLY)
  const reply = within(article)
  const step = await reply.findByRole('button', { name: STEP, expanded: false })
  step.focus()
  await userEvent.setup().keyboard('{Enter}')
  expect(step).toHaveFocus()
  expect(step).toHaveAttribute('aria-expanded', 'true')
  expect(reply.getByText(RECALL)).toBeVisible()
  expect(reply.queryByText(USAGE)).not.toBeInTheDocument()

  // Page while the disclosure still has focus, without moving focus to a
  // separate Load earlier control.
  await act(async () => {
    useChatStore.getState().enterHistoryReading(SID)
    await useChatStore.getState().loadOlderHistory(SID, SIZE)
  })
  const requestedOlderPage = read.mock.calls.some(([input]) => {
    const url = new URL(input, window.location.origin)
    return url.pathname === `/api/v1/sessions/${SID}/messages` && url.searchParams.get('before') === pos(2)
  })
  expect(requestedOlderPage, 'the reader requested the page before the original boundary').toBe(true)
  const bucket = useChatStore.getState().sessionsById[SID]
  expect(bucket.history.olderBoundary, 'the real older page was committed').toBe(pos(1))
  expect([pos(1), pos(2)].map((position) => bucket.historySourceAliases?.[position]), 'both saved calls belong to the same reply').toEqual([REPLY, REPLY])
  expect(screen.getByTestId('assistant-message'), 'the actual reply DOM node survives the fold').toBe(article)

  const steps = reply.getAllByRole('button', { name: 'Step · Recall memory +1 more' })
  expect(steps, 'the page seam does not split the Step').toHaveLength(1)
  const [updatedStep] = steps
  expect(updatedStep, 'the surviving Step stays expanded').toHaveAttribute('aria-expanded', 'true')
  expect(updatedStep, 'keyboard focus stays on the surviving Step').toHaveFocus()
  const body = document.getElementById(updatedStep.getAttribute('aria-controls') ?? '')
  if (!body || !article.contains(body)) throw new Error('The disclosure must control a body in the same reply')
  const olderRow = within(body).getByText(USAGE)
  const newerRow = within(body).getByText(RECALL)
  expect(olderRow).toBeVisible()
  expect(newerRow).toBeVisible()
  expect(olderRow.compareDocumentPosition(newerRow) & Node.DOCUMENT_POSITION_FOLLOWING).toBe(Node.DOCUMENT_POSITION_FOLLOWING)
})
