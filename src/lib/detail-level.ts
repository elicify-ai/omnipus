// detail-level.ts — the one rule module for chat detail levels
// (notifications spec §12, R-DL-1…3; §7.5 `min_level`).
//
// Settings → Chat → Detail level offers Normal · Verbose · Debug. This file
// decides, for every row kind of the §12.2 normative table (L1…L11), whether
// it shows at a level, and whether a system line with a given `min_level`
// shows at a level. It is a pure, client-side display decision: it never
// changes what the server stores or sends.
//
// Shared file: one owner (the chat-lines screen lane); other lanes import
// it and send change requests instead of editing it.

/** A chat detail level, lowest to highest. Default: `normal` (§12.1). */
export type DetailLevel = 'normal' | 'verbose' | 'debug'

/**
 * The row kinds of the §12.2 normative table, by the spec's own ids, plus the
 * parts of a row whose FORM changes with the level:
 * - `L6.result`: an "other" tool call's result and card (Verbose and Debug);
 * - `L6.raw`: its raw form (Debug only);
 * - `L7.steps`: every delegation step, not only the summary (Verbose and Debug);
 * - `L9.open`: technical details open by default (Debug only).
 * And two rows the §12.2 table does not list yet:
 * - `L2.verdict`: the Judge's verdict card under a goal result (Verbose and Debug;
 *   at Normal the goal outcome row L2 shows);
 * - `L9.notice`: the context-window notice (§11.2 ContextWindowNoticeFrame,
 *   "normal while happening; verbose after"): level-dynamic like L8.
 */
export type DetailRowKind =
  | 'L1' | 'L2' | 'L3' | 'L4' | 'L5' | 'L6' | 'L7' | 'L8' | 'L9' | 'L10' | 'L11'
  | 'L6.result' | 'L6.raw' | 'L7.steps' | 'L9.open' | 'L2.verdict' | 'L9.notice'

/** Context for the level-dynamic rows L8 (retries, backup-model switch, connection problems) and `L9.notice`. */
export interface DetailRowContext { // not-wire-format: in-browser render input for showsDetailRow, never sent or stored
  /** True while the row is still happening (the reply or turn it belongs to has not ended). */
  inProgress?: boolean
}

/** Every level, in ascending order. */
export const DETAIL_LEVELS: readonly DetailLevel[] = ['normal', 'verbose', 'debug']

/** The level a device starts at, and the level an unreadable stored value reads as (§12.1). */
export const DEFAULT_DETAIL_LEVEL: DetailLevel = 'normal'

const LEVEL_RANK: Record<DetailLevel, number> = { normal: 0, verbose: 1, debug: 2 }

// §12.2: the lowest level at which each row kind shows. L6 and L7 show at
// every level; only their FORM changes with the level (compact line vs line +
// result + raw; delegation summary vs every step), which the renderers decide.
// L8 and L9.notice show at every level while they are happening; once ended
// they need Verbose (D75 b; §11.2) — handled in showsDetailRow.
const ROW_MIN_LEVEL: Record<DetailRowKind, DetailLevel> = {
  L1: 'normal', // your messages and the agent's replies
  L2: 'normal', // task and goal results; "agent needs you" requests
  L3: 'normal', // a failure that stopped or changed a reply (details per L9)
  L4: 'normal', // the one "working…" line
  L5: 'normal', // tool calls with visible output
  L6: 'normal', // every other tool call (form differs per level)
  L7: 'normal', // delegation (summary at Normal, every step above)
  L8: 'verbose', // the record line once it has ended; while happening: every level
  L9: 'verbose', // technical details on a system line (collapsed Verbose, open Debug)
  L10: 'verbose', // timings, token counts, cost per reply
  L11: 'debug', // internal IDs and full failure details
  'L6.result': 'verbose', // "line + result"
  'L6.raw': 'debug', // "line + result + raw"
  'L7.steps': 'verbose', // "every step"
  'L9.open': 'debug', // "open by default"
  'L2.verdict': 'verbose', // the Judge's verdict card (planning-goals SD-C10)
  'L9.notice': 'verbose', // the context-window notice once its turn has ended; while happening: every level
}

/** True when `value` is one of the three detail levels. */
export function isDetailLevel(value: unknown): value is DetailLevel {
  return value === 'normal' || value === 'verbose' || value === 'debug'
}

/**
 * §7.5: a line shows at `level` when `level` is at or above the line's
 * `min_level` (Normal < Verbose < Debug).
 */
export function lineMeetsLevel(minLevel: DetailLevel, level: DetailLevel): boolean {
  return LEVEL_RANK[level] >= LEVEL_RANK[minLevel]
}

/**
 * §12.2: whether a row of `kind` shows at `level`.
 *
 * L8 and `L9.notice` are the level-dynamic rows: while happening
 * (`ctx.inProgress`) they show at every level (R-SL-5; §11.2 "normal while
 * happening"); once ended they show only at Verbose and Debug (D75 b;
 * "verbose after"). A caller that does not pass `inProgress: true` is treated
 * as "ended".
 */
export function showsDetailRow(level: DetailLevel, kind: DetailRowKind, ctx?: DetailRowContext): boolean {
  if ((kind === 'L8' || kind === 'L9.notice') && ctx?.inProgress === true) return true
  return lineMeetsLevel(ROW_MIN_LEVEL[kind], level)
}
