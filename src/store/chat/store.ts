// store.ts: Zustand chat-store creation, frame handling, and foreground synchronization

import { create } from 'zustand'
import { produce } from 'immer'
import { generateId } from '@/lib/constants'
import { useSessionStore } from '@/store/session'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { firstDrainableIndex } from './queue-target'
import { blockSendForWorkspaceEntry } from '@/store/session/workspaceSendGate'
import { recipientAddressHoldsQueue, setRosterReleaseDrain } from './recipientSend'
import { registerWorkspaceEntryQueueResume } from '@/store/session/workspaceEntryFlow'
import type { Message } from '@/lib/api'
import { logDiagnostic } from '@/lib/telemetry'
import { endTurnState, findLastAssistantMessageId, findOpenAssistantMessageId, getMessages } from './messages'
import { EMPTY_BUCKET, RATE_LIMIT_CLEAR_MS, rateLimitClearTimers, replayingClearTimers, replayingStartedAt, sawReplayMessageThisTurn } from './runtime-state'
import { applyMessageArray, emptySessionState, omitKeys } from './session'
import { flushHeldClearProjection, retryClearTranscriptRead } from './clear-refetch'
import type { ChatMessage, ChatStore, OutboundQueueItem, RateLimitEventData, SessionChatState } from './types'
import type { SessionModelChoice } from './model-choice'
import { createOutboundResponseSlice } from './slices/outbound-responses'
import { createOutboundLifecycleSlice } from './slices/outbound-lifecycle'
import { createFirstSendActions, firstSendBlocksQueue, getPendingFirstSend } from './first-send'
import { createFrameSlice } from './slices/frames'
import { initialDraftState } from './draft-state'
import { bindDraftHost } from './drafts'
import { currentSendCapability, drainSubmission, legacyQueueEntryToItem, observeBoundSendFrame } from '@/lib/bound-send'
import { withdrawMessage } from './withdraw-message'
import { createHistorySlice, emptyHistoryState } from './history'
import { createHistoryFrameOwner } from './history-replay'
import { applyHistoryPageToBucket } from './history-merge'
import { ingestHistorySystemLines } from './system-lines'
import { advanceHistoryEntryGenerations } from '@/lib/historyEntryReads'
import { mergeRecordedSessionTokens } from './session-usage'
import { currentHistoryState, withLiveHistoryBucket } from './history-live'
import { armStopGuard, interruptStreamingInOtherBucket, shownCheckpointFor, type CancelShown } from './stop-checkpoint'

// HIGH-2: consecutive unknown frame counter. Reset on any known-good frame.
// On threshold (5), promotes to a user-visible warning toast.
const chatRuntime = { unknownFrameCount: 0, agentIdAtLastMintSend: null as string | null }

/** Update only the foreground pending message's preference, never its request.
 *  A choice made in another chat/workspace must not affect this message. */
function pendingModelChoicePatch(
  state: ChatStore,
  model: string | null,
  provider: string | null | undefined,
  effort?: Pick<SessionModelChoice, 'effort' | 'effortByCommand'>,
): Partial<Pick<ChatStore, 'pendingFirstSend'>> {
  const pending = getPendingFirstSend(state)
  if (!pending || pending.sessionId !== null
    || useSessionStore.getState().activeSessionId !== '__pending'
    || (useWorkspacesStore.getState().activeWorkspaceId || null) !== pending.workspaceId) return {}
  return {
    pendingFirstSend: {
      ...pending,
      modelChoice: model ? { model, provider: provider ?? null, ...(effort?.effort ? { effort: effort.effort, ...(effort.effortByCommand ? { effortByCommand: true } : {}) } : {}) } : undefined,
    },
  }
}

/** Sends one drained queue item, forwarding its #823 correlation id/timestamp
 * for a QueuedOutboundMessage (a legacy plain-string entry has neither).
 * Module scope so it doesn't count against maybeDrainNext's/create()'s
 * grandfathered line budget (scripts/budgets/functions.txt). */
function drainQueuedMessage(get: () => ChatStore, next: OutboundQueueItem): void {
  // #1428 step 2 (spec 4.6.1): a legacy string entry is never sent; a stored
  // submission drains through the bound pipeline and its eligibility check.
  if (typeof next === 'string') {
    legacyQueueEntryToItem(next)
  } else if (next.submission) {
    drainSubmission(next.submission)
  } else {
    get().sendMessage(next.content, { clientMessageId: next.id, queuedAt: next.timestamp, queueSeq: next.seq ?? 0 })
  }
}

type JudgeVerdictHistoryEntry = Message & { type: 'judge_verdict'; verdict: NonNullable<Message['verdict']> }

/** Builds the withBucket patch for mergeJudgeVerdictHistory. Module scope
 * (same rationale as drainQueuedMessage above) so it doesn't count against
 * create()'s grandfathered line budget (scripts/budgets/functions.txt) —
 * see the action's own doc comment on the ChatStore interface / its call
 * site below for the full anchor-position reasoning; this function is a
 * pure extraction, no behaviour change. */
