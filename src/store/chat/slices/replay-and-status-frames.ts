// replay-and-status-frames.ts: replay, media, status, and integration frame reduction



import type { StoreApi } from 'zustand'
import { produce } from 'immer'
import { generateId } from '@/lib/constants'
import { retainToolCallMetadata } from '@/lib/api/sessions'
import { useUiStore } from '@/store/ui'
import { useSessionStore } from '@/store/session'
import { queryClient } from '@/lib/queryClient'
import type {
  WhatsAppPairingFrame,
  KnowledgeIndexProgressFrame,
  NotificationCreatedFrame,
  NotificationChangedFrame,
  NotificationDeletedFrame,
  NotificationClearedFrame,
  GoalStatusFrame,
  LoopStatusFrame,
  JudgeVerdictFrame,
  PlanStatusFrame,
  AskUserQuestionFrame,
  SessionStateFrame,
  ReplayMessageFrame,
  RateLimitFrame,
  BrowserHandoverNoticeFrame,
  GoalOutcomeFrame,
  ContextWindowNoticeFrame,
} from '@/lib/api/generated/asyncapi-types'
import { useJudgeActivityStore } from '@/store/judgeActivity'
import { useWhatsAppPairingStore } from '@/store/whatsappPairing'
import { useKnowledgeIndexStore } from '@/store/knowledgeIndex'
import { useNotificationsStore } from '@/store/notifications'
import { reconcileSecretRequests } from './secret-request-frames'
import { beginHelperAttach, noteServerClock, sessionStateClockSample } from '../provider-helper-rows'
import { useToolApprovalStore } from '@/store/toolApproval'
import { reconcilePendingAsks } from '@/store/pendingAskReconcile'
import { logDiagnostic } from '@/lib/telemetry'
import { clearRedirectedTurnMarker, findPrecedingAssistantIndex, isRedirectInstructionId, normalizeTruncationReason } from '@/lib/truncation'
import { buildGoalOutcomeInsertion } from '@/lib/goalOutcome'
import { buildHelperEventInsertion } from '@/lib/helperEvent'
import { buildJudgeVerdictInsertion } from '@/lib/judgeVerdictThread'
import {
  getLLMErrorDisplay,
  readEntryIdFromFrame,
  readLLMErrorFromReplayFrame,
} from '@/lib/llm-error'
import { noteServerAttentionFrame } from '@/store/session/foregroundAck'
import { mergeRecordedSessionTokens } from '../session-usage'
import { buildBrowserHandoverInsertion, buildGoalAckInsertion, evictGoalPillsOverCap, mergeGoalPillFrame } from '../goals'
import { MAX_MESSAGES_PER_SESSION, busyFlagIsUnbacked, endTurnState, evictMessageFromBucket, findAssistantMessageIdByTurnId, findLastAssistantMessageId, findOpenAssistantMessageId, getMessages } from '../messages'
import { withLiveHistoryBucket } from '../history-live'
import { schedulePlanStatusInvalidate, scheduleSessionListRefresh } from '../routing'
import { applyAnnouncedTurn } from './turn-started-frames'
import { sawReplayMessageThisTurn } from '../runtime-state'
import { applyMessageArray, bakeToolCallsByOwner, stampToolCallOffset } from '../session'
import { insertHistoryMessageId } from '../cursor'
import { applyMediaFrame } from './media-frames'
import { appendSystemErrorNotice } from './error-notice-frames'
import type { ChatMessage, ChatStore, PositionedToolCall, RateLimitEventData, SessionChatState } from '../types'
import { recordCombinedPart } from '../history-parts'



type Frame = Parameters<ChatStore['handleFrame']>[0]
interface ReplayAndStatusFrameContext {
  frame: Frame
  targetSid: string | null
  get: StoreApi<ChatStore>['getState']
  withBucket: (sid: string | null, updater: (bucket: SessionChatState) => Partial<SessionChatState>) => void
  showRateLimitEvent: (sid: string, event: RateLimitEventData) => void
}

// #823 Opus review round 2 item 2: a role:'user' replay_message can name the
// SAME message this tab already holds as its own send-time optimistic
// bubble — which is stored under the CLIENT's locally-generated id
// (sendMessage's own buildQueuedUserMessage), never the server's
// `messageId`, because nothing re-keys it once sent. Checking `messageId`
// alone therefore missed this case entirely and created a second, duplicate
// bubble on every reconnect that replayed a message this tab itself had
// sent. Detected via `client_message_id` (which the optimistic bubble's
// `id` equals) and RE-KEYED to the server's real id — safe here
// specifically because this is a RECONNECT replay, not the live first send:
// message_status for this client_message_id (the only OTHER reader keyed on
// it) already ran on an earlier connection cycle.
//
// FR-024 (session-core, BDD-07.3): when the replayed stored entry carries
// `input_disposition.state === 'discarded'` (Stop discarded this input
// before it was delivered), the reconciled bubble resolves to the same quiet
// 'discarded' deliveryStatus the live message_status frame stamped — never
// 'received', which would contradict the server's stored truth. Absent
// disposition keeps the historical 'received'.
// Returns true when it handled (deduped) the frame — the caller must return
// without any further processing of this replay_message.
function reconcileOwnOptimisticBubble(
  draft: SessionChatState,
  clientMessageId: string | undefined,
  messageId: string | undefined,
  role: string,
  inputDiscarded: boolean,
  targetSid: string | null,
): boolean {
  if (!clientMessageId || !draft.messageOrder.includes(clientMessageId) || clientMessageId === messageId) {
    return false
  }
  const resolvedDeliveryStatus = inputDiscarded ? 'discarded' as const : 'received' as const
  const idx = draft.messageOrder.indexOf(clientMessageId)
  const existing = draft.messagesById[clientMessageId]
  if (messageId) {
    delete draft.messagesById[clientMessageId]
    draft.messagesById[messageId] = { ...existing, id: messageId, deliveryStatus: resolvedDeliveryStatus }
    draft.messageOrder[idx] = messageId
  } else {
    existing.deliveryStatus = resolvedDeliveryStatus
  }
  console.warn('chat.replay_dedup_skipped', { id: messageId, role, reason: 'client-message-id-match' })
  logDiagnostic('chatReplayDedupSkipped', { messageId, role, reason: 'client-message-id-match', sessionId: targetSid })
  return true
}

