// xlsxFormulaFill.test.ts — piece 1 (missing formula results), Office preview
// #2054 stage 1, Excel (spec part X; chief's rulings 5, 11; parallel map:
// lane A2 owns the formula fill).
//
// Oracles (never the implementation):
//   - X-5: formula cells with NO stored result are calculated and the value
//     goes into the in-memory workbook before draw; cells WITH a stored
//     result are left untouched (X-B2); dependency chains resolve (X-B1);
//     each cell is computed once and memoised (X-B1); a cycle makes the
//     involved cells show formula text instead of hanging (X-B3); range reads
//     are bounded by the sheet's used range (X-5).
//   - X-6: uncomputable cells (unsupported function, external reference,
//     parse error) show formula text — never silently empty, never an error.
//   - X-7 / ruling 5: WEBSERVICE is excluded and falls to formula text; no
//     formula may cause a network request (X-B5 asserts zero fetch calls).
//   - OQ-8 / ruling 11: volatile functions (NOW/TODAY/RAND) calculate to
//     preview-time values and are never stored.
//   - X-18 / OQ-7 / ruling 11: past the wall-clock budget the piece stops at
//     a row boundary; remaining cells fall to formula text; one clear note.
//
// Expected values are derived from the REAL shared fixture
// (testdata/agent-formulas.xlsx, sheet "Sales"), independently re-derived
// here by hand from its cell values (read with openpyxl, 3 Dec 2026):
//   B2:B10 = 10,5,1,7,2,100,3,50,1        -> SUM = 179   (B11)
//   C2:C10 = 20,15,2,8,4,200,3,0,1        -> SUM = 253   (C11)
//   row sums B..E per row -> 100,80,10,34,20,1000,12,100,4 -> SUM = 1360 (F11)
//   H2 = B2*2 = 20; I2 = H2+1 = 21; H17 = F11*TaxRate = 1360*21 = 28560
//   (defined name TaxRate = 'Other Data'!$B$2 = 21); H16 = 'Other Data'!B2*2
//   = 42; H19 = IF(F11>1000,"big","small") = "big"; H20 = "North-South".
// Sales!H10 = SUM(B:B) = 358: in Excel, SUM(B:B) includes B11's own computed
// value, so the total is 179 + 179 = 358 (H10 is outside column B, so there is
// no circular reference). Chief Architect ruling, 3 Dec 2026; the fixture
// manifest (testdata/fixtures.json) also says 358.
//
// Assumed seam (reported to the lead; lane A2 owns the file):
//   xlsxFormulaFill.ts exports fillMissingFormulaResults(workbook, sheetName,
//   opts?) with
//     workbook = { sheets: Array<{ name, cells: Array<{ ref, formula?,
//       value? }>, usedRows, usedCols }>, definedNames?: Record<name, ref> }
//     opts = { budgetMs?, clock?, onComputed? }
//   and returns { values: Record<ref, number|string|boolean>,
//   formulaTextRefs: string[], stoppedAtRow?: number }.
//
// RED reason (baseline f5fa94e1d): xlsxFormulaFill.ts does not exist — every
// test fails on the missing module until A2 lands it.

import { describe, it, expect, vi, afterEach } from 'vitest'
import { MAX_RANGE_CELLS, createWorkbookCalculation, fillMissingFormulaResults } from './xlsxFormulaFill'
import type { XlsxWorkbookInput } from './xlsxFormulaFill'

type Cell = { ref: string; formula?: string; value?: number | string | boolean | null }

function cell(ref: string, value: Cell['value']): Cell {
  return { ref, value }
}
function fcell(ref: string, formula: string): Cell {
  return { ref, formula }
}

/** The Sales sheet of testdata/agent-formulas.xlsx, distilled to the IR
 *  (values above are the verified cell contents, not implementation output). */
