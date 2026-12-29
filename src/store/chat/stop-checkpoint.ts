// stop-checkpoint.ts: #1534 — what the screen showed when Stop was pressed,
// and the post-Stop token guards (arch-decision.md, sections 1 and 6).
//
// The browser tells the server, inside the cancel frame, how much of the
// stopped answer it had applied to its store: the last wire message_id it
// applied to the frozen bubble, that token's turn_id, and the Unicode code
// points of token content applied for that message_id. The server saves the
// stopped answer only up to that point (founder 2026-10-31, Q3 = A).
//
// Counting happens where a token is APPLIED to a bubble (frames.ts token
// case), never at socket receipt: frames still waiting in the socket's
// animation-frame batch were never on screen. A `replace: true` token resets
// the count for its message_id; ordinary tokens add. The "\n\n" the client
// inserts between two wire messages of one bubble is not wire text and is
// never counted.

import type { StoreApi } from 'zustand'
import type { CancelFrame, TokenFrame } from '@/lib/api/generated/asyncapi-types'
import { liveProjectionBucket } from './history-live'
import { findLastAssistantMessageId, getMessages } from './messages'
import { pendingCancelAckSids } from './runtime-state'
import type { ChatMessage, ChatStore, SessionChatState } from './types'

export type CancelShown = NonNullable<CancelFrame['shown']>

// Only the most recent bubbles of a session can still be streaming, so older
// counters are dropped to keep the bucket field bounded.
const MAX_COUNTED_BUBBLES = 8

function countCodePoints(text: string): number {
  // A surrogate pair is one code point; a lone surrogate counts as one, the
  // same as string iteration ([...text].length) without the allocation.
  let n = 0
  for (let i = 0; i < text.length; i++) {
    const unit = text.charCodeAt(i)
    if (unit >= 0xd800 && unit <= 0xdbff && i + 1 < text.length) {
      const next = text.charCodeAt(i + 1)
      if (next >= 0xdc00 && next <= 0xdfff) i++
    }
    n++
  }
  return n
}

/** Record, on the bucket draft, a keyed token that was just applied to `bubbleId`. */
export function recordAppliedToken(draft: SessionChatState, bubbleId: string, frame: TokenFrame): void {
  if (!frame.message_id) return
  const counters = { ...(draft.appliedTokenPoints ?? {}) }
  const previous = counters[bubbleId]
  delete counters[bubbleId] // re-insert as the most recent
  const before = frame.replace ? 0 : (previous?.codePoints[frame.message_id] ?? 0)
  counters[bubbleId] = {
    messageId: frame.message_id,
    ...((frame.turn_id ?? previous?.turnId) ? { turnId: frame.turn_id ?? previous?.turnId } : {}),
    codePoints: { ...(previous?.codePoints ?? {}), [frame.message_id]: before + countCodePoints(frame.content) },
  }
  const ids = Object.keys(counters)
  for (const old of ids.slice(0, Math.max(0, ids.length - MAX_COUNTED_BUBBLES))) delete counters[old]
  draft.appliedTokenPoints = counters
}

/**
 * The checkpoint for a bubble that is being frozen by Stop, read from the
 * same bucket in the same synchronous step as the freeze.
 *
 * - Tokens with a message_id were applied: that id, its token turn and count.
 * - Nothing applied and no text (an empty placeholder): `{code_points: 0}`,
 *   plus the turn when it is known. Never a local placeholder id.
 * - Text that came only from tokens without a message_id: undefined (the
 *   server falls back to cutting at the moment it receives Stop).
 *
 * `bubble` is undefined when the freeze had to create a new placeholder.
 */
export function shownCheckpointFor(bucket: SessionChatState, bubble: ChatMessage | undefined): CancelShown | undefined {
  const record = bubble ? bucket.appliedTokenPoints?.[bubble.id] : undefined
  if (record) {
    const turnId = record.turnId ?? bubble?.turnId
    return {
      message_id: record.messageId,
      ...(turnId ? { turn_id: turnId } : {}),
      code_points: record.codePoints[record.messageId] ?? 0,
    }
  }
  if (bubble?.content) return undefined
  const turnId = bubble?.turnId ?? bucket.activeTurnId ?? undefined
  return { ...(turnId ? { turn_id: turnId } : {}), code_points: 0 }
}

// ── Post-Stop token guards (arch-decision.md section 6) ─────────────────────
//
// A Stop with a known turn discards that turn's tokens, even under a new
// message_id. Without an old id, discard ambiguous tokens until a new local
// question is followed by a server turn announcement. Only that announced
// turn's tagged tokens can pass the anonymous guard.
type StopGuard = { replyId: string; turnId?: string; nextTurnId?: string }

const stopGuards = new Map<string, StopGuard>()
const lateStopDoneBySession = new Map<string, string>()

/** Arm the guard for the bubble a Stop just froze (or clear it when there is nothing to guard). */
export function armStopGuard(sid: string, shown: CancelShown | undefined, frozen: ChatMessage | undefined, activeTurnId?: string): void {
  const turnId = shown?.turn_id ?? frozen?.turnId ?? activeTurnId
  if (frozen && (turnId || (shown && !frozen.content))) stopGuards.set(sid, { replyId: frozen.id, turnId })
  else stopGuards.delete(sid)
}

function pendingGuard(sid: string): StopGuard | undefined {
  return pendingCancelAckSids.has(sid) ? stopGuards.get(sid) : undefined
}

/** The exact turn frozen by a Stop that has not received its terminal frame. */
export function pendingStoppedTurnId(sid: string): string | undefined {
  return pendingGuard(sid)?.turnId
}

