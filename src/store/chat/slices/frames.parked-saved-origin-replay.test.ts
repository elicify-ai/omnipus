// #1229 saved-origin replay variant (R5-delta finding F3, checker report
// 2026-12-18): the sibling frames.parked-start-no-result.test.ts covers the
// no-origin arm only — a start frame WITHOUT history_origin, stopped before
// replay completion. This file covers the saved-origin path a real replay of
// a PARKED AskUserQuestion takes: the start frame carries history_origin
// (what pkg/gateway/history_page_carriers.go::historyFactOrigin stamps on
// every entry-derived carrier — the wire position, the source record's own
// id and its own write time), and the replay terminator (a done frame with
// only frames_emitted) bakes the stranded call onto its owning assistant
// message (frames.ts done case, FX-E / ADR-082 D9, via
// src/store/chat/session.ts::bakeToolCallsByOwner).
//
// Oracle (#1229, CA ruling 06:26Z 16 Dec 2026): a parked card is WAITING, not
// failed — before and after the bake. Every expected value is derived, none
// read off the store's output:
//   - status 'running': a start with NO result frame is in progress (the
//     replay carrier withholds the result frame for a parked call);
//   - savedFromHistory true and savedAt = the source record's OWN write time
//     (frames.ts::runningToolCallFromStart origin arm): the origin's
//     timestamp IS that record's write time (historyFactOrigin fills it from
//     the record), so it is staged here once as ASSISTANT_STAMP on both the
//     replay_message row and the origin — never a store output, never the
//     wall clock;
//   - label 'Running...': src/lib/toolStatusConfig.tsx
//     getToolBadgeStatusConfig case 'running', pinned independently in
//     src/lib/toolStatusConfig.test.tsx (the running and error label rows).
// The position selector is built by the shared fixtures' pos() helper (a
// valid wire form by construction — HistoryEntryOrigin.position's regex).
import { describe, it, expect, beforeEach } from 'vitest'
import { act } from 'react'
import { useChatStore } from '../../chat'
import { useSessionStore } from '../../session'
import { getToolBadgeStatusConfig } from '../../../lib/toolStatusConfig'
import { pos } from '../../../../tests/chat-history-paging/fixtures'

const SID = 'sess-parked-saved-origin'
const CALL = 'ask-park-saved-1'
const OWNER = 'm-asst'
const TURN = 'mia-turn-1'
// The saved assistant record's own write time — the single source for the
// origin's timestamp (historyFactOrigin fills it from the record), hence the
// only legitimate expected savedAt.
const ASSISTANT_STAMP = '2026-12-16T06:00:01Z'

describe('chat store: replay of a parked AskUserQuestion saved on history (origin-bearing start, replay completion bakes it)', () => {
  beforeEach(() => {
    act(() => {
      useChatStore.setState({
        sessionsById: {},
        messages: [],
        isStreaming: false,
        isReplaying: false,
        toolCalls: {},
        toolCallOrder: [],
        textAtToolCallStart: {},
      })
      useSessionStore.setState({ activeSessionId: SID })
    })
  })

  it('bakes the saved-origin call onto its owner as running with its record write time, badge reads "Running...", not "Failed"', () => {
    act(() => {
      const chat = useChatStore.getState()
      chat.handleFrame({
        type: 'replay_message', id: 'm-user', role: 'user', content: 'please deploy the feature',
        timestamp: '2026-12-16T06:00:00Z', session_id: SID,
      })
      chat.handleFrame({
        type: 'replay_message', id: OWNER, role: 'assistant', content: 'Let me confirm the scope first.',
        agent_id: 'mia', turn_id: TURN, timestamp: ASSISTANT_STAMP, session_id: SID,
      })
      // The saved parked call's replay: a start frame WITH its history origin
      // (position, the record's id, the record's write time — historyFactOrigin)
      // and NO result frame.
      chat.handleFrame({
        type: 'tool_call_start', call_id: CALL, tool: 'AskUserQuestion', agent_id: 'mia',
        params: { questions: [] }, session_id: SID,
        history_origin: { position: pos(2), entry_id: OWNER, turn_id: TURN, timestamp: ASSISTANT_STAMP },
      })
    })

    // While the replay is still open, the saved origin is already recorded on
    // the live call.
    const live = useChatStore.getState().toolCalls[CALL]
    expect(live, 'the parked call must still have a chip (a stored row)').toBeDefined()
    expect(live?.status, 'a parked start with no result is in progress, not an error').toBe('running')
    expect(live?.savedFromHistory, 'the saved origin marks the call as coming from history').toBe(true)
    expect(live?.savedAt, 'savedAt is the record own write time carried by the origin').toBe(ASSISTANT_STAMP)

    // Replay completion: the replay terminator (done with only frames_emitted)
    // bakes the stranded call onto its owning assistant message.
    act(() => {
      useChatStore.getState().handleFrame({ type: 'done', session_id: SID, stats: { frames_emitted: 3 } })
    })

    const baked = useChatStore.getState().messagesById[OWNER]?.tool_calls?.find((call) => call.id === CALL)
    expect(baked, 'the parked call is baked onto its owning assistant message').toBeDefined()
    expect(baked?.status, 'the baked waiting call is running, never error/failed').toBe('running')
    expect(baked?.savedFromHistory, 'the bake keeps the saved origin').toBe(true)
    expect(baked?.savedAt, 'the bake keeps the record write time').toBe(ASSISTANT_STAMP)

    // What the person reads after a restart/reload: the badge config for the
    // baked call's stored status.
    const badge = getToolBadgeStatusConfig(baked!.status as 'running' | 'success' | 'error' | 'cancelled')
    expect(badge.label, 'toolStatusConfig.tsx case running').toBe('Running...')
    expect(badge.label, 'toolStatusConfig.tsx case error is the red chip #1229 reports').not.toBe('Failed')
  })
})