function buildJudgeVerdictHistoryPatch(
  b: SessionChatState,
  verdictEntries: JudgeVerdictHistoryEntry[],
  historyMessages: Message[],
): Partial<SessionChatState> {
  return produce(b, (draft) => {
    for (const verdictMsg of verdictEntries) {
      if (draft.messagesById[verdictMsg.id]) continue
      const historyIdx = historyMessages.indexOf(verdictMsg)
      // Anchor 1 — TURN ID (the reliable one, live-verified necessary):
      // scan the REST list backward from the verdict for the nearest
      // preceding entry that carries a turnId (the judged turn's own
      // assistant message — `writeGoalVerdictTranscript` writes the
      // verdict immediately after that turn's entries), then insert
      // after the LAST bucket message carrying that same turnId.
      // Timestamps CANNOT order against a replay-populated bucket:
      // replay frames carry no timestamp (pkg/gateway/replay.go's
      // generic ReplayMessageFrame sets Role/Content/AgentId/TurnId/
      // Model only), so every replay-created ChatMessage is stamped
      // with its ARRIVAL time — live-verified to make every bucket
      // "timestamp" newer than every persisted verdict timestamp,
      // which dumped both cards at index 0. turn_id is the one stable
      // per-turn correlator both carriers share (REST Message.turn_id
      // ↔ ReplayMessageFrame.turn_id → ChatMessage.turnId).
      let insertPos = -1
      for (let j = historyIdx - 1; j >= 0 && insertPos === -1; j--) {
        const anchorTurnId = historyMessages[j].turnId
        if (!anchorTurnId) continue
        for (let k = draft.messageOrder.length - 1; k >= 0; k--) {
          const m = draft.messagesById[draft.messageOrder[k]]
          if (m?.turnId === anchorTurnId) { insertPos = k + 1; break }
        }
      }
      // Anchor 2 — CONTENT (legacy fallback, best-effort): nearest
      // preceding user/assistant entry with non-empty content; insert
      // after the last bucket message with identical content. Only
      // reachable for transcripts whose entries predate turn-id
      // stamping. Best-effort by nature: identical contents across
      // turns resolve to the LAST match, which can over-shoot for a
      // repeat-reply pattern — accepted, since without turn ids there
      // is no better signal on either carrier.
      if (insertPos === -1) {
        for (let j = historyIdx - 1; j >= 0 && insertPos === -1; j--) {
          const anchor = historyMessages[j]
          if ((anchor.role !== 'user' && anchor.role !== 'assistant') || !anchor.content) continue
          for (let k = draft.messageOrder.length - 1; k >= 0; k--) {
            const m = draft.messagesById[draft.messageOrder[k]]
            if (m && (m.role === 'user' || m.role === 'assistant') && m.content === anchor.content) {
              insertPos = k + 1
              break
            }
          }
        }
      }
      // No anchor found at all (verdict precedes every bucket message,
      // or empty bucket) — append at the end.
      if (insertPos === -1) insertPos = draft.messageOrder.length
      draft.messagesById[verdictMsg.id] = verdictMsg as ChatMessage
      draft.messageOrder.splice(insertPos, 0, verdictMsg.id)
    }
  }) as Partial<SessionChatState>
}

// agentIdAtLastMintSend records the agent that was active when the most recent
// session-minting message went out (a send with no session_id). The
// `session_started` ack for that mint carries the agent the SERVER resolved,
// and adopting it unconditionally lets a late ack silently override a newer
// explicit user choice: pick Mia, send, switch the picker to Jim, then the
// in-flight ack (resolved under Mia) snaps the picker back to Mia and the next
// turn runs as an agent the user did not choose. Explicit user intent must win
// over a stale server echo, so the ack only adopts frame.agent_id while the
// selection is still the one the mint was sent under. null means "no mint in
// flight" (the ordinary case, where adopting the server's answer is correct).