// Extracted from handleReplayAndStatusFrame's 'session_state' case (budget
// split, ADR-092) — kept as its own named function purely to stay under the
// module-level function-size budget; no behaviour change from the inline
// version. See the case's own history for the reasoning below.
function handleSessionStateFrame(
  frame: SessionStateFrame,
  targetSid: string | null,
  get: StoreApi<ChatStore>['getState'],
  withBucket: ReplayAndStatusFrameContext['withBucket'],
): void {
  useToolApprovalStore.getState().reconcileWithSessionState(frame)
  reconcileSecretRequests(frame) // omnipus-system-agent K4
  // askuserquestion-tool-spec v3 US-6 S1/FR-9: reconcile pending
  // AskUserQuestion cards on every reconnect snapshot. The
  // hydrate/clear/race semantics live in the dedicated, unit-tested
  // reconcilePendingAsks (mirrors the toolApproval
  // reconcileWithSessionState pattern); this case only applies the
  // computed per-session changes.
  const askChanges = reconcilePendingAsks(
    frame.pending_asks ?? [],
    get().sessionsById,
  )
  for (const [sid, card] of Object.entries(askChanges)) {
    withBucket(sid, () => ({ pendingAsk: card }))
  }
  // ADR-082 D4/D5 (FR-008/FR-009), review CR3/S2: a connection that
  // just bound to a session (fresh mount, reconnect, or second tab)
  // learns here whether a turn is already running for it. `targetSid`
  // resolves to `frame.session_id` when the frame carries one (the
  // generated `SessionStateFrame` type carries an optional
  // `session_id` — CR3), falling back to `activeSid` only when it is
  // absent (an older gateway, or any other reason the field is
  // missing) — see the generic `frameSessionId` resolution above.
  // This matters because a client can be attached/foreground on one
  // session while a session_state snapshot for a DIFFERENT session
  // (e.g. a background tab's own reconnect, or a stale broadcast)
  // arrives — routing it to whatever happens to be foreground would
  // wrongly stamp an unrelated session's turn onto the active one.
  //
  // Mirror exactly the state a live turn THIS client had started
  // would already be in — isStreaming:true so the Stop control and
  // composer lock render immediately — without creating the
  // assistant bubble yet: replay history for this attach has not
  // arrived on the wire at this point (case 'replay_message' below
  // pushes messages in arrival order onto messageOrder), so opening
  // the bubble here would insert it BEFORE messages that are
  // chronologically earlier, corrupting order. The bubble opens
  // instead at the replay-terminating `done` (see case 'done'
  // above), which is guaranteed to fire only after every
  // replay_message for this attach has already landed — UNLESS a
  // token for this turn beats that done here (out-of-order gateway,
  // or a fast concurrent turn), in which case the 'token' case's own
  // ADR-082 review fix opens/marks the bubble first and this done
  // becomes a no-op for placeholder purposes.
  if (!targetSid) return
  if (frame.session_id && frame.history_state) {
    withBucket(targetSid, b => ({ history: { ...b.history, serverState: frame.history_state!, ...(frame.history_state!.status === 'unavailable' ? { historyLoaded: false } : {}) } }))
  }
  // FR-047: both incremental and snapshot attach carry attention_bound here,
  // not in SessionSnapshotFrame. Remember this addressed state for shown-commit
  // acknowledgement; unscoped connection-open state must never replace it.
  if (frame.session_id) {
    noteServerAttentionFrame(targetSid, frame)
    const receivedMs = Date.now()
    withBucket(targetSid, b => ({
      sessionTokens: mergeRecordedSessionTokens(b.sessionTokens, frame.session_tokens_total),
      // #1537 FR-008: emitted_at_ms when it agrees with emitted_at (else the
      // whole-second emitted_at; Q12 A S1) is the server's current time on attach — a
      // server-clock sample for the reload countdown. FR-014: this attach's
      // session_state opens the window that records which named helper rows
      // its projection delivers (reconciled at catch_up_complete).
      providerServerClock: noteServerClock(b.providerServerClock, sessionStateClockSample(frame.emitted_at, frame.emitted_at_ms), receivedMs),
      ...beginHelperAttach(),
    }))
  }
  // ADR-092 review finding D: a page reload or gateway reconnect re-fetches
  // this frame, but a plain WS reconnect never replays a fresh
  // session_mode_updated ack — that only fires from a LIVE
  // session_mode_update send, so a reload used to silently drop the chat's
  // per-chat Auto-approve modifier from the UI even though the server still
  // held it (session_mode_updated's own case comment above previously,
  // wrongly, called this a "reconnect snapshot echo" — no such echo
  // existed). frame.auto_approve_modifier is only meaningful when
  // frame.session_id is present (the connection-open emit, before any
  // session is attached, carries neither) — guard on that, not just
  // targetSid's truthiness, since targetSid can fall back to the active
  // session on that same connection-open emit. null/absent (a fresh gateway
  // process, or simply never set) explicitly CLEARS any stale local true —
  // same field, same semantics as the session_mode_updated ack case below.
  if (frame.session_id) {
    withBucket(targetSid, () => ({ autoApproveEffective: frame.auto_approve_modifier ?? null }))
  }
  const activeTurn = frame.active_turn
  if (activeTurn) {
    // S2: a stale/racing announcement for a turn this client
    // already finalized (its own done already processed — see
    // markTurnFinished in the 'done' case) must be ignored
    // outright. Re-applying it would set isStreaming:true /
    // activeTurnId again with no second done ever coming to close
    // it a second time — a permanent Stop button and locked
    // composer.
    // #823 catch-up redesign pass 2 (§6.3, Q3): no "bubble opened" flag
    // to maintain any more — bubble existence is now derived directly
    // from message_id-keyed lookups (resolveTokenBubbleByMessageId,
    // slices/frames.ts), not tracked as separate bucket state. Shared with
    // the live turn_started frame (turn-started-frames.ts).
    applyAnnouncedTurn(targetSid, activeTurn, withBucket)
  } else {
    const existing = get().sessionsById[targetSid]
    if (frame.session_id && frame.history_state && (existing?.activeTurnId || existing?.providerRetryEvent)) {
      // An addressed attach says the cached foreground turn has ended. Its
      // live terminal frame may have arrived while this socket was on another
      // chat. A cached working row is not evidence against that snapshot.
      withLiveHistoryBucket(withBucket, targetSid, (b) => produce(b, (draft) => {
        endTurnState(draft)
        draft.isStreaming = false
        draft.cancelStage = null
        // Drop the optimistic send bubble, not a partial reply. History
        // still needs any real output to reconcile it with the saved outcome.
        const toolOwners = new Set(Object.values(draft.toolCallOwnerMessageId ?? {}))
        for (const id of [...draft.messageOrder]) {
          const row = draft.messagesById[id]
          if (row?.role === 'assistant' && row.isStreaming && !row.historyPosition && !row.turnId && !row.agentId &&
              !row.content && !row.tool_calls?.length && !row.spans?.length && !row.media?.length && !toolOwners.has(id)) {
            evictMessageFromBucket(draft, id)
          }
        }
      }))
      return
    }
    // Legacy or unscoped state: no turn is announced for this
    // session. If a PRIOR snapshot (or the token case) had
    // announced one and it is still unresolved, clear it so a
    // stale announcement can never wedge the composer — but only
    // force isStreaming:false when no bubble is actually open;
    // a genuinely open, mid-stream bubble keeps streaming exactly
    // as before (its own done will finalize it normally).
    //
    // Check bucket existence BEFORE calling withBucket: withBucket
    // always creates (`?? emptySessionState()`) and writes back the
    // bucket it's given, even for a no-op `{}` patch. A session
    // this client has never otherwise heard of (no bucket yet) has
    // nothing to clear — calling withBucket unconditionally here
    // would materialize a brand-new empty bucket for it, which is
    // an observable regression: a bare "no turn in flight" snapshot
    // for a session with no other activity must stay a true no-op,
    // exactly like it was before this fix (chat.reconnect.test.ts's
    // "session_state WITHOUT active_turn leaves current behaviour
    // unchanged").
    // A snapshot without an announced turn also releases a busy flag with
    // nothing behind it (a straggler tool call re-armed it; see busyFlagIsUnbacked).
    if (existing && !existing.activeTurnId && busyFlagIsUnbacked(existing)) {
      withBucket(targetSid, () => ({ isStreaming: false }))
    }
    if (existing?.activeTurnId) {
      withBucket(targetSid, (b) => {
        // #823 catch-up redesign pass 2: "is a bubble actually open" is now
        // answered directly (findOpenAssistantMessageId) rather than via a
        // separately-tracked flag.
        const bubbleOpen = findOpenAssistantMessageId(b.messageOrder, b.messagesById) !== null
        // 6c F4: that lookup also returns a finished tail (a straggler tool's
        // done placeholder). With the turn cleared, release a busy flag that no
        // streaming row, running tool or steer-closed bubble backs.
        const release = !bubbleOpen || busyFlagIsUnbacked({ ...b, activeTurnId: null })
        return {
          activeTurnId: null,
          activeTurnAgentId: null,
          ...(release ? { isStreaming: false } : {}),
        }
      })
    }
  }
}

