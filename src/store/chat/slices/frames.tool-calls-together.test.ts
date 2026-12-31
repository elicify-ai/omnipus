// #2486 B12 (spec S2.3/R5, docs/internal/specs/2486-tool-calls-together.md).
//
// Reducer guard for a live, reloaded or caught-up chat tab: two tool calls
// from ONE model answer arrive as separate cards by call_id, keep reply order
// and their owning reply, and each result updates only its own call. These
// tests feed the real chat store the exact WebSocket frame sequence the live
// turn and the replay send (src/store/chat/slices/frames.ts). They drive no
// tool body: the two-bodies-at-once proof is end to end in
// tests/e2e/tool-calls-together.spec.ts.
//
// Oracle: spec "Chat: live, reload and a second tab" — each start is inserted
// once by call_id and records its owner; applyToolCallResultFrame updates the
// matching live or baked call; idle-armed busy clearing waits until no call
// is running; a caught-up tab shows every still-running call and never
// revives a terminal card. Badge labels come from
// src/lib/toolStatusConfig.tsx (running "Running...", success "Done",
// cancelled "Cancelled"), pinned independently in toolStatusConfig.test.tsx.
import { describe, it, expect, beforeEach } from 'vitest'
import { act } from 'react'
import { useChatStore } from '../../chat'
import { useSessionStore } from '../../session'
import { getToolBadgeStatusConfig } from '../../../lib/toolStatusConfig'
import { pos } from '../../../../tests/chat-history-paging/fixtures'

const SID = 'sess-tool-calls-together-2486'
const USER = 'm-user-together-2486'
const OWNER = 'm-assistant-together-2486'
const TURN = 'turn-together-2486'
const CALL_A = 'call-together-a-2486'
const CALL_B = 'call-together-b-2486'
const CALL_C = 'call-together-c-2486'

// The per-session state bucket holds the live call maps, the owning reply
// map and the idle-armed marks (the foreground projection omits the last two).
function sessionState() {
  const found = useChatStore.getState().sessionsById[SID]
  if (!found) throw new Error('No session state for the fixture session.')
  return found
}

