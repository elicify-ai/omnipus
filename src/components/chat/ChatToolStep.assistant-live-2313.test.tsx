import { AssistantRuntimeProvider, ThreadPrimitive } from '@assistant-ui/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import type { DelegationEvent } from '@/lib/delegationEvents.types'
import { useOmnipusRuntime } from '@/lib/omnipus-runtime'
import { queryClient } from '@/lib/queryClient'
import { activeWorkspacesQueryOptions } from '@/lib/workspaceQueries'
import { makeBucketMessages, useChatStore, type ChatMessage, type SessionChatState } from '@/store/chat'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import { useToolApprovalStore } from '@/store/toolApproval'
import { emptyHistoryPage, type HistoryReadPort } from '../../../tests/chat-history-paging/legacy-fixtures'
import { ReplyStatusFallbackProvider } from './AgentStatusIndicator'
import { AssistantMessage, StreamingDelegation } from './ChatScreen'

// Keep AssistantUI, the runtime adapter, the live reply, Step and event placement real.
// Stub the optional checklist history read and the event line's navigation edge.
vi.mock('@/lib/api/sessions', async (importOriginal) => ({
  ...await importOriginal<typeof import('@/lib/api/sessions')>(),
  fetchSessionMessages: vi.fn<HistoryReadPort>(async (sessionId) => emptyHistoryPage(sessionId)),
}))
vi.mock('@tanstack/react-router', async (importOriginal) => ({
  ...await importOriginal<typeof import('@tanstack/react-router')>(),
  useNavigate: () => vi.fn(),
}))

const SESSION = 'session-assistant-live-2313'
const TURN = 'turn-assistant-live-2313'
const EARLIER = 'assistant-earlier-2313'
const CURRENT = 'assistant-current-2313'
const TEXT = 'I am checking the available context.'
const TIMESTAMP = '2026-12-30T00:00:00Z'

type LiveCall = SessionChatState['toolCalls'][string]

function call(id: string, tool: string, overrides: Partial<LiveCall> = {}): LiveCall {
  return { id, call_id: id, tool, params: {}, status: 'running', ...overrides }
}

function seed(calls: LiveCall[], owners: Record<string, string>) {
  const earlier: ChatMessage = {
    id: EARLIER, role: 'assistant', content: 'Earlier context.', timestamp: TIMESTAMP, status: 'done',
  }
  const current: ChatMessage = {
    id: CURRENT, role: 'assistant', content: TEXT, timestamp: TIMESTAMP,
    status: 'streaming', isStreaming: true, turnId: TURN,
  }
  const messages = [earlier, current]
  const snapshots = Object.fromEntries(calls.map(({ id }) => [id, TEXT]))
  const projected = {
    toolCalls: Object.fromEntries(calls.map((entry) => [entry.id, entry])),
    toolCallOrder: calls.map(({ id }) => id),
    textAtToolCallStart: snapshots,
    isStreaming: true,
  }
  // Seed the adapter boundary directly: today's frame handlers normally stamp
  // an owner. Do not invent one to make the legacy/ownerless fixture pass.
  useChatStore.setState((state) => ({
    ...projected,
    messages,
    messagesById: { [EARLIER]: earlier, [CURRENT]: current },
    sessionsById: {
      ...state.sessionsById,
      [SESSION]: {
        ...state.sessionsById[SESSION],
        ...makeBucketMessages(messages),
        ...projected,
        activeTurnId: TURN,
        toolCallOwnerMessageId: owners,
      },
    },
  }))
  return { message: current, snapshots, owners }
}

function LiveTail({ fixture, events }: { fixture: ReturnType<typeof seed>; events: DelegationEvent[] }) {
  const runtime = useOmnipusRuntime()
  // Mirror the virtualized list's streaming-tail branch without depending on
  // DOM measurement or invoking PlainMessageList / VirtualAssistantMessageRow.
  return (
    <AssistantRuntimeProvider runtime={runtime}>
      <ReplyStatusFallbackProvider>
        <StreamingDelegation {...fixture} events={events}>
          <ThreadPrimitive.Root>
            <ThreadPrimitive.Viewport>
              <ThreadPrimitive.Messages>
                {({ message }) => message.id === CURRENT ? <AssistantMessage /> : null}
              </ThreadPrimitive.Messages>
            </ThreadPrimitive.Viewport>
          </ThreadPrimitive.Root>
        </StreamingDelegation>
      </ReplyStatusFallbackProvider>
    </AssistantRuntimeProvider>
  )
}

async function mount(fixture: ReturnType<typeof seed>, events: DelegationEvent[] = []) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  client.setQueryData(['agents'], [])
  client.setQueryData(activeWorkspacesQueryOptions.queryKey, [])
  render(<QueryClientProvider client={client}><LiveTail fixture={fixture} events={events} /></QueryClientProvider>)
  const row = await screen.findByTestId('assistant-message')
  expect(row).toHaveAttribute('data-message-id', CURRENT)
  expect(row, 'the current AssistantUI reply is still running').toHaveAttribute('data-status', 'running')
  return within(row)
}

