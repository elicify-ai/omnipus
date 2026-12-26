// fileSearchFilters.test.ts — #2205 Library search filters, RED.
// Spec: docs/internal/specs/library-search-2205-spec.md — test-plan rows
// T-U-18, T-U-19 and T-U-20; decisions D-1..D-4; wording 15.6; states 10.1.
//
// RED: the module under test, ./fileSearchFilters (spec 15.5: "filter state
// type; presets (D-3); instant resolution (D-4: local calendar days, leap-day
// clamp, one resolution per logical request); size bounds; summary and
// empty-state wording; labels for the seven generated enum values"), does not
// exist yet, so this file fails at import resolution — the saved run log is
// the RED evidence for all three rows. The imported names below are the
// module's planned surface; if the implementation lands with different names,
// only these imports are reconciled (the test author owns that), never the
// expected values.
//
// Oracles (all spec-derived, none read from code):
// - D-4: "Today" = from 00:00 today local; "Last N days" = from 00:00 on the
//   day N-1 days before today; "Last 12 months" = from 00:00 on the same
//   calendar day one year earlier, clamped to the last valid day of that
//   month (29 Feb → 28 Feb); custom range = From day 00:00 (on or after, D-1)
//   to the day after To at 00:00 (strictly before); computed as calendar
//   days, never multiples of 24 hours, so clock-change days are exact; the
//   browser resolves the instants once per logical request and reuses them
//   for that request's retry (the hook-side reuse is T-I-15's row; this unit
//   pins the determinism the reuse relies on and the day boundary it must
//   not cross).
// - D-2/D-3: size presets are inclusive binary-unit bounds (1 KB = 1,024
//   bytes).
// - 15.6: summary/left-out/skip sentences and filter phrases; custom dates
//   in the ambient locale's medium date format (the expected strings are
//   built with Intl's medium rule so the oracle tracks the spec rule rather
//   than one hard-coded locale).
//
// Fixed clocks: every instant below is stated as a UTC ISO string; the
// expected local midnights are epoch milliseconds of the calendar rule. The
// DST rows use the 2027 US changes — spring-forward Sunday 2027-03-14 (02:00
// EST → EDT) and fall-back Sunday 2027-11-07 (02:00 EDT → EST).

import { describe, it, expect, beforeAll, afterAll } from 'vitest'
import {
  typeLabel,
  filterPhrases,
  summaryLine,
  leftOutLine,
  skipLineParts,
  emptyWithFiltersSentence,
  noFilesMatchFiltersSentence,
  resolveDatePreset,
  resolveCustomRange,
  sizePresetBounds,
} from './fileSearchFilters'

// UTC local midnights (epoch ms), the fixed calendar for the preset rows.
const UTC_2027_03_14 = 1_804_982_400_000
const UTC_2027_03_08 = 1_804_464_000_000
const UTC_2027_02_13 = 1_802_476_800_000
const UTC_2027_02_28 = 1_803_772_800_000
const UTC_2027_03_15 = UTC_2027_03_14 + 86_400_000
const UTC_2027_12_05 = 1_827_964_800_000
const UTC_2027_12_06 = 1_828_051_200_000
// America/New_York local midnights on the two 2027 change-over days.
const NY_2027_03_14_MIDNIGHT_EST = 1_805_000_400_000 // 00:00 EST = 05:00Z
const NY_2027_11_07_MIDNIGHT_EDT = 1_825_560_000_000 // 00:00 EDT = 04:00Z

function mediumDate(year: number, month: number, day: number): string {
  return new Intl.DateTimeFormat(undefined, { dateStyle: 'medium' }).format(new Date(year, month - 1, day))
}

