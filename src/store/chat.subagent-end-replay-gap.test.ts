// chat.subagent-end-replay-gap.test.ts — #2094 (from the #2095 handback-swap
// investigation, REPORT-inv.md Q4/Q5).
//
// subagent_end was the one span frame the live reducer did NOT park when its
// subagent_start was missing: applySubagentEnd warned
// "subagent_end received for unknown span_id" and dropped the end outright,
// while subagent_message/subagent_state parked their update in
// SessionChatState.pendingSpanUpdatesBySpanId and it was applied once the
// start arrived. A client that attached live-only (history failed to load —
// the parallel history-500 lane) has no spans at all, so every delegation's
// end was dropped and the helper stayed "running" forever; a replay that
// delivers the end before the start did the same.
//
// Fix: an orphan subagent_end parks in the SAME bounded pending map (same
// PENDING_SPAN_UPDATE_CAP) and is applied by subagent_start — the span is
// created already terminal, with the end's own status, reason and final
// result, and the span index entry is released exactly as the live end path
// releases it (settleHistorySpans reads an absent entry as "ended").

import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { act } from 'react'
import { useChatStore } from './chat'
import { useSessionStore } from './session'

const TEST_SESSION_ID = 'end-replay-gap-test-session'

function resetStores() {
  act(() => {
    useChatStore.getState().clearStreamingState()
    useChatStore.setState({
      sessionsById: {},
      messages: [],
      isStreaming: false,
      toolCalls: {},
      toolCallOrder: [],
      textAtToolCallStart: {},
      sessionTokens: 0,
      sessionCost: 0,
      isReplaying: false,
      replayCompletedForSession: null,
      rateLimitEvent: null,
      lastUserMessageAt: null,
      cancelStage: null,
      lastReceivedEventTime: null,
    })
    useSessionStore.setState({
      activeSessionId: TEST_SESSION_ID,
      activeAgentId: null,
      activeAgentType: null,
    })
  })
}

beforeEach(resetStores)
afterEach(() => {
  vi.restoreAllMocks()
})

