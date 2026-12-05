import { act } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ClientFrameTypes, parseFrameSafe, type ServerFrame, type WsConnection, type WsFrame } from '@/lib/ws'
import { NotificationList } from '@/lib/api/generated/schemas'
import { useChatStore, getMessages } from '@/store/chat'
import { __resetFinishedTurnIdsForTests } from '@/store/chat/frames'
import { isTurnFinished } from '@/store/chat/routing'
import { useSessionStore } from '@/store/session'
import { useConnectionStore } from '@/store/connection'
import { subscribeNotificationCreated, useNotificationsStore } from '@/store/notifications'
import { useWorkspacesStore } from '@/store/workspacesStore'
import inputs from './stop-notice-frames.json'

// PROVENANCE (updated 2026-12-02, red5) — recorded for CHECK.
//
// red1 (2026-12-01) deleted 10 cases: the five scenario cases (`approved`,
// `partial_and_failure`, `settlement_failure`, `latch_expired`,
// `latch_no_session`) × two active-session states, because the then-current
// D68 removed stop_notice from the centre. Chief Architect addenda
// (2026-12-02 12:05Z and 12:35Z, restored on the Mac at b59fd6956) keep
// stop_notice working in landing 1 exactly as today: category system_wide,
// chat target via target.session_id, never a pop-up (D31), notify on without
// a switch, NO preference row, NO coalesce key — every failed Stop is a new
// unread entry, with one test for a repeat failure after reading. red5
// restores the four session-carrying scenarios in the `notification_created`
// shape (§7.2) and adds the mandated repeat-after-read test.
//
// `latch_no_session` is NOT restored: it fed the dropped no-session path, and
// the 14:20Z ruling makes that path unreachable — a web Stop always carries a
// session, and an empty session id reaching publishStopNotice stores nothing
// (producer side). `approved_zero` and `no_recipient` stay in the fixture as
// captured truth but keep no browser-side assertion: the producer publishes
// nothing for them (server rule, producer tests). The instrument control
// (genuine `error` frames) is unchanged from red1.

const OWNER = inputs.owner_session_id
const OTHER = 'stop-notice-other-live-chat'
const PARTIAL = 'A newer reply is still running.'
const CONTINUATION = ' It continued after the notice.'
const socket = { send: vi.fn<WsConnection['send']>() }

function reset() {
  act(() => {
    useChatStore.getState().clearStreamingState()
    __resetFinishedTurnIdsForTests()
    useChatStore.setState(useChatStore.getInitialState(), true)
    useSessionStore.setState(useSessionStore.getInitialState(), true)
    useConnectionStore.setState(useConnectionStore.getInitialState(), true)
    // The centre store too: the restored D68 scenarios deliver
    // notification_created frames, which the chat reducer routes here.
    // Merge semantics — a full replace would drop the store's actions.
    useNotificationsStore.setState({
      byId: {},
      wire: {},
      order: [],
      unreadCount: 0,
      floorRevision: 0,
      floorList: null,
    })
    useWorkspacesStore.setState({ activeWorkspaceId: 'stop-notice-workspace' })
    localStorage.clear()
    sessionStorage.clear()
    socket.send.mockReset().mockReturnValue(true)
    useConnectionStore.getState().setConnection(socket as unknown as WsConnection)
    useConnectionStore.getState().setConnected(true)
  })
}

beforeEach(reset)
afterEach(reset)

type ClientFrameType = (typeof ClientFrameTypes)[number]

// parseFrameSafe runs the generated WsFrame schema and still returns the broad
// wire union. A predicate on the extracted `.type` string does not narrow that
// union, so the predicate below names the exclusion itself. Returning the
// result as ServerFrame is then checked: a non-server member that is not in
// the generated client list fails compilation instead of being cast away.
// The runtime list is the same ClientFrameTypes set src/lib/ws.ts::_parseServerFrame uses.
function isClientDirection(type: string): type is ClientFrameType {
  return (ClientFrameTypes as readonly string[]).includes(type)
}

function isServerDirection(frame: WsFrame): frame is Exclude<WsFrame, { type: ClientFrameType }> {
  return !isClientDirection(frame.type)
}

function requireServerFrame(frame: WsFrame): ServerFrame {
  if (!isServerDirection(frame)) {
    throw new Error(`client-direction frame must not reach the chat reducer: ${frame.type}`)
  }
  return frame
}

function deliver(raw: unknown) {
  const frame = parseFrameSafe(raw)
  expect(frame, 'actual producer input must pass the same generated schema the SPA uses').not.toBeNull()
  if (!frame) throw new Error('producer input failed runtime schema validation')
  act(() => useChatStore.getState().handleFrame(requireServerFrame(frame)))
}

