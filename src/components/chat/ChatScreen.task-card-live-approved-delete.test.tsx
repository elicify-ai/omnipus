/**
 * ChatScreen.task-card-live-approved-delete.test.tsx — P5 (#2084, folded in
 * by the founder; the Mac finding is coordination/task-links-2084/mac-p3-p5/
 * README.md "P5").
 *
 * Seen on the Mac (once, on the validator): after Approve Once on delete_task
 * the LIVE turn showed a generic "Delete task · Done" row with no link; after
 * reopening, the semantic "I deleted the task" card showed. The reopened side
 * is covered (F1 rows and the a289c13ca fix); this file pins the LIVE side.
 *
 * Oracle (never the implementation):
 *  - docs/tasks.md L123: the chat shows "a short card instead of the raw
 *    tool result, both as it happens and when you reopen the chat later"; a
 *    delete's heading is "I deleted the task".
 *  - docs/tasks.md L133: "Every card for a create, an update, a start or a
 *    delete offers Open tasks, which opens the Tasks panel of the workspace
 *    the task is in, as reported back by the task tool ... cards without a
 *    schedule, and start and delete cards, have no Open calendar."
 *
 * The frames mirror the real live flow after an approval: tool_call_start,
 * the approval prompt (resolved by Approve Once), then the tool_call_result —
 * whose `result` is the tool's ForLLM string on the live wire
 * (pkg/agent/events.go::ToolExecEndPayload, "Result is the tool's ForLLM
 * content, forwarded to the browser via WebSocket"), i.e. the delete tool's
 * `{"deleted":"<id>","workspace_id":"<ws>"}` JSON (pkg/tools/task.go
 * ::TaskDeleteTool.Execute), with status "success".
 *
 * Fixture style reused from the F1-03/F1-04 harness (real ChatScreen, real
 * OmnipusRuntimeProvider, real chat store, real TaskToolUI; only the
 * WebSocket transport class, the REST fetch, the router Link and the
 * virtualizer metrics are stubbed; GenericToolCall is NOT mocked so a card
 * that regresses to the generic row is visible).
 */
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, act, screen, within } from '@testing-library/react'
import * as React from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { useMessagePartText } from '@assistant-ui/react'
import { useChatStore, makeBucketMessages } from '@/store/chat'
import type { ChatMessage } from '@/store/chat'
import { emptySessionState } from '@/store/chat/session'
import { useSessionStore } from '@/store/session'
import { useConnectionStore } from '@/store/connection'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useToolApprovalStore } from '@/store/toolApproval'
import type {
  ToolApprovalRequiredFrame,
  ToolCallResultFrame,
  ToolCallStartFrame,
} from '@/lib/api/generated/asyncapi-types'
import { OmnipusRuntimeProvider } from './OmnipusRuntimeProvider'

class ResizeObserverStub {
  observe() {}
  unobserve() {}
  disconnect() {}
}
vi.stubGlobal('ResizeObserver', ResizeObserverStub)
if (typeof Element !== 'undefined' && !Element.prototype.scrollIntoView) {
  Element.prototype.scrollIntoView = function () {}
}
if (typeof Element !== 'undefined' && !Element.prototype.scrollTo) {
  Element.prototype.scrollTo = function () {}
  Element.prototype.scrollBy = function () {}
}