describe('ChatStore — subagent_end arriving before subagent_start (#2094)', () => {
  it('a live subagent_end before its span\'s subagent_start is applied as terminal once the start arrives — no unknown-span warning', () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    act(() => {
      useChatStore.getState().appendMessage({
        id: 'asst-end-gap',
        role: 'assistant',
        content: 'Working...',
        timestamp: new Date().toISOString(),
        status: 'streaming',
        isStreaming: true,
      })
    })

    // The end arrives FIRST — no span exists yet for 'span-end-gap'.
    // Before the fix: warned "unknown span_id" and dropped the frame.
    act(() => {
      useChatStore.getState().handleFrame({
        type: 'subagent_end',
        span_id: 'span-end-gap',
        status: 'success',
        duration_ms: 4321,
        final_result: 'audit complete: 3 findings',
        agent_id: 'agent-child',
        session_id: TEST_SESSION_ID,
      })
    })

    act(() => {
      useChatStore.getState().handleFrame({
        type: 'subagent_start',
        span_id: 'span-end-gap',
        parent_call_id: 'call-end-gap',
        task_label: 'audit',
        agent_id: 'agent-child',
        session_id: TEST_SESSION_ID,
      })
    })

    const state = useChatStore.getState()
    const asstMsg = state.messages.find((m) => m.id === 'asst-end-gap')
    const span = asstMsg!.spans!.find((s) => s.spanId === 'span-end-gap')
    if (!span || span.status === 'running') throw new Error(`span should be terminal with the end's own data, got ${JSON.stringify(span)}`)
    expect(span.status).toBe('success')
    expect(span.durationMs).toBe(4321)
    expect(span.finalResult).toBe('audit complete: 3 findings')
    // The old behavior warned "subagent_end received for unknown span_id" and
    // dropped the frame; the park path must warn about the replay gap instead.
    expect(warn.mock.calls.some((call) => String(call[0]).includes('unknown span_id'))).toBe(false)
    expect(warn.mock.calls.some((call) => String(call[0]).includes('parked as a pending update'))).toBe(true)
    // The pending entry — including the parked end — is consumed once applied.
    expect(state.sessionsById[TEST_SESSION_ID]?.pendingSpanUpdatesBySpanId?.['span-end-gap']).toBeUndefined()
    // The span index no longer holds the ended span — settleHistorySpans
    // reads an absent entry as "ended: nothing applies after an end".
    expect(state.sessionsById[TEST_SESSION_ID]?.spanBySpanId?.['span-end-gap']).toBeUndefined()
  })

  it('a parked subagent_state plus an end with a reason settle the span terminal once the start arrives', () => {
    act(() => {
      useChatStore.getState().appendMessage({
        id: 'asst-end-gap2',
        role: 'assistant',
        content: 'Working...',
        timestamp: new Date().toISOString(),
        status: 'streaming',
        isStreaming: true,
      })
    })

    // The child's running state beats its start (replay gap), then the end
    // cancels it — both park on the same span_id and apply together.
    act(() => {
      useChatStore.getState().handleFrame({
        type: 'subagent_state',
        span_id: 'span-end-gap2',
        state: 'running',
        created_at: '2026-01-01T00:00:01.000Z',
        session_id: TEST_SESSION_ID,
      })
      useChatStore.getState().handleFrame({
        type: 'subagent_end',
        span_id: 'span-end-gap2',
        status: 'cancelled',
        reason: 'parent_cancelled',
        duration_ms: 250,
        agent_id: 'agent-child',
        session_id: TEST_SESSION_ID,
      })
    })

    act(() => {
      useChatStore.getState().handleFrame({
        type: 'subagent_start',
        span_id: 'span-end-gap2',
        parent_call_id: 'call-end-gap2',
        task_label: 'audit',
        agent_id: 'agent-child',
        session_id: TEST_SESSION_ID,
      })
    })

    const state = useChatStore.getState()
    const asstMsg = state.messages.find((m) => m.id === 'asst-end-gap2')
    const span = asstMsg!.spans!.find((s) => s.spanId === 'span-end-gap2')
    if (!span || span.status === 'running') throw new Error(`span should be terminal with the end's own data, got ${JSON.stringify(span)}`)
    expect(span.status).toBe('cancelled')
    expect(span.reason).toBe('parent_cancelled')
    expect(span.durationMs).toBe(250)
    // The parked 'running' lifecycle is settled by the end under the SAME
    // rule the live end path uses (LIFECYCLE_FOR_END): cancelled → stopped.
    expect(span.lifecycleState).toBe('stopped')
    // Both parked frames consumed together.
    expect(state.sessionsById[TEST_SESSION_ID]?.pendingSpanUpdatesBySpanId?.['span-end-gap2']).toBeUndefined()
  })

  it('an end whose subagent_start never arrives stays parked and never creates a span', () => {
    act(() => {
      useChatStore.getState().appendMessage({
        id: 'asst-end-orphan',
        role: 'assistant',
        content: 'Working...',
        timestamp: new Date().toISOString(),
        status: 'streaming',
        isStreaming: true,
      })
    })

    act(() => {
      useChatStore.getState().handleFrame({
        type: 'subagent_end',
        span_id: 'span-end-orphan',
        status: 'error',
        duration_ms: 0,
        session_id: TEST_SESSION_ID,
      })
    })

    const state = useChatStore.getState()
    // No span drawn anywhere — an end alone never opens one.
    expect(state.messages.every((m) => !m.spans?.length)).toBe(true)
    // No placeholder assistant row was opened either — still just our own.
    expect(state.messages).toHaveLength(1)
    // The end stays parked, waiting for a start that may still arrive; the
    // PENDING_SPAN_UPDATE_CAP bounds the map if it never does.
    expect(state.sessionsById[TEST_SESSION_ID]?.pendingSpanUpdatesBySpanId?.['span-end-orphan']?.endStatus).toBe('error')
  })

  it('an end arriving for an EXISTING span still terminalizes it in place — live path unchanged', () => {
    act(() => {
      useChatStore.getState().appendMessage({
        id: 'asst-live-end',
        role: 'assistant',
        content: 'Working...',
        timestamp: new Date().toISOString(),
        status: 'streaming',
        isStreaming: true,
      })
    })

    act(() => {
      useChatStore.getState().handleFrame({
        type: 'subagent_start',
        span_id: 'span-live-end',
        parent_call_id: 'call-live-end',
        task_label: 'audit',
        agent_id: 'agent-child',
        session_id: TEST_SESSION_ID,
      })
    })
    act(() => {
      useChatStore.getState().handleFrame({
        type: 'subagent_end',
        span_id: 'span-live-end',
        status: 'timeout',
        duration_ms: 5000,
        session_id: TEST_SESSION_ID,
      })
    })

    const state = useChatStore.getState()
    const asstMsg = state.messages.find((m) => m.id === 'asst-live-end')
    const span = asstMsg!.spans!.find((s) => s.spanId === 'span-live-end')
    if (!span || span.status === 'running') throw new Error(`span should be terminal with the end's own data, got ${JSON.stringify(span)}`)
    expect(span.status).toBe('timeout')
    expect(span.durationMs).toBe(5000)
    expect(state.sessionsById[TEST_SESSION_ID]?.spanBySpanId?.['span-live-end']).toBeUndefined()
  })
})

