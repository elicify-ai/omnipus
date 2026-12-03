// limits.test.ts — mark-and-ask pre-capture limits (epic #2054,
// part-stage4.md M-10 / AS-M7 / M-B8, test-plan row M-T05's cap + M-B8).
//
// Oracle: part-stage4.md M-10 —
//   • Excel: "the marked range may not exceed 10,000 cells (a constant fixed
//     at implementation between 2,000 and 10,000, tuned at the stage gate)":
//     so the exported constant must sit inside that band, "may not exceed"
//     means exactly LIMIT cells are allowed and LIMIT+1 refused, and a
//     40,000-cell selection (AS-M7) is refused under EVERY legal constant.
//   • Word: "the selection may not exceed 5,000 characters" — the number is
//     pinned by the spec, so the boundary rows are exact.
//   • Enforcement is pre-send (M-B8): these are pure limit decisions; no
//     upload row belongs here (and since founder Q136, 3 Dec 10:54Z, there is
//     no upload or picture at all — the pass-1 note "picture OUT until the
//     founder answers" is resolved: the answer is NO, so the 2,000 px / 2 MB
//     picture caps are permanent non-requirements, not withheld rows).
//   • NEW second pass (Chief Architect ruling 3 Dec 10:59Z): the marked
//     CONTENT itself travels as text and is cut at 8,000 characters — the
//     number the ruling pins, so the exported constant is exact.
//
// Assumed module: ./limits.ts (RED — does not exist yet; assumption listed
// in the lane C report, extended in the second pass). `countRangeCells`
// counts cells of an inclusive A1-style range (the viewer-reported selection
// shape, M-3/M-B1).

import { describe, it, expect } from 'vitest'
import {
  EXCEL_CELL_LIMIT,
  MARKED_CONTENT_CHAR_LIMIT,
  WORD_SELECTION_CHAR_LIMIT,
  countRangeCells,
  isExcelSelectionTooLarge,
  isWordSelectionTooLong,
} from './limits'

// Spreadsheet column letters, 0-based: 0→A, 25→Z, 26→AA, 199→GR.
function colName(i: number): string {
  let s = ''
  let n = i + 1
  while (n > 0) {
    const r = (n - 1) % 26
    s = String.fromCharCode(65 + r) + s
    n = Math.floor((n - 1) / 26)
  }
  return s
}

// A range covering exactly n cells: full rows of 200 columns (Excel's real
// grid is wide enough for every row built here), so AS-M7's 40,000-cell
// selection is a 200×200 block, not an impossible 40,000-column row.
function rangeOfCells(n: number): string {
  const cols = 200
  const rows = Math.ceil(n / cols)
  const remainder = n % cols
  const lastCol = remainder === 0 ? colName(cols - 1) : colName(remainder - 1)
  return `A1:${lastCol}${rows}`
}

describe('limits — Excel cell cap (M-10: constant in [2,000, 10,000], "may not exceed")', () => {
  it('the exported cap is an integer inside the spec-mandated band [2,000, 10,000]', () => {
    expect(Number.isInteger(EXCEL_CELL_LIMIT)).toBe(true)
    expect(EXCEL_CELL_LIMIT).toBeGreaterThanOrEqual(2000)
    expect(EXCEL_CELL_LIMIT).toBeLessThanOrEqual(10000)
  })

  it('a selection of exactly the cap is allowed — "may not exceed", boundary included', () => {
    // Property over the exported constant: true for ANY legal value the
    // implementer (or the founder's stage-gate tune) picks.
    expect(isExcelSelectionTooLarge(rangeOfCells(EXCEL_CELL_LIMIT))).toBe(false)
  })

  it('a selection of cap+1 cells is too large — the off-by-one at the real constant', () => {
    expect(isExcelSelectionTooLarge(rangeOfCells(EXCEL_CELL_LIMIT + 1))).toBe(true)
  })

  it('AS-M7: a 40,000-cell selection is too large (refused under every legal constant)', () => {
    const range = rangeOfCells(40000)
    expect(countRangeCells(range)).toBe(40000) // fixture self-check: the builder really built 40,000
    expect(isExcelSelectionTooLarge(range)).toBe(true)
  })

  it('a 2,000-cell selection is never too large (allowed under every legal constant)', () => {
    expect(isExcelSelectionTooLarge(rangeOfCells(2000))).toBe(false)
  })
})

describe('limits — countRangeCells (inclusive A1 arithmetic, M-10\'s cell unit)', () => {
  it('counts a single cell as 1', () => {
    expect(countRangeCells('B2')).toBe(1)
  })

  it('M-B1 shape: B2:F11 is 5 columns × 10 rows = 50 cells (inclusive both ends)', () => {
    // F−B+1 = 5 columns, 11−2+1 = 10 rows — arithmetic from the spec's unit,
    // not from any implementation output.
    expect(countRangeCells('B2:F11')).toBe(50)
  })

  it('counts a 4×4 block as 16', () => {
    expect(countRangeCells('A1:D4')).toBe(16)
  })
})

describe('limits — Word character cap (M-10: exactly 5,000 characters)', () => {
  it('the exported Word limit is exactly 5,000 — the number the spec pins', () => {
    expect(WORD_SELECTION_CHAR_LIMIT).toBe(5000)
  })

  it('a selection of 4,999 characters is allowed (max−1)', () => {
    expect(isWordSelectionTooLong('x'.repeat(4999))).toBe(false)
  })

  it('a selection of exactly 5,000 characters is allowed ("may not exceed")', () => {
    expect(isWordSelectionTooLong('x'.repeat(5000))).toBe(false)
  })

  it('a selection of 5,001 characters is too long (max+1)', () => {
    expect(isWordSelectionTooLong('x'.repeat(5001))).toBe(true)
  })
})

describe('limits — marked-content cap (ruling 3 Dec 10:59Z: content is cut at 8,000 characters)', () => {
  it('the exported content cap is exactly 8,000 — the number the ruling pins', () => {
    expect(MARKED_CONTENT_CHAR_LIMIT).toBe(8000)
  })
})