function beginReply(sid: string, turn: string) {
  act(() => useSessionStore.getState().setActiveSession(sid, 'mia'))
  deliver({
    type: 'session_state', session_id: sid, user_id: 'stop-helper-owner',
    emitted_at: '2026-10-22T08:00:00Z', pending_approvals: [],
    active_turn: { turn_id: turn, agent_id: 'mia', started_at: '2026-10-22T08:00:00Z' },
  })
  deliver({ type: 'token', session_id: sid, agent_id: 'mia', turn_id: turn, content: PARTIAL })
  const bucket = useChatStore.getState().sessionsById[sid]
  expect(bucket.isStreaming).toBe(true)
  expect(bucket.activeTurnId).toBe(turn)
  expect(getMessages(bucket).map((message) => message.content)).toContain(PARTIAL)
}

// §1.6 Out (spec line 151): stop_notice keeps "working as today" until landing
// 2 — and today, a Stop outcome is an operational centre notice that never
// touches a running reply. The snapshot below is the whole live-reply surface
// the removed base test guarded (REMOVED-TESTS-L1 §A): streaming state, turn
// identity, rendered messages, tool calls and accounting.
function replyState(sid: string) {
  const b = useChatStore.getState().sessionsById[sid]
  return structuredClone({
    isStreaming: b.isStreaming,
    activeTurnId: b.activeTurnId,
    activeTurnAgentId: b.activeTurnAgentId,
    messages: getMessages(b),
    toolCalls: b.toolCalls,
    toolCallOrder: b.toolCallOrder,
    sessionTokens: b.sessionTokens,
    sessionCost: b.sessionCost,
  })
}

// ── D68 (landing 1): a failed Stop produces a centre entry for its person ──