// F1 (#2094 review fix round 2, pta): after a parked end was applied by the
// first start, a duplicate/replayed start for the same span id appended a
// SECOND record marked running — bucketHasSpan checks only the ACTIVE index
// (spanBySpanId), and the end path releases that entry when it terminalizes
// a span (settlement reads an absent entry as "ended"). The same hole has
// existed on the ordinary path (start → end → duplicate start) since the
// index was introduced. Duplicate protection is now terminal-aware: a start
// for a span id this bucket already holds a record for is ignored — the
// finished record is kept with its status/result/duration, no new record, no
// pending slot, and the finished span stays out of the active index.
describe('ChatStore — duplicate subagent_start after the span finished (F1, fix round 2)', () => {
  it('end -> start -> duplicate start: exactly one span for that id, finished, no running duplicate, no pending slot', () => {
    act(() => {
      useChatStore.getState().appendMessage({
        id: 'asst-dup-after-parked',
        role: 'assistant',
        content: 'Working...',
        timestamp: new Date().toISOString(),
        status: 'streaming',
        isStreaming: true,
      })
    })

    // 1. The end beats its start and parks (live-only attach / replay gap).
    act(() => {
      useChatStore.getState().handleFrame({
        type: 'subagent_end',
        span_id: 'span-dup-after-parked',
        status: 'success',
        duration_ms: 4321,
        final_result: 'audit complete: 3 findings',
        agent_id: 'agent-child',
        session_id: TEST_SESSION_ID,
      })
    })
    // 2. The first start applies the parked end — span created terminal.
    act(() => {
      useChatStore.getState().handleFrame({
        type: 'subagent_start',
        span_id: 'span-dup-after-parked',
        parent_call_id: 'call-dup-after-parked',
        task_label: 'audit',
        agent_id: 'agent-child',
        session_id: TEST_SESSION_ID,
      })
    })
    // 3. The duplicate/replayed start (e.g. the second tab's snapshot copy
    // racing the live emit, #823) arrives after the span is finished.
    act(() => {
      useChatStore.getState().handleFrame({
        type: 'subagent_start',
        span_id: 'span-dup-after-parked',
        parent_call_id: 'call-dup-after-parked',
        task_label: 'audit',
        agent_id: 'agent-child',
        seq: 9,
        session_id: TEST_SESSION_ID,
      })
    })

    const state = useChatStore.getState()
    const asstMsg = state.messages.find((m) => m.id === 'asst-dup-after-parked')
    const matches = asstMsg!.spans!.filter((s) => s.spanId === 'span-dup-after-parked')
    // Exactly one span — the duplicate must not have appended a second
    // record marked running.
    expect(matches).toHaveLength(1)
    const span = matches[0]
    if (span.status === 'running') throw new Error(`the kept span should be the finished one, got ${JSON.stringify(span)}`)
    // The finished record kept the end's own data.
    expect(span.status).toBe('success')
    expect(span.durationMs).toBe(4321)
    expect(span.finalResult).toBe('audit complete: 3 findings')
    // No pending terminal slot left over.
    expect(state.sessionsById[TEST_SESSION_ID]?.pendingSpanUpdatesBySpanId?.['span-dup-after-parked']).toBeUndefined()
    // The finished span stays out of the active index.
    expect(state.sessionsById[TEST_SESSION_ID]?.spanBySpanId?.['span-dup-after-parked']).toBeUndefined()
  })

  it('start -> end -> duplicate start: exactly one span for that id, finished, no running duplicate, no pending slot', () => {
    act(() => {
      useChatStore.getState().appendMessage({
        id: 'asst-dup-after-live-end',
        role: 'assistant',
        content: 'Working...',
        timestamp: new Date().toISOString(),
        status: 'streaming',
        isStreaming: true,
      })
    })

    // 1. Ordinary live path: start creates the running span, the end
    // terminalizes it in place.
    act(() => {
      useChatStore.getState().handleFrame({
        type: 'subagent_start',
        span_id: 'span-dup-after-live-end',
        parent_call_id: 'call-dup-after-live-end',
        task_label: 'audit',
        agent_id: 'agent-child',
        session_id: TEST_SESSION_ID,
      })
    })
    act(() => {
      useChatStore.getState().handleFrame({
        type: 'subagent_end',
        span_id: 'span-dup-after-live-end',
        status: 'timeout',
        duration_ms: 5000,
        agent_id: 'agent-child',
        session_id: TEST_SESSION_ID,
      })
    })
    // 2. A duplicate/replayed start arrives after the span is finished.
    act(() => {
      useChatStore.getState().handleFrame({
        type: 'subagent_start',
        span_id: 'span-dup-after-live-end',
        parent_call_id: 'call-dup-after-live-end',
        task_label: 'audit',
        agent_id: 'agent-child',
        seq: 11,
        session_id: TEST_SESSION_ID,
      })
    })

    const state = useChatStore.getState()
    const asstMsg = state.messages.find((m) => m.id === 'asst-dup-after-live-end')
    const matches = asstMsg!.spans!.filter((s) => s.spanId === 'span-dup-after-live-end')
    expect(matches).toHaveLength(1)
    const span = matches[0]
    if (span.status === 'running') throw new Error(`the kept span should be the finished one, got ${JSON.stringify(span)}`)
    expect(span.status).toBe('timeout')
    expect(span.durationMs).toBe(5000)
    expect(state.sessionsById[TEST_SESSION_ID]?.pendingSpanUpdatesBySpanId?.['span-dup-after-live-end']).toBeUndefined()
    expect(state.sessionsById[TEST_SESSION_ID]?.spanBySpanId?.['span-dup-after-live-end']).toBeUndefined()
  })
})