// ADR-070 §2.1/§2.2, Fix 5c, A-I4 (function-budget extraction, function-size
// gate — a brand-new function must be under 240 lines from the start,
// scripts/budgets/functions.txt): the `role === 'assistant'` branch of
// handleReplayMessageFrame's produce callback, split out verbatim (same
// statements, same nesting, only re-indented) — no behavior change. Tries,
// in order: coalescing into a trailing empty placeholder bubble
// (tool_call_start already opened one), merging into the same-turn tail
// bubble (turn_id + agent_id correlation), and finally the T1.10 stale
// tool-call bake fallback. Returns true when the message was fully applied
// here (the original code's early `return` from the enclosing produce
// callback — the caller must not fall through to minting a fresh bubble),
// false when nothing matched and the caller should continue.
function applyAssistantReplayCoalesce(
  draft: SessionChatState,
  ctx: {
    text: string
    messageId: string | undefined
    replayAgentId: string | undefined
    replayModel: string
    replayTurnId: string | undefined
    /** replay_message.terminal_outcome — the entry is a distinct turn-ending outcome. */
    replayTerminalOutcome: boolean
    replayTruncated: boolean
    replayTruncationReason: ChatMessage['truncationReason']
    replayEffort: ReplayMessageFrame['effort']
    replayTurnReasoningTokens: ReplayMessageFrame['turn_reasoning_tokens']
  },
): boolean {
  const { text, messageId, replayAgentId, replayModel, replayTurnId, replayTerminalOutcome, replayTruncated, replayTruncationReason, replayEffort, replayTurnReasoningTokens } = ctx
  const lastMsgId = findLastAssistantMessageId(draft.messageOrder, draft.messagesById)
  // ADR-070 §2.2: a candidate is only eligible to receive more
  // replayed content — coalesce OR the same-turn merge below —
  // if it is still the RAW TAIL of messageOrder. Replay
  // bubbles are finalized (isStreaming:false) the instant
  // they're created, so isStreaming can't serve as the "still
  // open" signal the way it does live (§2.1); raw-tail
  // position is the substitute. Without this, a steer's
  // persisted user entry replayed between two same-turn
  // assistant entries would be skipped over by the backward
  // scan and the two entries would wrongly merge into one
  // bubble positioned before the steer message.
  const lastMsgIsRawTail =
    lastMsgId != null && draft.messageOrder[draft.messageOrder.length - 1] === lastMsgId
  if (lastMsgId && lastMsgIsRawTail && (draft.messagesById[lastMsgId].content ?? '') === '') {
    // Bake any tool calls that belong to this turn BEFORE taking the early
    // return. Without this, toolCallOrder accumulates across turns and ends
    // up baked onto the wrong (later) assistant message.
    if (draft.toolCallOrder.length > 0) {
      const existing = (draft.messagesById[lastMsgId].tool_calls ?? []) as PositionedToolCall[]
      const existingById = new Map(existing.map((tc) => [tc.id, tc]))
      const baked = draft.toolCallOrder
        .filter((id) => draft.toolCalls[id])
        .map((id) => stampToolCallOffset(id, draft.toolCalls[id], draft.textAtToolCallStart, existingById.get(id)?.textOffset))
      const mergedById = new Map<string, PositionedToolCall>(existing.map((tc) => [tc.id, tc]))
      for (const tc of baked) mergedById.set(tc.id, tc)
      draft.messagesById[lastMsgId].tool_calls = Array.from(mergedById.values())
      draft.toolCalls = {}
      draft.toolCallOrder = []
      draft.textAtToolCallStart = {}
    }
    const m = draft.messagesById[lastMsgId]
    m.content = text
    m.status = 'done'
    m.isStreaming = false
    m.pendingTextBoundary = false
    if (replayAgentId) m.agentId = replayAgentId
    // Stamp the per-turn model on the coalesced assistant turn (FR-014).
    // Only set when the frame carried a non-empty model —
    // legacy frames and non-model-producing turns stay
    // model-less.
    if (replayModel) m.model = replayModel
    // Fix 5c: stamp the turn-correlation id so a later
    // turn_canceled replay entry can find this exact message.
    if (replayTurnId) m.turnId = replayTurnId
    // ADR-087 D2 — this frame is the entry that closes the
    // bubble (coalesced into the empty placeholder), so it's
    // the one MarkLastEntryTruncated would have stamped.
    if (replayTruncated) {
      m.truncated = true
      m.truncationReason = replayTruncationReason
    }
    // Effort levels FR-058 / FR-036: the answering entry's stored record and thinking snapshot.
    stampReplayEffort(m, replayEffort, replayTurnReasoningTokens)
    // Coalesce path: this empty placeholder was created by the
    // turn's own tool_call_start frames, so any pending live tool
    // calls belong to THIS assistant. Bake them in before the early
    // return — otherwise toolCallOrder leaks into the next turn and
    // all calls get attributed to the LAST assistant at `done`.
    // Mirrors the non-coalesce bake path immediately below.
    if (draft.toolCallOrder.length > 0) {
      const existing = (m.tool_calls ?? []) as PositionedToolCall[]
      const existingById = new Map(existing.map((tc) => [tc.id, tc]))
      const baked = draft.toolCallOrder
        .filter((id) => draft.toolCalls[id])
        .map((id) => stampToolCallOffset(id, draft.toolCalls[id], draft.textAtToolCallStart, existingById.get(id)?.textOffset))
      const mergedById = new Map<string, PositionedToolCall>(existing.map((tc) => [tc.id, tc]))
      for (const tc of baked) mergedById.set(tc.id, tc)
      m.tool_calls = Array.from(mergedById.values())
      draft.toolCalls = {}
      draft.toolCallOrder = []
      draft.textAtToolCallStart = {}
    }
    return true
  }
  // Live/reload parity fix (A-I4): a real interleaved
  // (narration -> tool call -> narration) turn persists as
  // MULTIPLE transcript entries — pkg/agent/turn.go's
  // appendIntermediateAssistantTranscript writes the
  // pre-tool-call segment as its own entry, separate from the
  // post-tool-call segment (Bug #416) — but pkg/gateway/replay.go
  // emits one replay_message frame per entry unconditionally,
  // with no signal distinguishing "a new turn" from "the next
  // segment of the turn still streaming live". Live rendering
  // never splits these: the `token` case's agent_id-boundary
  // check (Fix 5a) keeps ONE bubble open across the whole
  // producer's turn, using pendingTextBoundary to insert a
  // paragraph break around each intervening tool call — the
  // bubble only closes on an actual producer change. Mirror
  // that here using turn_id (every modern entry sharing one
  // turnState's ts.turnID) + agent_id as the equivalent
  // "same producer, still the same turn" signal — replay
  // bubbles are already finalized (isStreaming:false) the
  // instant they're created, so isStreaming can't serve as the
  // open/closed boundary the way it does live; turn_id is the
  // substitute. This is deliberately restricted to entries that
  // both carry a turn_id — legacy/undecorated entries (no
  // turn_id) keep the pre-existing separate-bubble behavior,
  // never merged, since there is no reliable correlation data
  // for them.
  if (lastMsgId) {
    const candidate = draft.messagesById[lastMsgId]
    const sameTurn = !!replayTurnId && candidate.turnId === replayTurnId
    // Mirrors the 'token' case's exact boundary rule: only a
    // hard mismatch (BOTH sides known and different) blocks the
    // merge. An unset id on either side stays permissive.
    const compatibleProducer =
      !replayAgentId || !candidate.agentId || candidate.agentId === replayAgentId
    // Session-level check (see mergedReplayMessageIds' doc
    // comment) — not just this bubble's own field — so this
    // guard stays correct even if `candidate` is no longer the
    // bubble the id was originally merged into.
    const alreadyMerged = messageId != null && (
      (draft.mergedReplayMessageIds?.[messageId] ?? false) ||
      (candidate.mergedReplayIds?.includes(messageId) ?? false)
    )
    // ADR-070 §2.2: `lastMsgIsRawTail` (computed once, above,
    // alongside `lastMsgId`) refuses this merge whenever
    // something — in practice, a steer's persisted user entry
    // — has been replayed after `candidate` since it was
    // created, even when turnId/agentId still match.
    // A terminal outcome (turn-ending failure/limit notice) is its own
    // durable entry, and live shows it as a separate bubble (the narration
    // is closed by `done` first). Replay carries no `done` between entries,
    // so the gateway marks it (`terminal_outcome`) and it must never merge.
    if (sameTurn && compatibleProducer && !alreadyMerged && lastMsgIsRawTail && !replayTerminalOutcome) {
      // Bake any tool calls that started on this bubble since
      // the last segment landed, onto the SAME bubble we are
      // about to extend — this is the bubble live's `done`
      // handler would have baked onto too, since live never
      // split this content into separate bubbles in the first
      // place.
      if (draft.toolCallOrder.length > 0) {
        // Offsets are computed from `textAtToolCallStart` BEFORE
        // `candidate.content += '\n\n' + text` below appends the
        // next segment — each call's snapshot was captured back
        // when it started (mid-way through the content
        // accumulated so far), and since content only ever
        // grows at the end, that snapshot's `.length` is
        // already the correct split offset into whatever the
        // FINAL merged content becomes, including segments
        // appended after this bake (see stampToolCallOffset's
        // doc comment; pinned by the "WS-replay same-turn
        // merge" describe block's exact-offset assertion in
        // chat.tool-call-offset.test.ts).
        const existingCalls = (candidate.tool_calls ?? []) as PositionedToolCall[]
        const existingById = new Map(existingCalls.map((tc) => [tc.id, tc]))
        const baked = draft.toolCallOrder
          .filter((id) => draft.toolCalls[id])
          .map((id) => stampToolCallOffset(id, draft.toolCalls[id], draft.textAtToolCallStart, existingById.get(id)?.textOffset))
        const mergedById = new Map<string, PositionedToolCall>(existingCalls.map((tc) => [tc.id, tc]))
        for (const tc of baked) mergedById.set(tc.id, retainToolCallMetadata(tc, existingById.get(tc.id)))
        candidate.tool_calls = Array.from(mergedById.values())
        draft.toolCalls = {}
        draft.toolCallOrder = []
        draft.textAtToolCallStart = {}
      }
      // Consume the seam marker exactly like the live 'token'
      // handler: a tool call started on this bubble since the
      // last segment, so insert a paragraph break rather than
      // gluing the two segments together with no separator.
      if (candidate.pendingTextBoundary) {
        candidate.pendingTextBoundary = false
      }
      // #1452 D1 S7/S2a: the replay coalesce's own paragraph-break joiner.
      if (messageId) recordCombinedPart(candidate, messageId, '\n\n')
      candidate.content += '\n\n' + text
      // Keep the FIRST known model rather than the last — live
      // never shows a per-segment model tag at all (the
      // 'token' case never sets .model), so a single
      // once-set-only tag on the merged bubble is the closest
      // replay equivalent, and avoids the tag flip-flopping
      // across segments that may report different models.
      if (!candidate.model && replayModel) candidate.model = replayModel
      // ADR-087 D2 — only the LAST transcript entry of an
      // incomplete turn carries truncated/truncation_reason
      // (MarkLastEntryTruncated stamps the final assistant
      // entry only), so this only ever fires on the segment
      // that closes the merged bubble — earlier segments in
      // the same merge chain arrive with replayTruncated false
      // and leave candidate.truncated untouched.
      if (replayTruncated) {
        candidate.truncated = true
        candidate.truncationReason = replayTruncationReason
      }
      // Effort levels FR-058: the segment that carries the record is the answering entry.
      stampReplayEffort(candidate, replayEffort, replayTurnReasoningTokens)
      // Stamp agentId when previously unknown (mirrors the
      // 'token' case). compatibleProducer already guarantees
      // this never overwrites a genuinely different producer.
      if (replayAgentId) candidate.agentId = replayAgentId
      if (messageId) {
        candidate.mergedReplayIds = [...(candidate.mergedReplayIds ?? []), messageId]
        // Record at the session level too (see
        // mergedReplayMessageIds' doc comment) so a later
        // dedup check finds this id even after `candidate` is
        // no longer the tail bubble.
        draft.mergedReplayMessageIds = { ...(draft.mergedReplayMessageIds ?? {}), [messageId]: true }
      }
      return true
    }
  }
  // T1.10: Bake any live tool calls from the previous turn.
  if (lastMsgId && draft.toolCallOrder.length > 0) {
    const lastMsg = draft.messagesById[lastMsgId]
    const existing = (lastMsg.tool_calls ?? []) as PositionedToolCall[]
    const existingById = new Map(existing.map((tc) => [tc.id, tc]))
    const baked = draft.toolCallOrder
      .filter((id) => draft.toolCalls[id])
      .map((id) => stampToolCallOffset(id, draft.toolCalls[id], draft.textAtToolCallStart, existingById.get(id)?.textOffset))
    const mergedById = new Map<string, PositionedToolCall>(existing.map((tc) => [tc.id, tc]))
    for (const tc of baked) mergedById.set(tc.id, tc)
    lastMsg.tool_calls = Array.from(mergedById.values())
    draft.toolCalls = {}
    draft.toolCallOrder = []
    draft.textAtToolCallStart = {}
    draft.toolCallOwnerMessageId = {}
  }
  return false
}