describe('fileSearchFilters: date presets to instants (T-U-18, BS-7, BS-8, D-4) — UTC', () => {
  let previousTZ: string | undefined
  beforeAll(() => {
    previousTZ = process.env.TZ
    process.env.TZ = 'UTC'
  })
  afterAll(() => {
    process.env.TZ = previousTZ
  })

  it('environment guard: the process really follows UTC for these rows', () => {
    // If a runtime ignores the TZ switch these rows cannot be judged — the
    // guard must fail and say so, never silently judge the wrong zone.
    expect(new Date('2027-03-14T12:00:00Z').getHours()).toBe(12)
  })

  it('"Today" starts at local midnight of the clock\'s day (D-4)', () => {
    const { from } = resolveDatePreset('today', new Date('2027-03-14T12:00:00Z'))
    expect(from.getTime()).toBe(UTC_2027_03_14)
  })

  it('"Last 7 days" starts at local midnight 6 days before today (D-4)', () => {
    const { from } = resolveDatePreset('last7days', new Date('2027-03-14T12:00:00Z'))
    expect(from.getTime()).toBe(UTC_2027_03_08)
  })

  it('"Last 30 days" starts at local midnight 29 days before today (D-4)', () => {
    const { from } = resolveDatePreset('last30days', new Date('2027-03-14T12:00:00Z'))
    expect(from.getTime()).toBe(UTC_2027_02_13)
  })

  it('"Last 12 months" clamps the anniversary to the month\'s last day when it has none (D-4: 29 Feb → 28 Feb)', () => {
    // The clock sits ON 2028-02-29 (a leap day); one calendar year earlier is
    // 2027-02-29, which does not exist — the bound is 2027-02-28 00:00.
    const { from } = resolveDatePreset('last12months', new Date('2028-02-29T12:00:00Z'))
    expect(from.getTime()).toBe(UTC_2027_02_28)
  })

  it('a custom From=To range is on-or-after From midnight and strictly before the day after To (D-1, D-4)', () => {
    const { from, to } = resolveCustomRange({ from: '2027-12-05', to: '2027-12-05' })
    expect(from.getTime()).toBe(UTC_2027_12_05)
    expect(to.getTime()).toBe(UTC_2027_12_06)
  })

  it('a custom From-only range has no upper bound (10.2)', () => {
    const { from, to } = resolveCustomRange({ from: '2027-12-05' })
    expect(from.getTime()).toBe(UTC_2027_12_05)
    expect(to).toBeUndefined()
  })

  it('a custom To-only range has no lower bound and is strictly before the day after To (D-1)', () => {
    const { from, to } = resolveCustomRange({ to: '2027-12-05' })
    expect(from).toBeUndefined()
    expect(to.getTime()).toBe(UTC_2027_12_06)
  })

  it('a day boundary flips the preset at midnight, not at a 24-hour multiple (basis of the once-per-request reuse)', () => {
    // Two calls with the SAME clock argument resolve to the SAME instant —
    // the determinism a retried request relies on — while one second across
    // midnight lands on the next calendar day. The hook must therefore
    // resolve once per logical request (D-4): a retry across midnight reuses
    // the first resolution, never the shifted one.
    const before = resolveDatePreset('today', new Date('2027-03-14T23:59:59Z'))
    const again = resolveDatePreset('today', new Date('2027-03-14T23:59:59Z'))
    expect(again.from.getTime()).toBe(before.from.getTime())
    expect(before.from.getTime()).toBe(UTC_2027_03_14)
    const after = resolveDatePreset('today', new Date('2027-03-15T00:00:01Z'))
    expect(after.from.getTime()).toBe(UTC_2027_03_15)
  })
})

describe('fileSearchFilters: date presets to instants (T-U-18, BS-7, BS-8, D-4) — America/New_York clock-change days', () => {
  let previousTZ: string | undefined
  beforeAll(() => {
    previousTZ = process.env.TZ
    process.env.TZ = 'America/New_York'
  })
  afterAll(() => {
    process.env.TZ = previousTZ
  })

  it('environment guard: the process really follows America/New_York for these rows', () => {
    // 12:00Z is 08:00 EDT on the 2027 spring-forward day (02:00 EST → EDT
    // already passed). If the runtime ignored the TZ switch this is 12 and
    // the rows below cannot be judged.
    expect(new Date('2027-03-14T12:00:00Z').getHours()).toBe(8)
  })

  it('spring-forward day: "Today" is 00:00 local, which is EST — not now minus 12 hours (D-4: calendar days, never 24-hour multiples)', () => {
    const { from } = resolveDatePreset('today', new Date('2027-03-14T12:00:00Z'))
    expect(from.getTime()).toBe(NY_2027_03_14_MIDNIGHT_EST)
  })

  it('fall-back day: "Today" is 00:00 local, which is EDT — the day is 25 hours long and the bound is still calendar midnight (D-4)', () => {
    const { from } = resolveDatePreset('today', new Date('2027-11-07T12:00:00Z'))
    expect(from.getTime()).toBe(NY_2027_11_07_MIDNIGHT_EDT)
  })
})

describe('fileSearchFilters: size presets (T-U-19, BS-16, D-2, D-3)', () => {
  it('bounds are exact, inclusive and binary-unit (D-3: 1 KB = 1,024 bytes; D-2: both ends inclusive)', () => {
    expect(sizePresetBounds('under100kb')).toEqual({ min: 0, max: 102_399 })
    expect(sizePresetBounds('100kb1mb')).toEqual({ min: 102_400, max: 1_048_575 })
    expect(sizePresetBounds('1mb10mb')).toEqual({ min: 1_048_576, max: 10_485_759 })
    expect(sizePresetBounds('10mb100mb')).toEqual({ min: 10_485_760, max: 104_857_599 })
    expect(sizePresetBounds('100mbup')).toEqual({ min: 104_857_600, max: undefined })
  })
})

