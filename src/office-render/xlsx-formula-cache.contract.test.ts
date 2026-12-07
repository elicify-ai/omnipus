// #2054 AD-9 / CA 2026-12-05 D1; stage-1 Q11 and X-5/X-6/X-B1/X-B2.
// Real formula engine. Only the clock and randomness are controlled, never
// the formula/cache decision itself. No stored-result formula is recalculated.
import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  createWorkbookCalculation,
  fillMissingFormulaResults,
  type XlsxWorkbookInput,
} from '@/components/library/preview/xlsxFormulaFill'

const volatileCases = [
  // 1900 date system: 2000-01-01 = 36526; 26 years = 9497 days;
  // Jan 1 to Dec 3, 2026 = 336 days. 18:00 adds 0.75 day.
  { formula: 'NOW()', value: 46359.75 },
  { formula: 'TODAY()', value: 46359 },
  { formula: 'RAND()', value: 0.25 },
  // Inclusive endpoints coincide: the only possible integer is 7.
  { formula: 'RANDBETWEEN(7,7)', value: 7 },
]

function formulaBook(formula: string, value?: number): XlsxWorkbookInput {
  return {
    sheets: [{
      name: 'Values', usedRows: 1, usedCols: 1,
      cells: [{ ref: 'A1', formula, ...(value === undefined ? {} : { value }) }],
    }],
  }
}

afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
})

describe('Office cache contract — only calculated volatile values are moment-specific', () => {
  it.each(volatileCases)('$formula is calculated and marks the result do-not-cache', ({ formula, value }) => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date(2026, 11, 3, 18, 0, 0))
    vi.spyOn(Math, 'random').mockReturnValue(0.25)
    const input = formulaBook(formula)
    const before = JSON.stringify(input)
    const got = fillMissingFormulaResults(input, 'Values', { clock: () => 0 })
    expect(got, 'Q11/D1: a real preview-time value, not formula text, must carry the volatile flag').toEqual({
      values: { A1: value }, formulaTextRefs: [], reasons: {}, stoppedAtRow: undefined,
      unsupportedFunctions: [], volatileCalculated: true,
    })
    expect(JSON.stringify(input), 'Q11: preview calculation never stores values back into the file input').toBe(before)
  })

  it.each(volatileCases)('$formula with a saved result is untouched and cacheable', ({ formula }) => {
    const input = formulaBook(formula, 17)
    const before = JSON.stringify(input)
    const got = fillMissingFormulaResults(input, 'Values', { clock: () => 0 })
    expect(got, 'X-5/X-B2: appearance of a volatile function is not a calculation').toEqual({
      values: {}, formulaTextRefs: [], reasons: {}, stoppedAtRow: undefined,
      unsupportedFunctions: [], volatileCalculated: false,
    })
    expect(JSON.stringify(input), 'saved result 17 must remain byte-for-byte unchanged in the input description').toBe(before)
  })

  it('ordinary arithmetic is calculated without marking the picture moment-specific', () => {
    expect(fillMissingFormulaResults(formulaBook('2*3'), 'Values', { clock: () => 0 })).toEqual({
      values: { A1: 6 }, formulaTextRefs: [], reasons: {}, stoppedAtRow: undefined,
      unsupportedFunctions: [], volatileCalculated: false,
    })
  })

  it('1904-system TODAY falls to formula text without claiming a volatile value was calculated', () => {
    const input = { ...formulaBook('TODAY()'), date1904: true }
    const before = JSON.stringify(input)
    expect(fillMissingFormulaResults(input, 'Values', { clock: () => 0 }), 'X-6: refuse a plausible but wrong date').toEqual({
      values: {}, formulaTextRefs: ['A1'], reasons: { A1: 'date-system' }, stoppedAtRow: undefined,
      unsupportedFunctions: [], volatileCalculated: false,
    })
    expect(JSON.stringify(input), 'fallback must not store a date or replacement formula').toBe(before)
  })

  it('a sheet pulling a volatile dependency from another sheet shares its flag and the one calculation', () => {
    vi.spyOn(Math, 'random').mockReturnValue(0.25)
    const input: XlsxWorkbookInput = { sheets: [
      { name: 'Source', usedRows: 1, usedCols: 1, cells: [{ ref: 'A1', formula: 'RAND()' }] },
      { name: 'Consumer', usedRows: 1, usedCols: 2, cells: [{ ref: 'B1', formula: "'Source'!A1*4" }] },
    ] }
    const before = JSON.stringify(input)
    const computed: string[] = []
    const calculation = createWorkbookCalculation(input, {
      clock: () => 0,
      onComputed: (ref, sheet) => computed.push(`${sheet}!${ref}`),
    })
    // Consumer is filled first deliberately: Source!A1 must be calculated as
    // a dependency, not merely encountered in a preceding sheet iteration.
    const consumer = fillMissingFormulaResults(input, 'Consumer', { calculation })
    const source = fillMissingFormulaResults(input, 'Source', { calculation })
    expect(consumer).toEqual({
      values: { B1: 1 }, formulaTextRefs: [], reasons: {}, stoppedAtRow: undefined,
      unsupportedFunctions: [], volatileCalculated: true,
    })
    expect(source).toEqual({
      values: { A1: 0.25 }, formulaTextRefs: [], reasons: {}, stoppedAtRow: undefined,
      unsupportedFunctions: [], volatileCalculated: true,
    })
    expect(computed, 'X-B1: dependency then consumer, each exactly once').toEqual(['Source!A1', 'Consumer!B1'])
    expect(JSON.stringify(input), 'Q11: neither sheet stores calculated results').toBe(before)
  })
})
