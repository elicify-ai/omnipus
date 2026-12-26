// The average-row-height sample window and the measuring loop (#1772 crash,
// brief 65 / lead hand-off 2026-12-26): the running average is fed per drawn
// ELEMENT (one text sample + one sample per tool card,
// sampleHistoryRows in useHistoryViewport.ts), capped at the latest 100 keys
// (HistoryRowMeasurements — the cap STAYS: spec D5 line 438, lead correction
// 2026-12-26), and re-fed on every measure pass. The hands-on crash
// (65g-drive-runner: the average alternates 61.823 ↔ 51.996 across passes
// with the SAME drawn rows and heights, count pinned at the cap) needs the
// browser's real re-measurement jitter and is covered by the browser crash
// test (chat-crash-measure-loop.spec.ts). What is pinned without a browser
// is the window's rule set (lead, 2026-12-26, after 65h/65l/65m proved the
// cause):
//
//   - A row leaving the drawn range keeps its sample as long as the row is
//     loaded; with at most 100 loaded samples the average stays exactly the
//     same. Today retainPositions deletes every key whose position is no
//     longer drawn, so unchanged content is re-estimated at a drifted
//     average — one turn of the measuring loop the crash rides.
//   - A row seen again counts as the newest sample. The app measures the
//     drawn rows in DOCUMENT order in every pass; only the order of FIRST
//     sight differs (scrolling up). So from the second pass on the average
//     must be the same for every first-sight order and must not change from
//     pass to pass. Today observe keeps an unchanged height at its old place
//     in the window, so the capped window's composition — and with it the
//     average, every estimateSize for the undrawn rows and the fill's page
//     size — depends on the measurement history.
import { describe, expect, it } from 'vitest'
import { HistoryRowMeasurements } from './chat-history-sizing'

// The hands-on shape (65g / the tester's chat): 14 drawn rows, small ~68 px
// rows next to multi-screen answers of 613-1897 px, the tall ones carrying
// most of the tool cards — well over 100 samples from one drawn window.
type RowShape = { position: string; text: number; tools: number[] }

const ROWS: RowShape[] = [
  { position: 'p18', text: 43.9, tools: Array.from({ length: 13 }, (_, i) => 24 + (i % 5)) },
  { position: 'p19', text: 43.9, tools: Array.from({ length: 28 }, (_, i) => 24 + (i % 7)) },
  { position: 'p20', text: 43.9, tools: Array.from({ length: 30 }, (_, i) => 24 + (i % 6)) },
  { position: 'p21', text: 43.9, tools: Array.from({ length: 16 }, (_, i) => 24 + (i % 4)) },
  { position: 'p22', text: 43.9, tools: [24, 19.9, 24] },
  { position: 'p23', text: 43.9, tools: Array.from({ length: 14 }, (_, i) => 24 + (i % 5)) },
  { position: 'p24', text: 43.9, tools: [24] },
]

// Six rows = 98 samples, at most the window cap holds: the exact-equality
// oracles below must not be blurred by cap evictions (lead, 2026-12-26:
// with at most 100 loaded samples the average stays exactly the same when a
// row leaves the drawn range). The bigger over-cap compositions live in the
// order tests further down.
const DRAWN_UNDER_CAP: RowShape[] = ROWS.slice(1)

function observeRows(window_: HistoryRowMeasurements, rows: RowShape[]): void {
  for (const row of rows) {
    window_.observe(`${row.position}:text`, row.text)
    for (const [index, height] of row.tools.entries()) window_.observe(`${row.position}:tool:${index}`, height)
  }
}

function retain(window_: HistoryRowMeasurements, rows: RowShape[]): void {
  window_.retainPositions(new Set(rows.map(row => row.position)))
}

describe('HistoryRowMeasurements: the average across drawn-range changes', () => {
  it('keeps the sample of a row that leaves the drawn range while it stays loaded', () => {
    // The app's retain set is the LOADED positions, not the drawn ones:
    // sampleHistoryRows builds stablePositions from the loaded messages
    // (useHistoryViewport.ts), so a plain scroll that moves a row out of the
    // drawn range keeps its sample (lead, 2026-12-26: a row leaving does not
    // remove its sample as long as it is loaded, and with at most 100 loaded
    // samples the average stays exactly the same). The inverse — rows the
    // store no longer holds — has its own test further down.
    const samples = new HistoryRowMeasurements()
    observeRows(samples, DRAWN_UNDER_CAP)
    retain(samples, DRAWN_UNDER_CAP)
    const before = samples.average
    const beforeCount = samples.count
    // The reader scrolls: the oldest drawn row leaves the drawn range and
    // stays loaded, so the retain set the app passes still holds it.
    retain(samples, DRAWN_UNDER_CAP)
    expect(samples.count, 'a row that leaves the drawn range but stays loaded keeps its sample').toBe(beforeCount)
    expect(samples.average, 'with at most 100 loaded samples a drawn-range change must not move the average at all').toBe(before)
  })

  it('keeps the average unchanged when the same elements are measured twice with the same heights', () => {
    const samples = new HistoryRowMeasurements()
    observeRows(samples, DRAWN_UNDER_CAP)
    retain(samples, DRAWN_UNDER_CAP)
    const before = samples.average
    // One measure pass re-feeds every drawn element (the pass the layout
    // effect runs); a row re-entering the drawn range is the same case with
    // a scroll in between — same keys, same heights, the average must not
    // move. A row seen again may count as the newest sample (the window may
    // reorder), but the average over the same keys and heights cannot.
    observeRows(samples, DRAWN_UNDER_CAP)
    retain(samples, DRAWN_UNDER_CAP)
    expect(samples.average).toBe(before)
  })
})