function expectSharedLabel(reply: ReturnType<typeof within>, label: string) {
  const step = reply.getByRole('button', { name: /^Step\b/, expanded: false })
  expect.soft(step, 'collapsed Step working label').toHaveAccessibleName(`Step · ${label}`)
  expect.soft(reply.getByTestId('agent-status-text').textContent, 'reply indicator working label').toBe(label)
  return step
}

// AssistantUI's viewport observes content size; jsdom does not provide this API.
class ResizeObserverStub {
  observe() {}
  unobserve() {}
  disconnect() {}
}

let originalScrollTo: PropertyDescriptor | undefined

beforeEach(() => {
  vi.stubGlobal('ResizeObserver', ResizeObserverStub)
  originalScrollTo = Object.getOwnPropertyDescriptor(Element.prototype, 'scrollTo')
  Object.defineProperty(Element.prototype, 'scrollTo', { configurable: true, value: vi.fn() })
  useSessionStore.setState({ activeSessionId: SESSION })
  useChatStore.getState().resetSession()
  useChatPreferencesStore.setState({ detailLevel: 'normal' })
  useConnectionStore.setState({ ...useConnectionStore.getInitialState(), isConnected: true }, true)
  useToolApprovalStore.setState({ queue: [], resolvedIds: [] })
})

afterEach(() => {
  try {
    cleanup()
  } finally {
    if (originalScrollTo) Object.defineProperty(Element.prototype, 'scrollTo', originalScrollTo)
    else Reflect.deleteProperty(Element.prototype, 'scrollTo')
    vi.unstubAllGlobals()
  }
  queryClient.removeQueries({ queryKey: ['current-todo-history', SESSION] })
  useChatStore.getState().resetSession()
  useSessionStore.setState(useSessionStore.getInitialState(), true)
  useChatPreferencesStore.setState(useChatPreferencesStore.getInitialState(), true)
  useConnectionStore.setState(useConnectionStore.getInitialState(), true)
  useToolApprovalStore.setState(useToolApprovalStore.getInitialState(), true)
})

it('counts a visible ownerless live call attached to the current assistant in both working labels', async () => {
  const fixture = seed([call('ownerless', 'get_usage'), call('owned', 'recall_memory')], { owned: CURRENT })
  expect(fixture.owners).not.toHaveProperty('ownerless')
  const reply = await mount(fixture)

  const step = expectSharedLabel(reply, 'Get token usage +1 more')
  await userEvent.setup().click(step)
  expect(reply.getAllByTestId('tool-call-compact-line').map((line) => line.textContent)).toEqual([
    'Get token usage', 'Recall memory',
  ])
})

it('excludes foreign owners, saved and settled calls, and Normal-hidden calls from the working labels', async () => {
  const reply = await mount(seed([
    call('foreign', 'read_agent_metadata'),
    call('saved', 'recall_memory', { savedFromHistory: true }),
    call('settled', 'list_skills', { status: 'success', result: { skills: [] } }),
    call('hidden', 'show_to_user', { params: { path: 'hidden.txt' } }),
    call('owned', 'get_usage'),
  ], { foreign: EARLIER, saved: CURRENT, settled: CURRENT, hidden: CURRENT, owned: CURRENT }))

  const step = expectSharedLabel(reply, 'Get token usage')
  await userEvent.setup().click(step)
  expect(reply.getAllByTestId('tool-call-compact-line').map((line) => line.getAttribute('data-tool'))).toEqual([
    'recall_memory', 'list_skills', 'get_usage',
  ])
})

it('does not count a call slotted with an event as a running Step action', async () => {
  // Inject a derived event at the StreamingDelegation boundary. Pairing it
  // with an otherwise-eligible Normal status poll isolates event exclusion
  // from the visibility rule that already hides ordinary delegation calls.
  const poll = call('event-backed', 'delegate', { params: { action: 'status' } })
  const event: DelegationEvent = {
    id: `steered:${poll.id}`, kind: 'steered', sessionId: SESSION, anchorMessageId: CURRENT,
    agentName: 'Helper', at: Date.parse(TIMESTAMP),
  }
  const reply = await mount(seed([poll, call('owned', 'get_usage')], {
    [poll.id]: CURRENT, owned: CURRENT,
  }), [event])

  expect(reply.getByTestId('delegation-event-line')).toHaveAttribute('data-event-id', event.id)
  const step = expectSharedLabel(reply, 'Get token usage')
  await userEvent.setup().click(step)
  const body = document.getElementById(step.getAttribute('aria-controls') ?? '')
  if (!body) throw new Error('The expanded Step must have a controlled body')
  expect(within(body).getAllByTestId('tool-call-compact-line').map((line) => line.getAttribute('data-tool'))).toEqual(['get_usage'])
  expect(body).not.toContainElement(reply.getByTestId('delegation-event-line'))
})
