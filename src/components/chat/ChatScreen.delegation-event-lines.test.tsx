/**
 * Event lines in the chat thread.
 * AC-8: [open] on a line in the thread navigates to the child session.
 * AC-9: verbose chat still renders a delegate call as a badge.
 * AC-10 render half: refusal reason, no [open].
 * AC-5 render half: non-verbose, a status call renders a name-only line, no badge
 * and no event line (S-65).
 */
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, within, act, cleanup } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import * as React from 'react'
import { useChatStore, makeBucketMessages } from '@/store/chat'
import type { ChatMessage } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { useConnectionStore } from '@/store/connection'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import type { DelegationEvent } from '@/lib/delegationEvents.types'

const mockNavigate = vi.fn()
const eventBox = vi.hoisted(() => ({ current: [] as DelegationEvent[] }))

import { MockButton, MockTextarea } from '@/test/assistantUiMock'
vi.mock('@assistant-ui/react', async () => (await import('@/test/assistantUiMock')).createAssistantUiMock({
  ThreadPrimitive: {
    Viewport: React.forwardRef(
              (
                { children, className, style, 'data-testid': testId }: {
                  children?: React.ReactNode
                  className?: string
                  style?: React.CSSProperties
                  'data-testid'?: string
                },
                ref: React.Ref<HTMLDivElement>,
              ) => React.createElement('div', { ref, className, style, 'data-testid': testId }, children),
            ),
  },
  ComposerPrimitive: {
    Input: (props: Record<string, unknown>) =>
              React.createElement(MockTextarea, { ...props, 'data-testid': 'composer-input'}),
    Send: ({ children, className, 'data-testid': testId }: { children?: React.ReactNode; className?: string; 'data-testid'?: string }) =>
              React.createElement(MockButton, { type: 'button', className, 'data-testid': testId ?? 'chat-send', children: children}),
    AddAttachment: ({ children, className }: { children?: React.ReactNode; className?: string }) =>
              React.createElement(MockButton, { type: 'button', className, 'data-testid': 'add-attachment', children: children}),
  },
  AttachmentPrimitive: {
    Root: ({ children }: { children?: React.ReactNode }) => React.createElement('div', {}, children),
    Remove: ({ children }: { children?: React.ReactNode }) => React.createElement(MockButton, { type: 'button', children: children}),
  },
  useMessage: () => ({ id: 'msg_streaming', role: 'assistant', status: { type: 'running' }, content: [] }),
  useAttachment: vi.fn(() => ({ id: 'att', name: 'file.txt', contentType: 'text/plain', status: { type: 'complete' }, content: [] })),
}))

vi.mock('@tanstack/react-query', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-query')>()
  return {
    ...actual,
    useQuery: (opts: { queryKey?: readonly unknown[] }) => ({ data: queryDataWithEmptyHistory(opts?.queryKey), isError: false, refetch: vi.fn() }),
    useMutation: () => ({ mutate: vi.fn(), isPending: false }),
    useQueryClient: () => ({ invalidateQueries: vi.fn(), removeQueries: vi.fn() }),
  }
})

vi.mock('@tanstack/react-router', () => ({
  useRouter: () => ({ navigate: vi.fn() }),
  useSearch: () => ({}),
  useNavigate: () => mockNavigate,
  Link: ({ children }: { children: React.ReactNode }) => children,
}))

import { emptyHistoryPage, queryDataWithEmptyHistory, type HistoryReadPort } from '../../../tests/chat-history-paging/legacy-fixtures'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchAgents: vi.fn().mockResolvedValue([]),
    fetchSessionMessages: vi.fn<HistoryReadPort>(async (sessionId) => emptyHistoryPage(sessionId)),
    fetchAboutInfo: vi.fn().mockResolvedValue({ preview_port: 5001 }),
    createSession: vi.fn(),
    uploadFiles: vi.fn(),
    fetchProviders: vi.fn().mockResolvedValue([]),
    isApiError: vi.fn().mockReturnValue(false),
    fetchCommands: vi.fn().mockResolvedValue([]),
    fetchSkills: vi.fn().mockResolvedValue([]),
  }
})

