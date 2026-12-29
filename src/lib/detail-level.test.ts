import { describe, expect, it } from 'vitest'

// The one rule that decides what each detail level shows (notifications spec
// §12.1, R-DL-1). Expected values come from the §12.2 table (33 cells, dataset
// DS-DL, L6 and L8 literal per D75), the two rows §3.6 of the landing 2 spec
// adds, and the minimum level a chat line carries (§7.5).
//
// import.meta.glob matches only files that exist, so a tree without the module
// fails every row by name instead of failing to load.
const rule = Object.values(
  import.meta.glob<{
    showsDetailRow?: (level: string, kind: string, ctx?: { inProgress?: boolean }) => boolean
    lineMeetsLevel?: (minLevel: string, level: string) => boolean
  }>('/src/lib/detail-level.ts', { eager: true }),
)[0]

function shows(level: string, kind: string, inProgress?: boolean): boolean {
  if (typeof rule?.showsDetailRow !== 'function') {
    throw new Error('BLOCKED: the detail level rule is not implemented — required by notifications spec §12.1 (R-DL-1)')
  }
  return rule.showsDetailRow(level, kind, inProgress === undefined ? undefined : { inProgress })
}

function meets(minLevel: string, level: string): boolean {
  if (typeof rule?.lineMeetsLevel !== 'function') {
    throw new Error('BLOCKED: the chat line minimum level is not implemented — required by notifications spec §7.5')
  }
  return rule.lineMeetsLevel(minLevel, level)
}

// [row kind, the line or reply is still running (only where a cell depends on it), shown]
type Check = [string, boolean | undefined, boolean]
type Cell = [row: string, level: 'normal' | 'verbose' | 'debug', text: string, checks: Check[]]

const SHOWN = (kind: string): Check => [kind, undefined, true]
const HIDDEN = (kind: string): Check => [kind, undefined, false]

const CELLS: Cell[] = [
  ['L1', 'normal', 'messages and replies are shown', [SHOWN('L1')]],
  ['L1', 'verbose', 'messages and replies are shown', [SHOWN('L1')]],
  ['L1', 'debug', 'messages and replies are shown', [SHOWN('L1')]],
  ['L2', 'normal', 'task results and requests are shown', [SHOWN('L2')]],
  ['L2', 'verbose', 'task results and requests are shown', [SHOWN('L2')]],
  ['L2', 'debug', 'task results and requests are shown', [SHOWN('L2')]],
  ['L3', 'normal', 'a failure is shown without technical details', [SHOWN('L3'), HIDDEN('L9'), HIDDEN('L9.open')]],
  ['L3', 'verbose', 'a failure is shown with collapsed technical details', [SHOWN('L3'), SHOWN('L9'), HIDDEN('L9.open')]],
  ['L3', 'debug', 'a failure is shown with open technical details', [SHOWN('L3'), SHOWN('L9'), SHOWN('L9.open')]],
  ['L4', 'normal', 'the working line is shown', [SHOWN('L4')]],
  ['L4', 'verbose', 'the working line is shown', [SHOWN('L4')]],
  ['L4', 'debug', 'the working line is shown', [SHOWN('L4')]],
  ['L5', 'normal', 'tool calls with visible output are shown', [SHOWN('L5')]],
  ['L5', 'verbose', 'tool calls with visible output are shown', [SHOWN('L5')]],
  ['L5', 'debug', 'tool calls with visible output are shown', [SHOWN('L5')]],
  ['L6', 'normal', 'every other call is a line: no result, no raw form', [SHOWN('L6'), HIDDEN('L6.result'), HIDDEN('L6.raw')]],
  ['L6', 'verbose', 'line and result, no raw form', [SHOWN('L6'), SHOWN('L6.result'), HIDDEN('L6.raw')]],
  ['L6', 'debug', 'line, result and raw form', [SHOWN('L6'), SHOWN('L6.result'), SHOWN('L6.raw')]],
  ['L7', 'normal', 'delegation shows as a summary only', [SHOWN('L7'), HIDDEN('L7.steps')]],
  ['L7', 'verbose', 'delegation shows every step', [SHOWN('L7'), SHOWN('L7.steps')]],
  ['L7', 'debug', 'delegation shows every step', [SHOWN('L7'), SHOWN('L7.steps')]],
  ['L8', 'normal', 'shown while happening only', [['L8', true, true], ['L8', false, false]]],
  ['L8', 'verbose', 'shown, the record line stays', [['L8', true, true], ['L8', false, true]]],
  ['L8', 'debug', 'shown, the record line stays', [['L8', true, true], ['L8', false, true]]],
  ['L9', 'normal', 'no technical details', [HIDDEN('L9'), HIDDEN('L9.open')]],
  ['L9', 'verbose', 'technical details as a collapsed link', [SHOWN('L9'), HIDDEN('L9.open')]],
  ['L9', 'debug', 'technical details open', [SHOWN('L9'), SHOWN('L9.open')]],
  ['L10', 'normal', 'no timings, tokens or cost', [HIDDEN('L10')]],
  ['L10', 'verbose', 'timings, tokens and cost are shown', [SHOWN('L10')]],
  ['L10', 'debug', 'timings, tokens and cost are shown', [SHOWN('L10')]],
  ['L11', 'normal', 'no internal ids', [HIDDEN('L11')]],
  ['L11', 'verbose', 'no internal ids', [HIDDEN('L11')]],
  ['L11', 'debug', 'internal ids are shown', [SHOWN('L11')]],
]

