// detail-level.test.ts — notifications spec §12: detail levels
// Normal / Verbose / Debug. RED (landing 2 UI): the rule module does not
// exist — COMPILE-RED on `src/lib/detail-level.ts` until the frontend Opus
// lands it. §12.1: "One rule function in src/lib/ decides visibility for
// every row kind and level; every current consumer of verboseChatEnabled
// calls it and nothing else (R-DL-1, D8). A test enumerates every row kind ×
// level against the table below."
//
// Oracles come from the SPEC ONLY (docs/internal/specs/notifications-spec.md):
//   - §12.2 normative table L1–L11 (the # column is this file's row-kind id —
//     the spec's own identifiers, so a cell maps 1:1 to a spec row):
//     L1..L5 shown at all three levels; L6 every tool call (visibility at all
//     levels — the FORM differs: compact line at Normal, + result at Verbose,
//     + raw at Debug); L7 delegation (summary at Normal, every step after);
//     L8 retries/backup switch/connection problems — while happening only at
//     Normal, shown with the record line at Verbose and Debug; L9 technical
//     details — never Normal, collapsed Verbose, open Debug; L10 timings and
//     cost — Verbose and Debug; L11 internal IDs and full failure details —
//     Debug only.
//   - Rules line: "technical details only at Verbose and Debug (R-DL-2, D25);
//     the masked failure payload is the only raw payload shown (D43, D66);
//     secrets masked at every level (R-SEC-1, D16); the connection-problem
//     line shows at every level while it lasts (R-SL-5)".
//   - §7.5 min_level: "the lowest detail level that shows the line (record
//     lines are verbose, R-SL-5)" — Normal < Verbose < Debug; Debug never
//     appears as a LINE min_level (§7.5 enum normal·verbose), it is a UI
//     level that shows everything Verbose shows plus L11.
//   - D75 a (L6 Normal cell): "every such call, including calls hidden at
//     Normal today" — verified against the REAL thread filter
//     (src/lib/toolVisibility.ts::shouldRenderToolCall), which hides
//     successful ToolSearch/Skill calls at Normal today.
//
// Seam pinned: `src/lib/detail-level.ts` exporting `DetailLevel`
// ('normal'|'verbose'|'debug'), `DetailRowKind` ('L1'…'L11'),
// `showsDetailRow(level, kind, ctx?)` with `ctx.inProgress` for the two
// level-dynamic rows (L8; the fallback note / context notice ride §11.2's
// adapter ctx), and `lineMeetsLevel(minLevel, level)` for the §7.5 gate.

import { describe, it, expect } from 'vitest'
import {
  showsDetailRow,
  lineMeetsLevel,
  type DetailLevel,
  type DetailRowKind,
} from './detail-level'
import { shouldRenderToolCall } from './toolVisibility'

const LEVELS: DetailLevel[] = ['normal', 'verbose', 'debug']
const ROWS: DetailRowKind[] = ['L1', 'L2', 'L3', 'L4', 'L5', 'L6', 'L7', 'L8', 'L9', 'L10', 'L11']

// The §12.2 table, transcribed cell by cell. `true` = shown at that level.
const TABLE: Record<DetailRowKind, Record<DetailLevel, boolean>> = {
  L1: { normal: true, verbose: true, debug: true }, // messages and replies
  L2: { normal: true, verbose: true, debug: true }, // task/goal results, needs-you
  L3: { normal: true, verbose: true, debug: true }, // a failure line (details per L9)
  L4: { normal: true, verbose: true, debug: true }, // the one "working…" line
  L5: { normal: true, verbose: true, debug: true }, // tool calls with visible output
  L6: { normal: true, verbose: true, debug: true }, // every other tool call (form differs)
  L7: { normal: true, verbose: true, debug: true }, // delegation (summary vs steps)
  L8: { normal: true, verbose: true, debug: true }, // while happening (ctx decides Normal)
  L9: { normal: false, verbose: true, debug: true }, // technical details
  L10: { normal: false, verbose: true, debug: true }, // timings, tokens, cost
  L11: { normal: false, verbose: false, debug: true }, // internal IDs, full failure details
}

