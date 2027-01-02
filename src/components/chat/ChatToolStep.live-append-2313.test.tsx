import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'
import type { ServerFrame } from '@/lib/api/generated/asyncapi-types'
import { activeWorkspacesQueryOptions } from '@/lib/workspaceQueries'
import { useChatStore } from '@/store/chat'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useSessionStore } from '@/store/session'
import { emptyHistoryPage, type HistoryReadPort } from '../../../tests/chat-history-paging/legacy-fixtures'
import { VirtualAssistantMessageRow } from './ChatScreen'

// Keep the frame reducer, reply renderer, Step grouping and action rows real.
// Only the optional checklist recovery read needs a network stub.
vi.mock('@/lib/api/sessions', async (importOriginal) => ({
  ...await importOriginal<typeof import('@/lib/api/sessions')>(),
  fetchSessionMessages: vi.fn<HistoryReadPort>(async (sessionId) => emptyHistoryPage(sessionId)),
}))

const SESSION = 'session-step-live-append-2313'
const REPLY = 'reply-step-live-append-2313'
const TURN = 'turn-step-live-append-2313'
const ACTION_ROW = 'tool-call-compact-line'

function send(...frames: ServerFrame[]) {
  act(() => {
    for (const frame of frames) useChatStore.getState().handleFrame(frame)
  })
}

function start(callId: string, tool: string, params: Record<string, unknown> = {}): ServerFrame {
  return { type: 'tool_call_start', session_id: SESSION, call_id: callId, tool, params }
}

// PlainMessageList uses this row for in-flight replies. This is not the
// AssistantUI AssistantMessage / LiveToolStepGroup streaming renderer.
function FallbackReply() {
  const message = useChatStore((state) => state.messages.find(({ id }) => id === REPLY))
  if (!message) throw new Error('The token frame did not create the assistant reply')
  return <VirtualAssistantMessageRow message={message} liteMode={false} delegationEvents={[]} pairedReplyToIds={new Set()} />
}

afterEach(() => {
  cleanup()
  useChatStore.getState().resetSession()
  useSessionStore.setState(useSessionStore.getInitialState(), true)
  useChatPreferencesStore.setState(useChatPreferencesStore.getInitialState(), true)
})

it('keeps the same Normal Step expanded and focused when a call appends to its in-flight fallback reply', async () => {
  useSessionStore.setState({ activeSessionId: SESSION })
  useChatStore.getState().resetSession()
  useChatPreferencesStore.setState({ detailLevel: 'normal' })
  send(
    { type: 'token', session_id: SESSION, message_id: REPLY, turn_id: TURN, content: 'I will check the available context.' },
    start('usage', 'get_usage'),
  )

  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  client.setQueryData(['agents'], [])
  client.setQueryData(activeWorkspacesQueryOptions.queryKey, [])
  render(<QueryClientProvider client={client}><FallbackReply /></QueryClientProvider>)

  const article = screen.getByRole('article')
  expect(article).toHaveAttribute('data-message-id', REPLY)
  const reply = within(article)
  const step = reply.getByRole('button', { name: /^Step\b.*Get token usage/i, expanded: false })
  const user = userEvent.setup()
  await user.click(step)
  expect(step).toHaveAttribute('aria-expanded', 'true')
  expect(step).toHaveFocus()
  const initialAction = reply.getByTestId(ACTION_ROW)
  expect(initialAction).toHaveTextContent(/^Get token usage$/)
  expect(initialAction).toBeVisible()

  // No completion, narration or new reply between the two call starts.
  // Deliver the append through the store without remounting the reply.
  send(start('memory', 'recall_memory', { query: 'context' }))

  expect(screen.getByRole('article'), 'the append stays in the same reply').toBe(article)
  expect(reply.getByRole('button', { name: /^Step\b/i }), 'the only Step keeps its original toggle').toBe(step)
  expect(step, 'the append must not collapse the Step').toHaveAttribute('aria-expanded', 'true')
  expect(step, 'the append must not move keyboard focus').toHaveFocus()
  const actions = reply.getAllByTestId(ACTION_ROW)
  expect(actions.map((action) => action.textContent), 'the visible actions keep call-start order').toEqual([
    'Get token usage', 'Recall memory',
  ])
  for (const action of actions) expect(action).toBeVisible()
})