// FR-16/Fix 5c (function-budget extraction, function-size gate — a
// brand-new function must be under 240 lines from the start,
// scripts/budgets/functions.txt): the `turn_canceled` branch of
// handleReplayMessageFrame, split out verbatim (same statements, same
// nesting, only re-indented) — no behavior change. A `turn_canceled`
// transcript entry is metadata-only (never its own chat bubble) — this
// marks the matching assistant bubble (correlated by turn_id) interrupted,
// mirroring the live-cancel path's markLastMessageInterrupted.
function handleTurnCanceledReplayEntry({
  replayFrame,
  targetSid,
  withBucket,
}: {
  replayFrame: ReplayMessageFrame
  targetSid: string
  withBucket: ReplayAndStatusFrameContext['withBucket']
}): void {
  const canceledTurnId = replayFrame.turn_id
  if (!canceledTurnId) {
    // Legacy/undecorated cancellation entry (no turn_id) — nothing
    // to correlate against. Drop gracefully rather than guessing at
    // "last assistant message", which could mis-mark an unrelated
    // turn when async delegation has interleaved other frames.
    console.warn('chat.turn_canceled_missing_turn_id', { sessionId: targetSid })
    logDiagnostic('chatTurnCanceledMissingTurnId', { sessionId: targetSid })
    return
  }
  withBucket(targetSid, (b) => {
    return produce(b, (draft) => {
      const matchId = findAssistantMessageIdByTurnId(draft.messageOrder, draft.messagesById, canceledTurnId)
      if (!matchId) {
        // No assistant message in this bucket carries this turnId
        // (e.g. evicted from the ring buffer, or replay delivered the
        // cancellation before its assistant entry). No-op — never
        // guess which message to mark.
        //
        // Finding D (A-I4 round 4): live-verified this is the EXPECTED,
        // benign shape for the common case — a turn canceled before it
        // streamed any narration text at all (e.g. Stop clicked while
        // still on the first LLM call of a round, right after a
        // background delegate() dispatch). pkg/gateway/replay.go only
        // ever emits a replay_message frame — the ONLY frame type that
        // stamps `.turnId` onto a ChatMessage — when
        // TranscriptEntry.Content is non-empty; tool_call_start/
        // subagent_start (which DO still replay correctly, since they
        // key off entry.ToolCalls independent of Content) carry no
        // turn_id field on the wire at all. So a turn with empty
        // narration legitimately has NO bubble anywhere carrying its
        // turnId for this correlation to find — not a bug, just a gap
        // in what there is to correlate against. Confirmed this has NO
        // user-visible effect: the interrupted delegation still renders
        // correctly (SubagentBlock reads its OWN status field, set
        // independently via subagent_end/tool_call_result, never via
        // this turnId match) — reproduced via a real background
        // delegation canceled mid-dispatch, reloaded twice, span showed
        // "interrupted" correctly both times despite this no-op firing
        // both times too. Kept as a dev-visible console.warn (unchanged
        // behavior) but deliberately NOT escalated to production
        // error-telemetry (logDiagnostic) — that tier is for
        // conditions with observable impact, and this one has none.
        // The ring-buffer-eviction case this branch also covers is not
        // meaningfully more severe: the underlying data is safely in
        // transcript.jsonl regardless, only this session's bounded
        // in-memory window lost the (also-cosmetic) correlation.
        console.warn('chat.turn_canceled_no_match', { sessionId: targetSid, turnId: canceledTurnId })
        return
      }
      // A redirect instruction already stored after this turn's assistant
      // message means the turn was redirected, not interrupted (the
      // turn_canceled entry can land after the instruction in the transcript).
      const after = draft.messageOrder.slice(draft.messageOrder.indexOf(matchId) + 1)
      if (after.some((id) => draft.messagesById[id]?.role === 'user' && isRedirectInstructionId(id))) return
      const m = draft.messagesById[matchId]
      if (m) { m.isStreaming = false; m.status = 'interrupted'; m.pendingTextBoundary = false }
    }) as Partial<SessionChatState>
  })
  return
}

// Function-budget extraction (size budgets: a brand-new function must be
// under 240 lines from the start, scripts/budgets/functions.txt): the
// field-extraction preamble of handleReplayMessageFrame, split out verbatim
// (same expressions, same order, same comments) — no behavior change. One
// parsed object shared by the reducer and its extracted helpers below.
interface ReplayMessageFrameFields {
  role: 'user' | 'assistant' | 'system'
  text: string
  messageId: string | undefined
  replayClientMessageId: ReplayMessageFrame['client_message_id']
  messageTimestamp: string | undefined
  replayAgentId: string | undefined
  replayModel: string
  replayTurnId: string | undefined
  /** replay_message.terminal_outcome — the entry is a distinct turn-ending outcome. */
  replayTerminalOutcome: boolean
  replayTruncated: boolean
  replayTruncationReason: ChatMessage['truncationReason']
  replayEffort: ReplayMessageFrame['effort']
  replayTurnReasoningTokens: ReplayMessageFrame['turn_reasoning_tokens']
  replayInputDiscarded: boolean
  replayParticipant: ReplayMessageFrame['participant']
  replayReplyToMessageId: string | undefined
  replayReplyToParticipant: ReplayMessageFrame['reply_to_participant']
  replayRoomRef: ReplayMessageFrame['room_ref']
  /** #1452 D2: present only when `text` is a display preview of a longer chat message. */
  replayContentOriginalSizeBytes: ReplayMessageFrame['content_original_size_bytes']
  /** replay_message.attachments: the files saved with a person's message. */
  replayAttachments: ReplayMessageFrame['attachments']
}

function parseReplayMessageFrameFields(replayFrame: ReplayMessageFrame): ReplayMessageFrameFields {
  // Widened from 'user' | 'assistant' — the 'turn_canceled'
  // branch above always `break`s, so by this point
  // `replayFrame.role` can only be 'user' | 'assistant' | 'system'
  // | undefined (the wire type's fourth member is excluded by
  // control flow). The old, narrower cast silently dropped 'system'
  // even though `Message`/`ChatMessage` (and every downstream
  // consumer keyed off `role`) fully supports it — this is exactly
  // the shape the kickoff's own SYSTEM-role transcript entry
  // replays as.
  const role = (replayFrame.role || 'assistant') as 'user' | 'assistant' | 'system'
  const text = replayFrame.content ?? ''
  const messageId = replayFrame.id
  const messageTimestamp = replayFrame.timestamp
  const replayAgentId = replayFrame.agent_id
  // Per-turn model record on replay. The field is optional on the wire;
  // we read it as `model?: string` so frames without it (legacy or non-
  // model-producing turns) still parse. Trim and treat empty/whitespace
  // as absent — matches the renderer trim guard.
  const replayModelRaw = replayFrame.model
  const replayModel = typeof replayModelRaw === 'string' ? replayModelRaw.trim() : ''
  // Fix 5c: turn-correlation id, stamped by the backend on assistant
  // replay entries so a later turn_canceled entry (handled above) can
  // find this exact message. Captured on the ChatMessage so it survives
  // for the lifetime of the bucket entry (until ring-buffer eviction).
  const replayTurnId = replayFrame.turn_id
  // ADR-087 D2 — WS-replay truncation plumbing, layer 6 of the SPA's
  // six-layer path (§7.2). Same legacy-default rule as the cold-load
  // path (rawToMessage, src/lib/api.ts) via the same helper, so both
  // paths derive the same value from the same wire shape.
  const replayTruncated = replayFrame.truncated === true
  const replayTruncationReason = normalizeTruncationReason(
    replayFrame.truncated,
    replayFrame.truncation_reason,
  )
  // FR-024 (session-core, BDD-07.3/BDD-09.4): the read-only
  // `input_disposition` marker on a stored user entry — Stop discarded this
  // input before it was delivered into the agent's model input. Mapped onto
  // the SAME quiet deliveryStatus the live `message_status` frame stamps, so
  // a reload or reconnect replay shows the identical "Not delivered" status —
  // never an error, and the archived text is kept. Absent on every delivered
  // entry, so today's rendering is unchanged there.
  const replayInputDiscarded = replayFrame.input_disposition?.state === 'discarded'
  // U8/F15/F17 — the participant display fields, read off the SAME frame the
  // other stamps come from so replay and live mint identical bubbles for the
  // same message id. `participant` exists on server-written user entries
  // (channel participants, peer requests — never the web user's own, F17);
  // `reply_to_*` exists on connector/guest reply entries (assistant role).
  const replayParticipant = replayFrame.participant
  const replayReplyToMessageId = replayFrame.reply_to_message_id
  const replayReplyToParticipant = replayFrame.reply_to_participant
  // The terminal-outcome marker, read with the same expression the coalesce
  // call site used inline — moved here so every frame-derived stamp is
  // parsed in one place.
  const replayTerminalOutcome = replayFrame.terminal_outcome === true
  return {
    role,
    text,
    messageId,
    replayClientMessageId: replayFrame.client_message_id,
    messageTimestamp,
    replayAgentId,
    replayModel,
    replayTurnId,
    replayTerminalOutcome,
    replayTruncated,
    replayTruncationReason,
    replayEffort: replayFrame.effort,
    replayTurnReasoningTokens: replayFrame.turn_reasoning_tokens,
    replayInputDiscarded,
    replayParticipant,
    replayReplyToMessageId,
    replayReplyToParticipant,
    replayRoomRef: replayFrame.room_ref,
    replayContentOriginalSizeBytes: replayFrame.content_original_size_bytes,
    replayAttachments: replayFrame.attachments,
  }
}