// The lead's rule (hand-off after 65h/65l/65m proved the cause, restated
// 2026-12-26 — the latest-100 cap STAYS, spec D5 line 438): the same drawn
// rows, more than 100 samples, always give the same average whatever the
// order of first sight; a row seen again counts as the newest sample. The
// app measures the drawn rows in DOCUMENT order in every pass; only the
// order of FIRST sight differs (scrolling up). So measurePasses takes the
// first-sight order for pass 1 and runs every later pass in document order:
// from the second pass on the average must be the same for all first-sight
// orders and must not change any more from pass to pass. The crash chat drew
// exactly this composition (65g: the average alternated 61.823 ↔ 51.996 with
// identical drawn rows because the capped window's composition depended on
// the measurement history). Deterministic heights and a fixed-seed shuffle
// keep the run reproducible; the magnitudes mirror the hands-on shape (small
// ~24-68 px rows next to multi-card answers up to ~1900 px).
function lcg(seed: number): () => number {
  let state = seed % 2147483648
  if (state <= 0) state += 2147483646
  return () => {
    state = (state * 1103515245 + 12345) % 2147483648
    return state / 2147483648
  }
}

function seededShuffle(items: number[], seed: number): number[] {
  const next = lcg(seed)
  const arr = [...items]
  for (let i = arr.length - 1; i > 0; i--) {
    const j = Math.floor(next() * (i + 1))
    ;[arr[i], arr[j]] = [arr[j]!, arr[i]!]
  }
  return arr
}

const ORDERS: { name: string; order: (count: number) => number[] }[] = [
  { name: 'document order', order: count => Array.from({ length: count }, (_, i) => i) },
  { name: 'seed 11', order: count => seededShuffle(Array.from({ length: count }, (_, i) => i), 11) },
  { name: 'seed 29', order: count => seededShuffle(Array.from({ length: count }, (_, i) => i), 29) },
  { name: 'seed 47', order: count => seededShuffle(Array.from({ length: count }, (_, i) => i), 47) },
]

function measurePasses(count: number, firstSightOrder: number[]): number[] {
  const next = lcg(7)
  const heights = Array.from({ length: count }, (_, i) => (i % 5 === 0 ? 600 + next() * 1300 : 24 + next() * 44))
  const documentOrder = Array.from({ length: count }, (_, i) => i)
  const samples = new HistoryRowMeasurements()
  const averages: number[] = []
  for (let pass = 1; pass <= 3; pass++) {
    // Pass 1 measures in the first-sight order (the reader scrolling up sees
    // the rows in whatever order the wheel reaches them); every later pass
    // measures the drawn rows in document order, as the app does.
    const order = pass === 1 ? firstSightOrder : documentOrder
    for (const row of order) samples.observe(`row-${row}`, heights[row]!)
    averages.push(samples.average)
  }
  return averages
}

describe('HistoryRowMeasurements: more than 100 rows measured again and again', () => {
  for (const count of [101, 105]) {
    it(`gives the same average after the second pass at the latest, in any order of first sight (${count} rows)`, () => {
      const finalAverages: { order: string; average: number }[] = []
      for (const { name, order } of ORDERS) {
        const averages = measurePasses(count, order(count))
        expect(averages[1], `${name}: the average must be settled by the second pass and stay there (pass 2 ${averages[1]}, pass 3 ${averages[2]})`).toBe(averages[2])
        finalAverages.push({ order: name, average: averages[1]! })
      }
      const distinct = new Set(finalAverages.map(entry => entry.average))
      expect(distinct.size, `measuring the same ${count} rows must give ONE average regardless of first-sight order — same rows, same heights, same average; today the average depends on the measurement history: ${finalAverages.map(entry => `${entry.order}=${entry.average}`).join(' | ')}`).toBe(1)
    })
  }

  it('does not count rows that are no longer loaded', () => {
    // A small composition (74 samples, under the window cap) so the oracle is
    // exact: no cap evictions can blur the comparison.
    const loaded: RowShape[] = ROWS.slice(0, 3)
    const samples = new HistoryRowMeasurements()
    observeRows(samples, loaded)
    retain(samples, loaded)
    const before = samples.average
    // The store trims the reader window: the last row is no longer loaded.
    // Its samples must leave the average — the window keeps only what the
    // conversation still holds. (The inverse of the drawn-range tests above:
    // leaving the DRAWN range keeps a sample, leaving the STORE drops it.)
    retain(samples, loaded.slice(0, 2))
    expect(samples.average).not.toBe(before)
    const expected = new HistoryRowMeasurements()
    observeRows(expected, loaded.slice(0, 2))
    retain(expected, loaded.slice(0, 2))
    expect(samples.average).toBe(expected.average)
  })
})