describe('chat store: two tool calls from one answer (B12)', () => {
  beforeEach(() => {
    useSessionStore.setState({ activeSessionId: SID })
    act(() => { useChatStore.getState().resetSession() })
  })

  it('keeps interleaved calls by id', () => {
    act(() => {
      const chat = useChatStore.getState()
      chat.handleFrame({
        type: 'replay_message', id: USER, role: 'user', content: 'run both checks',
        timestamp: '2026-12-30T00:00:00Z', session_id: SID,
      })
      chat.handleFrame({
        type: 'replay_message', id: OWNER, role: 'assistant', content: 'Running both now.',
        agent_id: 'mia', turn_id: TURN, timestamp: '2026-12-30T00:00:01Z', session_id: SID,
      })
      chat.handleFrame({
        type: 'tool_call_start', call_id: CALL_A, tool: 'bash', agent_id: 'mia',
        params: { command: 'first' }, session_id: SID,
      })
      chat.handleFrame({
        type: 'tool_call_start', call_id: CALL_B, tool: 'bash', agent_id: 'mia',
        params: { command: 'second' }, session_id: SID,
      })
    })

    let state = sessionState()
    expect(state.toolCallOrder, 'both starts are kept in reply order, each id once').toEqual([CALL_A, CALL_B])
    expect(state.toolCalls[CALL_A]).toMatchObject({ id: CALL_A, call_id: CALL_A, tool: 'bash', status: 'running' })
    expect(state.toolCalls[CALL_B]).toMatchObject({ id: CALL_B, call_id: CALL_B, tool: 'bash', status: 'running' })
    expect(state.toolCallOwnerMessageId, 'both calls belong to the reply that issued them').toEqual({
      [CALL_A]: OWNER,
      [CALL_B]: OWNER,
    })
    expect(state.textAtToolCallStart, 'each call keeps the text it started after').toEqual({
      [CALL_A]: 'Running both now.',
      [CALL_B]: 'Running both now.',
    })
    expect(state.isStreaming, 'the busy flag is up while calls run').toBe(true)
    expect(Object.keys(state.idleArmedToolCalls ?? {}), 'the start from idle armed the busy flag').toEqual([CALL_A])

    // The second call finishes first: only its own card changes; the earlier
    // call stays running and the busy flag stays up.
    act(() => {
      useChatStore.getState().handleFrame({
        type: 'tool_call_result', call_id: CALL_B, tool: 'bash', status: 'success',
        result: 'second-result', duration_ms: 12, session_id: SID,
      })
    })
    state = sessionState()
    expect(state.toolCalls[CALL_B]).toMatchObject({ status: 'success', result: 'second-result', duration_ms: 12 })
    expect(state.toolCalls[CALL_A].status, 'the still-running call is untouched by its sibling result').toBe('running')
    expect(state.toolCallOrder, 'a result never reorders the calls').toEqual([CALL_A, CALL_B])
    expect(state.isStreaming, 'busy stays up while any call is still running').toBe(true)
    expect(Object.keys(state.idleArmedToolCalls ?? {}), 'the idle mark holds until the last running call ends').toEqual([CALL_A])

    // The first call ends: its result applies and the busy flag clears.
    act(() => {
      useChatStore.getState().handleFrame({
        type: 'tool_call_result', call_id: CALL_A, tool: 'bash', status: 'success',
        result: 'first-result', duration_ms: 20, session_id: SID,
      })
    })
    state = sessionState()
    expect(state.toolCalls[CALL_A]).toMatchObject({ status: 'success', result: 'first-result', duration_ms: 20 })
    expect(state.toolCallOrder).toEqual([CALL_A, CALL_B])
    expect(state.isStreaming, 'with no call running the idle-armed busy flag clears').toBe(false)
    expect(state.idleArmedToolCalls ?? {}, 'no idle mark is left once every call ended').toEqual({})

    // Turn end bakes both calls onto their owning reply, in reply order.
    act(() => {
      useChatStore.getState().handleFrame({ type: 'done', session_id: SID, turn_id: TURN })
    })
    state = sessionState()
    expect(state.messagesById[OWNER]?.tool_calls?.map((tc) => ({ id: tc.id, status: tc.status, result: tc.result }))).toEqual([
      { id: CALL_A, status: 'success', result: 'first-result' },
      { id: CALL_B, status: 'success', result: 'second-result' },
    ])
    expect(state.toolCalls, 'the live map is cleared after the bake').toEqual({})
    expect(state.toolCallOrder).toEqual([])
  })

  it('keeps one entry and its owner when a start or result frame is replayed', () => {
    act(() => {
      const chat = useChatStore.getState()
      chat.handleFrame({
        type: 'replay_message', id: USER, role: 'user', content: 'run both checks',
        timestamp: '2026-12-30T00:00:00Z', session_id: SID,
      })
      chat.handleFrame({
        type: 'replay_message', id: OWNER, role: 'assistant', content: 'Running both now.',
        agent_id: 'mia', turn_id: TURN, timestamp: '2026-12-30T00:00:01Z', session_id: SID,
      })
      chat.handleFrame({
        type: 'tool_call_start', call_id: CALL_A, tool: 'bash', agent_id: 'mia',
        params: { command: 'first' }, session_id: SID,
      })
      chat.handleFrame({
        type: 'tool_call_start', call_id: CALL_B, tool: 'bash', agent_id: 'mia',
        params: { command: 'second' }, session_id: SID,
      })
    })

    // A reconnect replays the same starts while both calls are still running.
    act(() => {
      const chat = useChatStore.getState()
      chat.handleFrame({
        type: 'tool_call_start', call_id: CALL_A, tool: 'bash', agent_id: 'mia',
        params: { command: 'first' }, session_id: SID,
      })
      chat.handleFrame({
        type: 'tool_call_start', call_id: CALL_B, tool: 'bash', agent_id: 'mia',
        params: { command: 'second' }, session_id: SID,
      })
    })
    let state = sessionState()
    expect(state.toolCallOrder, 'a replayed start does not add a second entry').toEqual([CALL_A, CALL_B])
    expect(Object.keys(state.toolCalls).sort(), 'no call is duplicated').toEqual([CALL_A, CALL_B])
    expect(state.toolCallOwnerMessageId).toEqual({ [CALL_A]: OWNER, [CALL_B]: OWNER })

    act(() => {
      useChatStore.getState().handleFrame({
        type: 'tool_call_result', call_id: CALL_B, tool: 'bash', status: 'success',
        result: 'second-result', duration_ms: 12, session_id: SID,
      })
    })
    // The reconnect replays B's start after B already ended: the stored
    // terminal state must not be downgraded back to running.
    act(() => {
      useChatStore.getState().handleFrame({
        type: 'tool_call_start', call_id: CALL_B, tool: 'bash', agent_id: 'mia',
        params: { command: 'second' }, session_id: SID,
      })
    })
    state = sessionState()
    expect(state.toolCalls[CALL_B]).toMatchObject({ status: 'success', result: 'second-result' })
    expect(state.toolCallOrder).toEqual([CALL_A, CALL_B])
    expect(Object.keys(state.toolCalls).sort()).toEqual([CALL_A, CALL_B])

    // Replayed results update the same entries once; the reply keeps one card
    // per call id in reply order after the bake.
    act(() => {
      const chat = useChatStore.getState()
      chat.handleFrame({
        type: 'tool_call_result', call_id: CALL_B, tool: 'bash', status: 'success',
        result: 'second-result', duration_ms: 12, session_id: SID,
      })
      chat.handleFrame({
        type: 'tool_call_result', call_id: CALL_A, tool: 'bash', status: 'success',
        result: 'first-result', duration_ms: 20, session_id: SID,
      })
      chat.handleFrame({
        type: 'tool_call_result', call_id: CALL_A, tool: 'bash', status: 'success',
        result: 'first-result', duration_ms: 20, session_id: SID,
      })
      chat.handleFrame({ type: 'done', session_id: SID, turn_id: TURN })
    })
    state = sessionState()
    expect(state.messagesById[OWNER]?.tool_calls?.map((tc) => ({ id: tc.id, status: tc.status }))).toEqual([
      { id: CALL_A, status: 'success' },
      { id: CALL_B, status: 'success' },
    ])
  })

  it('shows a still-running call and keeps a completed card after a replayed page', () => {
    act(() => {
      const chat = useChatStore.getState()
      chat.handleFrame({
        type: 'replay_message', id: USER, role: 'user', content: 'run both checks',
        timestamp: '2026-12-30T00:00:00Z', session_id: SID,
      })
      chat.handleFrame({
        type: 'replay_message', id: OWNER, role: 'assistant', content: 'Running both now.',
        agent_id: 'mia', turn_id: TURN, timestamp: '2026-12-30T00:00:01Z', session_id: SID,
      })
      // A caught-up tab's replay: call A has its saved end, call B is still
      // running (its start only).
      chat.handleFrame({
        type: 'tool_call_start', call_id: CALL_A, tool: 'bash', agent_id: 'mia',
        params: { command: 'first' }, session_id: SID,
        history_origin: { position: pos(2), entry_id: 'entry-a-start', turn_id: TURN, timestamp: '2026-12-30T00:00:01Z' },
      })
      chat.handleFrame({
        type: 'tool_call_result', call_id: CALL_A, tool: 'bash', status: 'success',
        result: 'first-result', duration_ms: 20, session_id: SID,
        history_origin: { position: pos(3), entry_id: 'entry-a-end', turn_id: TURN, timestamp: '2026-12-30T00:00:02Z' },
      })
      chat.handleFrame({
        type: 'tool_call_start', call_id: CALL_B, tool: 'bash', agent_id: 'mia',
        params: { command: 'second' }, session_id: SID,
        history_origin: { position: pos(4), entry_id: 'entry-b-start', turn_id: TURN, timestamp: '2026-12-30T00:00:02Z' },
      })
      chat.handleFrame({ type: 'done', session_id: SID, stats: { frames_emitted: 5 } })
    })

    const state = sessionState()
    const baked = state.messagesById[OWNER]?.tool_calls ?? []
    expect(baked.map((tc) => ({ id: tc.id, status: tc.status, result: tc.result }))).toEqual([
      { id: CALL_A, status: 'success', result: 'first-result' },
      { id: CALL_B, status: 'running', result: undefined },
    ])
    expect(state.toolCalls, 'the replay terminator bakes and clears the live map').toEqual({})
    expect(state.toolCallOrder).toEqual([])
    expect(getToolBadgeStatusConfig(baked[0].status as 'success').label, 'completed card stays done').toBe('Done')
    expect(getToolBadgeStatusConfig(baked[1].status as 'running').label, 'running card stays running').toBe('Running...')
  })

  it('never revives a cancelled call on a late start or result', () => {
    act(() => {
      const chat = useChatStore.getState()
      chat.handleFrame({
        type: 'replay_message', id: USER, role: 'user', content: 'run the check',
        timestamp: '2026-12-30T00:00:00Z', session_id: SID,
      })
      chat.handleFrame({
        type: 'replay_message', id: OWNER, role: 'assistant', content: 'Running the check.',
        agent_id: 'mia', turn_id: TURN, timestamp: '2026-12-30T00:00:01Z', session_id: SID,
      })
      chat.handleFrame({
        type: 'tool_call_start', call_id: CALL_C, tool: 'bash', agent_id: 'mia',
        params: { command: 'stopped' }, session_id: SID,
      })
      chat.handleFrame({
        type: 'tool_call_result', call_id: CALL_C, tool: 'bash', status: 'cancelled',
        result: 'stopped-result', session_id: SID,
      })
    })
    expect(sessionState().toolCalls[CALL_C]).toMatchObject({ status: 'cancelled', result: 'stopped-result' })

    // A late replay of the start and a late non-cancelled result must not
    // revive the cancelled card.
    act(() => {
      const chat = useChatStore.getState()
      chat.handleFrame({
        type: 'tool_call_start', call_id: CALL_C, tool: 'bash', agent_id: 'mia',
        params: { command: 'stopped' }, session_id: SID,
      })
      chat.handleFrame({
        type: 'tool_call_result', call_id: CALL_C, tool: 'bash', status: 'success',
        result: 'late-result', duration_ms: 9, session_id: SID,
      })
    })
    let state = sessionState()
    expect(state.toolCalls[CALL_C]).toMatchObject({ status: 'cancelled', result: 'stopped-result' })
    expect(state.toolCallOrder).toEqual([CALL_C])
    expect(Object.keys(state.toolCalls)).toEqual([CALL_C])
    expect(getToolBadgeStatusConfig(state.toolCalls[CALL_C].status as 'cancelled').label).toBe('Cancelled')

    act(() => {
      useChatStore.getState().handleFrame({ type: 'done', session_id: SID, turn_id: TURN })
    })
    state = sessionState()
    expect(state.messagesById[OWNER]?.tool_calls?.map((tc) => ({ id: tc.id, status: tc.status, result: tc.result }))).toEqual([
      { id: CALL_C, status: 'cancelled', result: 'stopped-result' },
    ])
  })
})