function salesWorkbook(): XlsxWorkbookInput {
  return {
    definedNames: { TaxRate: "'Other Data'!$B$2" },
    sheets: [
      {
        name: 'Sales',
        usedRows: 20,
        usedCols: 9,
        cells: [
          cell('A2', 'North'),
          cell('A3', 'South'),
          cell('B2', 10), cell('B3', 5), cell('B4', 1), cell('B5', 7), cell('B6', 2),
          cell('B7', 100), cell('B8', 3), cell('B9', 50), cell('B10', 1),
          cell('C2', 20), cell('C3', 15), cell('C4', 2), cell('C5', 8), cell('C6', 4),
          cell('C7', 200), cell('C8', 3), cell('C9', 0), cell('C10', 1),
          cell('D2', 30), cell('D3', 25), cell('D4', 3), cell('D5', 9), cell('D6', 6),
          cell('D7', 300), cell('D8', 3), cell('D9', 50), cell('D10', 1),
          cell('E2', 40), cell('E3', 35), cell('E4', 4), cell('E5', 10), cell('E6', 8),
          cell('E7', 400), cell('E8', 3), cell('E9', 0), cell('E10', 1),
          fcell('B11', '=SUM(B2:B10)'),
          fcell('C11', '=SUM(C2:C10)'),
          fcell('D11', '=SUM(D2:D10)'),
          fcell('E11', '=SUM(E2:E10)'),
          fcell('F2', '=SUM(B2:E2)'), fcell('F3', '=SUM(B3:E3)'), fcell('F4', '=SUM(B4:E4)'),
          fcell('F5', '=SUM(B5:E5)'), fcell('F6', '=SUM(B6:E6)'), fcell('F7', '=SUM(B7:E7)'),
          fcell('F8', '=SUM(B8:E8)'), fcell('F9', '=SUM(B9:E9)'), fcell('F10', '=SUM(B10:E10)'),
          fcell('F11', '=SUM(F2:F10)'),
          fcell('H2', '=B2*2'),
          fcell('H10', '=SUM(B:B)'),
          fcell('H12', '=NOW()'),
          fcell('H13', '=TODAY()'),
          fcell('H14', '=RAND()'),
          fcell('H16', "='Other Data'!B2*2"),
          fcell('H17', '=F11*TaxRate'),
          fcell('H18', '=SUM(B2:'),
          fcell('H19', '=IF(F11>1000,"big","small")'),
          fcell('H20', '=CONCATENATE(A2,"-",A3)'),
          fcell('H4', '=I4'),
          fcell('I4', '=H4'),
          fcell('H6', '=XLOOKUP("North",A2:A10,F2:F10)'),
          fcell('H7', '=[1]Sheet1!A1'),
          fcell('H8', '=WEBSERVICE("https://attacker.example/x")'),
          fcell('I2', '=H2+1'),
        ],
      },
      {
        name: 'Other Data',
        usedRows: 2,
        usedCols: 2,
        cells: [cell('A1', 'Rate'), cell('B2', 21)],
      },
    ],
  }
}