describe('fileSearchFilters: wording (T-U-20, BS-5, BS-20, BS-12, BS-46, BS-47, 15.6)', () => {
  it('labels the seven generated file_types values without extensions (15.5/15.6)', () => {
    expect(typeLabel('documents')).toBe('Documents')
    expect(typeLabel('spreadsheets')).toBe('Spreadsheets')
    expect(typeLabel('slides')).toBe('Slides')
    expect(typeLabel('pdfs')).toBe('PDFs')
    expect(typeLabel('images')).toBe('Images')
    expect(typeLabel('code')).toBe('Code')
    expect(typeLabel('other')).toBe('Other')
  })

  it('type names join with ", " (15.6)', () => {
    const phrases = filterPhrases({ types: ['pdfs', 'images'] })
    expect(phrases).toEqual(['PDFs, Images'])
  })

  it('modified preset phrases are the exact 15.6 strings', () => {
    expect(filterPhrases({ modified: { preset: 'today' } })).toEqual(['modified today'])
    expect(filterPhrases({ modified: { preset: 'last7days' } })).toEqual(['modified in the last 7 days'])
    expect(filterPhrases({ modified: { preset: 'last30days' } })).toEqual(['modified in the last 30 days'])
    expect(filterPhrases({ modified: { preset: 'last12months' } })).toEqual(['modified in the last 12 months'])
  })

  it('created preset phrases mirror the modified ones (15.6)', () => {
    expect(filterPhrases({ created: { preset: 'today' } })).toEqual(['created today'])
    expect(filterPhrases({ created: { preset: 'last7days' } })).toEqual(['created in the last 7 days'])
    expect(filterPhrases({ created: { preset: 'last30days' } })).toEqual(['created in the last 30 days'])
    expect(filterPhrases({ created: { preset: 'last12months' } })).toEqual(['created in the last 12 months'])
  })

  it('custom ranges read "from … to …", "from …" and "until …" with the To day AS CHOSEN, in the ambient locale medium date format (15.6)', () => {
    const dec5 = mediumDate(2027, 12, 5)
    expect(filterPhrases({ modified: { from: '2027-12-05', to: '2027-12-05' } })).toEqual([
      `modified from ${dec5} to ${dec5}`,
    ])
    expect(filterPhrases({ modified: { from: '2027-12-05' } })).toEqual([`modified from ${dec5}`])
    expect(filterPhrases({ modified: { to: '2027-12-05' } })).toEqual([`modified until ${dec5}`])
    expect(filterPhrases({ created: { from: '2027-12-05', to: '2027-12-05' } })).toEqual([
      `created from ${dec5} to ${dec5}`,
    ])
  })

  it('size phrases are the exact 15.6 strings (en-dash ranges)', () => {
    expect(filterPhrases({ size: 'under100kb' })).toEqual(['under 100 KB'])
    expect(filterPhrases({ size: '100kb1mb' })).toEqual(['100 KB–1 MB'])
    expect(filterPhrases({ size: '1mb10mb' })).toEqual(['1–10 MB'])
    expect(filterPhrases({ size: '10mb100mb' })).toEqual(['10–100 MB'])
    expect(filterPhrases({ size: '100mbup' })).toEqual(['100 MB and up'])
  })

  it('summary line with words names the words, the folder and every filter phrase (BS-5, 15.6)', () => {
    expect(
      summaryLine({
        words: 'annual report',
        folder: 'Reports',
        phrases: ['PDFs, Images', 'modified in the last 7 days'],
      }),
    ).toBe('Searching “annual report” under “Reports” — PDFs, Images, modified in the last 7 days. Only files are shown.')
  })

  it('summary line without words is the listing sentence (BS-47, 15.6)', () => {
    expect(
      summaryLine({ folder: 'Reports', phrases: ['under 100 KB'] }),
    ).toBe('Listing files under “Reports” — under 100 KB. Only files are shown.')
  })

  it('no filter set → no summary-line phrases; the bar keeps today\'s unchanged line (15.6)', () => {
    expect(filterPhrases({})).toEqual([])
    expect(summaryLine({ words: 'annual report', folder: 'Reports', phrases: [] })).toBe('')
    expect(summaryLine({ folder: 'Reports', phrases: [] })).toBe('')
  })

  it('the left-out sentence is singular for one file and plural otherwise (BS-12, 15.6)', () => {
    expect(leftOutLine(1)).toBe('1 file has no creation date and was left out.')
    expect(leftOutLine(2)).toBe('2 files have no creation date and were left out.')
    expect(leftOutLine(1_024)).toBe('1,024 files have no creation date and were left out.')
  })

  it('skip-line parts name the type filter and the date-or-size filters separately (BS-20, 15.6)', () => {
    expect(skipLineParts({ filteredType: 3, filteredMetadata: 5 })).toEqual([
      '3 outside the type filter',
      '5 outside the date or size filters',
    ])
    expect(skipLineParts({ filteredType: 0, filteredMetadata: 1 })).toEqual([
      '1 outside the date or size filters',
    ])
    expect(skipLineParts({ filteredType: 7, filteredMetadata: 0 })).toEqual([
      '7 outside the type filter',
    ])
  })

  it('empty state with words and filters, and with filters alone, are the exact 10.1 sentences (BS-46, BS-47)', () => {
    expect(emptyWithFiltersSentence('annual report')).toBe('No results for “annual report” with these filters.')
    expect(noFilesMatchFiltersSentence('Reports')).toBe('No files under “Reports” match these filters.')
  })
})