function hasMessageAfterStop(bucket: SessionChatState, guard: StopGuard, matches: (row: ChatMessage) => boolean): boolean {
  const stoppedAt = bucket.messageOrder.lastIndexOf(guard.replyId)
  if (stoppedAt === -1) return false
  for (let i = stoppedAt + 1; i < bucket.messageOrder.length; i++) {
    const row = bucket.messagesById[bucket.messageOrder[i]]
    if (row && matches(row)) return true
  }
  return false
}

/** A turn announcement alone could still be for the anonymous stopped reply. */
export function noteTurnAnnouncedAfterStop(sid: string, turnId: string, bucket: SessionChatState): void {
  const guard = pendingGuard(sid)
  if (!guard || guard.turnId || guard.nextTurnId || bucket.isReplaying) return
  if (hasMessageAfterStop(bucket, guard, row => row.role === 'user' && !row.historyPosition)) guard.nextTurnId = turnId
}

/** A keyed completion of another turn must not pay off this Stop. */
export function retainStopAcrossDone(sid: string, turnId: string | undefined, bucket: SessionChatState): boolean {
  const guard = pendingGuard(sid)
  if (!guard || !turnId || (guard.turnId ? guard.turnId === turnId : guard.nextTurnId !== turnId)) return false
  // Keep the later turn's identity after the ordinary done clears activeTurnId.
  if (bucket.activeTurnId === turnId || hasMessageAfterStop(bucket, guard, row => row.role === 'assistant' && row.turnId === turnId)) {
    guard.nextTurnId = turnId
  }
  return true
}

/** A terminal frame acknowledged this session's cancel: the Stop is settled. */
export function settleCancelAck(sid: string): void {
  pendingCancelAckSids.delete(sid)
  stopGuards.delete(sid)
}

/** The old reply already carries its note; a later reply must not be changed. */
export function settleLateStopError(sid: string, bucket: SessionChatState): boolean {
  const guard = pendingGuard(sid)
  if (!guard || bucket.isReplaying) return false
  const stoppedTurnId = guard.turnId
  const differentActiveTurn = stoppedTurnId && bucket.activeTurnId && bucket.activeTurnId !== stoppedTurnId
  if (!guard.nextTurnId && !differentActiveTurn) return false
  settleCancelAck(sid)
  // Only an exact stopped id can identify the old turn's following done.
  if (stoppedTurnId) lateStopDoneBySession.set(sid, stoppedTurnId)
  return true
}

/** Ignore matching old completions, including the empty reply's fallback done. */
export function isLateStopDone(sid: string, turnId: string | undefined, bucket: SessionChatState): boolean {
  // The streamer and outbound fallback can both send a done for an empty Stop.
  // Keep the exact id for both, bounded to one late Stop per session.
  return !bucket.isReplaying && !!turnId && lateStopDoneBySession.get(sid) === turnId && bucket.activeTurnId !== turnId
}

/** A socket drop: no terminal frame is coming for any outstanding cancel. */
export function settleAllCancelAcks(): void {
  pendingCancelAckSids.clear()
  stopGuards.clear()
  lateStopDoneBySession.clear()
}

/** True when this token belongs to an answer the user already stopped. */
export function isTokenAfterStop(sid: string, frame: TokenFrame): boolean {
  if (frame.turn_id && lateStopDoneBySession.get(sid) === frame.turn_id) return true
  const guard = pendingGuard(sid)
  if (!guard) return false
  return guard.turnId ? frame.turn_id === guard.turnId : !frame.turn_id || frame.turn_id !== guard.nextTurnId
}

// ── Stop's cross-bucket fallback (store.ts::markLastMessageInterrupted) ─────

/**
 * For a Stop on the active session only: when the active bucket holds no
 * interrupted assistant message, interrupt the streaming last assistant
 * message of the first other bucket that has one. This covers a message that
 * was appended to a different bucket before the active session was set.
 */
export function interruptStreamingInOtherBucket(
  state: ChatStore,
  sid: string | null,
  setState: StoreApi<ChatStore>['setState'],
): void {
  const activeBucket = sid ? state.sessionsById[sid] : undefined
  const hasInterruptedInActive = activeBucket && getMessages(liveProjectionBucket(activeBucket)).some(
    (m: ChatMessage) => m.role === 'assistant' && m.status === 'interrupted'
  )
  if (!hasInterruptedInActive) {
    for (const [bucketSid, bucket] of Object.entries(state.sessionsById)) {
      if (bucketSid === sid) continue
      const lastMsgId = findLastAssistantMessageId(bucket.messageOrder, bucket.messagesById)
      if (lastMsgId && bucket.messagesById[lastMsgId].isStreaming) {
        // Update the background bucket AND sync the updated messages to the foreground
        // flat field so callers reading get().messages can see the change.
        setState((s) => {
          const b = s.sessionsById[bucketSid]
          if (!b) return {}
          const updatedById = { ...b.messagesById }
          const target = updatedById[lastMsgId!]
          if (target && target.role === 'assistant') {
            // #3: role guard ensures status:'interrupted' is only stamped onto
            // AssistantMessage where that status is legal per the discriminated union.
            // The outer loop already restricts lastMsgId to role:'assistant' entries,
            // so this guard is defence-in-depth against future refactors that could
            // break that invariant.
            updatedById[lastMsgId!] = { ...target, isStreaming: false, status: 'interrupted', pendingTextBoundary: false } as ChatMessage
          }
          const updated: SessionChatState = { ...b, messagesById: updatedById }
          const updatedSessions = { ...s.sessionsById, [bucketSid]: updated }
          // Propagate to flat foreground so observers see the interrupted message.
          return {
            sessionsById: updatedSessions,
            messages: getMessages(updated),
          }
        })
        break
      }
    }
  }
}
