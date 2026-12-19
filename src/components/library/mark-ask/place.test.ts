// place.test.ts — mark-and-ask place-line vocabulary (epic #2054,
// part-stage4.md M-3 / M-9 / M-B1, test-plan rows M-T03/T04/T05's place half)
// + the marked-content text join and its 8,000-character cut (second pass).
//
// Oracle for the place lines: part-stage4.md M-9 pins the place-line
// vocabulary verbatim:
//   `Sheet "Sales", cells B2:F11` · `Slide 4, shape id 12` · `Selected text: "…"`
// and M-B1 pins the Excel string exactly. The place is what the viewer itself
// reported (M-3: sheet name + range; slide number + shape id; the selection
// text), so these functions carry the viewer's values verbatim — no
// normalisation, reformatting or case coercion is specced. (Canonical-case
// ranges are used below so the rows stay true under a case-normalising
// implementation too; case policy is deliberately unpinned — see the report.)
//
// Oracle for the content half (NEW second pass — Chief Architect ruling
// 3 Dec 10:59Z on founder Q136, relayed in office-spec/dev/tc-logs/
// msg-content.txt): the marked content itself travels as text — Excel: the
// marked cells' displayed values, one line per row, cells separated by " | ";
// content is CUT at 8,000 characters with a visible note. RECONCILIATION: the
// pack's second-pass plan assumed these in ./markedContent.ts and a
// MARKED_CONTENT_CHAR_LIMIT in limits.ts; the landed implementation puts them
// here (formatExcelContent / capMarkedContent / MARK_CONTENT_MAX) — same
// oracles, real seam. The pack's assumed markedContent.test.ts is withdrawn.
//
// Module (landed): ./place.ts.

import { describe, it, expect } from 'vitest'
import {
  MARK_CONTENT_MAX,
  capMarkedContent,
  formatExcelContent,
  formatExcelPlace,
  formatPptxPlace,
  formatWordPlace,
} from './place'

describe('place lines — M-9 vocabulary, exact strings', () => {
  it('M-B1: an Excel mark on Sheet "Sales" B2:F11 reads exactly as specced', () => {
    expect(formatExcelPlace('Sales', 'B2:F11')).toBe('Sheet "Sales", cells B2:F11')
  })

  it('Excel: a sheet name with a space and a multi-letter-column range are carried verbatim', () => {
    expect(formatExcelPlace('Q1 Budget', 'AA10:AB11')).toBe('Sheet "Q1 Budget", cells AA10:AB11')
  })

  it('PowerPoint: slide number and shape id render in the specced template', () => {
    expect(formatPptxPlace(4, 12)).toBe('Slide 4, shape id 12')
  })

  it('PowerPoint: multi-digit slide and shape ids stay unformatted (no separators)', () => {
    expect(formatPptxPlace(12, 345)).toBe('Slide 12, shape id 345')
  })

  it('Word: the selection is the place, quoted (M-9)', () => {
    expect(formatWordPlace('Fix the third paragraph')).toBe('Selected text: "Fix the third paragraph"')
  })
})

describe('formatExcelContent — the ruling\'s grid→text join (Excel values, one line per row)', () => {
  it('one line per row, cells separated by " | " (the ruling\'s exact separator)', () => {
    expect(formatExcelContent([['Q1', 'Q2', 'Q3'], ['12', '47', '83']])).toBe('Q1 | Q2 | Q3\n12 | 47 | 83')
  })

  it('a single-cell row is a bare line — no dangling separator', () => {
    expect(formatExcelContent([['North']])).toBe('North')
  })

  it('the row count is preserved — one output line per input row (invariant)', () => {
    const grid = Array.from({ length: 7 }, (_, r) => [`r${r}c1`, `r${r}c2`])
    expect(formatExcelContent(grid).split('\n')).toHaveLength(7)
  })

  it('the 8,000-character cut applies through the join — an oversized grid comes back cut with the visible note', () => {
    const joined = formatExcelContent([['x'.repeat(9000)]])
    expect(joined).toContain('x'.repeat(8000))
    expect(joined).not.toContain('x'.repeat(8001))
    expect(joined).toMatch(/cut/i)
  })
})

describe('capMarkedContent — the ruling\'s 8,000-character cut with a visible note', () => {
  it('the exported cap is exactly 8,000 — the number the ruling pins', () => {
    expect(MARK_CONTENT_MAX).toBe(8000)
  })

  it('content at exactly the cap is returned unchanged — "cut at 8,000" keeps the 8,000th character', () => {
    const exact = 'y'.repeat(8000)
    expect(capMarkedContent(exact)).toBe(exact)
  })

  it('content beyond the cap is cut: the 8,000-character prefix survives, the rest does not', () => {
    const cut = capMarkedContent('x'.repeat(9000))
    expect(cut).toContain('x'.repeat(8000))
    expect(cut).not.toContain('x'.repeat(8001))
  })

  it('the cut is visible — the result says the content was cut (the ruling\'s "visible note")', () => {
    expect(capMarkedContent('x'.repeat(9000))).toMatch(/cut/i)
  })

  it('content within the cap carries no cut note', () => {
    const text = 'Q1 | Q2 | Q3\n12 | 47 | 83'
    expect(capMarkedContent(text)).toBe(text)
  })
})