// Function-budget extraction (size budgets: a brand-new function must be
// under 240 lines from the start, scripts/budgets/functions.txt): the
// reconnection-dedup half of handleReplayMessageFrame's produce callback,
// split out verbatim (same statements, same comments) — no behavior change.
// Returns true when this replay entry was already applied to the bucket —
// by server-assigned id, by a prior same-turn merge, or (for legacy id-less
// entries) by the content+role+timestamp tuple — and the caller must return
// without re-applying it.
function replayAlreadyApplied(
  draft: SessionChatState,
  fields: Pick<ReplayMessageFrameFields, 'messageId' | 'role' | 'text' | 'messageTimestamp'>,
  targetSid: string,
): boolean {
  const { messageId, role, text, messageTimestamp } = fields
  if (messageId) {
    // Also check whether this id was already folded into an
    // existing bubble by the same-turn merge branch below — a
    // reconnect re-replaying frames the SPA already merged must
    // not merge them a second time (merge is an append, not an
    // idempotent overwrite, so a second pass would duplicate
    // content). Checked against the SESSION-level
    // mergedReplayMessageIds set (not just the current tail
    // bubble) — a merge always targets the then-current tail at
    // MERGE time, but by the time a reconnect re-replays that id,
    // a LATER turn may have produced a new tail bubble that never
    // saw this id merged into it. See mergedReplayMessageIds'
    // doc comment on SessionChatState for the exact failure this
    // closes. Also OR in the per-bubble field (belt-and-braces;
    // covers hand-built test fixtures that predate the
    // session-level set).
    const tailAssistantId = findLastAssistantMessageId(draft.messageOrder, draft.messagesById)
    const alreadyMerged =
      (draft.mergedReplayMessageIds?.[messageId] ?? false) ||
      (tailAssistantId != null &&
        (draft.messagesById[tailAssistantId].mergedReplayIds?.includes(messageId) ?? false))
    // A source bucket may reserve its recorded ID for tools before its
    // narration arrives. That one synthetic owner is not prose coverage.
    const pendingNarration = role === 'assistant' && draft.historyPendingNarrationId === messageId
    if ((draft.messageOrder.includes(messageId) && !pendingNarration) || alreadyMerged) {
      console.warn('chat.replay_dedup_skipped', { id: messageId, role, reason: alreadyMerged ? 'merged-id-match' : 'id-match' })
      logDiagnostic('chatReplayDedupSkipped', { messageId, role, reason: alreadyMerged ? 'merged-id-match' : 'id-match', sessionId: targetSid })
      return true
    }
  } else {
    const tailId = draft.messageOrder[draft.messageOrder.length - 1]
    const tail = tailId ? draft.messagesById[tailId] : null
    const tailTs = tail?.timestamp ?? ''
    const frameTs = messageTimestamp ?? ''
    // Only dedup on content+role if timestamps also match (or both absent).
    if (
      tail &&
      tail.role === role &&
      (tail.content ?? '') === text &&
      (tailTs === frameTs || (tailTs === '' && frameTs === ''))
    ) {
      console.warn('chat.replay_dedup_skipped', { role, reason: 'content-tuple-match' })
      logDiagnostic('chatReplayDedupSkipped', { role, reason: 'content-tuple-match', sessionId: targetSid })
      return true
    }
  }
  return false
}

// FX-E (ADR-082 D9), function-budget extraction (size budgets: a brand-new
// function must be under 240 lines from the start,
// scripts/budgets/functions.txt): the non-assistant bake of
// handleReplayMessageFrame, split out verbatim (same statements) — no
// behavior change; the caller keeps the role/toolCallOrder guard.
// Every branch above only bakes for `role === 'assistant'`
// (the empty-placeholder coalesce and same-turn-merge
// sub-paths bake-then-`return`; the T1.10 fallback
// immediately above bakes-then-falls-through), so a
// `role === 'assistant'` frame always leaves toolCallOrder
// empty by the time it reaches here. A user/system
// replay_message skips that whole `if` block, so without
// this, a tool call whose owner is a PRIOR assistant bubble —
// e.g. `set_goal` as the LAST thing in a turn, immediately
// followed by the transcript's next USER message with no
// further assistant narration replayed afterward — is left
// stranded in `toolCallOrder` forever: the only other bake
// site, the terminal `done` frame, is a no-op replay
// terminator (`isReplayTerminatorDone`, this file's `done`
// case) whenever the session has no live turn in flight — the
// ordinary case of reloading an already-completed session.
// The call then never reaches `message.tool_calls`, so
// SetGoalCardBlock (and any other tool-call renderer keyed off
// `message.tool_calls`) never sees it: the card renders live
// but silently vanishes on reload (e2e
// goal-card-position.spec.ts's post-reload assertion).
// Routed through the owner map (bakeToolCallsByOwner, same as
// the `done` case) rather than a flat "last assistant
// message" bake — correct even when more than one assistant
// bubble is currently open/pending an owner.
function bakePendingNonAssistantToolCalls(draft: SessionChatState): void {
  const fallbackMsgId = findLastAssistantMessageId(draft.messageOrder, draft.messagesById)
  bakeToolCallsByOwner(draft.messagesById, draft.toolCallOrder, draft.toolCalls, draft.toolCallOwnerMessageId ?? {}, fallbackMsgId, draft.textAtToolCallStart)
  draft.toolCalls = {}
  draft.toolCallOrder = []
  draft.textAtToolCallStart = {}
  draft.toolCallOwnerMessageId = {}
}

// Function-budget extraction (size budgets: a brand-new function must be
// under 240 lines from the start, scripts/budgets/functions.txt): the
// fresh-bubble mint of handleReplayMessageFrame, split out verbatim (same
// conditional spreads, same comments) — no behavior change. Pure over the
// parsed fields: reads nothing else (and mints an id/timestamp when the
// frame lacks one).
function buildReplayChatMessage(fields: ReplayMessageFrameFields): ChatMessage {
  const { role, text, messageId, messageTimestamp, replayAgentId, replayModel, replayTurnId, replayTruncated, replayTruncationReason, replayInputDiscarded, replayParticipant, replayReplyToMessageId, replayReplyToParticipant, replayRoomRef } = fields
  return {
    id: messageId ?? generateId(),
    role,
    content: text,
    timestamp: messageTimestamp ?? new Date().toISOString(),
    status: 'done' as const,
    ...(role === 'user' && fields.replayClientMessageId ? { clientMessageId: fields.replayClientMessageId } : {}),
    ...(fields.replayContentOriginalSizeBytes !== undefined && role !== 'system' ? { contentOriginalSizeBytes: fields.replayContentOriginalSizeBytes } : {}),
    ...(replayAgentId ? { agentId: replayAgentId } : {}),
    // Per-turn model record. Only on assistant messages (user/system turns
    // don't carry a producer model). Empty model is treated as
    // absent so the renderer doesn't show a phantom footer.
    ...(replayModel && role === 'assistant' ? { model: replayModel } : {}),
    // Fix 5c: turn-correlation id. Only meaningful on assistant
    // messages (the backend stamps turn_id on assistant + turn-
    // cancellation entries only) — lets a later turn_canceled
    // replay entry find this exact message.
    ...(replayTurnId && role === 'assistant' ? { turnId: replayTurnId } : {}),
    // #1452 S11a: a terminal outcome ends its turn segment in paged history.
    ...(fields.replayTerminalOutcome && role === 'assistant' ? { historyBoundary: 'terminal_outcome' as const } : {}),
    // ADR-087 D2 — only meaningful on assistant messages (the
    // backend only ever stamps this on the last assistant
    // transcript entry of an incomplete turn). D4a: an entry
    // with truncated:true and EMPTY content (`text === ''`)
    // still reaches here and still gets stamped — nothing in
    // this reducer conditions message creation on non-empty
    // content, so the bubble renders with no body and just the
    // D1 footer suffix, per spec.
    ...(replayTruncated && role === 'assistant'
      ? { truncated: true as const, truncationReason: replayTruncationReason }
      : {}),
    // FR-024 — the discarded-input marker exists on user entries only
    // (role-gated like turnId/model above): the minted bubble carries the
    // same quiet deliveryStatus the live path showed before the reload.
    ...(replayInputDiscarded && role === 'user' ? { deliveryStatus: 'discarded' as const } : {}),
    // The saved files of a person's message, as the history page and the
    // live echo carry them, so a rebuilt message shows the same picture or
    // file line. A row this tab already holds is not rebuilt here (the
    // checks before this point return first), so its files show once.
    ...(fields.replayAttachments?.length && role === 'user' ? { attachments: fields.replayAttachments } : {}),
    // U8/F15/F17 — participant label on user entries; the reply pair on
    // assistant entries. Role-gated like the stamps above so a minted
    // bubble matches exactly what the live path would have shown for the
    // same message id (the render parity this reducer exists for).
    ...(replayParticipant && role === 'user' ? { participant: replayParticipant } : {}),
    ...(replayReplyToMessageId && role === 'assistant' ? { replyToMessageId: replayReplyToMessageId } : {}),
    ...(replayReplyToParticipant && role === 'assistant' ? { replyToParticipant: replayReplyToParticipant } : {}),
    // K33 / FR-202: group-chat traffic (request or answer) renders collapsed.
    ...(replayRoomRef ? { roomRef: replayRoomRef } : {}),
    // Effort levels FR-058 / FR-036: the stored record and thinking snapshot, assistant entries only.
    ...(fields.replayEffort && role === 'assistant' ? { effort: fields.replayEffort } : {}),
    ...(fields.replayTurnReasoningTokens !== undefined && role === 'assistant' ? { turnReasoningTokens: fields.replayTurnReasoningTokens } : {}),
  }
}

/** Effort levels FR-058 / FR-036: stamp a replayed answering entry's effort record and thinking snapshot (both history transports carry the same stored values). */
function stampReplayEffort(
  message: ChatMessage,
  effort: ReplayMessageFrame['effort'],
  turnReasoningTokens: ReplayMessageFrame['turn_reasoning_tokens'],
): void {
  if (message.role !== 'assistant') return
  if (effort) message.effort = effort
  if (turnReasoningTokens !== undefined) message.turnReasoningTokens = turnReasoningTokens
}

