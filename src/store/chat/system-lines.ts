// system-lines.ts — notifications spec §7.5: the browser's half of the
// `system_line` carrier. Each chat keeps its server-authored system lines in
// arrival order, in this module's own small store (keyed by session id), so
// the chat store's bucket shape does not change.
//
// Rules (§7.5):
// - live copies carry `seq`, historical copies `history_origin`; both hold the
//   same content, and a line seen twice (live, then in history, or a REST
//   history page) is kept ONCE, de-duplicated by `line_id`;
// - a later line with `replaces_line_id` updates the earlier line in place
//   (no producer sends it yet: FR-L2-1);
// - every line is kept whatever the current detail level — visibility is a
//   render decision (src/lib/detail-level.ts), never a reason to drop data;
// - client-only lines (browser↔server loss, R-SL-6) never use this carrier.
//
// Entry points: `handleSystemLineFrame` for the live and replayed frame (the
// chat frame reducer calls it), `ingestHistorySystemLines` for REST history
// (`Message.system_line`, §7.5 history item 4).

import { create } from 'zustand'
import type { SystemLineFrame } from '@/lib/api/generated/asyncapi-types'
import { SystemLine as SystemLineSchema } from '@/lib/api/generated/schemas'
import { carrierToSystemLine, type SystemLineContent } from '@/lib/system-line-adapter'

/** One stored system line: the §7.5 content plus where this copy came from. */
export type SystemLineEntry = SystemLineContent & { provenance: 'live' | 'history' } // not-wire-format: client store entry

interface SystemLinesState {
  /** Lines per session id, in arrival order. */
  bySession: Record<string, SystemLineEntry[]>
}

export const useSystemLinesStore = create<SystemLinesState>()(() => ({ bySession: {} }))

const NO_LINES: readonly SystemLineEntry[] = Object.freeze([])

/** Adds one line to a list; returns the same list when nothing changes. */
function addLine(current: readonly SystemLineEntry[], entry: SystemLineEntry): readonly SystemLineEntry[] {
  // De-dup: the same line_id already held (live then history, or a repeat).
  // The first copy keeps its place and provenance; the content is the same.
  if (current.some((line) => line.line_id === entry.line_id)) return current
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

/** Applies one `system_line` frame to a list; returns the next list. */
export function applySystemLineFrame(
  lines: readonly SystemLineEntry[] | undefined,
  frame: SystemLineFrame,
): readonly SystemLineEntry[] {
  const current = lines ?? NO_LINES
  const content = carrierToSystemLine(frame)
  if (content === null) return current
  const provenance: SystemLineEntry['provenance'] = frame.history_origin !== undefined && frame.seq === undefined ? 'history' : 'live'
  return addLine(current, { ...content, provenance })
}

function updateSession(sessionId: string, next: (lines: readonly SystemLineEntry[]) => readonly SystemLineEntry[]): void {
  useSystemLinesStore.setState((state) => {
    const current = state.bySession[sessionId] ?? NO_LINES
    const updated = next(current)
    if (updated === current) return state
    return { bySession: { ...state.bySession, [sessionId]: [...updated] } }
  })
}

/**
 * The `system_line` case of the chat frame reducer: true when `frame` was a
 * system line (consumed), false for every other frame type. The line goes to
 * the frame's own `session_id` (required on the wire, §7.5); `targetSid` is
 * used only if a frame somehow arrives without one.
 */
export function handleSystemLineFrame(frame: { type: string }, targetSid?: string | null): boolean {
  if (frame.type !== 'system_line') return false
  const lineFrame = frame as SystemLineFrame
  const sessionId = typeof lineFrame.session_id === 'string' && lineFrame.session_id.length > 0 ? lineFrame.session_id : targetSid
  if (!sessionId) {
    console.warn('[system-lines] a system_line frame without a session was dropped', { line_id: lineFrame.line?.line_id })
    return true
  }
  updateSession(sessionId, (lines) => applySystemLineFrame(lines, lineFrame))
  return true
}

/**
 * §7.5 history item 4: REST history projects a saved line to the wire
 * `Message.system_line`, which the history reader keeps on the browser entry
 * as `systemLine`. Adds every such line of `entries` to `sessionId`, as
 * history copies, de-duplicated by `line_id` against live copies.
 *
 * Read structurally: the browser entry type gains `systemLine` in the history
 * reader's own change. Each line is checked against the generated
 * `SystemLine` schema; a line that fails is skipped with one warning naming
 * only the reason, never its text.
 */
export function ingestHistorySystemLines(sessionId: string, entries: readonly object[]): void {
  const lines = entries.flatMap((entry) => {
    const raw = (entry as { systemLine?: unknown }).systemLine
    if (raw === undefined) return []
    const parsed = SystemLineSchema.safeParse(raw)
    if (!parsed.success) {
      console.warn('system_line.history_rejected', { sessionId, reason: 'schema' })
      return []
    }
    return [parsed.data]
  })
  if (lines.length === 0) return
  updateSession(sessionId, (current) => {
    let next = current
    for (const line of lines) {
      const content = carrierToSystemLine({ type: 'system_line', session_id: sessionId, line })
      if (content !== null) next = addLine(next, { ...content, provenance: 'history' })
    }
    return next
  })
}

/** §7.5 store seam: the system lines of `sessionId`, in arrival order. */
export function getSystemLines(sessionId: string): readonly SystemLineEntry[] {
  return useSystemLinesStore.getState().bySession[sessionId] ?? NO_LINES
}

/** Hook form of getSystemLines, for renderers. */
export function useSystemLines(sessionId: string | null): readonly SystemLineEntry[] {
  return useSystemLinesStore((state) => (sessionId ? state.bySession[sessionId] : undefined) ?? NO_LINES)
}