export const useChatStore = create<ChatStore>((set, get) => {
  // ── Internal helpers that mutate a named session bucket ─────────────────────
  // These read/write sessionsById[sid] and then re-sync foreground fields.

  // ADR-091 D7/FR-E-002: returns null when no session is active, in every
  // environment — the test-mode FALLBACK_SID ('__default') fallback is
  // deleted (cross-family review finding 18). Frame writers must
  // early-return on null.
  function getActiveSid(): string | null {
    return useSessionStore.getState().activeSessionId
  }

  /**
   * Project a session bucket to foreground ChatStore fields
   * (messageOrder+messagesById → messages[], and messagesById passed
   * through as-is for O(1) per-id lookups — see ChatStore.messagesById's
   * doc comment). Also derives `lastAssistantMessageId` (see
   * ChatStore.lastAssistantMessageId's doc comment) — a backward linear
   * scan with early-exit, strictly dominated by the getMessages() O(N)
   * build already happening here.
   */
  function bucketToForeground(bucket: SessionChatState): Omit<SessionChatState, 'messageOrder' | 'trimmedCount' | 'spanBySpanId' | 'pendingSpanUpdatesBySpanId' | 'toolCallOwnerMessageId' | 'providerFallbackPairsSeen'> & { messages: ChatMessage[]; lastAssistantMessageId: string | null } {
    const rest = omitKeys(bucket, ['messageOrder', 'trimmedCount', 'spanBySpanId', 'pendingSpanUpdatesBySpanId', 'toolCallOwnerMessageId', 'providerFallbackPairsSeen'] as const)
    return {
      ...rest,
      messages: getMessages(bucket),
      // ADR-070 §2.7 (grill-spec round 2, NEW-002): routed through the same
      // eligibility helper the write-side handlers use, so the ARIA "New
      // response" announcement this field solely drives cannot fire early
      // for a bubble that was only closed because a mid-turn steer landed
      // after it. Traced against the ordinary (non-steer) case: the final
      // reply is always the raw tail once it's genuinely done, so this is a
      // no-op change there — same id, same behavior as before.
      lastAssistantMessageId: findOpenAssistantMessageId(bucket.messageOrder, bucket.messagesById),
    }
  }

  /** Find or lazily create a bucket for sid. No-op if sid is null. */
  function withBucket(sid: string | null, updater: (bucket: SessionChatState) => Partial<SessionChatState>): void {
    if (!sid) return
    set((state) => {
      const existing = state.sessionsById[sid] ?? emptySessionState()
      const patch = updater(existing)
      const updated: SessionChatState = { ...existing, ...patch }
      const sessionsById = { ...state.sessionsById, [sid]: updated }
      const activeSid = getActiveSid()
      const activeBucket = (activeSid ? sessionsById[activeSid] : null) ?? EMPTY_BUCKET
      return { sessionsById, ...bucketToForeground(activeBucket) }
    })
  }

  /** Re-sync foreground fields from sessionsById after an external session switch. */
  function syncForeground(): void {
    set((state) => {
      const activeSid = getActiveSid()
      const fg = (activeSid ? state.sessionsById[activeSid] : null) ?? EMPTY_BUCKET
      return bucketToForeground(fg)
    })
  }

  /**
   * Sets a session's rate-limit event and arms the shared auto-clear timer:
   * cancels any existing timer for the session, stores the new event, then
   * after RATE_LIMIT_CLEAR_MS clears it — but only if the bucket's event is
   * still referentially the one just set (a newer rate_limit event that
   * replaced it before the timer fired is left alone). Shared by
   * setRateLimitEvent and the 'rate_limit' WS-frame handler so the
   * "set + timeout + clear" logic isn't implemented twice.
   */
  function armRateLimitClear(sid: string, event: RateLimitEventData): void {
    if (rateLimitClearTimers[sid] != null) {
      clearTimeout(rateLimitClearTimers[sid])
      delete rateLimitClearTimers[sid]
    }
    withBucket(sid, () => ({ rateLimitEvent: event }))
    rateLimitClearTimers[sid] = setTimeout(() => {
      delete rateLimitClearTimers[sid]
      set((state) => {
        const bucket = state.sessionsById[sid]
        if (!bucket || bucket.rateLimitEvent !== event) return {}
        const updated: SessionChatState = { ...bucket, rateLimitEvent: null }
        const sessionsById = { ...state.sessionsById, [sid]: updated }
        const activeSid = getActiveSid()
        const fg = (activeSid ? sessionsById[activeSid] : null) ?? EMPTY_BUCKET
        return { sessionsById, ...bucketToForeground(fg) }
      })
    }, RATE_LIMIT_CLEAR_MS)
  }

  /**
   * BUG FIX (2026-07, offline-queue drain): pop and send the next drained
   * message, but ONLY if no turn is currently in flight. Called every time a
   * turn ends (done/error frames, explicit cancel, the C8 stream-clear sweep,
   * or a failed send) so queued messages go out one at a time instead of the
   * old synchronous loop that fired `sendMessage` for the whole queue in one
   * tick — which silently dropped every message after the first because the
   * very first call flips `isStreaming` synchronously and every subsequent
   * call in that same loop hit the `isStreaming` guard in `sendMessage` (that
   * guard shows a connection-error banner and returns WITHOUT re-enqueuing,
   * unlike the disconnected-WS branch checked immediately after the
   * isStreaming guard in sendMessage).
   *
   * Reads `isStreaming` fresh via `get()` rather than trusting a closed-over
   * value, since callers invoke this synchronously from inside a `set()`
   * update that may have just flipped it.
   */
  function maybeDrainNext(): void {
    const { pendingDrainQueue, isStreaming } = get()
    if (pendingDrainQueue.length === 0 || isStreaming || firstSendBlocksQueue(get())) return
    // #1428 (spec 4.10): no drain while the connection is unconfirmed or
    // unsupported; items stay queued. bound-send.ts drains again when the
    // connection reports `supported`. Checked BEFORE the pop, so nothing is lost.
    const capability = currentSendCapability()
    if (capability === 'unconfirmed' || capability === 'unsupported') return
    // Gate BEFORE the pop: sendMessage may refuse an unresolved destination.
    if (blockSendForWorkspaceEntry('drain')) return
    // @-recipient hold (founder 2026-10-11 Q1 B) — also BEFORE the pop: a
    // queued @-addressed message must not drain into an unaddressed first
    // send (recipient is valid only together with session_id, and dropping
    // the addressing silently is forbidden). The hold releases as soon as a
    // session exists, and the message then drains WITH its recipient.
    const head = pendingDrainQueue[firstDrainableIndex(pendingDrainQueue, useSessionStore.getState().activeSessionId)]
    if (head === undefined) return
    if (recipientAddressHoldsQueue(typeof head === 'string' ? head : head.content)) return
    // #1428: only a message written in the open chat (or a first message with
    // no chat yet) may go now; the others wait until their chat is opened.
    const index = firstDrainableIndex(pendingDrainQueue, useSessionStore.getState().activeSessionId)
    if (index < 0) return
    const next = pendingDrainQueue[index]
    set({ pendingDrainQueue: pendingDrainQueue.filter((_, i) => i !== index) })
    drainQueuedMessage(get, next)
  }

  const historyFrames = createHistoryFrameOwner({ set, get, withBucket })
  const frameSlice = createFrameSlice({ set, get: historyFrames.get, getActiveSid, bucketToForeground, withBucket: historyFrames.withBucket, syncForeground, armRateLimitClear, maybeDrainNext, runtime: chatRuntime })
  return {
    sessionsById: {},

    // ── Outbound queue initial state ─────────────────────────────────────────
    outboundQueue: [],
    pendingDrainQueue: [],
    pendingFirstSend: null,
    draftState: initialDraftState(),
    abandonedFirstSendIds: [],
    firstSendGeneration: 0,
    ...createFirstSendActions({ set, get, withBucket }),
    ...createHistorySlice({ set, get, withBucket }),
    history: emptyHistoryState(),
    acceptHistoryFallback: (sid, page, generation, baseline) => {
      let committed = false
      withBucket(sid, b => {
        if (b.history.viewGeneration !== generation || b.isReplaying || b.history.liveControlsReady || b.history.historyLoaded) return {}
        committed = true
        return applyHistoryPageToBucket(b, page, 'latest', baseline)
      })
      // #1452 D2 A2.4: an authoritative commit voids older full-content reads.
      if (committed) {
        advanceHistoryEntryGenerations(sid, page.entries.map(entry => entry.historyPosition))
        ingestHistorySystemLines(sid, page.entries) // Notifications spec §7.5: saved system lines, de-duplicated by line_id
      }
    },

    // Foreground selectors — derived from sessionsById[activeSessionId].
    // Initial values are the empty-session defaults projected through bucketToForeground.
    // Note: `messages` (the derived ordered array) and `messagesById` (the
    // raw per-id map, for O(1) lookups) are both exported on ChatStore;
    // messageOrder itself is not — see bucketToForeground.
    messages: [],
    messagesById: {},
    lastAssistantMessageId: null,
    isStreaming: false,
    isReplaying: false,
    replayCompletedForSession: null,
    toolCalls: {},
    toolCallOrder: [],
    textAtToolCallStart: {},
    sessionTokens: undefined,
    sessionCost: 0,
    rateLimitEvent: null,
    goalStatus: null,
    goalPills: {},
    loopStatus: null,
    pendingAsk: null,
    lastUserMessageAt: null,
    cancelStage: null,
    autoApproveEffective: null,
    lastReceivedEventTime: null,
    // ADR-092 UX fix: no pending pre-session Auto-approve choice at store
    // init. See ChatStore.pendingAutoApproveChoice's doc comment.
    pendingAutoApproveChoice: null,
    setPendingAutoApproveChoice: (choice) => set({ pendingAutoApproveChoice: choice }),
    // Explicit picks update the same pending chat's latest preference;
    // restored/derived seeds never change that message-owned preference.
    nextModel: null,
    nextModelProvider: null,
    explicitNextModelChoice: null,
    setNextModel: (model, provider, source) => set((state) => ({
      nextModel: model, nextModelProvider: provider ?? null,
      explicitNextModelChoice: source === 'user' && model
        ? { model, provider: provider ?? null, ...(state.nextEffort ? { effort: state.nextEffort, ...(state.nextEffortByCommand ? { effortByCommand: true } : {}) } : {}) }
        : null,
      ...(source === 'user' ? pendingModelChoicePatch(state, model, provider, { effort: state.nextEffort, effortByCommand: state.nextEffortByCommand }) : {}),
    })),
    nextEffort: '',
    nextEffortByCommand: false,
    setNextEffort: (effort, byCommand, source) => set((state) => {
      // Not set stores nothing extra: a choice without effort keeps its pre-effort shape.
      const effortFields = effort ? { effort, ...(byCommand ? { effortByCommand: true } : {}) } : {}
      if (source !== 'user' || !state.nextModel) return { nextEffort: effort, nextEffortByCommand: byCommand }
      return {
        nextEffort: effort,
        nextEffortByCommand: byCommand,
        explicitNextModelChoice: { model: state.nextModel, provider: state.nextModelProvider, ...effortFields },
        ...pendingModelChoicePatch(state, state.nextModel, state.nextModelProvider, effortFields),
      }
    }),

    setReplaying: (value) => {
      const sid = getActiveSid()
      if (!sid) return
      if (value) {
        // Always reset the window start on setReplaying(true), even when
        // isReplaying is already true. A second attach to the same session
        // (e.g. user re-clicks the session button, or the SPA re-fires attach
        // after a session_started frame) must give a fresh MIN_REPLAY_DISPLAY_MS
        // window — otherwise a stale `replayingStartedAt` from minutes earlier
        // makes the elapsed-time computation in the false-path collapse the
        // disabled window to zero on the next 'done' frame.
        replayingStartedAt[sid] = Date.now()
        // Cancel any pending false-flip timer scheduled by a previous attach;
        // letting it fire would clobber the freshly-started replay window.
        if (replayingClearTimers[sid]) {
          clearTimeout(replayingClearTimers[sid])
          delete replayingClearTimers[sid]
        }
        // Recovery metadata is immediate even while transcript frames are buffered.
        withBucket(sid, () => ({ isReplaying: true, awaitingCatchUp: true }))
        return
      }
      // No-op if already false.
      const current = get().sessionsById[sid]
      if (!current?.isReplaying) {
        if (sawReplayMessageThisTurn[sid]) {
          console.warn('[chat] setReplaying(false) ignored — isReplaying was already false despite replay_message having been processed. Likely attachToSession race.')
          logDiagnostic('chatSetReplayingIgnored', { sessionId: sid })
        }
        return
      }
      sawReplayMessageThisTurn[sid] = false
      const elapsed = Date.now() - (replayingStartedAt[sid] ?? 0)
      // FR-I-014: keep the "Loading session history…" overlay visible for at least
      // MIN_REPLAY_DISPLAY_MS after replay starts.  250ms was too short — Playwright's
      // page.click() waits for network-idle before returning, which can take 250+ ms,
      // meaning the timer fired before the test could observe the disabled state.
      // 750ms is a conservative minimum that survives typical CI latency while still
      // clearing quickly enough for interactive use.
      const MIN_REPLAY_DISPLAY_MS = 750
      if (elapsed >= MIN_REPLAY_DISPLAY_MS) {
        withBucket(sid, () => ({ isReplaying: false }))
        // D1: replay→idle — apply any transcript projection the /clear
        // re-read held back during replay (no new network read).
        flushHeldClearProjection(sid, withBucket)
      } else {
        // Cancel any previous pending timer before scheduling a new one so a
        // burst of `done` frames doesn't queue multiple stale clears.
        if (replayingClearTimers[sid]) {
          clearTimeout(replayingClearTimers[sid])
        }
        replayingClearTimers[sid] = setTimeout(() => {
          delete replayingClearTimers[sid]
          withBucket(sid, () => ({ isReplaying: false }))
          // D1: the deferred display window just made the bucket idle.
          flushHeldClearProjection(sid, withBucket)
        }, MIN_REPLAY_DISPLAY_MS - elapsed)
      }
    },

    setMessages: (messages) => {
      const sid = getActiveSid()
      if (!sid) return
      const empty = emptySessionState()
      const msgs = messages as ChatMessage[]
      const msgById: Record<string, ChatMessage> = {}
      const msgOrder: string[] = []
      for (const m of msgs) { msgById[m.id] = m; msgOrder.push(m.id) }
      withBucket(sid, () => ({
        ...empty,
        messagesById: msgById,
        messageOrder: msgOrder,
      }))
    },

    // D5 (FR-030/031 clear refresh): the history-Retry recovery control.
    // Repeats the rejecting read AND the merge application for the retained
    // /clear operation — never a /clear resend. No-op when no clear
    // operation owes a refresh.
    retryClearTranscript: (sessionId) => {
      retryClearTranscriptRead(sessionId, withBucket)
    },

    // ADR-049 D2/D4/SD-C10 (verdict-card fix): originally, the WS
    // live/replayed `judge_verdict` frame (see `case 'judge_verdict'` below)
    // never inserted a thread message — it was a deliberately GLOBAL frame
    // (no `session_id` on the wire, JudgeVerdictFrame.yaml), so it was
    // routed to `useJudgeActivityStore` (the ActivityPanel) only. The ONLY
    // carrier that could place a verdict in a specific chat thread was the
    // persisted REST transcript (`type: judge_verdict`, forwarded by
    // rawToMessage). But ChatScreen.tsx's ordinary `historyData` effect only
    // calls `setMessages` (a full bucket OVERWRITE) when the bucket is still
    // empty and WS replay hasn't already populated it — in the normal
    // (WS-connected) case, WS replay wins that race almost every time, so
    // the REST fetch resolves into a no-op and any judge_verdict entry it
    // carried was silently lost, reload or not (reproduced live: two real
    // judge rounds recorded in the transcript, ActivityPanel showed them,
    // the thread never did, even after a hard reload).
    //
    // Live-thread-card fix (2026-09-14): the frame now OPTIONALLY carries
    // `session_id` (scope=task/scope=goal), and `case 'judge_verdict'`
    // inserts the SAME thread card directly (src/lib/judgeVerdictThread.ts),
    // keyed by this same entry id — so in the normal WS-connected case this
    // action is now a no-op (its `if (draft.messagesById[verdictMsg.id])
    // continue` guard below skips a card already inserted live/on replay).
    // It remains the ONLY path for a scope this frame doesn't cover
    // (scope=plan — no session_id) and for a session whose WS replay never
    // ran (a cold REST-only load with no live connection).
    //
    // This action is the fix: called whenever `historyData` resolves AND the
    // active bucket is populated with replay not in flight (ChatScreen.tsx's
    // gated effect — see its own doc comment for why the gate is
    // load-bearing), it walks the REST-fetched transcript and inserts any
    // `judge_verdict` entry the bucket doesn't already have — positioned by
    // TURN-ID anchor first (the judged turn's assistant message; see the
    // anchor-1 comment below), content-match fallback second, append-at-end
    // last. Neither raw entry ids nor timestamps work as the position key
    // against a replay-populated bucket — live-verified against a real
    // gateway: WS replay's assistant-bubble coalescing does not preserve the
    // underlying transcript entry's own id on the resulting ChatMessage
    // (an id-neighbor scan found no match and dropped every verdict at
    // position 0), and replay frames carry no timestamp so replay-created
    // messages are stamped with ARRIVAL time (a timestamp comparison made
    // every bucket entry "newer" than every persisted verdict — same
    // position-0 symptom). Id-based dedup (via messagesById), so a
    // live/replayed duplicate delivery (there isn't one today, but
    // future-proofing) or a repeat REST fetch never double-inserts.
    mergeJudgeVerdictHistory: (sessionId, historyMessages) => {
      const verdictEntries = historyMessages.filter(
        (m): m is JudgeVerdictHistoryEntry =>
          m.type === 'judge_verdict' && !!m.verdict,
      )
      if (verdictEntries.length === 0) return
      withBucket(sessionId, (b) => buildJudgeVerdictHistoryPatch(b, verdictEntries, historyMessages))
    },

    appendMessage: (message) => {
      const sid = getActiveSid()
      if (!sid) return
      withBucket(sid, (b) => {
        const msgs = [...getMessages(b), message]
        return applyMessageArray(msgs, b)
      })
    },

    updateLastAssistantMessage: (content, done = false) => {
      const sid = getActiveSid()
      if (!sid) return
      withBucket(sid, (b) => {
        return produce(b, (draft) => {
          let msgId = findLastAssistantMessageId(draft.messageOrder, draft.messagesById)
          if (msgId === null) {
            const placeholder: ChatMessage = {
              id: generateId(),
              role: 'assistant',
              content: '',
              timestamp: new Date().toISOString(),
              status: 'streaming',
              isStreaming: true,
            }
            draft.messagesById[placeholder.id] = placeholder
            draft.messageOrder.push(placeholder.id)
            msgId = placeholder.id
          }
          const msg = draft.messagesById[msgId]
          msg.content = msg.content + content
          msg.isStreaming = !done
          msg.status = done ? 'done' : 'streaming'
          // Clear the seam marker whenever the bubble finalizes — a "boundary
          // pending" flag is meaningless once no further token is coming.
          if (done) msg.pendingTextBoundary = false
          draft.isStreaming = !done
        }) as Partial<SessionChatState>
      })
    },

    markLastMessageInterrupted: (sessionId) => {
      const sid = sessionId ?? getActiveSid()
      // #1534: the checkpoint is read from the very bubble this call freezes,
      // in the same synchronous step (stop-checkpoint.ts).
      let shown: CancelShown | undefined
      let frozen: ChatMessage | undefined
      withLiveHistoryBucket(withBucket, sid, (b) => {
        // ADR-070 §2.7 (grill-spec round 2, NEW-001): a bare
        // findLastAssistantMessageId scan would resolve to an already-closed
        // closedBySteer bubble if Stop/Escape/`/cancel` fires in the window
        // between a steer closing the pre-steer bubble and the next frame
        // opening a new one — mislabeling an already-finished, correct
        // reply segment as 'interrupted'. findOpenAssistantMessageId
        // refuses that; null is then handled by the SAME "no assistant
        // message exists yet" placeholder branch immediately below, which
        // already exists for the analogous pre-existing case (cancel fired
        // before the first token frame) — the trigger condition just got
        // broader, not the branch itself.
        const candidate = findOpenAssistantMessageId(b.messageOrder, b.messagesById)
        const lastMsgId = b.history.viewMode === 'historical' && candidate && !b.messagesById[candidate]?.isStreaming ? null : candidate
        frozen = lastMsgId ? b.messagesById[lastMsgId] : undefined
        shown = shownCheckpointFor(b, frozen)
        if (!lastMsgId) {
          // FR-21 / T21–T23: No assistant message exists yet (cancel fired between
          // session_started and the first token frame). The server may still send
          // "Error processing message: turn canceled" as token+done frames via the
          // outbound bus. We must create a placeholder interrupted message NOW so:
          //   1. The UI shows the (interrupted) label immediately.
          //   2. The token handler discards the error-string token (it checks
          //      msgs[lastIdx].status === 'interrupted' and returns {} on match).
          //   3. The done handler preserves 'interrupted' status over 'done'.
          // Bucket-level isStreaming is set to false immediately here because the
          // server may take several seconds to process the cancel and send the done
          // frame. Clearing isStreaming now lets the useEffect([isStreaming]) fire
          // and schedule the "Stopping…" → "stop" label reset via the T25 minimum-
          // display timer (stoppingStartedAt was set BEFORE cancelStream() was called
          // by the Escape/click handler, so the timer fires after the remaining
          // portion of the 1000ms minimum window — not immediately).
          const placeholder: ChatMessage = {
            id: generateId(),
            role: 'assistant',
            content: '',
            timestamp: new Date().toISOString(),
            status: 'interrupted',
            isStreaming: false,
          }
          const msgs = [...getMessages(b), placeholder]
          // S7: clear any ADR-082 active-turn announcement alongside
          // isStreaming — see the produce() branch below for why.
          return {
            ...applyMessageArray(msgs, b),
            isStreaming: false,
            activeTurnId: null, activeTurnAgentId: null, idleArmedToolCalls: undefined,
          }
        }
        // FR-21 / T21–T26: set isStreaming:false AND status:'interrupted' on the message.
        // Setting isStreaming:false is necessary so that buildMessageStatus() in
        // omnipus-runtime.ts returns { type: "incomplete", reason: "cancelled" } rather
        // than { type: "running" } — only then does AssistantUI properly render the
        // message as cancelled and the (interrupted) label becomes visible.
        // Trailing tokens from the server are handled in the 'token' case handler which
        // now checks `status === 'interrupted'` FIRST and discards any trailing tokens
        // rather than creating a second placeholder or overwriting the interrupted status.
        return produce(b, (draft) => {
          const m = draft.messagesById[lastMsgId!]
          if (m) { m.isStreaming = false; m.status = 'interrupted'; m.pendingTextBoundary = false }
          // #1787: keep the stopped turn's agent on the row before endTurnState clears it,
          // so a stop notice made from an empty row still names its owner.
          if (m && !m.agentId && draft.activeTurnAgentId) m.agentId = draft.activeTurnAgentId
          // T24b fix: bucket-level isStreaming must ALSO clear immediately
          // here, exactly like the no-message placeholder branch above does —
          // clearing only the message's own isStreaming left the BUCKET (and
          // therefore the foreground `isStreaming` ChatScreen/useCancelState
          // read for the Stop button's `isStreaming || stopLabel==='stopping'`
          // render condition and its reset effect) gated on the server's
          // terminal `done` frame. For an ordinary cancel that frame arrives
          // in well under a second, but an AWAITED delegate cancel cascade
          // (the server must first unwind the running subagent turn) can
          // intermittently take longer than the 5s the e2e allots the button
          // to disappear. Since a last assistant message already exists by
          // the time Stop is clicked in every real scenario (T21/T24a/T24b
          // all have one), this branch — not the placeholder one — is the one
          // that actually runs, so it must carry the same immediate clear.
          draft.isStreaming = false
          // S7: an explicit user cancel ends streaming here, synchronously —
          // clear any ADR-082 active-turn announcement in the same write.
          // The invariant elsewhere in this file ("activeTurnId is never set
          // while isStreaming is false") is written by every path that
          // stops streaming, not just the 'session_state'/'done' cases —
          // this is one of them. Leaving activeTurnId set here would let a
          // later, unrelated done for this session misread it as "replay
          // still awaiting catch-up" and open a stray empty placeholder.
          endTurnState(draft)
        }) as Partial<SessionChatState>
      })
      // An explicit `sessionId` (e.g. the browser panel's pinned session)
      // must never leak into interrupting a message in some OTHER,
      // unrelated session — the cross-bucket fallback scan below exists only
      // to cover legacy edge cases for the DEFAULT (active-session) call
      // site, where a message can land in a bucket other than the one
      // `getActiveSid()` currently names (e.g. a race in test scaffolding).
      // Skip it whenever the caller named a specific target.
      if (sid) armStopGuard(sid, shown, frozen)
      if (sessionId !== undefined) {
        maybeDrainNext()
        return shown
      }
      // If no streaming assistant message was found in the active bucket, search
      // all buckets. This handles scenarios where a message was appended to a
      // different bucket before the active session was set (e.g. in test scaffolding).
      interruptStreamingInOtherBucket(get(), sid, useChatStore.setState)
      // This turn is over (interrupted) — send the next drained message, if any.
      maybeDrainNext()
      return shown
    },

    startToolCall: (callId, tool, params) => {
      const sid = getActiveSid()
      if (!sid) return
      withBucket(sid, (b) => {
        const lastMsgId = b.messageOrder[b.messageOrder.length - 1]
        const lastMsg = lastMsgId ? b.messagesById[lastMsgId] : undefined
        const textSnapshot = (lastMsg?.role === 'assistant' ? lastMsg.content : '') ?? ''
        return {
          toolCalls: {
            ...b.toolCalls,
            [callId]: { id: callId, call_id: callId, tool, params, status: 'running' },
          },
          toolCallOrder: [...b.toolCallOrder, callId],
          textAtToolCallStart: { ...b.textAtToolCallStart, [callId]: textSnapshot },
        }
      })
    },

    resolveToolCall: (callId, result, status, durationMs, error) => {
      const sid = getActiveSid()
      if (!sid) return
      withBucket(sid, (b) => {
        if (!b.toolCalls[callId]) {
          console.debug('[chat] resolveToolCall for unknown call_id', callId)
          return {}
        }
        return {
          toolCalls: {
            ...b.toolCalls,
            [callId]: { ...b.toolCalls[callId], result, status, duration_ms: durationMs, error },
          },
        }
      })
    },

    cancelToolCall: (callId) => {
      const sid = getActiveSid()
      if (!sid) return
      withBucket(sid, (b) => {
        if (!b.toolCalls[callId]) return {}
        return {
          toolCalls: {
            ...b.toolCalls,
            [callId]: { ...b.toolCalls[callId], status: 'cancelled' },
          },
        }
      })
    },

    updateSessionStats: (tokens, cost) => {
      const sid = getActiveSid()
      if (!sid) return
      withBucket(sid, (b) => ({
        sessionTokens: b.sessionTokens === undefined ? undefined : b.sessionTokens + tokens,
        sessionCost: b.sessionCost + cost,
      }))
    },

    seedSessionTokens: (total, sessionId) => {
      const sid = sessionId ?? getActiveSid()
      if (!sid || total === undefined) return
      withBucket(sid, b => ({ sessionTokens: mergeRecordedSessionTokens(b.sessionTokens, total) }))
    },

    setRateLimitEvent: (event) => {
      const sid = getActiveSid()
      if (!sid) return
      armRateLimitClear(sid, event)
    },

    clearRateLimitEvent: () => {
      const sid = getActiveSid()
      if (!sid) return
      if (rateLimitClearTimers[sid] != null) {
        clearTimeout(rateLimitClearTimers[sid])
        delete rateLimitClearTimers[sid]
      }
      withBucket(sid, () => ({ rateLimitEvent: null }))
    },

    resetSession: () => {
      const sid = getActiveSid()
      if (!sid) return
      if (rateLimitClearTimers[sid] != null) {
        clearTimeout(rateLimitClearTimers[sid])
        delete rateLimitClearTimers[sid]
      }
      // Cancel any pending deferred replay-clear timer for this session, or it
      // later fires withBucket(sid, {isReplaying:false}) on the freshly-reset
      // bucket. Mirror the sibling timer maps above.
      if (replayingClearTimers[sid] != null) {
        clearTimeout(replayingClearTimers[sid])
        delete replayingClearTimers[sid]
      }
      sawReplayMessageThisTurn[sid] = false
      withBucket(sid, () => emptySessionState())
    },

    resetSessionForReplay: (sessionId) => {
      // Rebuild transient replay state; restart boot/list-version and
      // dismissal survive withBucket's shallow merge, so reconnect cannot
      // revive a notice the user dismissed on this boot.
      sawReplayMessageThisTurn[sessionId] = false
      replayingStartedAt[sessionId] = Date.now()
      // Re-attach refreshes the replay window — cancel any stale
      // setReplaying(false) timer left over from the previous attach so it
      // can't fire mid-window and prematurely re-enable the composer.
      if (replayingClearTimers[sessionId]) {
        clearTimeout(replayingClearTimers[sessionId])
        delete replayingClearTimers[sessionId]
      }
      withBucket(sessionId, () => ({
        ...emptySessionState(),
        isReplaying: true,
      }))
    },

    // ── Outbound queue actions ────────────────────────────────────────────────

    ...createOutboundLifecycleSlice({ set, get: () => currentHistoryState(get(), getActiveSid()), getActiveSid, withBucket: (sid, update) => withLiveHistoryBucket(withBucket, sid, update), bucketToForeground, maybeDrainNext, runtime: chatRuntime }),
    ...createOutboundResponseSlice(),

    handleFrame: frame => { observeBoundSendFrame(frame); historyFrames.handle(frame, frameSlice.handleFrame) },
    withdrawRefusedMessage: (sid, clientMessageId) => withdrawMessage(withBucket, get, sid, clientMessageId),
  }
})

