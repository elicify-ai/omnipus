// chat.system-lines.test.ts — notifications spec §7.5: the SystemLineFrame
// store path. RED (landing 2 UI): the chat store has no `system_line` case,
// so every frame below is silently dropped today — the first red of each test
// is the missing line, not a compile error.
//
// Oracles come from the SPEC ONLY (docs/internal/specs/notifications-spec.md):
//   - §7.5 transport: `{ type: system_line, session_id, seq, line,
//     history_origin? }` — seq for live hub-sequenced delivery, history_origin
//     on every entry-derived historical copy.
//   - §7.5 parity: live, reload and paged history render the same SystemLine
//     content; live `seq` and historical `history_origin` differ by design and
//     are not compared; "a line received live and again in history is shown
//     once — de-dup by line_id"; "a later line with replaces_line_id updates
//     the earlier line in place".
//   - §7.5 field table: line_id is the stable id a later line updates in
//     place; the client de-duplicates live and history copies by line_id.
//   - §11.1 technical-details bullet: details received live are kept in the
//     client store whatever the current level (not discarded at Normal).
//   - §11.2 Stop row: the Stop outcome line is targeted at the chat where Stop
//     was pressed (the SPA holds it in that session's list, not others').
//   - §11.2 record row + §7.5 min_level: the store KEEPS a verbose record line
//     whatever the current UI level — visibility is decided at render
//     (src/lib/detail-level.ts), never by discarding data.
//   - §7.5 last paragraph: client-only lines (browser↔server loss) never use
//     this carrier and never enter the persisted list.
//
// Store entry seam pinned by this test: `getSystemLines(sessionId)` on the
// store barrel returns that session's system lines in arrival order, each
// carrying the §7.5 component-props field set (every field kept per the CA
// ruling) plus `provenance: 'live' | 'history'`. replaces_line_id is a
// component-props/store-entry field only — the landing-2 WIRE SystemLine has
// 5 fields (CA 2026-12-02 + 17:55Z), so the in-place-update frame below is
// cast: the field joins the wire when the first producer needs it, and the
// update rule is built now (§7.5 line_id meaning).

import { describe, it, expect, beforeEach } from 'vitest'
import { act } from 'react'
import { useChatStore, getSystemLines } from './chat'
import { useSessionStore } from './session'
import { useConnectionStore } from './connection'
import { emptyHistoryFixture } from '../../tests/chat-history-paging/empty-history'
import { makeBucketMessages } from './chat/messages'
import type { ChatMessage } from './chat/types'
import type { SystemLineFrame, SystemLine } from '@/lib/api/generated/asyncapi-types'

const SID = 'system-line-sid'
const OTHER = 'system-line-other-sid'

const STOP_LINE = {
  line_id: 'sl-stop-1',
  line_type: 'warning',
  text: "I couldn't stop all of this reply's work: some of it could not be reached and may still be running. Press Stop again.",
  min_level: 'normal',
  created_at: '2026-12-03T09:40:00Z',
} as const

const RECORD_LINE = {
  line_id: 'sl-record-1',
  line_type: 'resolved',
  text: 'Connection to OpenRouter restored after 2 retries (14 s).',
  min_level: 'verbose',
  created_at: '2026-12-03T09:41:00Z',
} as const

const HISTORY_ORIGIN = {
  // HistoryEntryOrigin.position: exactly hp1_ + 43 chars of [A-Za-z0-9_-]
  // (47 total); the last character is from the canonical base64url set
  // [AEIMQUYcgkosw048] (historyPosition, src/lib/api/history-validation.ts).
  position: 'hp1_abcdefghijklmnopqrstuvwxyz0123456789ABCD048',
}

function seedBucket(sid: string, seedMessages: ChatMessage[] = []): void {
  act(() => {
    useChatStore.setState((state) => ({
      sessionsById: {
        ...state.sessionsById,
        [sid]: {
          ...emptyHistoryFixture(),
          ...makeBucketMessages(seedMessages),
          toolCalls: {},
          toolCallOrder: [],
          textAtToolCallStart: {},
          isStreaming: false,
          isReplaying: false,
          replayCompletedForSession: null,
          sessionTokens: 0,
          sessionCost: 0,
          rateLimitEvent: null,
          lastUserMessageAt: null,
          cancelStage: null,
          lastReceivedEventTime: null,
        },
      },
      messages: seedMessages,
    }))
  })
}

function liveFrame(line: SystemLine, seq = 41, sessionId = SID): SystemLineFrame {
  return { type: 'system_line', session_id: sessionId, seq, line }
}

function historyFrame(line: SystemLine, sessionId = SID): SystemLineFrame {
  return { type: 'system_line', session_id: sessionId, history_origin: HISTORY_ORIGIN, line }
}

beforeEach(() => {
  act(() => {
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
    })
    useSessionStore.setState({ activeSessionId: SID, activeAgentId: null, activeAgentType: null })
  })
  seedBucket(SID)
  seedBucket(OTHER)
})

