// #1684 — a sent-file card disappears from the chat after a page reload:
// live, the turn shows the file card (Download / "Open in Library <name>"),
// the tool row and the reply text; after a reload only the tool row and the
// reply text remain. The issue blames the reload fold (history-fold.ts
// foldSegment, history-state.ts mergeHistoryEntry) dropping the card when a
// turn's saved records fold into one bubble.
//
// Oracle: the issue's observable, and chat-links spec BS-5.4 ("Survives
// reload and re-registration"): "Given a send_file card for a workspace
// file, When the page reloads and the WebSocket history snapshot
// (sendPreparedHistorySnapshot) replays the media frame, Then its MediaPart
// carries library_ref and the card still shows 'Open in Library'". REST
// history pages carry no sent-file card (spec "REST history path", V) — the
// card travels only in the replayed media frame, which is the frame this
// test feeds.
//
// Real: the whole chat store — the replay reducer, the media reducer
// (applyMediaFrame → attachMedia by tool call) and the reload fold
// (foldTurnSegments) that assembles the snapshot's records into display
// rows. Frame shapes mirror the real replay captures (the fixture
// mia-main-attach-frames.fixture.ts shapes; MediaFrame/LibraryRef are the
// generated contract types).
import { beforeEach, describe, expect, it } from 'vitest'
import { act } from 'react'
import { useChatStore } from './store'
import { useSessionStore } from '@/store/session'
import type { ServerFrame } from '@/lib/ws'

const SID = 'ta-1684-chat'
const CALL = 'ta-1684-send-file-call'
const TURN = 'ta-1684-turn'
const CARD = {
  type: 'file',
  url: 'wsfiles://ta-1684-ws/report.pdf',
  filename: 'report.pdf',
  content_type: 'application/pdf',
  library_ref: { workspace_id: 'ta-1684-ws', path: 'report.pdf' },
}

function feed(...frames: Array<Record<string, unknown>>): void {
  act(() => {
    for (const fr of frames) {
      useChatStore.getState().handleFrame({ session_id: SID, ...fr } as unknown as ServerFrame)
    }
  })
}

beforeEach(() => {
  act(() => {
    useChatStore.setState(useChatStore.getInitialState(), true)
    useSessionStore.setState({ ...useSessionStore.getInitialState(), activeSessionId: SID, activeAgentId: 'mia' })
    // The real attach flow marks the bucket replaying before any frame
    // arrives; the snapshot's records are history, exactly as on a reload.
    useChatStore.getState().setReplaying(true)
  })
})

describe('#1684: the sent-file card survives the reload fold', () => {
  it('after the snapshot replay the folded turn still carries the file card with its library_ref', () => {
    feed(
      // A fresh attach to a chat whose one turn sent a workspace file
      // (session_snapshot, reason unknown_position — the recorded attach).
      { type: 'session_state', pending_approvals: [] },
      { type: 'session_snapshot', reason: 'unknown_position', seq: 1 },
      // The turn's saved records: the person's ask, the send_file tool call
      // (the "tool row" the issue says remains), the replayed media frame
      // carrying the card (server order: right after the tool result), and
      // the reply text.
      { type: 'replay_message', id: 'm-user', role: 'user', content: 'Please share the report.' },
      { type: 'tool_call_start', call_id: CALL, tool: 'send_file', turn_id: TURN, params: { path: 'report.pdf' } },
      { type: 'tool_call_result', call_id: CALL, tool: 'send_file', status: 'success', duration_ms: 12, result: { text: 'Shared report.pdf from the workspace Library.' } },
      { type: 'media', tool_call_id: CALL, parts: [CARD] },
      { type: 'replay_message', id: 'm-reply', role: 'assistant', turn_id: TURN, model: 'test-model', content: 'Here is the report.' },
      { type: 'done', stats: { duplicate_tool_call_id_count: 0, frames_emitted: 6, orphan_count: 0, truncated_result_count: 0 } },
      { type: 'catch_up_complete', mode: 'snapshot', seq: 1 },
    )

    const bucket = useChatStore.getState()
    const messages = bucket.sessionsById[SID]?.messages ?? bucket.messages
    // Fixture guards: the turn's records are really there.
    expect(
      messages.some((m) => (m.tool_calls ?? []).some((call) => call.id === CALL)),
      'fixture: the send_file tool row is in the reloaded transcript',
    ).toBe(true)
    expect(
      messages.some((m) => m.role === 'assistant' && (m.content ?? '').includes('Here is the report.')),
      'fixture: the reply text is in the reloaded transcript',
    ).toBe(true)

    // The defect: the card must still be there (BS-5.4: "the card still
    // shows 'Open in Library'" — media with library_ref), on the turn's
    // folded row, not lost by the fold.
    const cardRow = messages.find((m) => (m.media ?? []).some((item) => item.type === 'file' && item.libraryRef && item.filename === 'report.pdf'))
    expect(
      cardRow,
      '#1684: the sent-file card must survive the reload fold (chat-links BS-5.4) — after a reload only the tool row and reply text remain and the card is gone',
    ).toBeTruthy()
    expect(
      cardRow?.media?.find((item) => item.filename === 'report.pdf')?.toolCallId,
      'BS-5.2/§5.2: the card stays grouped with its send_file tool call',
    ).toBe(CALL)
  })
})
