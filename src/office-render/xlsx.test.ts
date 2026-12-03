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

import { describe, it, expect } from 'vitest'
import { renderXlsxPages } from './xlsx'
import { buildXlsxBytes } from '@/components/library/preview/testdata/xlsxTestBytes'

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