// Same cycle-break registration as session/chat foreground callbacks. Entry
// and New chat resume only AFTER their coherent destination is committed.
registerWorkspaceEntryQueueResume(() => useChatStore.getState().drainOutboundQueue())
// R2-S3-02: the team list loading releases an @-message held on it.
setRosterReleaseDrain(() => useChatStore.getState().drainOutboundQueue())
// #1428 step 2: the draft state lives in this store (drafts.ts reads it through this binding).
bindDraftHost(useChatStore)

// Expose syncForeground so setActiveSession can call it after switching sessions.
// Avoiding a direct import of the session store here to keep the cycle-break intact.
export function syncChatForeground(): void {
  // Re-read active session from the session store and sync foreground fields.
  const activeSid = useSessionStore.getState().activeSessionId
  useChatStore.setState((state) => {
    const fg = (activeSid ? state.sessionsById[activeSid] : null) ?? EMPTY_BUCKET
    // Project messageOrder+messagesById → messages for foreground consumers
    // (messagesById itself passes through as-is — see bucketToForeground).
    const rest = omitKeys(fg, ['messageOrder', 'trimmedCount', 'spanBySpanId', 'pendingSpanUpdatesBySpanId', 'toolCallOwnerMessageId', 'providerFallbackPairsSeen'] as const)
    return { ...rest, messages: getMessages(fg) }
  })
}
