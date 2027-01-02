// Oracle: #2059 round 7 (VA-01c follow-up) — a saved tool result reads the
// same after a reload as it did live. Live, a tool result frame carries the
// tool's text as a bare string. A saved history page carries the same text
// wrapped as { text: "<tool text>" } (plus error: true on a failure).
//
// Background command: the three entries below are copied from the validator
// instance's GET /sessions/{id}/messages response (Omnipus chat, 2026-12-04,
// background session b732eade). Live, that chat showed exactly two lines:
// "Running in background · sleep 2; echo done" and
// "sleep 2; echo done finished"; after a reload it showed none. The reload
// path here is the real one end to end: the REST page goes through the real
// fetchSessionMessages adapter into a store bucket, the real
// useDelegationEvents hook derives the lines, and the real
// DelegationEventLine renders them.
//
// Delegate run: the saved run result has the same { text } shape (validator
// history, Jim's chat: {"text": "{\"generation\":1,…,\"state\":\"running\"}"}).
// A queued run's state and its child session id are read from that text, so
// the saved and the live record must derive the same lines.
import { afterEach, describe, expect, it, vi } from 'vitest'
import * as React from 'react'
import { act, cleanup, render, renderHook } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { ToolCall } from '@/lib/api'
import { fetchSessionMessages } from '@/lib/api/sessions'
import { deriveDelegationEvents } from '@/lib/delegationEvents'
import type { DelegationSpanView } from '@/lib/delegationEvents'
import { useDelegationEvents } from '@/hooks/useDelegationEvents'
import { useChatStore, makeBucketMessages } from '@/store/chat'
import type { ChatMessage } from '@/store/chat/types'
import { DelegationEventLine } from './DelegationEventLine'
import { entry, page, SID } from '../../../tests/chat-history-paging/fixtures'

vi.mock('@tanstack/react-router', () => ({ useNavigate: () => vi.fn() }))

const LAUNCH = '{"sessionId":"b732eade","status":"running"}'
const POLL_RUNNING = '{"sessionId":"b732eade","status":"running"}'
const POLL_DONE = '{"sessionId":"b732eade","status":"done"}'
const READ_DONE = '{"sessionId":"b732eade","status":"done","output":"done\\n"}'
const LIVE_LINES = ['Running in background · sleep 2; echo done', 'sleep 2; echo done finished']

interface BashStep { id: string; at: string; params: Record<string, unknown>; text: string; duration: number }

const STEPS: BashStep[] = [
  { id: 'call_200565_0', at: '2026-12-04T05:12:02.00077Z', params: { command: 'sleep 2; echo done', run_in_background: true, timeout_seconds: 60 }, text: LAUNCH, duration: 365 },
  { id: 'call_194345_0', at: '2026-12-04T05:12:04.232252Z', params: { action: 'poll', session_id: 'b732eade' }, text: POLL_RUNNING, duration: 82 },
  { id: 'call_199489_0', at: '2026-12-04T05:12:05.683958Z', params: { action: 'poll', session_id: 'b732eade' }, text: POLL_DONE, duration: 83 },
  { id: 'call_200611_0', at: '2026-12-04T05:12:07.248955Z', params: { action: 'read', session_id: 'b732eade' }, text: READ_DONE, duration: 79 },
]

// The saved entries exactly as the validator's history page returned them.
function savedBashEntries() {
  return STEPS.map((step, index) => entry(index + 1, {
    id: step.id,
    type: 'tool_call',
    role: undefined,
    content: undefined,
    agent_id: 'omnipus',
    turn_id: 'omnipus-turn-13',
    timestamp: step.at,
    view_membership: 'chat',
    tool_calls: [{ id: step.id, tool: 'bash', status: 'success', duration_ms: step.duration, parameters: step.params, result: { text: step.text } }],
  } as never))
}