function fill(wb: XlsxWorkbookInput = salesWorkbook(), opts?: Parameters<typeof fillMissingFormulaResults>[2]) {
  return fillMissingFormulaResults(wb, 'Sales', opts)
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('xlsxFormulaFill (piece 1) — fills missing results on an agent-written sheet (X-5, X-T01)', () => {
  it('B11 = SUM(B2:B10) fills 179 — the fixture value derived by hand, not from any implementation', () => {
    const r = fill()
    expect(r.values['B11'], 'SUM over the verified raw values 10+5+1+7+2+100+3+50+1 (X-T01)').toBe(179)
    expect(r.values['C11']).toBe(253)
    expect(r.values['D11']).toBe(427)
    expect(r.values['E11']).toBe(501)
  })

  it('F11 = SUM(F2:F10) resolves THROUGH the freshly computed row sums (a chain over computed cells)', () => {
    const r = fill()
    expect(r.values['F2'], 'row 2: 10+20+30+40').toBe(100)
    expect(r.values['F9'], 'row 9: 50+0+50+0 — includes C9/E9 = 0, not skipped').toBe(100)
    expect(r.values['F11'], 'the total over the computed F2:F10 = 1360 (X-T01, manifest)').toBe(1360)
  })

  it('ordinary text/number semantics survive: IF and CONCATENATE see the computed total (X-B1)', () => {
    const r = fill()
    expect(r.values['H2'], 'B2*2 with B2 = 10').toBe(20)
    expect(r.values['I2'], 'H2+1 with H2 computed in the same pass').toBe(21)
    expect(r.values['H19'], 'IF(F11>1000,...) with F11 = 1360').toBe('big')
    expect(r.values['H20'], 'CONCATENATE of A2 "North" and A3 "South"').toBe('North-South')
  })

  it("cross-sheet references resolve ('Other Data'!B2, X-T05's external-ref contrast)", () => {
    const r = fill()
    expect(r.values['H16'], "'Other Data'!B2*2 with B2 = 21").toBe(42)
  })

  it('defined names resolve (H17 = F11*TaxRate, TaxRate = Other Data B2 = 21)', () => {
    const r = fill()
    expect(r.values['H17'], '1360 * 21 — the manifest value, re-derived by hand').toBe(28560)
  })
})

describe('xlsxFormulaFill (piece 1) — stored results are left untouched (X-B2, X-T02)', () => {
  it('a fully-stored sheet computes nothing: no values, no recomputation, stored 999 stays 999', () => {
    const onComputed = vi.fn()
    const wb: XlsxWorkbookInput = {
      sheets: [
        {
          name: 'Stored',
          usedRows: 11,
          usedCols: 6,
          cells: [
            cell('A1', 2),
            cell('B2', 10),
            // stored-results.xlsx Sales shape (generated on demand by
            // testdata/make_xlsx_fixtures.py, not committed): every F cell
            // carries BOTH <f> and <v>; F11's stored 999 is deliberately
            // NOT the computed 1360 — the piece must leave it alone.
            { ref: 'F2', formula: '=SUM(B2:E2)', value: 100 },
            { ref: 'F11', formula: '=SUM(F2:F10)', value: 999 },
          ],
        },
      ],
    }
    const r = fillMissingFormulaResults(wb, 'Stored', { onComputed })
    expect(r.values, 'nothing may be recomputed on a stored-results file (X-B2)').toEqual({})
    expect(r.formulaTextRefs, 'stored formulas are healthy — no formula text').toEqual([])
    expect(onComputed, 'no cell was computed at all').not.toHaveBeenCalled()
  })

  it('a MIXED sheet computes only the missing cell and never touches a stored neighbour', () => {
    const onComputed = vi.fn()
    const wb: XlsxWorkbookInput = {
      sheets: [
        {
          name: 'Mixed',
          usedRows: 12,
          usedCols: 3,
          cells: [
            cell('B2', 10),
            { ref: 'F2', formula: '=B2*2', value: 999 }, // stored (even though "wrong" vs 20)
            fcell('B11', '=SUM(B2:B10)'), // missing -> compute
          ],
        },
      ],
    }
    const r = fillMissingFormulaResults(wb, 'Mixed', { onComputed })
    expect(r.values, 'only the missing cell is computed').toEqual({ B11: 10 })
    expect(onComputed.mock.calls.map((c) => c[0]), 'exactly one cell computed (memoisation visible)').toEqual(['B11'])
  })
})

describe('xlsxFormulaFill (piece 1) — chains, memoisation, cycles (X-B1, X-B3, X-T03, X-T04)', () => {
  it('the Calc chain B1 = A1*2, C1 = B1+1 resolves through the uncalculated predecessor', () => {
    const wb: XlsxWorkbookInput = {
      sheets: [
        {
          name: 'Calc',
          usedRows: 1,
          usedCols: 3,
          cells: [cell('A1', 2), fcell('B1', '=A1*2'), fcell('C1', '=B1+1')],
        },
      ],
    }
    const r = fillMissingFormulaResults(wb, 'Calc')
    expect(r.values['B1'], 'the fixture X-B1 chain').toBe(4)
    expect(r.values['C1'], 'C1 sees the computed B1, not an empty cell').toBe(5)
  })

  it('each cell is computed exactly once (memoised) even when two cells reference it', () => {
    const onComputed = vi.fn()
    const wb: XlsxWorkbookInput = {
      sheets: [
        {
          name: 'Memo',
          usedRows: 3,
          usedCols: 3,
          cells: [cell('A1', 2), fcell('B1', '=A1*2'), fcell('C1', '=B1+1'), fcell('D1', '=B1*10')],
        },
      ],
    }
    const r = fillMissingFormulaResults(wb, 'Memo', { onComputed })
    expect(r.values['D1'], 'D1 = B1*10 = 40').toBe(40)
    const computed = onComputed.mock.calls.map((c) => c[0]) as string[]
    expect(computed.filter((ref) => ref === 'B1'), 'B1 is referenced by C1 and D1 but computed ONCE (X-B1)').toHaveLength(1)
    expect(computed.filter((ref) => ref === 'A1'), 'a plain-value cell is never "computed"').toHaveLength(0)
  })

  it('a two-cell cycle (H4 = I4, I4 = H4) returns both as formula text and does not hang (X-B3)', () => {
    // The test COMPLETING is the no-hang proof (vitest's 5s default is the
    // bound; the fixture adds no timeout cap — a hang must fail loudly).
    const r = fill()
    expect(r.formulaTextRefs, 'cycle members fall to formula text (X-6, X-B3)').toEqual(
      expect.arrayContaining(['H4', 'I4']),
    )
    expect(r.values['H4'], 'a cycle member never gets a bogus value').toBeUndefined()
    expect(r.values['I4']).toBeUndefined()
  })
})

describe('xlsxFormulaFill (piece 1) — uncomputable formulas show formula text (X-6, X-T05)', () => {
  it('an unsupported function (XLOOKUP) lands in formulaTextRefs, sheet still fills', () => {
    const r = fill()
    expect(r.formulaTextRefs).toContain('H6')
    expect(r.values['H6']).toBeUndefined()
    expect(r.values['B11'], 'the rest of the sheet still calculates (X-6: not an error state)').toBe(179)
  })

  it('an external workbook reference ([1]Sheet1!A1) lands in formulaTextRefs', () => {
    const r = fill()
    expect(r.formulaTextRefs).toContain('H7')
    expect(r.values['H7']).toBeUndefined()
  })

  it('a malformed formula (truncated "=SUM(B2:") lands in formulaTextRefs, never throws out of the piece', () => {
    const r = fill()
    expect(r.formulaTextRefs).toContain('H18')
    expect(() => fill(), 'the piece must not throw for the whole sheet because one cell cannot parse').not.toThrow()
  })
})

describe('xlsxFormulaFill (piece 1) — nothing reaches the network (X-7, X-B5, X-T06)', () => {
  it('WEBSERVICE is excluded (formula text) and zero fetch calls happen during the whole fill', () => {
    const fetchSpy = vi.fn(() => Promise.reject(new Error('test must never fetch')))
    vi.stubGlobal('fetch', fetchSpy)
    const r = fill()
    expect(r.formulaTextRefs, 'WEBSERVICE is excluded by policy (ruling 5) -> formula text').toContain('H8')
    expect(r.values['H8']).toBeUndefined()
    expect(fetchSpy, 'X-B5: the gate test asserts no fetch occurred during preparation').not.toHaveBeenCalled()
  })
})

describe('xlsxFormulaFill (piece 1) — whole-column ranges are bounded by the used range (X-5, X-T07)', () => {
  it('SUM(B:B) evaluates over the used range only (Excel value semantics)', () => {
    // No stopwatch here (Mac ruling, 3 Dec 2026): the self-failing
    // 'whole-column SUMs over a sheet used to the row limit finish' row below
    // pins the used-range clamp; this row pins the value only.
    const r = fill()
    // Excel semantics: SUM(B:B) includes B11's own computed 179 -> 358
    // (Chief Architect ruling, 3 Dec 2026; the fixture manifest agrees).
    expect(r.values['H10'], 'SUM(B:B) = raw 179 + B11 computed 179 (Excel semantics; see header note)').toBe(358)
  })
})

describe('xlsxFormulaFill (piece 1) — volatile functions calculate at preview time (OQ-8, ruling 11)', () => {
  it('NOW/TODAY produce a plausible preview-time serial; RAND lands in [0,1)', () => {
    const r = fill()
    // Property checks on the real clock and the real random source: Excel
    // serials 40000 = 2009-07 and 60000 = 2064-05 bound any preview-time
    // date. The exact serials are pinned below with a faked clock.
    const now = r.values['H12'] as number
    const today = r.values['H13'] as number
    expect(now, 'NOW() calculates to a serial in the plausible window (not empty, not error)').toBeGreaterThan(40000)
    expect(now).toBeLessThan(60000)
    expect(today).toBeGreaterThan(40000)
    expect(today).toBeLessThan(60000)
    const rand = r.values['H14'] as number
    expect(rand).toBeGreaterThanOrEqual(0)
    expect(rand).toBeLessThan(1)
    expect(r.formulaTextRefs, 'volatile functions are NOT excluded — they calculate (OQ-8 answer)').not.toContain('H12')
  })

  it('NOW/TODAY give the exact Excel serial of the preview time (1900 date system, the default)', () => {
    // The TEST controls time (Mac ruling, 3 Dec 2026; no production seam).
    // Fixed instant: 3 Dec 2026 18:00:00 local time (the local constructor,
    // because Excel's NOW is the reader's local wall-clock time).
    // Serial derived by hand, 1900 system (date1904 is unset -> false):
    //   2000-01-01 = 36526 (Excel's well-known anchor)
    //   2000..2025 = 26 years x 365 + 7 leap days (2000,04,08,12,16,20,24)
    //              = 9497 -> 2026-01-01 = 46023
    //   Jan..Nov 2026 = 31+28+31+30+31+30+31+31+30+31+30 = 334 days,
    //   + 2 more to 3 Dec -> 2026-12-03 = 46023 + 336 = 46359
    //   18:00 = 0.75 of a day -> NOW() = 46359.75; TODAY() = 46359
    vi.useFakeTimers()
    try {
      vi.setSystemTime(new Date(2026, 11, 3, 18, 0, 0))
      const wb = salesWorkbook()
      expect(wb.date1904, 'the fixture uses the default 1900 date system').toBeFalsy()
      const r = fill(wb)
      expect(r.values['H12'], 'NOW() = date serial + time fraction of the faked clock').toBe(46359.75)
      expect(r.values['H13'], 'TODAY() = the whole-day part of NOW()').toBe(46359)
      expect(r.values['H13']).toBe(Math.floor(r.values['H12'] as number))
    } finally {
      vi.useRealTimers()
    }
  })

  it('RAND returns the random source draw exactly (the engine draws from Math.random)', () => {
    // fast-formula-parser 1.0.19, formulas/functions/math.js:471-472:
    //   RAND: () => { return Math.random(); }
    // xlsxFormulaFill.ts does not override RAND (only EXCLUDED_FUNCTIONS are
    // replaced), so a mocked draw must come through unchanged.
    const spy = vi.spyOn(Math, 'random').mockReturnValue(0.25)
    try {
      const r = fill()
      expect(r.values['H14'], 'RAND() = the Math.random draw').toBe(0.25)
    } finally {
      spy.mockRestore()
    }
  })
})

describe('xlsxFormulaFill (piece 1) — the calculation budget stops at a row boundary (X-18, OQ-7, ruling 11)', () => {
  it('past the budget the remaining formula cells fall to formula text, split exactly at a row boundary', () => {
    // Deterministic wall-clock: the injected clock reports the budget blown
    // (Infinity) after the 3rd reading — any compliant implementation must
    // stop after at most 3 computed cells. The contract under test is the
    // PARTITION (computed above the boundary, formula text at/below it), not
    // the exact cut — the gate (X-T19) measures the real budget.
    let reads = 0
    const clock = () => {
      reads += 1
      return reads > 3 ? Number.POSITIVE_INFINITY : 0
    }
    const r = fill(salesWorkbook(), { budgetMs: 100, clock })
    const boundary = r.stoppedAtRow
    // A number, not any exact row: the budget traversal order is the
    // implementation's own (toBe(expect.any(Number)) here could never pass —
    // toBe compares by Object.is, and a matcher is not a row). The workbook's
    // first formula row is 2, so no correct boundary can sit below it.
    expect(boundary, 'the stop must be reported as a row boundary (one clear note feeds off it)').toEqual(
      expect.any(Number),
    )
    expect(boundary, 'the workbook has no formula above row 2 — the stop cannot precede it').toBeGreaterThanOrEqual(2)
    const computedRefs = Object.keys(r.values)
    const computedRows = computedRefs.map((ref: string) => Number(ref.slice(1)))
    const textRows = (r.formulaTextRefs as string[]).map((ref: string) => Number(ref.slice(1)))
    expect(computedRefs.length, 'the budget bound at most 3 computed cells').toBeLessThanOrEqual(3)
    for (const row of computedRows) {
      expect(row, 'computed cells sit strictly above the stop boundary').toBeLessThan(boundary as number)
    }
    for (const row of textRows) {
      expect(row, 'every formula cell at or below the boundary falls to formula text (X-6 behaviour)').toBeGreaterThanOrEqual(
        boundary as number,
      )
    }
    // Every formula cell is accounted for in exactly one bucket — none silently dropped.
    const allFormulas = salesWorkbook()
      .sheets[0].cells.filter((c: Cell) => c.formula !== undefined)
      .map((c: Cell) => c.ref)
    const accounted = [...computedRefs, ...r.formulaTextRefs]
    for (const ref of allFormulas) {
      expect(accounted, `no formula cell (${ref}) may vanish silently at the budget stop`).toContain(ref)
    }
  })
})

// Round-2 regression rows (Mac reviewers on f63343f23, lead C's list): the
// behaviours behind A2's five fixes, as unit rows on the plain-description
// seam. Oracles: the CA Excel rulings (decisions/2026-12-03-office-preview-
// excel-rulings.md sections 1-4) and the spec budget/range rules (X-5/X-6/X-18).
describe('piece 1 — the round-2 regression rows (A2 fixes, CA rulings)', () => {
  it('keeps MAX_RANGE_CELLS at 4,000,000 (CA ruling section 4: keep; the notice rows are pta3-cap-notice in xlsxPrepare.test.ts, XlsxPreview.test.tsx and office-render/xlsx.test.ts)', () => {
    expect(MAX_RANGE_CELLS, 'the ruling keeps the cap at exactly 4,000,000 cells').toBe(4_000_000)
  })

  it('a range read past MAX_RANGE_CELLS is refused: formula text with reason range-too-large (X-5/X-6)', () => {
    // 200,000 used rows x 25 columns (B..Z) = 5,000,000 clamped cells — over
    // the 4,000,000 cap. The parser would need the whole range as one array,
    // so the read must be refused BEFORE it runs (no giant allocation).
    const wb: XlsxWorkbookInput = {
      sheets: [
        {
          name: 'Big',
          usedRows: 200_000,
          usedCols: 26,
          cells: [cell('A1', 1), fcell('B1', 'SUM(B1:Z200000)')],
        },
      ],
    }
    const r = fillMissingFormulaResults(wb, 'Big')
    expect(r.values['B1'], 'nothing was computed for the oversized range').toBeUndefined()
    expect(r.formulaTextRefs, 'the cell falls to formula text').toContain('B1')
    expect(r.reasons['B1'], 'the named reason is range-too-large').toBe('range-too-large')
  })

  it('the budget stops INSIDE a big range read (checked every 4,096 cells), not only between formulas (X-18)', () => {
    // A 10,000-cell range so the mid-read check (read % 4096 === 0) fires.
    // Fake clock: (1) the budget starts at 0 ms, (2) the per-formula check
    // reads 50 ms — in budget, (3) the evaluate check reads 60 ms — in
    // budget, (4) the mid-read check at cell 4,096 reads 500 ms — OUT. An
    // implementation that only checks between formulas never reads the clock
    // again and would SUM the 10,000 blanks to 0: this row fails there.
    const calls: number[] = []
    const answers = [0, 50, 60, 500]
    const clock = (): number => {
      const at = calls.push(1) - 1
      return answers[at] ?? 500
    }
    const wb: XlsxWorkbookInput = {
      sheets: [
        {
          name: 'Slow',
          usedRows: 10_000,
          usedCols: 1,
          cells: [fcell('B2', 'SUM(A1:A10000)')],
        },
      ],
    }
    const r = fillMissingFormulaResults(wb, 'Slow', { budgetMs: 100, clock })
    expect(r.reasons['B2'], 'the stop came from the budget, mid-read').toBe('budget')
    expect(r.stoppedAtRow, 'the stop is reported at the formula row').toBe(2)
    expect(r.values['B2'], 'no value survived the mid-read stop').toBeUndefined()
  })

  it('a cell another sheet asks first is calculated ONCE: every reader sees the same RAND() draw (X-B1)', () => {
    // OQ-8: volatile functions calculate to preview-time values; the
    // workbook-calculation rule makes that value ONE draw, shared. No exact
    // number is pinned — the property under test is equality of the readers.
    const wb: XlsxWorkbookInput = {
      sheets: [
        {
          name: 'Main',
          usedRows: 2,
          usedCols: 1,
          cells: [fcell('A1', 'Other!A1'), fcell('A2', 'Other!A1*2')],
        },
        { name: 'Other', usedRows: 1, usedCols: 1, cells: [fcell('A1', 'RAND()')] },
      ],
    }
    const calc = createWorkbookCalculation(wb)
    const main = calc.fillSheet('Main')
    const other = calc.fillSheet('Other')
    expect(main.values['A2'], 'the doubled cell is exactly twice the draw').toBe((main.values['A1'] as number) * 2)
    expect(other.values['A1'], 'the second sheet fills to the SAME number — one calculation, not a re-roll').toBe(
      main.values['A1'],
    )
  })

  it('a 1904-system workbook: DATE shows formula text (date-system) and its dependants do too (dependency)', () => {
    // fast-formula-parser knows the 1900 system only; its DATE answer in a
    // 1904 book would be a plausible but wrong date (1,462 days off), so the
    // cell must show its formula text, and anything waiting on it with it.
    const mk = (date1904: boolean): XlsxWorkbookInput => ({
      date1904,
      sheets: [
        {
          name: 'S',
          usedRows: 2,
          usedCols: 1,
          cells: [fcell('A1', 'DATE(2026,1,1)'), fcell('A2', 'A1+1')],
        },
      ],
    })
    const r = fillMissingFormulaResults(mk(true), 'S')
    expect(r.reasons['A1'], 'the date function is refused in a 1904 book').toBe('date-system')
    expect(r.reasons['A2'], 'the dependent falls with it').toBe('dependency')
    expect(r.values['A1']).toBeUndefined()
    expect(r.values['A2']).toBeUndefined()
    const control = fillMissingFormulaResults(mk(false), 'S')
    expect(control.values['A1'], 'the same formulas in a 1900 book calculate — the 1904 flag is the discriminator').toEqual(
      expect.any(Number),
    )
  })

  it('a 1904-system workbook keeps a STORED date-formula result: not recalculated, not replaced, and dependants read it (cr3-R2-1c)', () => {
    // A1 = DATE(2026,1,1) with its stored result. In the 1904 system the
    // serial of 2026-01-01 is the 1900 serial 46023 minus the 1,462-day
    // offset = 44561 (derived by hand: 2026-01-01 = 46023 in the 1900
    // system, see the NOW/TODAY row). A stored result is the file's own
    // answer in the file's own date system: the piece must not recalculate
    // it (the parser would answer in the 1900 system) and must not replace
    // it with formula text. A2 = A1+1 has no stored result and no date
    // function, so it calculates from the stored 44561 -> 44562.
    const wb: XlsxWorkbookInput = {
      date1904: true,
      sheets: [
        {
          name: 'S',
          usedRows: 2,
          usedCols: 1,
          cells: [{ ref: 'A1', formula: '=DATE(2026,1,1)', value: 44561 }, fcell('A2', 'A1+1')],
        },
      ],
    }
    const onComputed = vi.fn()
    const r = fillMissingFormulaResults(wb, 'S', { onComputed })
    expect(r.values['A1'], 'the stored date result is not recalculated (no new value for A1)').toBeUndefined()
    expect(r.formulaTextRefs, 'the stored date result is not replaced by formula text').not.toContain('A1')
    expect(r.reasons['A1'], 'no date-system refusal for a STORED result').toBeUndefined()
    expect(r.values['A2'], 'the dependant reads the stored 1904 serial 44561 -> 44562').toBe(44562)
    expect(r.formulaTextRefs).toEqual([])
  })

  it('N1: a too-deep chain met from another sheet is not cached as failed — Data fills, and Summary refills to 200 (sfh r1)', () => {
    // The round-1 bug: Summary!A1 = Data!D200 walked the 199-deep running
    // balance, hit the depth limit, and the cascade CACHED D136..D200 as
    // failed, so the Data sheet then showed them as formula text for good.
    // The fix: a too-deep failure is not cached; Data calculates every cell
    // (D200 = 200), and a Summary refill sees the same 200.
    // cr3-R2-1b (round 3): the production pipeline fills Summary ONCE, first;
    // that first result is what a person sees, so it is asserted too (200,
    // no formula-text fallback), and the refill must agree with it.
    const dataCells: Cell[] = [cell('D1', 1)]
    for (let n = 2; n <= 200; n++) dataCells.push(fcell(`D${n}`, `D${n - 1}+1`))
    const wb: XlsxWorkbookInput = {
      sheets: [
        { name: 'Summary', usedRows: 1, usedCols: 1, cells: [fcell('A1', 'Data!D200')] },
        { name: 'Data', usedRows: 200, usedCols: 4, cells: dataCells },
      ],
    }
    const calc = createWorkbookCalculation(wb)
    const firstSummary = calc.fillSheet('Summary')
    expect(firstSummary.values['A1'], 'the FIRST Summary pass (the one the pipeline shows) calculates Data!D200 = 200').toBe(200)
    expect(firstSummary.formulaTextRefs, 'the first Summary pass has no formula-text fallback').toEqual([])
    const data = calc.fillSheet('Data')
    expect(data.values['D200'], 'the deepest cell of the running balance calculates').toBe(200)
    for (let n = 2; n <= 200; n += 41) {
      expect(data.values[`D${n}`], `D${n} was not left cached as failed from the Summary pass`).toBeDefined()
    }
    const summary = calc.fillSheet('Summary')
    expect(summary.values['A1'], 'the refilled Summary shows the same 200').toBe(200)
    expect(summary.values, 'the refill agrees with the first pass').toEqual(firstSummary.values)
  })

  it('a 200-cell loop ENDS: every cell falls to formula text with reason cycle or dependency (X-B3)', () => {
    const loopCells: Cell[] = [fcell('A1', 'A200+1')]
    for (let n = 2; n <= 200; n++) loopCells.push(fcell(`A${n}`, `A${n - 1}+1`))
    const wb: XlsxWorkbookInput = { sheets: [{ name: 'Loop', usedRows: 200, usedCols: 1, cells: loopCells }] }
    const r = fillMissingFormulaResults(wb, 'Loop')
    expect(r.formulaTextRefs, 'every loop cell shows its formula text — the pass ended, not hung').toHaveLength(200)
    for (const ref of r.formulaTextRefs) {
      expect(['cycle', 'dependency'], `${ref} names a cycle-shaped reason, got ${String(r.reasons[ref])}`).toContain(
        r.reasons[ref],
      )
    }
    expect(Object.keys(r.values), 'no loop cell produced a value').toHaveLength(0)
  })

  it('a 1,000-deep chain calculates to A1 = 1000 (calculateDeep goes deepest-first, X-B1)', () => {
    const chainCells: Cell[] = [cell('A1000', 1)]
    for (let n = 1; n <= 999; n++) chainCells.push(fcell(`A${n}`, `A${n + 1}+1`))
    const wb: XlsxWorkbookInput = { sheets: [{ name: 'Deep', usedRows: 1000, usedCols: 1, cells: chainCells }] }
    const r = fillMissingFormulaResults(wb, 'Deep')
    expect(r.values['A1'], 'the 999 additions resolve to 1000').toBe(1000)
    expect(r.formulaTextRefs, 'nothing fell to formula text').toHaveLength(0)
  })

  it('SUM(A2:XFD1000) is a range-too-large read (the whole-width clamp passes 4,000,000 cells)', () => {
    // 249 used rows (A2..A250 of the clamp) x 16,384 columns = 4,079,616
    // cells — over the cap the CA kept at 4,000,000 (ruling section 4).
    const wb: XlsxWorkbookInput = {
      sheets: [{ name: 'Wide', usedRows: 250, usedCols: 16_384, cells: [fcell('A1', 'SUM(A2:XFD1000)')] }],
    }
    const r = fillMissingFormulaResults(wb, 'Wide')
    expect(r.reasons['A1'], 'the whole-width range is refused, not read').toBe('range-too-large')
    expect(r.values['A1']).toBeUndefined()
  })

  it('whole-column SUMs over a sheet used to the row limit finish: the scan is the used rows, not the column height (X-5)', () => {
    // pta-r3 item 7: a deterministic work-bound check instead of a stopwatch
    // (it fails in milliseconds when the used-range clamp is removed; the
    // removed 2,000 ms line could not fire, the unclamped read is synchronous).
    // The unbounded-scan fixture (Mac decision on 60b511a4a, item 7): the
    // formula reads a range whose NATURAL shape runs to the sheet's row
    // limit, and the sheet's used range is 30 rows. Correct behaviour clamps
    // the read to the used range first — 30 rows x 8 columns = 240 cells —
    // and the value is the sum over the used rows only (5562, derived from
    // the cells below). Without the used-range clamp the read is
    // 1,048,576 x 8 = 8,388,608 cells, and the row FAILS BY ITSELF, with no
    // stopwatch assertion: the read crosses the MAX_RANGE_CELLS cap and the
    // cell falls to formula text instead of a value. A bare SUM(B:B)-per-
    // column shape stays under the cap (1,048,576 < 4,000,000) and the
    // mutant then grinds through allocation thrash for minutes instead of
    // failing (measured twice) — the values would even be identical, because
    // absent cells contribute nothing to SUM — so this fixture uses the
    // 8-column range the cap can refuse. Absent cells are still the reason
    // the clamped value is checkable at all; this row complements the
    // value-semantics SUM(B:B) row above, which cannot discriminate the
    // mutation. The formulas sit in column K, outside the summed span B..I,
    // so nothing refers to itself.
    const cells: Cell[] = []
    for (let n = 1; n <= 10; n++) cells.push(cell(`B${n}`, n)) // rows 1..10 of column B sum to 55
    for (let n = 1; n <= 10; n++) cells.push(cell(`C${n}`, n * 100)) // column C sums to 5500
    cells.push(cell('D3', 7)) // column D sums to 7 (the other D cells are absent -> 0)
    // columns E..I stay empty -> 0 each
    for (let n = 1; n <= 24; n++) cells.push(fcell(`K${n}`, '=SUM(B1:I1048576)'))
    const wb: XlsxWorkbookInput = {
      sheets: [{ name: 'Limit', usedRows: 30, usedCols: 11, cells }],
    }
    const r = fillMissingFormulaResults(wb, 'Limit')
    for (let n = 1; n <= 24; n++) {
      expect(r.reasons[`K${n}`], 'the clamped read is accepted, not refused at the cap').toBeUndefined()
      expect(r.values[`K${n}`], `K${n} sums the whole range over the used rows only`).toBe(55 + 5500 + 7)
    }
    expect(r.formulaTextRefs, 'no cell fell to formula text — the bounded scan fits the budget').toEqual([])
    expect(r.stoppedAtRow, 'no budget stop — the scan is bounded by the used range').toBeUndefined()
  })
})
