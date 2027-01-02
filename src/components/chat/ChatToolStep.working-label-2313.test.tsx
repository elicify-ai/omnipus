import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import type { ServerFrame } from '@/lib/api/generated/asyncapi-types'
import { queryClient } from '@/lib/queryClient'
import { activeWorkspacesQueryOptions } from '@/lib/workspaceQueries'
import { useChatStore } from '@/store/chat'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import { emptyHistoryPage, type HistoryReadPort } from '../../../tests/chat-history-paging/legacy-fixtures'
import { ReplyStatusFallbackProvider, THINKING_PHRASES } from './AgentStatusIndicator'
import { VirtualAssistantMessageRow } from './ChatScreen'

// Same live Normal rendering path as the live-append fixture. Only the
// optional checklist history read crosses a stubbed network boundary.
vi.mock('@/lib/api/sessions', async (importOriginal) => ({
  ...await importOriginal<typeof import('@/lib/api/sessions')>(),
  fetchSessionMessages: vi.fn<HistoryReadPort>(async (sessionId) => emptyHistoryPage(sessionId)),
}))

const SESSION = 'session-step-working-label-2313'
const REPLY = 'reply-step-working-label-2313'
const TURN = 'turn-step-working-label-2313'
const EARLIER_REPLY = 'earlier-reply-step-working-label-2313'
const EARLIER_TURN = 'earlier-turn-step-working-label-2313'

function send(...frames: ServerFrame[]) {
  act(() => {
    for (const frame of frames) useChatStore.getState().handleFrame(frame)
  })
}

function token(messageId: string, turnId: string, content: string): ServerFrame {
  return { type: 'token', session_id: SESSION, message_id: messageId, turn_id: turnId, content }
}

function start(tool: string, params: Record<string, unknown> = {}): ServerFrame {
  return { type: 'tool_call_start', session_id: SESSION, call_id: `call-${tool}`, tool, params }
}

function finish(tool: string, result: unknown): ServerFrame {
  return { type: 'tool_call_result', session_id: SESSION, call_id: `call-${tool}`, tool, result, status: 'success' }
}

function FallbackReply() {
  const message = useChatStore((state) => state.messages.find(({ id }) => id === REPLY))
  if (!message) throw new Error('The token frame did not create the assistant reply')
  return <VirtualAssistantMessageRow message={message} liteMode={false} delegationEvents={[]} pairedReplyToIds={new Set()} />
}

function renderReply() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  client.setQueryData(['agents'], [])
  client.setQueryData(activeWorkspacesQueryOptions.queryKey, [])
  render(
    <QueryClientProvider client={client}>
      <ReplyStatusFallbackProvider><FallbackReply /></ReplyStatusFallbackProvider>
    </QueryClientProvider>,
  )
  const article = screen.getByRole('article')
  expect(article).toHaveAttribute('data-message-id', REPLY)
  return within(article)
}

beforeEach(() => {
  useSessionStore.setState({ activeSessionId: SESSION })
  useChatStore.getState().resetSession()
  useChatPreferencesStore.setState({ detailLevel: 'normal' })
  useConnectionStore.setState({ ...useConnectionStore.getInitialState(), isConnected: true }, true)
})

afterEach(() => {
  cleanup()
  queryClient.removeQueries({ queryKey: ['current-todo-history', SESSION] })
  useChatStore.getState().resetSession()
  useSessionStore.setState(useSessionStore.getInitialState(), true)
  useChatPreferencesStore.setState(useChatPreferencesStore.getInitialState(), true)
  useConnectionStore.setState(useConnectionStore.getInitialState(), true)
})

it('shares the first visible running label and count, then hands off in call order without borrowing hidden or foreign calls', () => {
  // Start a real same-session call under an earlier reply. A new turn closes
  // that reply without assigning its still-unresolved call to the new one.
  send(
    token(EARLIER_REPLY, EARLIER_TURN, 'I started checking earlier context.'),
    start('read_agent_metadata'),
    token(REPLY, TURN, 'I will check the available context.'),
  )
  const bucket = useChatStore.getState().sessionsById[SESSION]
  expect(bucket.toolCallOwnerMessageId?.['call-read_agent_metadata']).toBe(EARLIER_REPLY)
  expect(bucket.toolCalls['call-read_agent_metadata']?.status).toBe('running')

  const reply = renderReply()
  const statusText = () => reply.getByTestId('agent-status-text').textContent
  const generic = statusText()
  expect.soft(THINKING_PHRASES, 'the earlier reply alone cannot supply a working label').toContain(generic)

  const step = () => reply.getByRole('button', { name: /^Step\b/i, expanded: false })
  const expectSharedLabel = (label: string) => {
    expect.soft(step(), `collapsed Step for ${label}`).toHaveAccessibleName(`Step · ${label}`)
    expect.soft(statusText(), `working indicator for ${label}`).toBe(label)
  }

  // The Normal-hidden call starts first: it must neither win nor count.
  send(start('show_to_user', { path: 'hidden-note.txt' }), start('get_usage'))
  expect(useChatStore.getState().toolCalls['call-show_to_user']?.status).toBe('running')
  expectSharedLabel('Get token usage')

  send(start('recall_memory', { query: 'context' }))
  expectSharedLabel('Get token usage +1 more')

  send(finish('get_usage', { tokens: 12 }))
  expectSharedLabel('Recall memory')

  send(finish('show_to_user', 'File shown'), finish('recall_memory', { memories: [] }))
  expect.soft(step()).toHaveAccessibleName('Step · Recall memory +1 more')
  expect.soft(statusText(), 'the still-active reply returns to its original generic phrase').toBe(generic)

  send({ type: 'done', session_id: SESSION, message_id: REPLY, turn_id: TURN })
  expect(reply.queryByTestId('reply-status-indicator')).not.toBeInTheDocument()
})

it('keeps an accepted checklist active form ahead of the visible running action', () => {
  send(token(REPLY, TURN, 'I will check the available context.'), start('get_usage'))
  const reply = renderReply()
  const activeForm = 'Preparing the usage summary'
  send(
    start('set_todos', {
      outcome: 'Prepare the usage summary',
      todos: [{ text: 'Prepare the usage summary', status: 'in_progress', active_form: activeForm }],
    }),
    finish('set_todos', 'Checklist saved'),
  )

  expect(useChatStore.getState().toolCalls['call-get_usage']?.status).toBe('running')
  expect(reply.getByRole('button', { name: 'Step · Get token usage', expanded: false })).toBeVisible()
  expect(reply.getByTestId('agent-status-text').textContent).toBe(activeForm)
})
