import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactElement } from 'react'
import { afterEach, expect, it, vi } from 'vitest'
import type { Message } from '@/lib/api/generated/openapi-types'
import { activeWorkspacesQueryOptions } from '@/lib/workspaceQueries'
import { useChatStore, type ChatMessage } from '@/store/chat'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useSessionStore } from '@/store/session'
import { entry, expectValidPage, page, pos } from '../../../tests/chat-history-paging/fixtures'
import { VirtualizedMessageList } from './ChatMessageList'
import { MessageItem } from './MessageItem'

const SID = 'session-step-reopened-2313'
const TURN = 'turn-step-reopened-2313'
const REPLY = 'reply-step-reopened-2313'
const SIZE = { limit: 20, min_rows: 1 }
const READ = 'Read the token usage of this week'
const MOVE = 'Move the imported documents under the client project'

type SavedCall = NonNullable<Message['tool_calls']>[number]

const at = (ms: number) => new Date(Date.parse('2026-12-29T10:00:00.000Z') + ms).toISOString()

function saved(tool: string, fields: Partial<SavedCall> = {}): SavedCall {
  return { id: `call-${tool}`, tool, status: 'success', content_state: 'full', parameters: {}, result: { text: 'Completed' }, ...fields }
}

// The pair from AC-9: 100-140 ms and 120-180 ms, so 80 ms together.
const USAGE = saved('get_usage', { activity_description: READ, started_at: at(100), duration_ms: 40 })
const RECALL = saved('recall_memory', { activity_description: MOVE, started_at: at(120), duration_ms: 60 })

function SavedThread() {
  const messages = useChatStore((state) => state.messages)
  return <VirtualizedMessageList messages={messages} liteMode={false} agentName="Mia" />
}

function renderWithQuery(ui: ReactElement) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  for (const key of [['agents'], activeWorkspacesQueryOptions.queryKey, ['skills'], ['commands', 'web']]) {
    client.setQueryData(key, [])
  }
  render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>)
}

/** Reopen a saved chat through the real history read. Only HTTP is stubbed. */
async function reopen(calls: SavedCall[], earlier = false) {
  const sources = calls.map((call, index) => entry(2 + index, {
    id: `source-${call.id}`, type: 'tool_call', role: 'assistant', turn_id: TURN, content: '', tool_calls: [call],
  }))
  const rank = 2 + sources.length
  const answer = entry(rank, { id: REPLY, role: 'assistant', turn_id: TURN, content: 'The documents are in place.' })
  const padding = earlier ? Array.from({ length: SIZE.limit - sources.length - 1 }, (_, i) => entry(rank + 1 + i)) : []
  const entries = [...sources, answer, ...padding]
  const latest = page(entries, { sessionId: SID, earlier, info: SIZE })
  expectValidPage(latest, entries.map((_, i) => pos(2 + i)), entries.length)

  vi.stubGlobal('fetch', vi.fn(async () =>
    new Response(JSON.stringify(latest), { headers: { 'Content-Type': 'application/json' } })))
  vi.stubGlobal('ResizeObserver', undefined) // Use the product's non-virtualized fallback.
  useSessionStore.getState().setActiveSession(SID, 'mia')
  useChatPreferencesStore.setState({ detailLevel: 'normal' })
  await useChatStore.getState().loadLatestHistory(SID, SIZE)
  expect(useChatStore.getState().history.hasEarlier).toBe(earlier)
  renderWithQuery(<SavedThread />)
  const article = await screen.findByTestId('assistant-message')
  expect(article).toHaveAttribute('data-message-id', REPLY)
  return within(article)
}

const rowTexts = () => screen.getAllByTestId('tool-call-compact-line').map((line) => line.textContent)

afterEach(() => {
  cleanup()
  useChatStore.getState().releaseSessionHistory(SID)
  useChatStore.setState(useChatStore.getInitialState(), true)
  useSessionStore.setState(useSessionStore.getInitialState(), true)
  useChatPreferencesStore.setState(useChatPreferencesStore.getInitialState(), true)
  vi.unstubAllGlobals()
})

it('shows the last description, the count and the overlapped time, without the hidden call, and describes each opened row', async () => {
  const hidden = saved('show_to_user', { activity_description: 'Show the result', started_at: at(0), duration_ms: 5000 })
  const reply = await reopen([hidden, USAGE, RECALL])
  const step = reply.getByRole('button', { name: /^Step/, expanded: false })
  expect(step).toHaveAccessibleName(`Step · ${MOVE} +1 more · 80ms`)

  await userEvent.setup().click(step)
  expect(rowTexts()).toEqual([READ, MOVE])
})

it('shows readable tool names and no time for an older chat without descriptions or start times', async () => {
  const reply = await reopen([saved('get_usage', { duration_ms: 40 }), saved('recall_memory', { duration_ms: 60 })])
  const step = reply.getByRole('button', { name: /^Step/, expanded: false })
  expect(step).toHaveAccessibleName('Step · Recall memory +1 more')

  await userEvent.setup().click(step)
  expect(rowTexts()).toEqual(['Get token usage', 'Recall memory'])
})

it('keeps the failed action and its reason behind the disclosure, then describes the action', async () => {
  const reply = await reopen([USAGE, { ...RECALL, status: 'error', error: 'The folder is missing.' }])
  const step = reply.getByRole('button', { name: /^Step/, expanded: false })
  expect(step).toHaveAccessibleName('Step failed · 80ms')
  expect(reply.queryByText(MOVE, { exact: false })).not.toBeInTheDocument()

  await userEvent.setup().click(step)
  expect(rowTexts()).toEqual([READ, MOVE])
  expect(reply.getByText('The folder is missing.')).toBeVisible()
})

it('claims neither a count nor a time while the page before this reply is not loaded', async () => {
  const reply = await reopen([USAGE, RECALL], true)
  expect(reply.getByRole('button', { name: /^Step/, expanded: false })).toHaveAccessibleName(`Step · ${MOVE}`)
})

it('shows the same line and rows in the single-message view', async () => {
  useChatPreferencesStore.setState({ detailLevel: 'normal' })
  const message: ChatMessage = {
    id: REPLY, session_id: SID, role: 'assistant', content: '', timestamp: at(0), status: 'done',
    tool_calls: [
      { id: 'a', tool: 'get_usage', params: {}, status: 'success', activity_description: READ, started_at: at(100), duration_ms: 40 },
      { id: 'b', tool: 'recall_memory', params: {}, status: 'success', activity_description: MOVE, started_at: at(120), duration_ms: 60 },
    ],
  }
  renderWithQuery(<MessageItem message={message} />)
  const step = screen.getByRole('button', { name: /^Step/, expanded: false })
  expect(step).toHaveAccessibleName(`Step · ${MOVE} +1 more · 80ms`)

  await userEvent.setup().click(step)
  expect(rowTexts()).toEqual([READ, MOVE])
})