describe('§7.5 SystemLineFrame store path', () => {
  it('a live frame (seq) lands exactly one entry with the line content and live provenance', () => {
    act(() => useChatStore.getState().handleFrame(liveFrame(STOP_LINE)))
    const lines = getSystemLines(SID)
    expect(lines).toHaveLength(1)
    expect(lines[0].line_id).toBe('sl-stop-1')
    expect(lines[0].line_type).toBe('warning')
    expect(lines[0].text).toBe(STOP_LINE.text)
    expect(lines[0].min_level).toBe('normal')
    expect(lines[0].provenance).toBe('live')
  })

  it('a reloaded/replayed copy (history_origin) lands with history provenance and the same content', () => {
    act(() => useChatStore.getState().handleFrame(historyFrame(STOP_LINE)))
    const lines = getSystemLines(SID)
    expect(lines).toHaveLength(1)
    expect(lines[0].provenance).toBe('history')
    expect(lines[0].text).toBe(STOP_LINE.text)
    expect(lines[0].created_at).toBe(STOP_LINE.created_at)
  })

  it('parity: a line received live and again in history is shown ONCE — de-dup by line_id, live fields not duplicated', () => {
    act(() => useChatStore.getState().handleFrame(liveFrame(STOP_LINE, 41)))
    act(() => useChatStore.getState().handleFrame(historyFrame(STOP_LINE)))
    const lines = getSystemLines(SID)
    expect(lines).toHaveLength(1)
    expect(lines.filter((l) => l.line_id === 'sl-stop-1')).toHaveLength(1)
  })

  it('a later line with replaces_line_id updates the earlier line IN PLACE — not appended (§7.5 line_id meaning)', () => {
    act(() => useChatStore.getState().handleFrame(liveFrame(STOP_LINE, 41)))
    // The landing-2 wire SystemLine has 5 fields (CA trim); replaces_line_id
    // joins the wire with its first producer. The update rule is §7.5's, built
    // now — the frame below is the component-props shape, cast at this one seam.
    const replacement = {
      ...liveFrame(STOP_LINE, 42),
      line: { ...STOP_LINE, line_id: 'sl-stop-2', text: 'I found nothing running to stop before the Stop request ran out of time. If this reply is still working, press Stop again.', replaces_line_id: 'sl-stop-1' },
    } as unknown as SystemLineFrame
    act(() => useChatStore.getState().handleFrame(replacement))
    // In place, not delete-and-append: a line arriving AFTER the replaced one
    // must still sort behind it. A delete-and-append implementation would put
    // the replacement last ("sl-record-1" first) and fail this order.
    act(() => useChatStore.getState().handleFrame(liveFrame(RECORD_LINE, 43)))
    const lines = getSystemLines(SID)
    expect(lines).toHaveLength(2)
    expect(lines.map((l) => l.line_id)).toStrictEqual(['sl-stop-2', 'sl-record-1'])
    expect(lines[0].text).toContain('I found nothing running to stop before the Stop request ran out of time')
    expect(lines[0].text).toContain('I found nothing running to stop')
  })

  it('a line for ANOTHER session never lands in this session\'s list — the Stop line is targeted at its chat (§11.2 Stop row)', () => {
    act(() => useChatStore.getState().handleFrame(liveFrame(STOP_LINE, 41, OTHER)))
    expect(getSystemLines(SID)).toHaveLength(0)
    expect(getSystemLines(OTHER)).toHaveLength(1)
  })

  it('the store KEEPS a verbose record line whatever the current UI level — visibility is render-time (§7.5 min_level, §11.1)', () => {
    act(() => useChatStore.getState().handleFrame(liveFrame(RECORD_LINE, 43)))
    expect(getSystemLines(SID)).toHaveLength(1)
    expect(getSystemLines(SID)[0].min_level).toBe('verbose')
  })

  it('two distinct lines (different line_id) both land in arrival order — no over-eager de-dup', () => {
    act(() => useChatStore.getState().handleFrame(liveFrame(STOP_LINE, 41)))
    act(() => useChatStore.getState().handleFrame(liveFrame(RECORD_LINE, 42)))
    const lines = getSystemLines(SID)
    expect(lines.map((l) => l.line_id)).toStrictEqual(['sl-stop-1', 'sl-record-1'])
  })

  it('a second failed Stop appends a SECOND line — no replaces_line_id, both persist (CA 12:33Z analogue)', () => {
    act(() => useChatStore.getState().handleFrame(liveFrame(STOP_LINE, 41)))
    const second = {
      ...liveFrame(STOP_LINE, 42),
      line: { ...STOP_LINE, line_id: 'sl-stop-2', created_at: '2026-12-03T09:45:00Z' },
    }
    act(() => useChatStore.getState().handleFrame(second))
    const lines = getSystemLines(SID)
    expect(lines.map((l) => l.line_id)).toStrictEqual(['sl-stop-1', 'sl-stop-2'])
  })

  it('details received at Normal are KEPT in the store — raising the level later shows them, never discards (§11.1, §12.1)', () => {
    act(() => useChatStore.getState().handleFrame({
      type: 'error',
      session_id: SID,
      message: 'x',
      payload: {
        llm_error: {
          code: 'provider_auth_failed',
          message: 'OpenRouter rejected the API key.',
          retryable: false,
          message_assembled: true,
          detail: 'http_status=401 request_id=req-retention-1',
        },
      },
    }))
    // The live-only detail travels on the frame and must survive in the
    // bucket whatever the current level (the store never discards it at
    // Normal — visibility is decided at render by src/lib/detail-level.ts).
    const bucket = useChatStore.getState().sessionsById[SID]
    expect(JSON.stringify(bucket)).toContain('http_status=401 request_id=req-retention-1')
  })

  it('client-only lines (browser↔server loss) never enter the persisted system-line list (§7.5, R-SL-6)', () => {
    act(() => useChatStore.getState().handleFrame(liveFrame(STOP_LINE, 41)))
    const before = getSystemLines(SID)
    // A connection drop is client state, not a system_line frame: dropping
    // the connection renders the client-only connection line and must NOT
    // add to (or remove from) the persisted system-line list.
    act(() => {
      useConnectionStore.setState({ isConnected: false, connectionError: 'socket closed' })
    })
    expect(getSystemLines(SID)).toStrictEqual(before)
  })
})
