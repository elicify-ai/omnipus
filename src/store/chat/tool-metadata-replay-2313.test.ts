// #2313: a newer copy of the same call wins replay without erasing metadata
// it does not carry. Neither replay path should create a second owner or call.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ServerFrame, ToolCallStartFrame } from '@/lib/api/generated/asyncapi-types'
import { queryClient } from '@/lib/queryClient'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import { entry, expectValidFrame, expectValidPage, page, pos, session, SID, snapshot } from '../../../tests/chat-history-paging/fixtures'
import { resetRealStores } from '../../../tests/l1-room-ui/harness'
import { abortHistoryReads } from './history'
import { useChatStore } from './store'

const CALL = 'replayed-metadata-call'
const AGENT = 'mia'
const STARTED_AT = '2026-12-29T08:00:00.100Z'
const PARAMS = { command: 'echo fixture', description: 'Original Bash argument' }
const RESULT = { text: 'fixture' }

beforeEach(() => {
  resetRealStores()
  useSessionStore.getState().setActiveSession(SID, AGENT)
  queryClient.setQueryData(['sessions'], [session()])
})

afterEach(() => {
  abortHistoryReads(SID)
  useConnectionStore.setState(useConnectionStore.getInitialState(), true)
  useChatStore.setState(useChatStore.getInitialState(), true)
  useSessionStore.setState(useSessionStore.getInitialState(), true)
  queryClient.clear()
  vi.unstubAllGlobals()
})

function bucket() {
  return useChatStore.getState().sessionsById[SID]
}

function deliver(frame: ServerFrame) {
  expectValidFrame(frame)
  useChatStore.getState().handleFrame(frame)
}

function start(overrides: Partial<ToolCallStartFrame> = {}): ToolCallStartFrame {
  return { type: 'tool_call_start', session_id: SID, agent_id: AGENT, call_id: CALL, tool: 'bash', params: { ...PARAMS }, ...overrides }
}

function expectOnlyOwner(owner: string) {
  expect(bucket().messageOrder, 'one displayed owner row').toStrictEqual([owner])
  expect(Object.keys(bucket().messagesById), 'no duplicate or hidden owner row').toStrictEqual([owner])
  expect(bucket().toolCallOrder, 'no duplicate queued row').toStrictEqual([])
  const calls = bucket().messagesById[owner]?.tool_calls
  expect(calls, 'one call attached to the original owner').toHaveLength(1)
  expect(calls?.[0]?.params, 'genuine Bash arguments, with no display metadata mixed in').toStrictEqual(PARAMS)
  return calls?.[0]
}

describe('#2313 same-occurrence tool metadata through replay', () => {
  it('preserves the baked start when snapshot projection prefers a newer description-only copy', () => {
    const owner = 'snapshot-tool-owner'
    const position = pos(1)
    const source = entry(1, {
      id: owner, role: 'assistant', content: '', type: 'tool_call',
      tool_calls: [{ id: CALL, tool: 'bash', parameters: { ...PARAMS }, status: 'error', content_state: 'full', started_at: STARTED_AT }],
    })
    const history = page([source], { rows: 1 })
    const origin = { position, entry_id: owner, timestamp: source.timestamp }
    const description = 'Read the fixture output'
    const header = snapshot(history)
    expectValidPage(history, [position], 1)

    deliver(header)
    deliver(start({ history_origin: origin, started_at: STARTED_AT }))
    deliver({ type: 'tool_call_result', session_id: SID, history_origin: origin, call_id: CALL, tool: 'bash', status: 'error', result: null })
    // History done bakes the selected occurrence and clears its live copy. The
    // next frames use the same source and ID but carry only the description of
    // the two optional metadata fields. This makes sourceProjection reconcile
    // both representations in one group, not merge two separate page rows.
    deliver({ type: 'done', session_id: SID })
    deliver(start({ history_origin: origin, activity_description: description }))
    deliver({ type: 'tool_call_result', session_id: SID, history_origin: origin, call_id: CALL, tool: 'bash', status: 'success', result: RESULT })
    deliver({ type: 'catch_up_complete', session_id: SID, mode: 'snapshot', boot_id: header.boot_id, seq: header.seq })

    expect(bucket().history.historyLoaded, 'instrument: snapshot was accepted').toBe(true)
    expect(bucket().toolCallOwnerMessageId?.[CALL]).toBe(owner)
    const projected = bucket().history.tailEntries
    // The latest tail stores the projected sources before display binding can
    // merge in another cached/live row and mask a sourceProjection loss.
    expect(projected.map(row => [row.id, row.historyPosition])).toStrictEqual([[owner, position]])
    expect(projected[0]?.tool_calls, 'the newer status/result and description still win').toMatchObject([
      { id: CALL, tool: 'bash', status: 'success', result: RESULT, activity_description: description },
    ])
    const owned = expectOnlyOwner(owner)
    expect(projected[0]?.tool_calls?.[0]?.started_at, 'projected source keeps the exact baked start').toBe(STARTED_AT)
    expect(owned?.started_at, 'rendered owner keeps the exact baked start').toBe(STARTED_AT)
  })

  it('keeps the baked start and offset when a metadata-free queued copy is coalesced into the same reply', () => {
    const owner = 'first-replayed-segment'
    const turn = 'metadata-replay-turn'
    const first = 'Checking.'
    function segment(id: string, content: string) {
      deliver({ type: 'replay_message', role: 'assistant', session_id: SID, id, agent_id: AGENT, turn_id: turn, content })
    }

    segment(owner, first)
    deliver(start({ started_at: STARTED_AT }))
    deliver({ type: 'tool_call_result', session_id: SID, call_id: CALL, tool: 'bash', status: 'error', result: null })
    segment('second-replayed-segment', 'Still checking.')
    expect(bucket().messagesById[owner]?.tool_calls).toMatchObject([
      { id: CALL, status: 'error', started_at: STARTED_AT, textOffset: first.length },
    ])

    deliver(start())
    deliver({ type: 'tool_call_result', session_id: SID, call_id: CALL, tool: 'bash', status: 'success', result: RESULT })
    // Like the re-bake fixture in chat.tool-call-offset.test.ts, model an older
    // bucket that still has this call queued but has lost its text snapshot.
    // Today's duplicate-start guard populates the live record, not its queue slot.
    useChatStore.setState(state => ({ sessionsById: {
      ...state.sessionsById,
      [SID]: { ...state.sessionsById[SID], toolCallOrder: [CALL] },
    } }))
    expect(bucket().toolCalls[CALL], 'instrument: the queued copy has the newer result').toMatchObject({ status: 'success', result: RESULT })
    expect(bucket().toolCalls[CALL]).not.toHaveProperty('started_at')
    expect(bucket().toolCalls[CALL]).not.toHaveProperty('activity_description')
    expect(bucket().textAtToolCallStart).not.toHaveProperty(CALL)
    expect(bucket().toolCallOwnerMessageId?.[CALL], 'instrument: both copies belong to the same reply').toBe(owner)

    segment('last-replayed-segment', 'Finished.')

    const owned = expectOnlyOwner(owner)
    expect(bucket().messagesById[owner]).toMatchObject({ agentId: AGENT, turnId: turn, status: 'done', content: 'Checking.\n\nStill checking.\n\nFinished.' })
    expect(bucket().toolCalls).toStrictEqual({})
    expect(owned, 'the queued outcome wins but retains the baked text offset').toMatchObject({ id: CALL, tool: 'bash', status: 'success', result: RESULT, textOffset: first.length })
    expect(owned?.started_at, 'coalesced call keeps the exact baked start').toBe(STARTED_AT)
  })
})
