// system-lines.ts — notifications spec §7.5: the chat store's half of the
// `system_line` carrier. Each session bucket keeps its server-authored system
// lines in arrival order (`SessionChatState.systemLines`).
//
// Rules (§7.5):
// - live copies carry `seq`, historical copies `history_origin`; both hold the
//   same content, and a line seen twice (live, then in history) is kept ONCE,
//   de-duplicated by `line_id`;
// - a later line with `replaces_line_id` updates the earlier line in place;
// - every line is kept whatever the current detail level — visibility is a
//   render decision (src/lib/detail-level.ts), never a reason to drop data;
// - client-only lines (browser↔server loss, R-SL-6) never use this carrier.

import type { SystemLineFrame } from '@/lib/api/generated/asyncapi-types'
import { carrierToSystemLine, type SystemLineContent } from '@/lib/system-line-adapter'
import type { SessionChatState } from './types'
import { useChatStore } from './store'

/** One stored system line: the §7.5 content plus where this copy came from. */
export type SystemLineEntry = SystemLineContent & { provenance: 'live' | 'history' } // not-wire-format: client store entry

const NO_LINES: readonly SystemLineEntry[] = Object.freeze([])

/** Applies one `system_line` frame to a bucket's list; returns the next list. */
export function applySystemLineFrame(
  lines: readonly SystemLineEntry[] | undefined,
  frame: SystemLineFrame,
): SystemLineEntry[] {
  const current = lines ?? []
  const content = carrierToSystemLine(frame)
  if (content === null) return [...current]
  const provenance: SystemLineEntry['provenance'] = frame.history_origin !== undefined && frame.seq === undefined ? 'history' : 'live'
  const entry: SystemLineEntry = { ...content, provenance }
  // De-dup: the same line_id already held (live then history, or a repeat).
  // The first copy keeps its place and provenance; the content is the same.
  if (current.some((line) => line.line_id === entry.line_id)) return [...current]
  const replaces = entry.replaces_line_id
  if (replaces !== undefined) {
    const index = current.findIndex((line) => line.line_id === replaces)
    if (index >= 0) {
      const next = [...current]
      next[index] = entry
      return next
    }
  }
  return [...current, entry]
}

/**
 * The `system_line` case of the frame reducer: true when `frame` was a
 * system line (consumed), false for every other frame type.
 */
export function handleSystemLineFrame(
  frame: { type: string },
  targetSid: string | null,
  withBucket: (sid: string | null, updater: (bucket: SessionChatState) => Partial<SessionChatState>) => void,
): boolean {
  if (frame.type !== 'system_line') return false
  const lineFrame = frame as SystemLineFrame
  if (targetSid) withBucket(targetSid, (b) => ({ systemLines: applySystemLineFrame(b.systemLines, lineFrame) }))
  return true
}

/** §7.5 store seam: the system lines of `sessionId`, in arrival order. */
export function getSystemLines(sessionId: string): readonly SystemLineEntry[] {
  return useChatStore.getState().sessionsById[sessionId]?.systemLines ?? NO_LINES
}