/** Seeds the session bucket the chat reads and returns the lines the real hook derives from it. */
function derivedLines(messages: ChatMessage[]) {
  act(() => {
    useChatStore.setState((s) => ({
      ...s,
      sessionsById: {
        ...s.sessionsById,
        [SID]: { ...(s.sessionsById?.[SID] ?? {}), ...makeBucketMessages(messages), toolCalls: {}, toolCallOrder: [], toolCallOwnerMessageId: {} },
      },
    }) as never)
  })
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  client.setQueryData(['agents'], [{ id: 'omnipus', name: 'Omnipus' }])
  const wrapper = ({ children }: { children: React.ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>
  const { result } = renderHook(() => useDelegationEvents(SID), { wrapper })
  return result.current
}

/** The words a sighted person reads on each line, without its visually hidden parts. */
function renderedTexts(events: ReturnType<typeof derivedLines>): string[] {
  return events.map((event) => {
    const { container, unmount } = render(<DelegationEventLine event={event} />)
    const copy = container.querySelector('[data-testid="delegation-event-line"]')?.cloneNode(true) as Element | undefined
    copy?.querySelectorAll('.sr-only').forEach((node) => node.remove())
    const text = copy?.textContent ?? ''
    unmount()
    return text
  })
}

/** The visually hidden type prefix of each line, outside any live region (§11.1). */
function hiddenPrefixes(events: ReturnType<typeof derivedLines>): string[][] {
  return events.map((event) => {
    const { container, unmount } = render(<DelegationEventLine event={event} />)
    const prefixes = Array.from(container.querySelectorAll('[data-testid="delegation-event-line"] .sr-only'))
      .filter((node) => !node.matches('[role="status"], [role="alert"], [aria-live]'))
      .map((node) => node.textContent?.trim() ?? '')
    unmount()
    return prefixes
  })
}

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

describe('#2059 VA-01c round 7 — a background command keeps its lines after a reload', () => {
  it('history/reload: the saved { text } results still yield "Running in background" and "finished"', async () => {
    vi.stubGlobal('fetch', async () => new Response(JSON.stringify(page(savedBashEntries())), { status: 200, headers: { 'Content-Type': 'application/json' } }))
    const history = await fetchSessionMessages(SID)
    expect(history.entries.map((row) => row.tool_calls?.[0]?.result), 'instrument: the adapter kept the saved envelopes as the SPA receives them').toEqual(STEPS.map((step) => ({ text: step.text })))

    const events = derivedLines(history.entries as ChatMessage[])
    expect(events.map((event) => event.kind), 'a launch line and a finished line, as live').toEqual(['bash_launched', 'bash_finished'])
    expect(renderedTexts(events), 'same sentences as live').toEqual(LIVE_LINES)
  })

  it('live control: the bare result strings yield the same two lines', () => {
    const live = STEPS.map((step) => ({
      id: `live-${step.id}`,
      role: 'assistant',
      content: '',
      timestamp: step.at,
      status: 'done',
      tool_calls: [{ id: step.id, tool: 'bash', status: 'success', params: step.params, result: step.text }],
    }) as ChatMessage)
    const events = derivedLines(live)
    expect(events.map((event) => event.kind)).toEqual(['bash_launched', 'bash_finished'])
    expect(renderedTexts(events)).toEqual(LIVE_LINES)
    // §11.2 delegation row: a launch is an information line, a finish a resolved one.
    expect(hiddenPrefixes(events)).toEqual([['Info:'], ['Resolved:']])
  })
})

describe('#2059 VA-01c round 7 — a delegate run reads the same from its saved result', () => {
  const RUN_TEXT = '{"generation":1,"is_3p":false,"session_id":"session_child_q","state":"queued"}\nQueued because the concurrency limit 1 is in use; queue position 1.'

  function runCall(result: unknown): ToolCall {
    return { id: 'run-q', tool: 'delegate', status: 'success', params: { action: 'run', agent_id: 'worker', label: 'Lamp inspection', task: 'Inspect the lamp' }, result }
  }

  function derive(result: unknown, span: Partial<DelegationSpanView>) {
    return deriveDelegationEvents({
      sessionId: 'parent-q',
      agentNames: { worker: 'General Purpose' },
      messages: [{
        id: 'm1',
        timestamp: '2026-12-04T05:00:00.000Z',
        toolCalls: [runCall(result)],
        spans: [{ spanId: 'span-q', parentCallId: 'run-q', taskLabel: 'Lamp inspection', agentId: 'worker', status: 'running', ...span } as DelegationSpanView],
      }],
    })
  }

  it('a queued run that has started reads "started" with its child session, saved or live', () => {
    const span = { lifecycleState: 'running', childSessionId: '' }
    const live = derive(RUN_TEXT, span)
    expect(live.map((event) => [event.kind, event.childSessionId]), 'instrument: live derives started with the child session').toEqual([['started', 'session_child_q']])
    expect(derive({ text: RUN_TEXT }, span), 'saved { text } result derives the same lines as live').toEqual(live)
  })

  it('a queued run that ended before it ran has no line, saved or live', () => {
    const span = { status: 'error', lifecycleState: 'failed', childSessionId: 'session_child_q' } as Partial<DelegationSpanView>
    expect(derive(RUN_TEXT, span), 'instrument: live derives no line').toEqual([])
    expect(derive({ text: RUN_TEXT }, span), 'saved { text } result derives no line either').toEqual([])
  })
})