describe('stop_notice in landing 1 (D68 12:05Z/12:35Z, restored at b59fd6956)', () => {
  const CASES = ['approved', 'latch_expired', 'partial_and_failure', 'settlement_failure'] as const

  // §1.6 Out (spec line 151): stop_notice "works as today" until landing 2 —
  // the restored half of the removed base cases (REMOVED-TESTS-L1 A1–A8):
  // the notice lands in the centre AND both live replies it must never touch
  // stay running, through a later token and a centre reload.
  it.each(CASES.flatMap((scenario) => [
    [scenario, OWNER], [scenario, OTHER],
  ]))('%s, active=%s: the notice lands in the centre while both live replies keep running', (scenario, active) => {
    const created: Array<{ id: string; popup: boolean }> = []
    const unsubscribe = subscribeNotificationCreated((event) =>
      created.push({ id: event.entry.id, popup: event.popup }),
    )
    // it.each widens the scenario to string; the fixture keeps literal keys.
    const frames = inputs.cases[scenario as keyof typeof inputs.cases]
    const ownerTurn = `${scenario}-replacement-owner-turn`
    const otherTurn = `${scenario}-unrelated-current-turn`
    beginReply(OWNER, ownerTurn)
    if (scenario === 'partial_and_failure') {
      // Same cancellation-routing setup as the actual SPA: an outstanding
      // Stop for A, then foreground B. The partial response may acknowledge
      // A; a later failure must never fall through onto B.
      act(() => { useChatStore.getState().cancelStream(OWNER) })
    }
    beginReply(OTHER, otherTurn)
    act(() => useSessionStore.getState().setActiveSession(active, 'mia'))
    const beforeOwner = replyState(OWNER)
    const beforeOther = replyState(OTHER)

    for (const raw of frames) deliver(raw)

    // §1.6 Out, spec line 151 ("works as today"): a Stop outcome notice is
    // operational — it must not replace, finish or rewrite either live reply.
    expect(replyState(OWNER), 'an older Stop notice must not replace/finish the newer owner reply').toStrictEqual(beforeOwner)
    expect(replyState(OTHER), 'another chat must remain completely intact').toStrictEqual(beforeOther)
    expect(isTurnFinished(OWNER, ownerTurn), 'the owner reply is not finished by its own old Stop notice').toBe(false)
    expect(isTurnFinished(OTHER, otherTurn), 'the unrelated reply is not finished by a foreign Stop notice').toBe(false)
    expect(useConnectionStore.getState().connectionError, 'a Stop outcome is not a connection failure').toBeNull()

    const store = useNotificationsStore.getState()
    for (const raw of frames) {
      const wire = (raw as { notification: { id: string; category: string; severity: string; body: string; target: { session_id: string } } }).notification
      expect(store.byId[wire.id]?.type, 'D68: the centre shows the stop_notice entry').toBe('stop_notice')
      expect(store.wire[wire.id]?.category, 'D68 12:05Z: category system_wide — it sits under System-wide').toBe(
        'system_wide',
      )
      expect(store.wire[wire.id]?.target, 'D68 12:05Z: chat target via target.session_id').toEqual({
        screen: 'chat',
        session_id: inputs.owner_session_id,
      })
      expect(store.byId[wire.id]?.read, 'a failed Stop is a new unread entry').toBe(false)
      // D68 12:05Z (decisions/2026-11-30-ca-1604-brief-spec-check.md:59):
      // "severity/text/coalesce key as today" — the centre entry keeps the
      // producer's captured severity and a non-empty body, per outcome. The
      // captured record (this fixture, paired by the Go producer test) holds
      // severity "warning" for approved/latch/partial-progress outcomes and
      // "error" for the failure outcomes; "today" is pinned per frame, not as
      // one constant.
      expect(store.byId[wire.id]?.severity, 'D68 12:05Z: the entry keeps the producer severity for this outcome').toBe(wire.severity)
      expect(store.byId[wire.id]?.body.length, 'D68 12:05Z: the entry body is non-empty').toBeGreaterThan(0)
    }
    // D68 12:05Z: "never a pop-up (D31)" — the producer's created events say
    // popup false; the popup host renders none for them (pinned in
    // popupHost.test.tsx).
    expect(created.map((c) => c.popup), 'D68: a Stop outcome never pops up').toEqual(
      frames.map(() => false),
    )

    // The unrelated live reply can still receive tokens on its original
    // bubble; no hidden markTurnFinished or replacement placeholder.
    deliver({ type: 'token', session_id: OTHER, agent_id: 'mia', turn_id: otherTurn, content: CONTINUATION })
    const otherMessages = getMessages(useChatStore.getState().sessionsById[OTHER])
    expect(otherMessages.filter((message) => message.role === 'assistant'), 'the notice must not open a second bubble').toHaveLength(1)
    expect(otherMessages.find((message) => message.role === 'assistant')?.content).toBe(PARTIAL + CONTINUATION)

    // A centre reload (hydrate from the REST list shape) keeps every entry —
    // and still must not disturb the running replies.
    const notices = frames.map((raw) => (raw as { notification: unknown }).notification)
    const reloadRevision = Math.max(...frames.map((raw) => (raw as { notification: { revision: number } }).notification.revision))
    const reload = NotificationList.parse({ items: notices, unread_count: notices.length, revision: reloadRevision })
    expect(reload.items, 'fixture: the reload list carries every notice').toHaveLength(notices.length)
    act(() => useNotificationsStore.getState().hydrate(reload))
    expect(useNotificationsStore.getState().order, '§8.4: the reload keeps every stop_notice entry').toHaveLength(notices.length)
    expect(replyState(OWNER), 'the reload must not disturb the running owner reply').toStrictEqual(beforeOwner)
    expect(useChatStore.getState().sessionsById[OTHER].isStreaming, 'the reload must not finish the unrelated reply').toBe(true)
    unsubscribe()
  })

  it('a repeat failure after reading is a NEW unread entry — stop_notice has no coalesce key (D68 12:35Z)', () => {
    const [partial, failure] = inputs.cases.partial_and_failure
    const store = () => useNotificationsStore.getState()

    deliver(partial)
    expect(store().byId[partial.notification.id]?.read, 'the partial outcome arrives unread').toBe(false)
    expect(store().unreadCount).toBe(1)

    act(() => store().markRead(partial.notification.id))
    expect(store().byId[partial.notification.id]?.read, 'the person read the first outcome').toBe(true)
    expect(store().unreadCount).toBe(0)

    deliver(failure)
    // No coalesce key: the second failure is its own new entry, unread, and
    // newest-first — it must not merge into (or un-read) the row the person
    // already read.
    expect(store().order, 'D68 12:35Z: every failed Stop is a new entry').toEqual([
      failure.notification.id,
      partial.notification.id,
    ])
    expect(store().byId[failure.notification.id]?.read, 'the new outcome is unread').toBe(false)
    expect(store().byId[partial.notification.id]?.read, 'the read row stays read').toBe(true)
    expect(store().unreadCount, 'the badge counts the new entry only').toBe(1)
  })
})

describe('genuine turn failures still close their own reply (control kept from the former stop-notice suite)', () => {
  it('instrument control: a genuine turn error still closes its own reply', () => {
    beginReply(OWNER, 'genuine-error-turn')
    for (const raw of inputs.cases.real_turn_error_control) deliver(raw)
    const b = useChatStore.getState().sessionsById[OWNER]
    expect(b.isStreaming).toBe(false)
    expect(b.activeTurnId).toBeNull()
    expect(
      getMessages(b)
        .filter((message) => message.role === 'assistant')
        .map(({ content, status }) => ({ content, status })),
    ).toStrictEqual([{ content: 'A real turn failed.', status: 'error' }])
    expect(isTurnFinished(OWNER, 'genuine-error-turn')).toBe(true)
  })
})