// ADR-051/Fix 5c/ADR-070/ADR-087 (function-budget extraction, function-size
// gate — grandfathered row may only shrink, scripts/budgets/functions.txt):
// the `replay_message` reducer, split out of `handleReplayAndStatusFrame`
// verbatim (same statements, same nesting, only re-indented) — no behavior
// change. Handles one WS-replay transcript entry: `turn_canceled` metadata
// entries (delegated to handleTurnCanceledReplayEntry above), dedup against
// an already-live or already-replayed entry, the empty-placeholder coalesce
// and same-turn merge paths for assistant entries (delegated to
// applyAssistantReplayCoalesce above), and finally minting a fresh bubble
// for whatever wasn't coalesced/merged away. See the inline comments below
// for the many individually-cited fixes this reducer carries — unchanged
// by the extraction.
function handleReplayMessageFrame({
  frame,
  targetSid,
  withBucket,
}: {
  frame: Frame
  targetSid: string | null
  withBucket: ReplayAndStatusFrameContext['withBucket']
}): void {
  if (!targetSid) return
  sawReplayMessageThisTurn[targetSid] = true
  const replayFrame = frame as ReplayMessageFrame
  // FR-16 / Fix 5c: turn_canceled entries are metadata-only and must
  // never render as their own chat bubble. ReplayMessageFrame carries
  // no status/truncated field, so — unlike a fresh REST cold-load,
  // where the persisted TranscriptEntry.Status already says
  // "interrupted" — this WS-replay path only learns a turn was
  // cancelled from this separate turn_canceled entry, correlated by
  // TurnId to the specific assistant entry it interrupted (both
  // stamped from TranscriptEntry.TurnID by pkg/gateway/replay.go).
  // Find that message via turnId (captured below whenever an
  // assistant replay_message frame carries one) and mark it
  // interrupted the same way the live-cancel path
  // (markLastMessageInterrupted) does, so reload and live rendering
  // match — that parity is the entire point of this fix.
  if (replayFrame.role === 'turn_canceled') {
    handleTurnCanceledReplayEntry({ replayFrame, targetSid, withBucket })
    return
  }
  const fields = parseReplayMessageFrameFields(replayFrame)
  withBucket(targetSid, (b) => {
    return produce(b, (draft) => {
      // Cursor advancement is handled centrally before the switch (I1);
      // no per-case advance needed here.
      const msgs = getMessages(b)
      // #823 Opus review round 2 item 2 — see reconcileOwnOptimisticBubble above.
      if (reconcileOwnOptimisticBubble(draft, replayFrame.client_message_id, fields.messageId, fields.role, fields.replayInputDiscarded, targetSid)) return
      if (replayAlreadyApplied(draft, fields, targetSid)) return
      // Coalesce assistant text into the trailing empty assistant bubble
      // that tool_call_start frames already created.
      if (
        fields.role === 'assistant' &&
        applyAssistantReplayCoalesce(draft, {
          text: fields.text,
          messageId: fields.messageId,
          replayAgentId: fields.replayAgentId,
          replayModel: fields.replayModel,
          replayTurnId: fields.replayTurnId,
          replayTerminalOutcome: fields.replayTerminalOutcome,
          replayTruncated: fields.replayTruncated,
          replayTruncationReason: fields.replayTruncationReason,
          replayEffort: fields.replayEffort,
          replayTurnReasoningTokens: fields.replayTurnReasoningTokens,
        })
      ) {
        return
      }
      // FX-E (ADR-082 D9): bake any STILL-pending tool calls before
      // opening a message of a NON-assistant role (user/system) — see
      // bakePendingNonAssistantToolCalls above for the full reasoning.
      if (fields.role !== 'assistant' && draft.toolCallOrder.length > 0) {
        bakePendingNonAssistantToolCalls(draft)
      }
      // Founder ruling 2026-10-07 (S7): the stored user entry of a
      // /stop-redirect (id "redirect-…") directly after a cancelled assistant
      // turn means that turn was redirected, not interrupted — drop its
      // cancel marker (a turn_canceled entry marked it just before).
      if (fields.role === 'user' && isRedirectInstructionId(fields.messageId)) {
        const chat = draft.messageOrder.map((id) => draft.messagesById[id])
        const j = findPrecedingAssistantIndex(chat, chat.length)
        if (j >= 0) clearRedirectedTurnMarker(chat[j])
      }
      const newMsg = buildReplayChatMessage(fields)
      draft.messagesById[newMsg.id] = newMsg
      // #823 Opus review round 2 item 2 (founder decision Q1): a
      // replay_message is HISTORY the server already persisted — insert it
      // before the pending tail (unresolved queued/sending/failed sends),
      // not blindly at the true end of messageOrder, so a pending message a
      // session_snapshot preserved never renders ABOVE history it was sent
      // after.
      insertHistoryMessageId(draft.messageOrder, draft.messagesById, newMsg.id)
      // Ring buffer enforcement during replay — evict oldest entry plus all dependent maps.
      if (draft.messageOrder.length > MAX_MESSAGES_PER_SESSION) {
        const evictId = draft.messageOrder[0]
        evictMessageFromBucket(draft as unknown as SessionChatState, evictId)
        draft.trimmedCount += 1
      }
      void msgs // suppress unused warning — only used for dedup context above
    }) as Partial<SessionChatState>
  })
}
/**
 * #1789: the agent a live error bubble belongs to. The live frame carries none, so read it
 * from the nearest earlier message in the same session that has one. The foreground agent
 * is never used: this session may be a background one.
 */
function ownerAgentOf(msgs: ChatMessage[], m: ChatMessage): string | undefined {
  if (m.agentId) return m.agentId
  const at = msgs.indexOf(m)
  for (let i = at - 1; i >= 0; i--) if (msgs[i].agentId) return msgs[i].agentId
  return undefined
}
/**
 * #1789: the live error frame carries no entry id, so the bubble it made cannot
 * match a saved entry by id. Find it instead of adding a second copy: same code
 * and text, in the current turn (after the last user message), same agent,
 * within a few seconds of the saved entry, and not yet stamped with an id. An
 * older replayed error with identical text stays a separate row.
 *
 * For an uncoded entry the live row is the centred error notice — N5 (fix
 * round 4): the C2 branch builds `appendSystemErrorNotice` for uncoded
 * refusals, so the adoption matches a system/error row (role system, not the
 * retired assistant `refusalNotice` marker). The saved refusal is written WITH
 * its agent id (`session_refusal.go::AppendSessionRefusal`) while the live
 * frame carries none, so an UNKNOWN live owner — a fresh chat with no earlier
 * agent-bearing row for `ownerAgentOf` to read — still adopts; a KNOWN live
 * owner must equal the replay's agent. R4-1 (fix round 5): the candidate must
 * also be LIVE — an uncoded row loaded from saved history (REST page or
 * snapshot replay) carries a `historyPosition` and is the record's own
 * persisted copy, never a live twin to adopt. A coded entry keeps the strict
 * rule it always had: same `errorCode`, and when the frame names an agent the
 * live card's owner must equal it (an unknown owner never matched and still
 * does not).
 */
function findLiveCopyOfSavedError(
  msgs: ChatMessage[], display: string, code: string | undefined,
  agentId: string | undefined, timestamp: string | undefined,
): ChatMessage | undefined {
  let lastUser = -1
  for (let i = msgs.length - 1; i >= 0; i--) if (msgs[i].role === 'user') { lastUser = i; break }
  return msgs.slice(lastUser + 1).find((m) => {
    if (m.status !== 'error' || m.errorEntryId || m.content !== display) return false
    if (code) return m.errorCode === code && (!agentId || ownerAgentOf(msgs, m) === agentId) && isSameMoment(m.timestamp, timestamp)
    return !m.errorCode && m.role === 'system' && !m.historyPosition && (() => {
      const owner = ownerAgentOf(msgs, m)
      return !agentId || !owner || owner === agentId
    })() && isSameMoment(m.timestamp, timestamp)
  })
}
/** #1789: a live bubble and a saved entry describe one event only if their times are close. */
const SAME_EVENT_WINDOW_MS = 15_000
function isSameMoment(a: string | undefined, b: string | undefined): boolean {
  const ta = a ? Date.parse(a) : NaN
  const tb = b ? Date.parse(b) : NaN
  return Number.isFinite(ta) && Number.isFinite(tb) && Math.abs(ta - tb) <= SAME_EVENT_WINDOW_MS
}