// Landing 2 spec §3.6: two rows next to the table, not changing its cells.
const ADDED_ROWS: Cell[] = [
  ['L2.verdict', 'normal', "the judge's verdict card is not shown", [HIDDEN('L2.verdict')]],
  ['L2.verdict', 'verbose', "the judge's verdict card is shown", [SHOWN('L2.verdict')]],
  ['L2.verdict', 'debug', "the judge's verdict card is shown", [SHOWN('L2.verdict')]],
  ['L9.notice', 'normal', 'the context notice is shown while its turn runs, then gone', [['L9.notice', true, true], ['L9.notice', false, false]]],
  ['L9.notice', 'verbose', 'the context notice stays', [['L9.notice', true, true], ['L9.notice', false, true]]],
  ['L9.notice', 'debug', 'the context notice stays', [['L9.notice', true, true], ['L9.notice', false, true]]],
]

describe('detail level rule (notifications spec §12.2, DS-DL)', () => {
  it.each(CELLS)('row %s at %s: %s', (_row, level, _text, checks) => {
    expect(checks.map(([kind, inProgress]) => [kind, inProgress, shows(level, kind, inProgress)])).toEqual(checks)
  })

  it.each(ADDED_ROWS)('row %s at %s: %s', (_row, level, _text, checks) => {
    expect(checks.map(([kind, inProgress]) => [kind, inProgress, shows(level, kind, inProgress)])).toEqual(checks)
  })

  it('S-63: raising the level after a failure shows its technical details, collapsed', () => {
    expect([shows('normal', 'L9'), shows('verbose', 'L9'), shows('verbose', 'L9.open')]).toEqual([false, true, false])
  })

  it('S-66: lowering the level after the reply ends hides the backup-model note', () => {
    expect([shows('verbose', 'L8', false), shows('normal', 'L8', false)]).toEqual([true, false])
  })

  it.each([
    ['normal', 'normal', true],
    ['normal', 'verbose', true],
    ['normal', 'debug', true],
    ['verbose', 'normal', false],
    ['verbose', 'verbose', true],
    ['verbose', 'debug', true],
  ] as const)('a chat line with minimum level %s, read at %s, is shown: %s', (minLevel, level, expected) => {
    expect(meets(minLevel, level)).toBe(expected)
  })
})