vi.mock('./historical-markdown', () => ({
  HistoricalMessageMarkdown: ({ content }: { content: string }) =>
    React.createElement('div', { 'data-testid': 'historical-markdown' }, content),
}))
vi.mock('@/assets/logo/omnipus-avatar.svg?url', () => ({ default: 'omnipus-avatar.svg' }))
vi.mock('./RateLimitIndicator', () => ({ RateLimitIndicator: () => null }))
vi.mock('./tools/BrowserTool', () => ({ isReplayBrowserToolName: () => false, BrowserToolReplayBlock: () => null }))
vi.mock('./tools/WebServeUI', () => ({ WebServeBlock: () => null }))
vi.mock('./markdown-text', () => ({ MarkdownText: () => React.createElement('div', {}) }))
vi.mock('./composer/ModelPicker', () => ({ ModelPicker: () => null }))
vi.mock('./composer/TokenCounter', () => ({ TokenCounter: () => null }))
vi.mock('@/lib/memory-observer', () => ({
  startMemoryObserver: () => ({ dispose: vi.fn(), getCurrentSnapshot: vi.fn() }),
  addMemoryObserver: () => () => {},
  getCurrentSnapshot: () => ({ usedJSHeapSizeBytes: null, level: 'ok', supported: false }),
}))

vi.mock('./useChatDelegationEvents', () => ({
  useChatDelegationEvents: () => eventBox.current,
}))

import { ChatScreen } from './ChatScreen'

const SID = 'test-session-delegation-lines'

function message(id: string, content: string, tool?: ChatMessage['tool_calls']): ChatMessage {
  return {
    id,
    role: 'assistant',
    content,
    timestamp: '2026-09-25T00:00:00.000Z',
    status: 'done',
    tool_calls: tool,
  }
}