vi.mock('@/lib/ws', () => ({
  WsConnection: class {
    connect() {}
    disconnect() {}
    send() {
      return false
    }
  },
  subscribeConnectionEvents: () => () => {},
}))
vi.mock('@/lib/memory-observer', () => ({
  startMemoryObserver: () => ({ dispose: vi.fn(), getCurrentSnapshot: vi.fn() }),
  addMemoryObserver: () => () => {},
  getCurrentSnapshot: () => ({ usedJSHeapSizeBytes: null, level: 'ok', supported: false }),
}))
vi.mock('@tanstack/react-router', async (importOriginal) => {
  const original = await importOriginal<typeof import('@tanstack/react-router')>()
  return {
    ...original,
    useRouter: () => ({ navigate: vi.fn() }),
    useSearch: () => ({}),
    Link: ({ to, params, search, children, ...rest }: {
      to?: unknown
      params?: Record<string, unknown>
      search?: Record<string, unknown>
      children?: React.ReactNode
    } & Record<string, unknown>) => {
      let href = typeof to === 'string' ? to : ''
      for (const [k, v] of Object.entries(params ?? {})) href = href.replace(`$${k}`, String(v))
      const searchEntries = Object.entries(search ?? {}).map(([k, v]) => [k, String(v)] as [string, string])
      const qs = searchEntries.length > 0 ? '?' + new URLSearchParams(searchEntries).toString() : ''
      return (
        <a href={href + qs} {...rest}>
          {children}
        </a>
      )
    },
  }
})
vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchAgents: vi.fn().mockResolvedValue([
      { id: 'agent-1', name: 'Mia', color: '#6E8BA8', icon: 'lightbulb', figure: 'Omnipus', role: 'general' },
    ]),
    fetchSessionMessages: vi.fn().mockResolvedValue({ session_id: 'x', messages: [], info: {} }),
    fetchCommands: vi.fn().mockResolvedValue([]),
    fetchSkills: vi.fn().mockResolvedValue([]),
    uploadFiles: vi.fn(),
    fetchProviders: vi.fn().mockResolvedValue([]),
  }
})
vi.mock('@/assets/logo/omnipus-avatar.svg?url', () => ({ default: 'omnipus-avatar.svg' }))
vi.mock('./RateLimitIndicator', () => ({ RateLimitIndicator: () => null }))
vi.mock('./ActivityBar', () => ({ ActivityBar: () => null }))
vi.mock('./composer/AgentPicker', () => ({ AgentPicker: () => null }))
vi.mock('./composer/ModelPicker', () => ({ ModelPicker: () => null }))
vi.mock('./composer/TokenCounter', () => ({ TokenCounter: () => null }))
vi.mock('./markdown-text', () => ({
  MarkdownText: () => {
    const { text } = useMessagePartText()
    return React.createElement('span', { 'data-testid': 'assistant-text' }, text)
  },
}))
// NOT mocked, on purpose: ./tools/GenericToolCall. The generic row the Mac
// saw must be the real one so the card's absence is visible.

import { ChatScreen } from './ChatScreen'

const SID = 'sess_p5_live_delete_ta'
const CALL_ID = 'call_p5_live_delete_ta_1'
const TASK_ID = 'task_9'
// The task's workspace AS THE RESULT REPORTS IT (L133: "as reported back by
// the task tool"); deliberately different from the chat's own workspace.
const RESULT_WORKSPACE = 'ws_9'

function Providers({ children }: { children: React.ReactNode }) {
  const queryClientRef = React.useRef<QueryClient | null>(null)
  if (!queryClientRef.current) {
    queryClientRef.current = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  }
  return (
    <QueryClientProvider client={queryClientRef.current}>
      <OmnipusRuntimeProvider>{children}</OmnipusRuntimeProvider>
    </QueryClientProvider>
  )
}

function seedSession(streaming: boolean): void {
  const messages: ChatMessage[] = [
    { id: `${SID}_user`, role: 'user', content: 'Please delete that task', timestamp: new Date().toISOString(), status: 'done' },
    {
      id: `${SID}_assistant`,
      role: 'assistant',
      content: 'On it.',
      timestamp: new Date().toISOString(),
      status: streaming ? 'streaming' : 'done',
      isStreaming: streaming,
      agentId: 'agent-1',
      turnId: 'turn-p5',
    },
  ]
  const bucket = makeBucketMessages(messages)
  useChatStore.setState((s) => ({
    ...s,
    sessionsById: {
      [SID]: {
        ...emptySessionState(),
        ...bucket,
        isStreaming: streaming,
        isReplaying: false,
        replayCompletedForSession: SID,
        toolCalls: {},
        toolCallOrder: [],
        textAtToolCallStart: {},
        toolCallOwnerMessageId: {},
        goalStatus: null,
        goalPills: {},
        sessionTokens: 0,
        sessionCost: 0,
        rateLimitEvent: null,
        lastUserMessageAt: null,
        cancelStage: null,
        lastReceivedEventTime: null,
        trimmedCount: 0,
      },
    },
    messages,
    isStreaming: streaming,
    isReplaying: false,
    replayCompletedForSession: SID,
    toolCalls: {},
    toolCallOrder: [],
    textAtToolCallStart: {},
    toolCallOwnerMessageId: {},
    goalStatus: null,
    goalPills: {},
    pendingAsk: null,
  }))
  useSessionStore.setState({ activeSessionId: SID, activeAgentId: 'agent-1' })
  useConnectionStore.setState({
    connection: null,
    isConnected: true,
    liteMode: false,
    connectionError: null,
    reconnectPhase: null,
    reconnectAttempt: 0,
  })
}

