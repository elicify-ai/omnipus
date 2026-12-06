// xlsx.test.ts — the office-render sheet pictures (Office preview #2054).
//
// Round 3 BLOCKING (Mac reviewers on 707d74838): captionLines put the
// workbook's notices (prepared.notShown) on the FIRST sheet picture only, so
// a person exporting or scrolling past sheet 2+ sees a grid with no warning
// that parts of the workbook are not shown. The contract: EVERY returned
// sheet picture carries the workbook warnings; the per-sheet lines (this
// sheet's charts, the calculation stop on the stopped sheet) stay per-sheet.
//
// RED first (landing-trains): this row goes in BEFORE the fix, and it goes
// green when captionLines stops gating notShown on the first page.

import { describe, it, expect, vi } from 'vitest'
import { renderXlsxPages } from './xlsx'
import { buildXlsxBytes } from '@/components/library/preview/testdata/xlsxTestBytes'
import { MAX_RANGE_CELLS } from '@/components/library/preview/xlsxFormulaFill'

describe('renderXlsxPages — the workbook warnings on every sheet picture (round 3)', () => {
  it('every sheet picture carries the notShown lines, not only the first', async () => {
    // Two sheets; a style-only cellIs rule on the SECOND sheet puts a line
    // in notShown (a dxf with no fill/font cannot be drawn). Both pictures
    // must show that line.
    const bytes = await buildXlsxBytes({
      sheets: [
        { name: 'Alpha', rows: [[1], [2]] },
        {
          name: 'Beta',
          rows: [[7]],
          rules: [{ sqref: 'A1', operator: 'greaterThan', formulae: ['0'], priority: 1 }],
        },
      ],
      dxfs: [{}],
    })
    const target = document.createElement('div')
    document.body.appendChild(target)
    try {
      await renderXlsxPages(bytes.buffer.slice(0) as ArrayBuffer, target)
      const pageEls = Array.from(target.querySelectorAll<HTMLElement>('section[data-office-page]'))
      expect(pageEls.map((p) => p.dataset.sheetName), 'one picture per sheet').toEqual(['Alpha', 'Beta'])
      const line = 'Some greater-than or less-than rules change only bold, italics, borders or similar, which this preview does not draw, so their cells look unchanged.'
      for (const [i, page] of pageEls.entries()) {
        const lines = Array.from(page.querySelectorAll('ul li')).map((li) => li.textContent)
        expect(lines, `sheet picture ${i + 1} (${page.dataset.sheetName}) carries the workbook warning`).toContain(line)
      }
    } finally {
      target.remove()
    }
  })
})

// ---------------------------------------------------------------------------
// sfh3-sec3b (sfh-r3-707d74838.md section 3): one calculation covers the
// whole workbook, so when time runs out on sheet 1 the formulas of sheets 2
// and 3 also show their formula text. captionLines used to write the stop
// line on the stopped sheet only (fixed in c33b71cbb / 48d8cde57). This row
// checks the exact stop sentence on the stopped sheet and the exact
// later-sheet sentence, once, on every later sheet picture.
describe('renderXlsxPages — the calculation stop on later sheet pictures (sfh3-sec3b)', () => {
  it('sfh3-sec3b: a stop on sheet 1 is stated, in exact words, on the pictures of sheets 1, 2 and 3', async () => {
    const prepMod = await import('@/components/library/preview/xlsxPrepare')
    const realPrepare = prepMod.prepareXlsx
    // The TEST controls the budget: 0 ms once, then 1000 ms -> out at the
    // first check on sheet 1.
    const spy = vi.spyOn(prepMod, 'prepareXlsx').mockImplementation((data, opts) => {
      let calls = 0
      const clock = (): number => (calls++ === 0 ? 0 : 1000)
      return realPrepare(data, { ...opts, budgetMs: 50, clock })
    })
    const bytes = await buildXlsxBytes({
      sheets: [
        { name: 'One', rows: [[1], [2]], extraCells: { B1: '<f>A1*2</f>', B2: '<f>A2*2</f>' } },
        { name: 'Two', rows: [[3]], extraCells: { B1: '<f>A1*2</f>' } },
        { name: 'Three', rows: [[4]], extraCells: { B1: '<f>A1*2</f>' } },
      ],
    })
    const target = document.createElement('div')
    document.body.appendChild(target)
    try {
      await renderXlsxPages(bytes.buffer.slice(0) as ArrayBuffer, target)
      const pageEls = Array.from(target.querySelectorAll<HTMLElement>('section[data-office-page]'))
      expect(pageEls.map((p) => p.dataset.sheetName), 'one picture per sheet').toEqual(['One', 'Two', 'Three'])
      const linesOf = (page: HTMLElement) => Array.from(page.querySelectorAll('ul li')).map((li) => li.textContent ?? '')
      // Preconditions: the stop happened on sheet 1, and the later sheets'
      // formulas really fell to formula text.
      expect(pageEls[1].textContent, 'Two!B1 shows its formula text').toContain('=A1*2')
      // Pinned EXACTLY after XD's fix (c33b71cbb). The stop row is 1: the
      // clock is out at the first check, before One!B1 (row 1) calculates.
      expect(linesOf(pageEls[0]), 'the stopped sheet carries the exact stop line').toContain(
        'Calculation stopped early at row 1 to keep the preview quick. Formulas from there on, including those on any later sheets, show their formula text; Excel shows their results.',
      )
      for (const page of pageEls.slice(1)) {
        const lines = linesOf(page)
        expect(lines, `sheet picture "${page.dataset.sheetName}" carries the exact later-sheet stop line; got: ${JSON.stringify(lines)}`).toContain(
          'Calculation stopped early at row 1 of “One” to keep the preview quick, so formulas on this sheet that the file saved no result for show their formula text too; Excel shows their results.',
        )
        expect(
          lines.filter((l) => l.startsWith('Calculation stopped')),
          `sheet picture "${page.dataset.sheetName}" has exactly one stop line (not the stopped-sheet wording too)`,
        ).toHaveLength(1)
      }
    } finally {
      spy.mockRestore()
      target.remove()
    }
  })
})