function seed(messages: ChatMessage[]) {
  const bucket = makeBucketMessages(messages)
  act(() => {
    useChatStore.setState((s) => ({
      ...s,
      sessionsById: {
        [SID]: {
          ...((s.sessionsById ?? {})[SID] ?? {}),
          ...bucket,
          isStreaming: false,
          isReplaying: false,
          replayCompletedForSession: SID,
          toolCalls: {},
          toolCallOrder: [],
          textAtToolCallStart: {},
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
      isStreaming: false,
      isReplaying: false,
      replayCompletedForSession: SID,
    }))
  })
}

beforeEach(() => {
  mockNavigate.mockClear()
  eventBox.current = []
  useConnectionStore.setState({
    isConnected: true,
    liteMode: false,
    reconnectPhase: null,
    reconnectAttempt: 0,
    connectionError: null,
    connection: null,
  })
  vi.unstubAllGlobals()
  // PlainMessageList, so a finished message is in the DOM without virtualizer geometry.
  ;(globalThis as { ResizeObserver?: unknown }).ResizeObserver = undefined
  useSessionStore.setState({ activeSessionId: SID, activeAgentId: 'agent-1' })
  act(() => {
    useChatStore.getState().resetSession()
    useChatPreferencesStore.setState({ detailLevel: 'normal' })
  })
})

afterEach(() => {
  vi.unstubAllGlobals()
})

async function renderScreen() {
  await act(async () => {
    render(<ChatScreen />)
  })
}

describe('ChatScreen delegation event lines', () => {
  it('places lines after their anchor message, in time order, and unanchored lines at the end', async () => {
    seed([message('m1', 'First answer'), message('m2', 'Second answer')])
    eventBox.current = [
      { id: 'late', kind: 'finished', sessionId: SID, at: 20, anchorMessageId: 'm1', agentName: 'Mia', title: 'Later', childSessionId: 'c-late' },
      { id: 'early', kind: 'delegated', sessionId: SID, at: 10, anchorMessageId: 'm1', agentName: 'Mia', title: 'Earlier', childSessionId: 'c-early' },
      { id: 'tail', kind: 'bash_launched', sessionId: SID, at: 5, command: 'npm test' },
    ]
    await renderScreen()

    const first = screen.getByText('First answer')
    const early = screen.getByText('Delegated to Mia · Earlier')
    const late = screen.getByText('Mia finished · Later')
    const second = screen.getByText('Second answer')
    const tail = screen.getByText('Running in background · npm test')
    const following = Node.DOCUMENT_POSITION_FOLLOWING
    expect(first.compareDocumentPosition(early) & following).toBeTruthy()
    expect(early.compareDocumentPosition(late) & following).toBeTruthy()
    expect(late.compareDocumentPosition(second) & following).toBeTruthy()
    expect(second.compareDocumentPosition(tail) & following).toBeTruthy()
  })

  it('AC-8: [open] on a thread line navigates to that child session', async () => {
    const user = userEvent.setup()
    seed([message('m1', 'Done')])
    eventBox.current = [
      { id: 'fin', kind: 'finished', sessionId: SID, at: 1, anchorMessageId: 'm1', agentName: 'Ray', title: 'Ship it', childSessionId: 'child-ray' },
    ]
    await renderScreen()
    await user.click(screen.getByRole('button', { name: '[open]' }))
    expect(mockNavigate).toHaveBeenCalledWith({
      to: '/sessions/$sessionId',
      params: { sessionId: 'child-ray' },
    })
  })

  it('AC-10: a refusal line in the thread shows its reason and no [open]', async () => {
    seed([message('m1', 'I tried')])
    eventBox.current = [
      { id: 'openable', kind: 'delegated', sessionId: SID, at: 1, anchorMessageId: 'm1', agentName: 'Mia', title: 'Try', childSessionId: 'child-mia' },
      { id: 'nope', kind: 'refused', sessionId: SID, at: 2, reason: 'unknown skill' },
    ]
    await renderScreen()
    // Non-vacuity: this thread can render [open], so the refusal's lack of one is real.
    expect(screen.getAllByRole('button', { name: '[open]' })).toHaveLength(1)
    const refusal = screen.getByText('Delegation refused · unknown skill').closest('[data-testid="delegation-event-line"]')
    expect(refusal).not.toBeNull()
    expect(within(refusal as HTMLElement).queryByRole('button', { name: '[open]' })).toBeNull()
  })

  it('AC-9: verbose chat still renders a delegate run as a badge', async () => {
    act(() => {
      useChatPreferencesStore.setState({ detailLevel: 'verbose' })
    })
    seed([
      message('m1', 'Delegating.', [
        {
          id: 'tc-run',
          tool: 'delegate',
          params: { action: 'run', task: 'do X' },
          status: 'success',
          result: { ok: true },
        },
      ]),
    ])
    await renderScreen()
    expect(document.querySelector('[data-testid="tool-call-badge"][data-tool="delegate"]')).not.toBeNull()
  })

  it('AC-5 render half: non-verbose, a status call renders a name-only line, no badge and no event line', async () => {
    const statusCall = {
      id: 'tc-status',
      tool: 'delegate',
      params: { action: 'status' },
      status: 'success' as const,
      result: { ok: true },
    }
    // Non-vacuity for the badge: the same call renders a badge once verbose is on.
    act(() => {
      useChatPreferencesStore.setState({ detailLevel: 'verbose' })
    })
    seed([message('m-verbose', 'Polling.', [statusCall])])
    await renderScreen()
    expect(document.querySelector('[data-testid="tool-call-badge"][data-tool="delegate"]')).not.toBeNull()
    cleanup()

    // Non-vacuity for the line: this screen does render a line when an event exists.
    act(() => {
      useChatPreferencesStore.setState({ detailLevel: 'normal' })
    })
    eventBox.current = [
      { id: 'shown', kind: 'delegated', sessionId: SID, at: 1, anchorMessageId: 'm-line', agentName: 'Mia', title: 'Real', childSessionId: 'c1' },
    ]
    seed([message('m-line', 'A real event.')])
    await renderScreen()
    expect(screen.getByTestId('delegation-event-line')).toBeInTheDocument()
    cleanup()

    eventBox.current = []
    seed([message('m-status', 'Just a poll.', [statusCall])])
    await renderScreen()
    expect(document.querySelector('[data-testid="tool-call-badge"][data-tool="delegate"]')).toBeNull()
    expect(document.querySelector('[data-testid="tool-call-compact-line"][data-tool="delegate"]')).not.toBeNull()
    expect(screen.queryByTestId('delegation-event-line')).toBeNull()
  })

  it('places the delegated line between the text before the call and the text after it, with finished directly after', async () => {
    const before = "I'll hand this to the worker."
    const after = 'The worker has finished. All done.'
    const call = {
      id: 'call-wire',
      tool: 'delegate',
      params: { action: 'run', label: 'Wire the gate' },
      status: 'success' as const,
      result: { ok: true },
      textOffset: before.length,
    }
    const msg = message('m-inline', before + after, [call] as NonNullable<ChatMessage['tool_calls']>)
    msg.spans = [
      {
        spanId: 'span-wire',
        parentCallId: 'call-wire',
        taskLabel: 'Wire the gate',
        status: 'success',
        durationMs: 10,
        childSessionId: 'child-gp',
      },
    ]
    seed([msg])
    eventBox.current = [
      {
        id: 'finished:span-wire',
        kind: 'finished',
        sessionId: SID,
        at: 2,
        anchorMessageId: 'm-inline',
        agentName: 'General Purpose',
        title: 'Wire the gate',
        childSessionId: 'child-gp',
      },
      {
        id: 'delegated:span-wire',
        kind: 'delegated',
        sessionId: SID,
        at: 1,
        anchorMessageId: 'm-inline',
        agentName: 'General Purpose',
        title: 'Wire the gate',
        childSessionId: 'child-gp',
      },
    ]
    await renderScreen()

    const beforeEl = screen.getByText(before)
    const delegated = screen.getByText('Delegated to General Purpose · Wire the gate')
    const finished = screen.getByText('General Purpose finished · Wire the gate')
    const afterEl = screen.getByText(after)
    const following = Node.DOCUMENT_POSITION_FOLLOWING
    expect(beforeEl.compareDocumentPosition(delegated) & following).toBeTruthy()
    expect(delegated.compareDocumentPosition(finished) & following).toBeTruthy()
    expect(finished.compareDocumentPosition(afterEl) & following).toBeTruthy()
  })

  it('keeps a live line after the bubble when its call has a snapshot but no tool part', async () => {
    // The live path is the virtualized list. The other tests in this file turn
    // ResizeObserver off so they stay on the replay list.
    class StubResizeObserver {
      observe() {}
      unobserve() {}
      disconnect() {}
    }
    ;(globalThis as { ResizeObserver?: unknown }).ResizeObserver = StubResizeObserver

    const msg = message('m-live', "I'll hand this to the worker.")
    msg.isStreaming = true
    msg.spans = [
      {
        spanId: 'span-live',
        parentCallId: 'call-live',
        taskLabel: 'Wire the gate',
        status: 'running',
      },
    ]
    const bucket = makeBucketMessages([msg])
    const snapshots = { 'call-live': "I'll hand this to the worker." }
    act(() => {
      useChatStore.setState((s) => ({
        ...s,
        sessionsById: {
          [SID]: {
            ...((s.sessionsById ?? {})[SID] ?? {}),
            ...bucket,
            isStreaming: true,
            isReplaying: false,
            replayCompletedForSession: SID,
            toolCalls: {},
            toolCallOrder: [],
            textAtToolCallStart: snapshots,
            sessionTokens: 0,
            sessionCost: 0,
            rateLimitEvent: null,
            lastUserMessageAt: null,
            cancelStage: null,
            lastReceivedEventTime: null,
            trimmedCount: 0,
          },
        },
        messages: [msg],
        isStreaming: true,
        isReplaying: false,
        replayCompletedForSession: SID,
        textAtToolCallStart: snapshots,
      }))
    })
    eventBox.current = [
      {
        id: 'delegated:span-live',
        kind: 'delegated',
        sessionId: SID,
        at: 1,
        anchorMessageId: 'm-live',
        agentName: 'General Purpose',
        title: 'Wire the gate',
        childSessionId: 'child-gp',
      },
    ]
    await renderScreen()

    const anchor = screen.getByTestId('streaming-message-anchor')
    const lines = screen.getAllByText('Delegated to General Purpose · Wire the gate')
    expect(lines).toHaveLength(1)
    const position = anchor.compareDocumentPosition(lines[0])
    // After the bubble, not inside it. A missing part must not swallow the line.
    expect(position & Node.DOCUMENT_POSITION_CONTAINED_BY).toBe(0)
    expect(position & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })
})

// ── #2059 (visual audit F07), review round 1 ──────────────────────────────────
// Helper (delegation) lines and the still-working line are chat notices: they
// sit in the composer's centred column (ChatColumn: mx-auto, w-full,
// max-w-3xl), never the wider message column, on the plain list and on the
// live (virtualized) list alike. Their text keeps the composer card's 16 px
// edge: the inset is applied once between the column edge and the text.
// jsdom has no layout, so the oracle is the class contract (ChatColumn is the
// one place that width rule lives).
const NOTICE_INSET = 'px-[var(--space-3)]'
// Tailwind utilities that hide or clip text instead of wrapping it.
const LINE_CLIPPING = /(^|\s)(truncate|text-ellipsis|text-clip|whitespace-nowrap|whitespace-pre|overflow-hidden|overflow-x-hidden|overflow-clip|line-clamp-\d+|line-clamp-\[[^\]]*\])(?=\s|$)/

function expectInComposerColumn(row: HTMLElement, insets: number) {
  const column = row.closest<HTMLElement>('[data-chat-column]')
  expect(column, 'the notice sits in the chat column, not the message column').not.toBeNull()
  expect(column!.className.split(/\s+/)).toEqual(expect.arrayContaining(['mx-auto', 'w-full', 'max-w-3xl']))
  let found = 0
  for (let el: HTMLElement | null = row; el; el = el.parentElement) {
    if (el.className.split(/\s+/).includes(NOTICE_INSET)) found++
    if (el === column) break
  }
  expect(found, 'the 16 px text inset is applied exactly once').toBe(insets)
  expect(row.closest('[data-testid="assistant-message"], article'), 'a notice, not part of the reply').toBeNull()
}

function stillWorkingOn(messageId: string) {
  act(() => {
    useConnectionStore.setState({
      isConnected: false,
      reconnectPhase: 'gave_up',
      disconnectedAssistantMessageId: messageId,
    } as never)
  })
}

describe('#2059 — helper lines and the still-working line sit in the composer column', () => {
  afterEach(() => {
    useConnectionStore.setState({ disconnectedAssistantMessageId: null, isConnected: true, reconnectPhase: null } as never)
  })

  it('plain list: lines after a reply, lines at the end, and the still-working line', async () => {
    seed([message('m1', 'First answer'), message('m2', 'Second answer')])
    eventBox.current = [
      { id: 'after-m1', kind: 'delegated', sessionId: SID, at: 10, anchorMessageId: 'm1', agentName: 'Mia', title: 'Earlier', childSessionId: 'c-early' },
      { id: 'tail', kind: 'bash_launched', sessionId: SID, at: 5, command: 'npm test' },
    ]
    stillWorkingOn('m2')
    await renderScreen()

    const lines = screen.getAllByTestId('delegation-event-line')
    expect(lines, 'instrument: both lines rendered').toHaveLength(2)
    for (const line of lines) expectInComposerColumn(line, 1)
    const status = screen.getByTestId('assistant-connection-status')
    expect(status).toHaveTextContent("Connection lost. The rest of the answer appears when you're connected again.")
    expectInComposerColumn(status, 1)
  })

  it('a helper line inside a reply stays with its tool call and wraps its full text (hands-on round 2, VA-01)', async () => {
    // A line slotted under the tool call it reports on is part of that reply:
    // it stays in the reply, not in the composer column. A long sentence (a
    // refusal reason at 375 px) wraps onto further lines; nothing on its path
    // may clip it behind an ellipsis.
    const reason = 'unknown skill because the requested helper skill is not installed in this workspace'
    const call = {
      id: 'call-refused',
      tool: 'delegate',
      params: { action: 'run', label: 'Wire the gate' },
      status: 'success' as const,
      result: { ok: true },
      textOffset: 5,
    }
    const msg = message('m-reply', 'Start. Then more.', [call] as NonNullable<ChatMessage['tool_calls']>)
    msg.spans = [
      { spanId: 'span-refused', parentCallId: 'call-refused', taskLabel: 'Wire the gate', status: 'success', durationMs: 10, childSessionId: 'child-gp' },
    ]
    seed([msg])
    eventBox.current = [
      { id: 'delegated:span-refused', kind: 'delegated', sessionId: SID, at: 1, anchorMessageId: 'm-reply', agentName: 'General Purpose', title: 'Wire the gate', childSessionId: 'child-gp' },
      { id: 'refused-in-reply', kind: 'refused', sessionId: SID, at: 2, anchorMessageId: 'm-reply', reason },
    ]
    await renderScreen()

    const line = screen.getByText('Delegated to General Purpose · Wire the gate').closest<HTMLElement>('[data-testid="delegation-event-line"]')
    expect(line).not.toBeNull()
    expect(line!.closest('article'), 'instrument: the line is slotted inside the reply').not.toBeNull()
    expect(line!.closest('[data-chat-column]'), 'a line inside a reply is not a standalone notice').toBeNull()

    for (const row of screen.getAllByTestId('delegation-event-line')) {
      const text = row.querySelector('span')!
      expect(text.className, 'the line text opts in to wrapping long unbroken text').toMatch(/(^|\s)wrap-break-word(\s|$)/)
      for (let el: HTMLElement | null = text; el && el !== row.parentElement; el = el.parentElement) {
        expect(el.className, `no clipping utility on <${el.tagName.toLowerCase()}> of the line`).not.toMatch(LINE_CLIPPING)
      }
    }
    expect(screen.getByText(`Delegation refused · ${reason}`).textContent, 'the whole sentence is rendered').toBe(`Delegation refused · ${reason}`)
  })

  it('live list: lines after the streaming reply', async () => {
    class StubResizeObserver {
      observe() {}
      unobserve() {}
      disconnect() {}
    }
    ;(globalThis as { ResizeObserver?: unknown }).ResizeObserver = StubResizeObserver
    const live = message('msg_streaming', 'Working on it.')
    live.isStreaming = true
    live.status = 'streaming'
    const bucket = makeBucketMessages([live])
    act(() => {
      useChatStore.setState((s) => ({
        ...s,
        sessionsById: {
          [SID]: {
            ...((s.sessionsById ?? {})[SID] ?? {}),
            ...bucket,
            isStreaming: true,
            isReplaying: false,
            replayCompletedForSession: SID,
            toolCalls: {},
            toolCallOrder: [],
            textAtToolCallStart: {},
            sessionTokens: 0,
            sessionCost: 0,
            rateLimitEvent: null,
            lastUserMessageAt: null,
            cancelStage: null,
            lastReceivedEventTime: null,
            trimmedCount: 0,
          },
        },
        messages: [live],
        isStreaming: true,
        isReplaying: false,
        replayCompletedForSession: SID,
      }))
    })
    eventBox.current = [
      { id: 'live-line', kind: 'delegated', sessionId: SID, at: 1, anchorMessageId: 'msg_streaming', agentName: 'Ray', title: 'Ship it', childSessionId: 'child-ray' },
    ]
    await renderScreen()

    expect(screen.getByTestId('streaming-message-anchor'), 'instrument: the live list rendered the streaming reply').toBeInTheDocument()
    const line = screen.getByText('Delegated to Ray · Ship it').closest<HTMLElement>('[data-testid="delegation-event-line"]')
    expect(line).not.toBeNull()
    expectInComposerColumn(line!, 1)
  })

  it('live reply: the still-working line follows the reply, in the composer column', async () => {
    // The AssistantUI mock's ThreadPrimitive.Messages renders nothing, so the
    // live reply (AssistantMessage, the component ThreadPrimitive.Messages
    // draws for the streaming message) is rendered directly here.
    const live = message('msg_streaming', 'Working on it.')
    live.isStreaming = true
    live.status = 'streaming'
    seed([live])
    stillWorkingOn('msg_streaming')
    const { AssistantMessage } = await import('./ChatScreen')
    await act(async () => {
      render(<AssistantMessage />)
    })

    // Instrument: the live reply rendered its still-working line at all (the
    // mock's MessagePrimitive.Root keeps only className, so the reply root is
    // found by the row class it carries, not by its test id).
    const status = screen.getByTestId('assistant-connection-status')
    expect(status).toHaveTextContent("Connection lost. The rest of the answer appears when you're connected again.")
    expectInComposerColumn(status, 1)
    const replyRoot = document.querySelector('.group.flex')
    expect(replyRoot, 'instrument: the reply root rendered').not.toBeNull()
    expect(replyRoot!.contains(status), 'the still-working line follows the reply, not inside it').toBe(false)
  })
})