async function mount(): Promise<void> {
  await act(async () => {
    render(
      <Providers>
        <ChatScreen />
      </Providers>,
    )
  })
}

async function withVirtualizerMetrics(fn: () => Promise<void>) {
  const height = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'offsetHeight')
  const width = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'offsetWidth')
  Object.defineProperty(HTMLElement.prototype, 'offsetHeight', { configurable: true, get: () => 800 })
  Object.defineProperty(HTMLElement.prototype, 'offsetWidth', { configurable: true, get: () => 800 })
  try {
    await fn()
  } finally {
    if (height) Object.defineProperty(HTMLElement.prototype, 'offsetHeight', height)
    if (width) Object.defineProperty(HTMLElement.prototype, 'offsetWidth', width)
  }
}

function startFrame(): ToolCallStartFrame {
  return { type: 'tool_call_start', session_id: SID, tool: 'delete_task', call_id: CALL_ID, params: { task_id: TASK_ID } }
}

// The live result is the ForLLM JSON string (ToolExecEndPayload.Result), not
// an object and not the persisted {text} envelope.
function approvedResultFrame(): ToolCallResultFrame {
  return {
    type: 'tool_call_result',
    session_id: SID,
    tool: 'delete_task',
    call_id: CALL_ID,
    result: JSON.stringify({ deleted: TASK_ID, workspace_id: RESULT_WORKSPACE }),
    status: 'success',
  }
}

const APPROVE_APPROVAL: ToolApprovalRequiredFrame = {
  type: 'tool_approval_required',
  approval_id: 'ap_p5_approve',
  tool_call_id: CALL_ID,
  tool_name: 'delete_task',
  args: { task_id: TASK_ID },
  agent_id: 'agent-1',
  session_id: SID,
  turn_id: 'turn-p5',
  expires_in_ms: 600000,
  // C-24/C-26: the card offers exactly the server's choices — the wire type
  // makes offered_actions required. delete_task is an always-ask tool, so no
  // time choice rides along.
  offered_actions: ['allow_once', 'deny', 'cancel'],
  allow_durations: [],
}

function sendFrames(frames: Array<ToolCallStartFrame | ToolCallResultFrame>): void {
  act(() => {
    for (const frame of frames) useChatStore.getState().handleFrame(frame)
  })
}

describe('P5 — an approved delete_task shows the "I deleted the task" card live, with Open tasks and no Open calendar', () => {
  beforeEach(() => {
    useToolApprovalStore.setState({ queue: [], resolvedIds: [] })
    useChatPreferencesStore.getState().setVerboseChatEnabled(false)
    act(() => {
      useChatStore.getState().resetSession()
    })
  })
  afterEach(() => {
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
    vi.stubGlobal('ResizeObserver', ResizeObserverStub)
  })

  it('Approve Once, the result arrives over the live socket: the semantic card renders live — not the generic row', async () => {
    seedSession(true)
    await withVirtualizerMetrics(async () => {
      await mount()
      sendFrames([startFrame()])
      // The approval prompt appears; the person presses Approve Once and the
      // resolution is confirmed.
      act(() => {
        useToolApprovalStore.getState().enqueue(APPROVE_APPROVAL)
      })
      act(() => {
        useToolApprovalStore.getState().markResolved('ap_p5_approve')
      })
      // The tool then runs; its tool_call_result frame arrives over the live
      // socket (status success, the ForLLM JSON string as the result).
      sendFrames([approvedResultFrame()])
      // The card settles one async tick after the frame (the same settle the
      // denial row needed); findByTestId waits for the settled card itself.
      await screen.findByTestId('task-tool-card')
    })
    const card = screen.getByTestId('task-tool-card')
    expect((within(card).getByTestId('task-tool-verb').textContent ?? '').trim()).toBe('I deleted the task')
    // L133: the delete card offers Open tasks, to the workspace the RESULT
    // reported (never the chat's own, never a guess).
    const open = within(card).getByTestId('task-tool-link-open')
    expect(open.getAttribute('href')).toContain(RESULT_WORKSPACE)
    expect(open.getAttribute('href')).toContain('panel=tasks')
    // L133: delete cards have no Open calendar.
    expect(within(card).queryAllByTestId('task-tool-link-calendar')).toEqual([])
    // The generic "Delete task · Done" row the Mac saw never appears.
    expect(screen.queryAllByTestId('tool-call-badge')).toEqual([])
    // A settled success is a card, not an alert.
    expect(screen.queryAllByRole('alert')).toEqual([])
  })
})
