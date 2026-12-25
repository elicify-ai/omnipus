// system-lines.ts — notifications spec §7.5: the browser's half of the
// `system_line` carrier. A server-authored system line (a Stop warning,
// "connection restored", …) is one ordinary system row in the chat's message
// list, like the backup-model note: the live frame, its replay and a REST
// history page all build the same row, whose id is the line's `line_id` (the
// server saves the entry under that id), so a line seen twice is kept once.
//
// Every line is kept whatever the current detail level — visibility is a
// render decision (SystemMessageRows filters by `min_level`), never a reason
// to drop data. Client-only lines (browser↔server loss, R-SL-6) never use
// this carrier.
//
// Entry point: `handleSystemLineFrame` for the live and replayed frame (the
// chat frame reducer calls it). A REST history page needs nothing here: its
// reader keeps the saved line on the entry (`systemLine`, §7.5 history
// item 4) and the entry's id is the same `line_id`.

import { produce } from 'immer'
import type { SystemLineFrame } from '@/lib/api/generated/asyncapi-types'
import { useSessionStore } from '@/store/session'
import { insertHistoryMessageId } from './cursor'
import { evictMessageFromBucket, MAX_MESSAGES_PER_SESSION } from './messages'
import type { SessionChatState } from './types'

type WithBucket = (sid: string | null, updater: (bucket: SessionChatState) => Partial<SessionChatState>) => void

/**
 * Adds one `system_line` frame to a chat as its message-list row. A row with
 * this `line_id` already held (live then replay, or a history page first)
 * adds nothing. Only a live copy that arrives while the chat is in front and
 * not catching up is announced, once (§11.1); a replayed or background line
 * never is.
 */
export function buildSystemLineInsertion(bucket: SessionChatState, frame: SystemLineFrame, inForeground: boolean): Partial<SessionChatState> {
  const line = frame.line
  if (bucket.messagesById[line.line_id]) return {}
  const liveCopy = frame.seq !== undefined || frame.history_origin === undefined
  return produce(bucket, (draft) => {
    draft.messagesById[line.line_id] = {
      id: line.line_id,
      session_id: frame.session_id,
      role: 'system',
      status: 'done',
      content: line.text,
      timestamp: line.created_at,
      systemLine: line,
      announceSystemLine: liveCopy && inForeground && !bucket.isReplaying && !bucket.awaitingCatchUp,
    }
    insertHistoryMessageId(draft.messageOrder, draft.messagesById, line.line_id)
    if (draft.messageOrder.length > MAX_MESSAGES_PER_SESSION) {
      evictMessageFromBucket(draft, draft.messageOrder[0])
      draft.trimmedCount += 1
    }
  })
}

/**
 * The `system_line` case of the chat frame reducer: true when `frame` was a
 * system line (consumed), false for every other frame type. The line goes to
 * the frame's own `session_id` (required on the wire, §7.5); `targetSid` is
 * used only if a frame somehow arrives without one.
 */
export function handleSystemLineFrame(frame: { type: string }, targetSid: string | null | undefined, withBucket: WithBucket): boolean {
  if (frame.type !== 'system_line') return false
  const lineFrame = frame as SystemLineFrame
  const sessionId = typeof lineFrame.session_id === 'string' && lineFrame.session_id.length > 0 ? lineFrame.session_id : targetSid
  if (!sessionId) {
    console.warn('[system-lines] a system_line frame without a session was dropped', { line_id: lineFrame.line?.line_id })
    return true
  }
  const inForeground = useSessionStore.getState().activeSessionId === sessionId
  withBucket(sessionId, (b) => buildSystemLineInsertion(b, lineFrame, inForeground))
  return true
}
