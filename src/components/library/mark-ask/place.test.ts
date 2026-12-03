// place.test.ts — mark-and-ask place-line vocabulary (epic #2054,
// part-stage4.md M-3 / M-9 / M-B1, test-plan rows M-T03/T04/T05's place half).
//
// Oracle: part-stage4.md M-9 pins the place-line vocabulary verbatim:
//   `Sheet "Sales", cells B2:F11` · `Slide 4, shape id 12` · `Selected text: "…"`
// and M-B1 pins the Excel string exactly. The place is what the viewer itself
// reported (M-3: sheet name + range; slide number + shape id; the selection
// text), so these functions carry the viewer's values verbatim — no
// normalisation, reformatting or case coercion is specced. (Canonical-case
// ranges are used below so the rows stay true under a case-normalising
// implementation too; case policy is deliberately unpinned — see the report.)
//
// Assumed module: ./place.ts (RED — does not exist yet; assumption listed in
// the lane C report).

import { describe, it, expect } from 'vitest'
import { formatExcelPlace, formatPptxPlace, formatWordPlace } from './place'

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
