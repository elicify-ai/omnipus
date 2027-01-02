import { AssistantRuntimeProvider, ThreadPrimitive } from '@assistant-ui/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import type { TokenFrame, ToolCallResultFrame, ToolCallStartFrame } from '@/lib/api/generated/asyncapi-types'
import { useOmnipusRuntime } from '@/lib/omnipus-runtime'
import { queryClient } from '@/lib/queryClient'
import { activeWorkspacesQueryOptions } from '@/lib/workspaceQueries'
import { parseFrameSafe } from '@/lib/ws'
import { makeBucketMessages, useChatStore } from '@/store/chat'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import { useToolApprovalStore } from '@/store/toolApproval'
import { emptyHistoryPage, type HistoryReadPort } from '../../../tests/chat-history-paging/legacy-fixtures'
import { ReplyStatusFallbackProvider } from './AgentStatusIndicator'
import { AssistantMessage, StreamingDelegation } from './ChatScreen'

// Same AssistantUI streaming tail as ChatToolStep.assistant-live-2313. The
// only API stub is optional checklist history; the frame parser, store,
// runtime adapter, Step and reply status all run for real.
vi.mock('@/lib/api/sessions', async (importOriginal) => ({
  ...await importOriginal<typeof import('@/lib/api/sessions')>(),
  fetchSessionMessages: vi.fn<HistoryReadPort>(async (sessionId) => emptyHistoryPage(sessionId)),
}))

const SESSION = 'session-step-activity-description-2313'
const REPLY = 'reply-step-activity-description-2313'
const TURN = 'turn-step-activity-description-2313'
const CALL = 'call-step-activity-description-2313'
const TOOL = 'mcp_fixture_lookup'
const FALLBACK = 'Mcp fixture lookup'
const OWNED_ARGUMENT = 'Keep this genuine tool input'
// Already normalized/masked by the server at this boundary, not raw model text.
const DESCRIPTION = 'Checking [REDACTED] for matching records'
const TOKEN: TokenFrame = {
  type: 'token', session_id: SESSION, message_id: REPLY, turn_id: TURN, content: 'I will look for matching records.',
}

function start(params: Record<string, unknown>, activityDescription?: string): ToolCallStartFrame {
  return {
    type: 'tool_call_start', session_id: SESSION, call_id: CALL, tool: TOOL, params,
    ...(activityDescription === undefined ? {} : { activity_description: activityDescription }),
  }
}

function send(...frames: (TokenFrame | ToolCallStartFrame | ToolCallResultFrame)[]) {
  act(() => {
    for (const frame of frames) {
      const parsed = parseFrameSafe(JSON.stringify(frame))
      if (parsed?.type !== 'token' && parsed?.type !== 'tool_call_start' && parsed?.type !== 'tool_call_result') {
        throw new Error(`Generated WebSocket contract rejected ${frame.type}`)
      }
      useChatStore.getState().handleFrame(parsed)
    }
  })
}

function LiveTail() {
  const runtime = useOmnipusRuntime()
  const message = useChatStore((state) => state.messagesById[REPLY])
  const snapshots = useChatStore((state) => state.textAtToolCallStart)
  const owners = useChatStore((state) => state.sessionsById[SESSION]?.toolCallOwnerMessageId)
  if (!message) throw new Error('The token frame did not create the assistant reply')
  return (
    <AssistantRuntimeProvider runtime={runtime}>
      <ReplyStatusFallbackProvider>
        <StreamingDelegation message={message} snapshots={snapshots} owners={owners} events={[]}>
          <ThreadPrimitive.Root>
            <ThreadPrimitive.Viewport>
              <ThreadPrimitive.Messages>
                {({ message }) => message.id === REPLY ? <AssistantMessage /> : null}
              </ThreadPrimitive.Messages>
            </ThreadPrimitive.Viewport>
          </ThreadPrimitive.Root>
        </StreamingDelegation>
      </ReplyStatusFallbackProvider>
    </AssistantRuntimeProvider>
  )
}

async function mount() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  client.setQueryData(['agents'], [])
  client.setQueryData(activeWorkspacesQueryOptions.queryKey, [])
  render(<QueryClientProvider client={client}><LiveTail /></QueryClientProvider>)
  const row = await screen.findByTestId('assistant-message')
  expect(row).toHaveAttribute('data-message-id', REPLY)
  expect(row).toHaveAttribute('data-status', 'running')
  return within(row)
}