describe('§12.2 — every row kind × every level, against the normative table', () => {
  it.each(ROWS)('%s is visible exactly at the levels the table shows', (kind) => {
    for (const level of LEVELS) {
      const ctx = kind === 'L8' ? { inProgress: true } : undefined
      expect(showsDetailRow(level, kind, ctx), `${kind} at ${level}`).toBe(TABLE[kind][level])
    }
  })

  it('the enumeration is complete: all 11 spec rows and all 3 levels are covered', () => {
    expect(ROWS).toHaveLength(11)
    expect(LEVELS).toHaveLength(3)
  })

  it('L8 at Normal hides once the reply ends — the fallback note too (D75 b)', () => {
    expect(showsDetailRow('normal', 'L8', { inProgress: true })).toBe(true)
    expect(showsDetailRow('normal', 'L8', { inProgress: false })).toBe(false)
    expect(showsDetailRow('verbose', 'L8', { inProgress: false })).toBe(true)
    expect(showsDetailRow('debug', 'L8', { inProgress: false })).toBe(true)
  })

  it('L11 (internal IDs, full failure details) never shows at Normal or Verbose — Debug only', () => {
    expect(showsDetailRow('normal', 'L11')).toBe(false)
    expect(showsDetailRow('verbose', 'L11')).toBe(false)
    expect(showsDetailRow('debug', 'L11')).toBe(true)
  })

  it('needs-you requests (L2) show at EVERY level — never hidden by a detail level', () => {
    for (const level of LEVELS) expect(showsDetailRow(level, 'L2')).toBe(true)
  })

  it('the connection-problem line shows at every level while it lasts (rules line, R-SL-5)', () => {
    for (const level of LEVELS) expect(showsDetailRow(level, 'L8', { inProgress: true })).toBe(true)
  })
})

// ── §7.5 min_level gate ────────────────────────────────────────────────────

describe('§7.5 min_level — the lowest detail level that shows the line', () => {
  it('a normal line shows at all three UI levels', () => {
    expect(lineMeetsLevel('normal', 'normal')).toBe(true)
    expect(lineMeetsLevel('normal', 'verbose')).toBe(true)
    expect(lineMeetsLevel('normal', 'debug')).toBe(true)
  })

  it('a verbose record line hides at Normal and shows at Verbose and Debug (R-SL-5)', () => {
    expect(lineMeetsLevel('verbose', 'normal')).toBe(false)
    expect(lineMeetsLevel('verbose', 'verbose')).toBe(true)
    expect(lineMeetsLevel('verbose', 'debug')).toBe(true)
  })
})

// ── D75 a — calls hidden at Normal today become visible (compact) ──────────

describe('§12.2 L6 at Normal — every other tool call, including calls hidden today (D75 a)', () => {
  it('a successful ToolSearch call — hidden at Normal today — shows as a compact line at Normal', () => {
    expect(shouldRenderToolCall('ToolSearch', { query: 'pdf' }, false, false)).toBe(true)
  })

  it('a successful Skill call — hidden at Normal today — shows at Normal', () => {
    expect(shouldRenderToolCall('Skill', { skill: 'weather' }, false, false)).toBe(true)
  })

  it('control: a normal visible call still shows at Normal — the instrument could see a hide', () => {
    expect(shouldRenderToolCall('web_fetch', { url: 'https://example.com' }, false, false)).toBe(true)
  })

  it('L6 at Verbose and Debug still shows everything, unchanged', () => {
    expect(shouldRenderToolCall('ToolSearch', { query: 'pdf' }, true, false)).toBe(true)
    expect(shouldRenderToolCall('Skill', { skill: 'weather' }, true, false)).toBe(true)
  })
})