// ---------------------------------------------------------------------------
// pta3-cap-notice on the pictures: the notice list (notShown) is carried to
// every sheet picture, so a range refused at the 4,000,000-cell cap must be
// named there too.
describe('renderXlsxPages — the 4,000,000-cell range cap is named on the picture (pta3-cap-notice)', () => {
  it('pta3-cap-notice: the sheet picture carries the exact range-cap notice when a range is refused', async () => {
    const bytes = await buildXlsxBytes({
      sheets: [{ name: 'Wide', rows: [[null], [1]] }],
      extraCells: { A1: '<f>SUM(A2:XFD1000)</f>', XFD250: '<v>1</v>' },
    })
    const target = document.createElement('div')
    document.body.appendChild(target)
    try {
      await renderXlsxPages(bytes.buffer.slice(0) as ArrayBuffer, target)
      const page = target.querySelector<HTMLElement>('section[data-office-page]')
      expect(page?.dataset.sheetName).toBe('Wide')
      expect(page?.textContent, 'precondition: A1 shows its formula text').toContain('=SUM(A2:XFD1000)')
      const lines = Array.from(page?.querySelectorAll('ul li') ?? []).map((li) => li.textContent ?? '')
      // Pinned EXACTLY after XD's fix (c33b71cbb).
      const rangeCapLine = `Formulas that read a range of more than ${MAX_RANGE_CELLS.toLocaleString('en-US')} cells are not calculated in this preview, so they show their formula text; Excel shows their results.`
      expect(rangeCapLine, 'the constant-built sentence is the ruled literal').toBe(
        'Formulas that read a range of more than 4,000,000 cells are not calculated in this preview, so they show their formula text; Excel shows their results.',
      )
      expect(lines, `the picture carries the exact range-cap sentence; got: ${JSON.stringify(lines)}`).toContain(rangeCapLine)
    } finally {
      target.remove()
    }
  })
})

// ---------------------------------------------------------------------------
// sfh3-sec3b follow-up (second reader): a LATER sheet with no formulas at all
// still gets the stop caption after a stop on sheet 1 — the wording is
// conditional ("formulas on this sheet that the file saved no result for"),
// so it stays true for a sheet with none. Exactly once on that sheet.
describe('renderXlsxPages — the later-sheet stop line on a sheet with no formulas (sfh3-sec3b)', () => {
  it('a formula-free sheet after the stopped sheet carries the conditional stop line exactly once', async () => {
    const prepMod = await import('@/components/library/preview/xlsxPrepare')
    const realPrepare = prepMod.prepareXlsx
    // The TEST controls the budget: out at the first check on sheet 1.
    const spy = vi.spyOn(prepMod, 'prepareXlsx').mockImplementation((data, opts) => {
      let calls = 0
      const clock = (): number => (calls++ === 0 ? 0 : 1000)
      return realPrepare(data, { ...opts, budgetMs: 50, clock })
    })
    const bytes = await buildXlsxBytes({
      sheets: [
        { name: 'One', rows: [[1], [2]], extraCells: { B1: '<f>A1*2</f>', B2: '<f>A2*2</f>' } },
        { name: 'Plain', rows: [[5, 'text'], [6, 'more']] },
      ],
    })
    const target = document.createElement('div')
    document.body.appendChild(target)
    try {
      await renderXlsxPages(bytes.buffer.slice(0) as ArrayBuffer, target)
      const pageEls = Array.from(target.querySelectorAll<HTMLElement>('section[data-office-page]'))
      expect(pageEls.map((p) => p.dataset.sheetName), 'one picture per sheet').toEqual(['One', 'Plain'])
      // Precondition: the formula-free sheet really has no formula text.
      expect(pageEls[1].textContent ?? '', 'Plain shows no formula text').not.toContain('=')
      const lines = Array.from(pageEls[1].querySelectorAll('ul li')).map((li) => li.textContent ?? '')
      expect(
        lines.filter((l) => l === 'Calculation stopped early at row 1 of “One” to keep the preview quick, so formulas on this sheet that the file saved no result for show their formula text too; Excel shows their results.'),
        `the formula-free later sheet carries the conditional stop line exactly once; got: ${JSON.stringify(lines)}`,
      ).toHaveLength(1)
      expect(lines.filter((l) => l.startsWith('Calculation stopped')), 'and no other stop line').toHaveLength(1)
    } finally {
      spy.mockRestore()
      target.remove()
    }
  })
})