function expectSharedLabel(reply: ReturnType<typeof within>, label: string, phase: string) {
  const step = reply.getByRole('button', { name: /^Step\b/, expanded: false })
  expect.soft(step, `${phase}: the collapsed Normal Step`).toHaveAccessibleName(`Step · ${label}`)
  expect.soft(reply.getByTestId('agent-status-text').textContent, `${phase}: the working indicator`).toBe(label)
}

// AssistantUI's viewport needs these browser APIs; jsdom does not supply them.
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

it('uses the sanitized server description on both Normal surfaces, even after a later start for the same call omits it', async () => {
  send(TOKEN, start({ query: 'initial fixture' }, DESCRIPTION))
  const reply = await mount()
  expectSharedLabel(reply, DESCRIPTION, 'initial start')

  const newerParams = { query: 'newer fixture' }
  send(start(newerParams))
  const { toolCalls, toolCallOrder, sessionsById } = useChatStore.getState()
  expect(toolCallOrder, 'the duplicate frame did not create another occurrence').toStrictEqual([CALL])
  expect(sessionsById[SESSION]?.toolCallOwnerMessageId?.[CALL]).toBe(REPLY)
  expect(toolCalls[CALL], 'the newer live copy was selected, not ignored').toMatchObject({ status: 'running', params: newerParams })
  expectSharedLabel(reply, DESCRIPTION, 'newer start without display metadata')
})

it('retains the same description when the runtime selects a metadata-free live copy over a baked copy', async () => {
  send(TOKEN)
  // Model the replay overlap at the store/runtime seam. Keep the older copy
  // on this reply only; do not feed its metadata through the live reducer.
  useChatStore.setState((state) => {
    const bucket = state.sessionsById[SESSION]
    const owner = bucket.messagesById[REPLY]
    if (owner?.role !== 'assistant') throw new Error('Expected the seeded assistant reply')
    const baked = { id: CALL, tool: TOOL, status: 'running' as const, params: {}, activity_description: DESCRIPTION }
    const messages = [{ ...owner, tool_calls: [baked] }]
    const index = makeBucketMessages(messages)
    return { messages, messagesById: index.messagesById, sessionsById: { ...state.sessionsById, [SESSION]: { ...bucket, ...index } } }
  })
  const newerParams = { query: 'live fixture' }
  send(start(newerParams))

  const { toolCalls, sessionsById } = useChatStore.getState()
  expect(toolCalls[CALL], 'the owned live copy is running').toMatchObject({ id: CALL, status: 'running', params: newerParams })
  expect(toolCalls[CALL], 'only the baked copy carries the description').not.toHaveProperty('activity_description')
  expect(sessionsById[SESSION]?.toolCallOwnerMessageId?.[CALL]).toBe(REPLY)
  expect(sessionsById[SESSION]?.messagesById[REPLY]?.tool_calls?.map(({ id }) => id)).toStrictEqual([CALL])
  expectSharedLabel(await mount(), DESCRIPTION, 'same-occurrence baked/live overlap')
})

it.each([
  { source: 'no arguments', params: {} },
  { source: 'a tool-owned activity_description argument', params: { activity_description: OWNED_ARGUMENT } },
])('uses the readable tool name with $source and no server description', async ({ params }) => {
  send(TOKEN, start(params))
  const call = useChatStore.getState().toolCalls[CALL]
  expect(call?.params, 'the supplied arguments reach the real reducer unchanged').toStrictEqual(params)
  expect(call, 'the server did not provide synthetic display metadata').not.toHaveProperty('activity_description')
  expectSharedLabel(await mount(), FALLBACK, 'missing server description')
})

it('keeps the description, adds the time and describes the opened row once the action finishes in a still-active reply', async () => {
  send(TOKEN, start({ query: 'fixture' }, DESCRIPTION))
  const reply = await mount()
  send({
    type: 'tool_call_result', session_id: SESSION, call_id: CALL, tool: TOOL, status: 'success', result: 'Found',
    started_at: '2026-12-29T10:00:00.000Z', duration_ms: 6200,
  })
  const step = reply.getByRole('button', { name: /^Step\b/, expanded: false })
  expect(step).toHaveAccessibleName(`Step · ${DESCRIPTION} · 6.2s`)

  await userEvent.setup().click(step)
  expect(reply.getByTestId('tool-call-compact-line').textContent).toBe(DESCRIPTION)
})