export function handleReplayAndStatusFrame({ frame, targetSid, get, withBucket, showRateLimitEvent }: ReplayAndStatusFrameContext): boolean {
  switch (frame.type) {
        case 'replay_error': {
          // ADR-051 — historical (replay) error frame. Mirrors the live
          // `case 'error'` translation path but with two replay-specific
          // twists: (1) the typed payload has NO `detail` field (the gateway
          // strips provider internals before persisting to transcript.jsonl),
          // so the "Technical details" disclosure will never mount on replay
          // — `errorCode` is still stamped for code-based styling though;
          // (2) coalesce into the trailing streaming assistant bubble when
          // one exists (a partial assistant reply followed by the error in
          // the same turn is one logical unit), else push a fresh error
          // bubble. The live `case 'error'` did not coalesce because a live
          // streaming bubble is closed by the C8 union sweep above; on
          // replay, bubbles are created finalized (isStreaming:false) so
          // that sweep is a no-op and we need to explicitly coalesce.
          if (!targetSid) break
          const replayEntryId = readEntryIdFromFrame(frame)
          const replayLlmError = readLLMErrorFromReplayFrame(frame)
          // Only the message is used here; the detail level never changes it.
          const replayDisplay = replayLlmError
            ? getLLMErrorDisplay(replayLlmError, true).message
            : (frame.message ?? '')
          withBucket(targetSid, (b) => {
            // Dedup: if a bubble carrying this entry_id is already in the
            // bucket (live path stamped it on the same error, or a
            // reconnect re-replayed the same window), no-op. This is the
            // symmetric half of the live `case 'error'` dedup. R4-1 (fix
            // round 5): a row whose own id IS the entry id — a REST-loaded
            // persisted copy of that exact record — is already shown too;
            // adopting any other row for it would let two rows claim one
            // record.
            if (replayEntryId) {
              const alreadyRendered = getMessages(b).some(
                (m) => m.errorEntryId === replayEntryId || m.id === replayEntryId,
              )
              if (alreadyRendered) return {}
              const live = findLiveCopyOfSavedError(getMessages(b), replayDisplay, replayLlmError?.code, frame.agent_id, frame.timestamp)
              if (live) {
                return produce(b, (draft) => {
                  const m = draft.messagesById[live.id]
                  if (m) m.errorEntryId = replayEntryId
                }) as Partial<SessionChatState>
              }
              // Architect round-5 F1: a saved error with no code is an Omnipus
              // notice, such as the refusal of one task-chat message — never a
              // turn's end. It stays its own row: it never relabels, empties or
              // closes the assistant answer before it, and its entry id dedups
              // a re-replay. N4 (fix round 3): the row carries the record's
              // persisted shape — role "system", status "error" — so live,
              // socket-snapshot reload and REST history all draw the same
              // centred error notice through one renderer, not an unmarked
              // assistant bubble.
              if (!replayLlmError) return appendSystemErrorNotice(b, replayDisplay, replayEntryId)
            }
            // Coalesce into the trailing streaming assistant bubble when
            // one exists. The live path closes the bubble via the C8 union
            // sweep (it iterates isStreaming/status==='streaming'); on
            // replay, bubbles are created finalized, so find the trailing
            // assistant message explicitly and stamp it. Same content rule
            // as the live path: keep existing streamed narration, only use
            // the translated copy when the bubble is empty.
            const lastAssistantId = findLastAssistantMessageId(b.messageOrder, b.messagesById)
            if (lastAssistantId) {
              const lastMsg = b.messagesById[lastAssistantId]
              // Only coalesce when the trailing assistant bubble was itself
              // part of THIS error turn — i.e. it's currently marked as
              // 'streaming' (live-replay hybrid: bubble carried over from
              // the live side and not yet closed) OR has empty/blank content
              // (a placeholder that never received tokens before the error
              // fired). Otherwise push a fresh error bubble (the trailing
              // assistant message belongs to a PRIOR, healthy turn).
              const lastContentEmpty = !lastMsg.content || !lastMsg.content.trim()
              if (lastMsg.isStreaming || lastMsg.status === 'streaming' || lastContentEmpty) {
                return produce(b, (draft) => {
                  const m = draft.messagesById[lastAssistantId]
                  if (!m) return
                  if (lastContentEmpty) m.content = replayDisplay
                  m.isStreaming = false
                  m.status = 'error'
                  m.pendingTextBoundary = false
                  if (replayLlmError) {
                    m.errorCode = replayLlmError.code
                    if (replayEntryId) m.errorEntryId = replayEntryId
                  }
                }) as Partial<SessionChatState>
              }
            }
            // No trailing assistant bubble to coalesce into — push a fresh
            // error bubble. Matches the live path's errMsg shape (minus the
            // verbose detail, which the replay payload never carries).
            const replayErrMsg: ChatMessage = {
              id: generateId(),
              role: 'assistant',
              content: replayDisplay,
              timestamp: new Date().toISOString(),
              status: 'error',
              isStreaming: false,
              ...(replayLlmError
                ? {
                    errorCode: replayLlmError.code,
                    ...(replayEntryId ? { errorEntryId: replayEntryId } : {}),
                  }
                : {}),
            }
            const replayMsgs = [...getMessages(b), replayErrMsg]
            return applyMessageArray(replayMsgs, b)
          })
          break
        }

        case 'replay_message': {
          handleReplayMessageFrame({ frame, targetSid, withBucket })
          break
        }

        case 'media': {
          // Screenshots, inline media and office-preview thumbnail groups
          // (office-preview spec §5.2). Body lives in media-frames.ts (chat-links
          // U8) so this pinned function does not grow.
          applyMediaFrame(frame, targetSid, withBucket)
          break
        }

        case 'rate_limit': {
          // ADR-091 D7/FR-E-002: rate_limit is session-scoped
          // (SESSION_SCOPED_FRAME_TYPES) — a missing-id instance is already
          // dropped at the top of handleFrame, so targetSid is guaranteed
          // non-null here. No `?? getActiveSid()` fallback (cross-family
          // review finding 18: that fallback is exactly what let an untagged
          // rate_limit get filed under whatever session happened to be
          // active).
          if (!targetSid) break
          const rlFrame = frame as RateLimitFrame
          const event: RateLimitEventData = {
            scope: rlFrame.scope,
            resource: rlFrame.resource,
            policyRule: rlFrame.policy_rule,
            retryAfterSeconds: rlFrame.retry_after_seconds,
            agentId: rlFrame.agent_id,
            tool: rlFrame.tool,
          }
          showRateLimitEvent(targetSid, event)
          break
        }

        case 'goal_status': {
          // ADR-049 D6/US-12 + ADR-053 FE-1/US-14: session-scoped (in
          // SESSION_SCOPED_FRAME_TYPES above) — targetSid is already
          // resolved/dropped per the routing rules at the top of handleFrame.
          //
          // PER-GOAL-ID pill map (FE-1): the frame carries `goal_id`. Key the
          // pill map by exactly that goal_id so a session with 2 goals shows 2
          // pills (DEL-F41: no `'_default'` fallback — an absent goal_id files
          // nothing). Also maintain the legacy single `goalStatus` (latest
          // frame across all goals) for back-compat with GoalIndicator's
          // loop-only rendering path AND Stop's isGoalRunning. The tray/pill
          // components still decide whether/how to RENDER each state — no
          // special-casing of that kind here (GoalPillTray owns the "keep a
          // terminal pill visible briefly, then stop showing it" behaviour).
          //
          // What IS special-cased here, deliberately: `evictGoalPillsOverCap`
          // (regression fix, bc66345f follow-up — see goalPills' doc comment
          // above and the function's own comment for the full reasoning).
          // Before bc66345f every frame shared the `'_default'` key, so this
          // map never grew past 1 entry; bc66345f's stable per-generation
          // `goal_id` (a correct, necessary fix — the multi-goal tray cannot
          // work without it) incidentally made this map's cardinality
          // unbounded, leaking one permanent tombstone per terminated goal
          // (done/failed/cleared) with no way for the user to dismiss it.
          // This is a memory-bound/GC decision (is this entry ever going to
          // change again?), not a render decision (should it be shown right
          // now?) — the render policy the comment above still refers to is
          // untouched.
          //
          // DEL-F41 (FR-039): an EMPTY-goal_id frame is an UNKNOWN
          // association and files NO pill at all — the invented `'_default'`
          // compatibility key is removed outright. The old `'_default'`
          // eviction dance (ADR-088 D5) existed only to evict that compat
          // entry once a keyed frame arrived; with the entry never minted,
          // there is nothing to evict. An unknown goal can never be matched
          // to the exact keyed criteria the thinking/error indicators read,
          // so it stays neutral.
          //
          // ADR-088 code-review round 1, Finding 1 (HIGH): the pill for
          // the goal's own key is no longer stored verbatim — it goes through
          // `mergeGoalPillFrame` so a routine, criteria-less progress frame
          // cannot clobber a record a prior `set_goal` write already
          // authored. `goalStatus` (the legacy single latest-frame selector,
          // feeding only `GoalIndicator`, which never reads criteria) stays
          // store-verbatim — this fix is scoped to `goalPills` only, the
          // field the record card actually reads. See `mergeGoalPillFrame`'s
          // doc comment for the merge rule.
          if (!targetSid) break
          const goalFrame = frame as GoalStatusFrame
          // DEL-F41 (FR-039): the pill key is the frame's OWN goal_id and
          // nothing else — an unknown association (a frame carrying no
          // goal_id at all) mints NO `_default` compatibility key.
          const goalId = goalFrame.goal_id && goalFrame.goal_id.length > 0 ? goalFrame.goal_id : null
          withBucket(targetSid, (b) => {
            // Operator-reported UX fix (2026-09-08): the goal-ack line — see
            // buildGoalAckInsertion's doc comment above for the full design
            // (why this frame, why idempotent-by-goal_id, and the durability
            // tradeoff vs. a persisted transcript anchor). Applied in the
            // SAME withBucket pass as the pill-map update below (one set()
            // call) rather than a second withBucket, so a reattach that
            // fires both the pill update and the first-ever ack insertion
            // renders as one atomic state transition, not two.
            const ackInsertion = buildGoalAckInsertion(b, goalFrame)
            // Unknown association: no keyed pill (DEL-F41). The legacy scalar
            // `goalStatus` is still written verbatim — KEEP (FR-039): Stop's
            // isGoalRunning reads it — but `goalPills` (the exact-keyed join
            // the thinking/error indicators read) gets no entry.
            if (!goalId) {
              return { goalStatus: goalFrame, ...ackInsertion }
            }
            const storedPill = b.goalPills?.[goalId]
            const mergedPill = mergeGoalPillFrame(storedPill, goalFrame)
            const merged = { ...(b.goalPills ?? {}), [goalId]: mergedPill }
            return {
              goalStatus: goalFrame,
              goalPills: evictGoalPillsOverCap(merged),
              ...ackInsertion,
            }
          })
          break
        }

        case 'browser_handover_notice': {
          // ADR-085 BROWSER-FR-042 (render half) / FR-044 (SPA idempotency
          // half), wave B8 (C-73 — this arm and buildBrowserHandoverInsertion
          // are this file's ENTIRE B8 region; neither reads nor edits any
          // goal_status symbol). Session-scoped (in SESSION_SCOPED_FRAME_TYPES
          // above) — targetSid is already resolved/dropped per the routing
          // rules at the top of handleFrame. See buildBrowserHandoverInsertion's
          // doc comment for the idempotency/append-at-tail rationale (mirrors
          // buildGoalAckInsertion's pattern — C-73).
          if (!targetSid) break
          const handoverFrame = frame as BrowserHandoverNoticeFrame
          withBucket(targetSid, (b) => buildBrowserHandoverInsertion(b, handoverFrame) ?? {})
          break
        }

        case 'context_window_notice': {
          if (!targetSid) break
          const noticeFrame: ContextWindowNoticeFrame = frame
          // Live and replay share this carrier. Preference never controls storage.
          withBucket(targetSid, (b) => {
            if (b.messagesById[noticeFrame.entry_id]) return {}
            return produce(b, (draft) => {
              draft.messagesById[noticeFrame.entry_id] = {
                id: noticeFrame.entry_id,
                session_id: noticeFrame.session_id,
                role: 'system',
                type: noticeFrame.type,
                content: noticeFrame.notice.message,
                timestamp: noticeFrame.timestamp,
                status: 'done',
                agentId: noticeFrame.agent_id,
                turnId: noticeFrame.turn_id,
                contextWindowNotice: noticeFrame.notice,
              }
              insertHistoryMessageId(draft.messageOrder, draft.messagesById, noticeFrame.entry_id)
              if (draft.messageOrder.length > MAX_MESSAGES_PER_SESSION) {
                evictMessageFromBucket(draft, draft.messageOrder[0])
                draft.trimmedCount += 1
              }
            })
          })
          break
        }

        case 'goal_outcome': {
          // Goal outcome line (founder decision 2026-09-14) — how a goal ended,
          // pushed live at the ending or re-sent by replay from the persisted
          // `system_subtype: goal_outcome` entry. Session-scoped (in
          // SESSION_SCOPED_FRAME_TYPES above). buildGoalOutcomeInsertion
          // (src/lib/goalOutcome.ts) drops a frame whose id the bucket already
          // holds, so live + replay + cold load converge on one line.
          if (!targetSid) break
          const outcomeFrame = frame as GoalOutcomeFrame
          withBucket(targetSid, (b) => buildGoalOutcomeInsertion(b, outcomeFrame) ?? {})
          break
        }

        case 'helper_event': {
          if (!targetSid) break
          const inForeground = useSessionStore.getState().activeSessionId === targetSid
          withBucket(targetSid, (b) => buildHelperEventInsertion(b, frame, inForeground))
          break
        }

        case 'loop_status': {
          // ADR-049 D6/US-12: session-scoped, same store-verbatim pattern as goal_status.
          if (!targetSid) break
          const loopFrame = frame as LoopStatusFrame
          withBucket(targetSid, () => ({ loopStatus: loopFrame }))
          break
        }

        case 'ask_user_question': {
          // askuserquestion-tool-spec v3 §3: session-scoped (card.session_id,
          // resolved into targetSid above). Store the card verbatim — a
          // pending card renders the tabbed question zone and locks the
          // composer; a terminal (answered/cancelled) card renders the
          // collapsed record (§0.6: from THIS record, never a parse of the
          // resume message) and unlocks the composer.
          if (!targetSid) break
          const askFrame = frame as AskUserQuestionFrame
          withBucket(targetSid, () => ({ pendingAsk: askFrame.card }))
          break
        }

        case 'plan_status': {
          // ADR-049 R3/FR-099: GLOBAL frame — PlanStatusFrame carries no
          // session_id (correlated by plan_id, not any chat thread), so it
          // is NOT routed through targetSid/withBucket at all. Invalidate
          // the plan/task query caches so PlansFilterBand/BoardView (which read
          // Plan.state/plan_phase/paused_reason directly off the REST
          // response, not off this frame) refetch and re-render with the
          // new state — including the "paused — owner disabled" surfacing
          // (US-10 AS-7), which is driven entirely by the refetched Plan
          // object's own fields, not by anything stored from this frame.
          //
          // Scoped + debounced (refetch-storm fix) — see
          // schedulePlanStatusInvalidate's doc comment above.
          const planFrame = frame as PlanStatusFrame
          schedulePlanStatusInvalidate(planFrame.plan_id)
          break
        }

        case 'judge_verdict': {
          // ADR-049 D2/D4/US-13: ALWAYS feeds the ActivityPanel's judge row
          // via a dedicated global store (mirrors the #283/#264
          // whatsapp_pairing/notification pattern: accessed via getState()
          // at frame time, never routed through a session bucket) —
          // unconditional, regardless of session_id.
          //
          // Live-thread-card fix (2026-09-14): the frame now OPTIONALLY
          // carries `session_id` for scope=task/scope=goal
          // (JudgeVerdictFrame.yaml). When present, ALSO insert the verdict
          // as a thread message in that session — see
          // buildJudgeVerdictInsertion's own doc comment
          // (src/lib/judgeVerdictThread.ts) for the anchoring/de-dup
          // contract. A frame without session_id (scope=plan, or any legacy
          // emission) keeps exactly today's panel-only behaviour.
          const verdictFrame = frame as JudgeVerdictFrame
          useJudgeActivityStore.getState().apply(verdictFrame)
          if (verdictFrame.session_id) {
            withBucket(verdictFrame.session_id, (b) => buildJudgeVerdictInsertion(b, verdictFrame) ?? {})
          }
          break
        }

        case 'knowledge_index_progress': {
          // ADR-067 FR-080: GLOBAL frame (no session_id — it describes a
          // knowledge base, not a chat). Same shape as the whatsapp_pairing /
          // notification cases: applied through getState() at frame time so
          // chatStore stays decoupled from the knowledge store.
          //
          // Without this case the frame was validated, counted as known, and
          // then dropped on the floor — which is why every knowledge base in
          // the Library reported "no indexing progress received" forever.
          useKnowledgeIndexStore.getState().apply(frame as KnowledgeIndexProgressFrame)
          break
        }

        case 'whatsapp_pairing': {
          // #283: global (not session-tied) — record QR/status for the Channels
          // config panel. Accessed via getState() at frame time (not a hook
          // subscription) so chatStore stays decoupled from the pairing store.
          useWhatsAppPairingStore
            .getState()
            .apply(frame as WhatsAppPairingFrame)
          break
        }

        case 'notification_created':
        case 'notification_changed': {
          // #264: global (not session-tied) — push into the dedicated
          // Notifications store backing the header notification center. Mirrors
          // the #283 whatsapp_pairing case: accessed via getState() at frame
          // time so chatStore stays decoupled from the notifications store.
          // The store applies the §8.4.3 revision rule.
          useNotificationsStore
            .getState()
            .apply(frame as NotificationCreatedFrame | NotificationChangedFrame)
          break
        }

        case 'notification_deleted':
        case 'notification_cleared': {
          // §7.2 removals: one item, or every id of one Clear all / sweep.
          // The store removes an id only when the frame is newer than the
          // item (§8.4.3 rule 2); a replayed frame changes nothing.
          useNotificationsStore
            .getState()
            .applyRemoval(frame as NotificationDeletedFrame | NotificationClearedFrame)
          break
        }

        case 'tool_approval_required':
          // ADR-091 D7/FR-E-002: session-scoped (SESSION_SCOPED_FRAME_TYPES)
          // — a missing-id instance is already dropped at the top of
          // handleFrame, so frame.session_id (which enqueue reads directly)
          // is guaranteed present here.
          useToolApprovalStore.getState().enqueue(frame)
          // session-core-build-20261008 ARCHITECT-ANSWER-U8-U11, U11 N2:
          // approval frames carry the HELPER's session id, never the main's,
          // so the frame itself must never be matched against mains. The
          // roster refetch is what lets a main's needs_attention refresh
          // from server truth.
          scheduleSessionListRefresh({ atOnce: true })
          break

        case 'tool_approval_resolved':
          // The server closed this approval (a decision from any tab, timeout,
          // Stop, agent deletion, shutdown) — drop it here and keep it dropped.
          useToolApprovalStore.getState().markResolved(frame.approval_id)
          // U11 N2, same reasoning as tool_approval_required above: any
          // approval frame refreshes the roster; the frame's helper session
          // id is never matched against mains.
          scheduleSessionListRefresh({ atOnce: true })
          break

        case 'session_state': {
          // ADR-092 budget split: the full handling (tool-approval
          // reconcile, pending-ask reconcile, and active-turn mirroring) now
          // lives in handleSessionStateFrame above — see that function's
          // doc comment and inline comments for the complete reasoning.
          handleSessionStateFrame(frame as SessionStateFrame, targetSid, get, withBucket)
          break
        }

        case 'system_overload':
          useUiStore.getState().addToast({
            message: frame.message ?? 'System at capacity — agent action blocked. Retry shortly.',
            variant: 'warning',
          })
          break

        case 'replay_warning':
          // Gateway detected duplicate tool_call_ids in the transcript on
          // replay. Server-only slog.Warn was invisible to operators because
          // the count was buried in done.Stats. One-shot toast surfaces it.
          useUiStore.getState().addToast({
            message: frame.message,
            variant: 'warning',
          })
          break

        case 'cancel_stage':
          // B3: gateway is broadcasting cancel progress for this session.
          // Write the stage into the per-session bucket so the UI can update
          // the stop-button label in real time. The done handler (above) clears
          // it back to null once the turn is definitively over.
          withBucket(targetSid, () => ({ cancelStage: frame.stage }))
          break

        case 'session_mode_updated':
          // ADR-092: acknowledgement of a LIVE session_mode_update send —
          // the session's resolved per-chat Auto-approve state. Always an
          // ack; there is no rejection case. A page reload or WS reconnect
          // does NOT re-arrive here (there is no "echo" of this frame on
          // reconnect) — that case is covered separately by
          // SessionStateFrame.auto_approve_modifier in
          // handleSessionStateFrame's 'session_state' case above, which is
          // what actually survives a reload. targetSid (not frame.session_id
          // directly) matches every other session-scoped case in this
          // switch — same resolver, same fallback behaviour if the frame is
          // ever missing it.
          withBucket(targetSid, () => ({ autoApproveEffective: frame.auto_approve_effective }))
          break

        case 'device_pairing_request':
          // I2: a new device is requesting pairing approval. DevicesSection
          // polls the ['devices'] query while open; invalidating it surfaces the
          // new pending request immediately instead of waiting for the next poll.
          queryClient.invalidateQueries({ queryKey: ['devices'] })
          break
    default:
      return false
  }
  return true
}
