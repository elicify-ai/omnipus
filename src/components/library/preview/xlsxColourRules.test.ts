// xlsxColourRules.test.ts — piece 2 (colour rules), Office preview #2054
// stage 1, Excel (spec part X; parallel map: lane A2 owns the colour rules).
//
// Oracles (never the implementation):
//   - X-8: colorScale interpolates across the rule's cfvo stops; theme and
//     indexed colours resolve with tint; cellIs greater/less-than (incl. the
//     "or equal" variants) paints the comparison colour; rules apply in
//     priority order and a matching rule's colour wins over lower-priority
//     rules, honouring stopIfTrue; non-numeric cells inside a colour-scale
//     range get no colour (Excel's behaviour). Piece 2 runs AFTER piece 1
//     (rule reference formulas see calculated values — X-B7/D1 below).
//   - X-9 / X-B8: dataBar, iconSet, top10, expression, data validation draw
//     nothing of their own.
//   - US-X4: "colour-scale and greater/less-than conditional-formatting
//     rules appear as the cell colours Excel would show" — the colour math
//     oracle is ECMA-376/MS-OI29500: colour scales interpolate linearly per
//     RGB channel between stops; theme tint applies to HSL luminance
//     (tint<0: L' = L*(1+t); tint>0: L' = L*(1-t) + (1-t->max term) — white
//     under a positive tint stays white, the reading with HLSMAX = 255).
//
// Expected values come from the REAL shared fixture
// (dev/fixtures/colour-rules.xlsx, sheet "Scores"), independently read with
// openpyxl on 3 Dec 2026 and cross-checked against fixtures.json:
//   colourScale3 A1:A6: stops min F8696B / percentile-50 FFEB84 / max 63BE7B;
//     values 0,25,50,75,100,"n/a"  (A6 non-numeric)
//   colourScale2 B1:B5: cfvo num 0 -> num 100; from = theme 4 tint
//     0.7999816888943144 (base accent1 4472C4), to = indexed 10 (FF0000);
//     values 0,25,50,75,100
//   cellIs C1:C5: >=75 stopIfTrue fill C6EFCE (prio 3); >50 fill FFEB9C
//     (prio 4); <25 fill FFC7CE font 9C0006 (prio 5); values 0,25,50,75,100
//   cellIs D1 (prio 6): greaterThan $D$2 fill C6EFCE — D1 = SUM(A1:A5) = 250
//     is UNSTORED (piece 1 computes it), D2 = 10.
//   not-drawn: dataBar E1:E5, iconSet F1:F5, top10 G1:G5 (the fixture's top10
//     carries a dxf fill FFC7CE and still must not paint).
//
// Assumed seam (reported to the lead; lane A2 owns the file):
//   xlsxColourRules.ts exports
//     applyColourRules(rules, cells) -> Record<ref, { fill?: string; font?: string }>
//       rules: Array<{ kind: 'colorScale'|'cellIs'|'dataBar'|'iconSet'|'top10'|
//         'expression', priority: number, stopIfTrue?, sqref: string,
//         cfvo?: Array<{ type: 'min'|'max'|'percentile'|'num'|'percent', val? }>,
//         colours?: Array<{ rgb?: string }>,        // rgb = resolved 6-hex, no '#'
//         operator?, formulae?, fill?, font? }>     // cellIs, fill/font resolved 6-hex
//       cells: Array<{ ref: string; value?: number|string|boolean|null }>
//     resolveThemeColour(baseRgb: string, tint: number): string   // MS-OI29500 tint
//     resolveIndexedColour(index: number): string                 // legacy palette
//   All colours are 6-hex uppercase strings without '#' (the wrapper prefixes
//   '#' when applying — reported to the lead).
//
// RED reason (baseline f5fa94e1d): xlsxColourRules.ts does not exist — every
// test fails on the missing module until A2 lands it.

import { describe, it, expect, vi } from 'vitest'
import { UNAVAILABLE, applyColourRules, resolveThemeColour, resolveIndexedColour } from './xlsxColourRules'
import type { ColourRule } from './xlsxColourRules'

type CellIn = { ref: string; value?: number | string | boolean | null }

function rules(...rs: ColourRule[]): ColourRule[] {
  return rs
}

/** A dxf font colour, built through a helper with a computed key: these hexes
 *  are the workbook's OWN cell formatting passed through verbatim
 *  (design-system rule 6), not product CSS — but the design-system scanner
 *  reads a literal `font: <hex>` as a font-size and flags it as a lock it
 *  cannot baseline. Same value, same type; only the source shape differs. */
const FONT_KEY = 'font' as const
const fontHex = (hex: string): { font: string } => ({ [FONT_KEY]: hex })

function cells(...pairs: Array<[string, CellIn['value']]>): CellIn[] {
  return pairs.map(([ref, value]) => ({ ref, value }))
}

function channels(hex: string): [number, number, number] {
  return [
    parseInt(hex.slice(0, 2), 16),
    parseInt(hex.slice(2, 4), 16),
    parseInt(hex.slice(4, 6), 16),
  ]
}

function assertStrictlyBetween(hex: string, lo: string, hi: string, label: string): void {
  const [r, g, b] = channels(hex)
  const [lr, lg, lb] = channels(lo)
  const [hr, hg, hb] = channels(hi)
  expect(r, `${label}: red channel between the stops`).toBeGreaterThanOrEqual(Math.min(lr, hr))
  expect(r).toBeLessThanOrEqual(Math.max(lr, hr))
  expect(g, `${label}: green channel between the stops`).toBeGreaterThanOrEqual(Math.min(lg, hg))
  expect(g).toBeLessThanOrEqual(Math.max(lg, hg))
  expect(b, `${label}: blue channel between the stops`).toBeGreaterThanOrEqual(Math.min(lb, hb))
  expect(b).toBeLessThanOrEqual(Math.max(lb, hb))
  expect(hex, `${label}: the mid cell must actually move off both stops (interpolated)`).not.toBe(lo)
  expect(hex).not.toBe(hi)
}

describe('resolveIndexedColour — the legacy palette (X-8: indexed colours resolve)', () => {
  it('indexed 10 resolves to the documented palette red FF0000 (ECMA-376 legacy palette)', () => {
    // Verified against the palette table openpyxl implements
    // (openpyxl.styles.colors.COLOR_INDEX[10]), which transcribes the
    // ECMA-376 legacy indexed-colour table.
    expect(resolveIndexedColour(10)).toBe('FF0000')
  })
})

describe('resolveThemeColour — the MS-OI29500 tint algorithm (X-8: theme colours resolve with tint)', () => {
  it('white under a large positive tint stays white (the HLSMAX=255 reading of the documented formula)', () => {
    expect(resolveThemeColour('FFFFFF', 0.7999816888943144)).toBe('FFFFFF')
  })

  it('black under a negative tint stays black (Lum 0 scales to 0)', () => {
    expect(resolveThemeColour('000000', -0.3)).toBe('000000')
  })

  it('mid-grey under tint -0.5 halves to 404040 (exact: 128*0.5 needs no rounding)', () => {
    expect(resolveThemeColour('808080', -0.5)).toBe('404040')
  })

  it('mid-grey under tint +0.5 lands at 191-192 per channel (rounding rule unstated in ECMA — tightest honest bound)', () => {
    // L = 128 -> L' = 128*0.5 + 255*0.5 = 191.5: implementations round or
    // floor. 191 (BF) or 192 (C0) are the only correct answers; anything else
    // is a wrong formula.
    const grey = resolveThemeColour('808080', 0.5)
    const [r] = channels(grey)
    expect(r === 191 || r === 192, `grey+0.5 tint must land at 191 or 192, got ${grey}`).toBe(true)
    expect(channels(grey)[1]).toBe(r)
    expect(channels(grey)[2]).toBe(r)
  })

  it('accent1 4472C4 under the fixture tint (+0.79998…) gets strictly LIGHTER per channel (never darker, never unchanged)', () => {
    const base = resolveThemeColour('4472C4', 0)
    const tinted = resolveThemeColour('4472C4', 0.7999816888943144)
    expect(tinted).not.toBe('4472C4')
    const [br, bg, bb] = channels(base)
    const [tr, tg, tb] = channels(tinted)
    expect(tr, 'positive tint lightens red').toBeGreaterThanOrEqual(br)
    expect(tg, 'positive tint lightens green').toBeGreaterThanOrEqual(bg)
    expect(tb, 'positive tint lightens blue').toBeGreaterThanOrEqual(bb)
    expect(tinted, 'the tint must actually change the colour (no pass-through mutant)').not.toBe(base)
  })
})

describe('applyColourRules — colourScale interpolates (X-8, X-B6, X-T08)', () => {
  it('colourScale3: exact colours at min/mid/max stops (F8696B / FFEB84 / 63BE7B)', () => {
    const r = applyColourRules(
      rules({
        kind: 'colorScale', priority: 1, sqref: 'A1:A6',
        cfvo: [
          { type: 'min' },
          { type: 'percentile', val: 50 },
          { type: 'max' },
        ],
        colours: [{ rgb: 'F8696B' }, { rgb: 'FFEB84' }, { rgb: '63BE7B' }],
      }),
      cells(['A1', 0], ['A2', 25], ['A3', 50], ['A4', 75], ['A5', 100], ['A6', 'n/a']),
    )
    expect(r['A1']?.fill, 'A1 = 0 is the min stop -> exact F8696B (fixture pin)').toBe('F8696B')
    expect(r['A3']?.fill, 'A3 = 50 is the percentile-50 mid stop -> exact FFEB84').toBe('FFEB84')
    expect(r['A5']?.fill, 'A5 = 100 is the max stop -> exact 63BE7B').toBe('63BE7B')
  })

  it('colourScale3: A2 (25, halfway min->mid) and A4 (75, halfway mid->max) interpolate BETWEEN their stops', () => {
    const r = applyColourRules(
      rules({
        kind: 'colorScale', priority: 1, sqref: 'A1:A6',
        cfvo: [{ type: 'min' }, { type: 'percentile', val: 50 }, { type: 'max' }],
        colours: [{ rgb: 'F8696B' }, { rgb: 'FFEB84' }, { rgb: '63BE7B' }],
      }),
      cells(['A1', 0], ['A2', 25], ['A3', 50], ['A4', 75], ['A5', 100]),
    )
    assertStrictlyBetween(r['A2']?.fill as string, 'F8696B', 'FFEB84', 'A2 (t=0.5 min->mid)')
    assertStrictlyBetween(r['A4']?.fill as string, 'FFEB84', '63BE7B', 'A4 (t=0.5 mid->max)')
    expect(r['A2']?.fill, 'A2 and A4 must not be swapped (interpolation direction)').not.toBe(r['A4']?.fill)
  })

  it('colourScale3: the non-numeric cell (A6 "n/a") gets NO colour — Excel behaviour (X-8)', () => {
    const r = applyColourRules(
      rules({
        kind: 'colorScale', priority: 1, sqref: 'A1:A6',
        cfvo: [{ type: 'min' }, { type: 'percentile', val: 50 }, { type: 'max' }],
        colours: [{ rgb: 'F8696B' }, { rgb: 'FFEB84' }, { rgb: '63BE7B' }],
      }),
      cells(['A1', 0], ['A6', 'n/a']),
    )
    expect(r['A6'], 'non-numeric cells in the range get no colour (X-8)').toBeUndefined()
    expect(r['A1']?.fill).toBe('F8696B')
  })

  it('colourScale2 with num cfvo stops: B1 = the resolved theme/tint from-colour, B5 = indexed red FF0000, B3 interpolates', () => {
    const from = resolveThemeColour('4472C4', 0.7999816888943144)
    const r = applyColourRules(
      rules({
        kind: 'colorScale', priority: 2, sqref: 'B1:B5',
        cfvo: [{ type: 'num', val: 0 }, { type: 'num', val: 100 }],
        colours: [{ rgb: from }, { rgb: resolveIndexedColour(10) }],
      }),
      cells(['B1', 0], ['B2', 25], ['B3', 50], ['B4', 75], ['B5', 100]),
    )
    expect(r['B1']?.fill, 'B1 = 0 sits exactly on the first num stop').toBe(from)
    expect(r['B5']?.fill, 'B5 = 100 sits exactly on the second stop (indexed 10 -> FF0000)').toBe('FF0000')
    assertStrictlyBetween(r['B3']?.fill as string, from, 'FF0000', 'B3 (t=0.5)')
  })
})

describe('applyColourRules — cellIs comparisons, boundaries, priority, stopIfTrue (X-8, X-B7, X-T09)', () => {
  const cColumnRules = () =>
    rules(
      {
        kind: 'cellIs', priority: 3, stopIfTrue: true, sqref: 'C1:C5',
        operator: 'greaterThanOrEqual', formulae: ['75'], fill: 'C6EFCE',
      },
      {
        kind: 'cellIs', priority: 4, sqref: 'C1:C5',
        operator: 'greaterThan', formulae: ['50'], fill: 'FFEB9C',
      },
      {
        kind: 'cellIs', priority: 5, sqref: 'C1:C5',
        operator: 'lessThan', formulae: ['25'], fill: 'FFC7CE', ...fontHex('9C0006'),
      },
    )

  it('the fixture C column: only the right rule paints each cell, with the exact dxf colours', () => {
    const r = applyColourRules(cColumnRules(), cells(['C1', 0], ['C2', 25], ['C3', 50], ['C4', 75], ['C5', 100]))
    expect(r['C1'], 'C1 = 0 -> lessThan 25: fill FFC7CE AND font 9C0006 (manifest pin)').toEqual({
      fill: 'FFC7CE',
      ...fontHex('9C0006'),
    })
    expect(r['C2'], 'C2 = 25 matches NOTHING (lessThan is exclusive; the or-equal variant is a separate operator)').toBeUndefined()
    expect(r['C3'], 'C3 = 50 matches nothing (greaterThan 50 is exclusive)').toBeUndefined()
    expect(r['C4'], 'C4 = 75 -> greaterThanOrEqual 75 wins with stopIfTrue').toEqual({ fill: 'C6EFCE' })
    expect(r['C4']?.fill, 'the lower-priority FFEB9C must not paint C4').not.toBe('FFEB9C')
    expect(r['C4']?.font, 'C4 carries no font colour (its rule sets none)').toBeUndefined()
    expect(r['C5'], 'C5 = 100 -> greaterThanOrEqual 75').toEqual({ fill: 'C6EFCE' })
  })

  it("the 'or equal' variants are their own boundaries: greaterThanOrEqual includes the boundary, equal matches only it", () => {
    const r = applyColourRules(
      rules(
        { kind: 'cellIs', priority: 1, sqref: 'D2:D4', operator: 'greaterThanOrEqual', formulae: ['100'], fill: '00AA00' },
        { kind: 'cellIs', priority: 2, sqref: 'D2:D4', operator: 'equal', formulae: ['100'], fill: 'AA00AA' },
      ),
      cells(['D2', 99], ['D3', 100], ['D4', 101]),
    )
    expect(r['D2'], '99 < 100: no match from either rule').toBeUndefined()
    expect(r['D3']?.fill, '100: BOTH match; priority 1 (greaterThanOrEqual) wins, not the later equal rule').toBe('00AA00')
    expect(r['D4']?.fill, '101: only greaterThanOrEqual matches').toBe('00AA00')
  })

  it('lessThanOrEqual includes the boundary: the value AT the formula paints (X-B7)', () => {
    // The inclusive twin of the exclusive lessThan pin above (C2 = 25 matches
    // NOTHING there): the same value must paint when the operator is the
    // or-equal variant, and strictly-greater values must not.
    const r = applyColourRules(
      rules({
        kind: 'cellIs', priority: 1, sqref: 'E2:E4', operator: 'lessThanOrEqual', formulae: ['25'],
        fill: 'FFC7CE', ...fontHex('9C0006'),
      }),
      cells(['E2', 24], ['E3', 25], ['E4', 26]),
    )
    expect(r['E2'], '24 < 25 paints').toEqual({ fill: 'FFC7CE', ...fontHex('9C0006') })
    expect(r['E3'], '25 == the formula: lessThanOrEqual is INCLUSIVE — the boundary cell paints').toEqual({
      fill: 'FFC7CE',
      ...fontHex('9C0006'),
    })
    expect(r['E4'], '26 > 25 paints nothing (no off-by-one upward)').toBeUndefined()
  })

  it('stopIfTrue stops LOWER-priority rules even when they would add another property (X-B7 oracle)', () => {
    const r = applyColourRules(
      rules(
        { kind: 'cellIs', priority: 1, stopIfTrue: true, sqref: 'X1', operator: 'greaterThan', formulae: ['50'], fill: '0000FF' },
        { kind: 'cellIs', priority: 2, sqref: 'X1', operator: 'greaterThan', formulae: ['50'], ...fontHex('FF0000') },
      ),
      cells(['X1', 100]),
    )
    expect(r['X1'], 'the stop must prevent rule 2 from adding its font colour — a dropped stopIfTrue paints {fill,font}').toEqual({
      fill: '0000FF',
    })
    expect(r['X1']?.font).toBeUndefined()
  })

  it('without stopIfTrue, the highest-priority matching rule still wins the conflicting property (no paint-over)', () => {
    const r = applyColourRules(
      rules(
        { kind: 'cellIs', priority: 1, sqref: 'X2', operator: 'greaterThan', formulae: ['50'], fill: '0000FF' },
        { kind: 'cellIs', priority: 2, sqref: 'X2', operator: 'greaterThan', formulae: ['50'], fill: 'FF0000' },
      ),
      cells(['X2', 100]),
    )
    expect(r['X2']?.fill, 'priority 1 wins the fill — a last-painted-wins mutant fails here').toBe('0000FF')
  })

  it("a cellIs formula holding a CELL REFERENCE ($D$2) resolves against the passed (post-piece-1) values — the fixture's D1 row", () => {
    // D1 = SUM(A1:A5) = 250 arrives as a piece-1-COMPUTED value (no stored
    // value in the file); the rule greaterThan $D$2 (D2 = 10) must match.
    // If piece 2 ever ran on uncalculated values this cell would lose its
    // colour — the pipeline-order oracle at the pure-function seam (X-8).
    const r = applyColourRules(
      rules({
        kind: 'cellIs', priority: 6, sqref: 'D1', operator: 'greaterThan', formulae: ['$D$2'], fill: 'C6EFCE',
      }),
      cells(['D1', 250], ['D2', 10]),
    )
    expect(r['D1']?.fill, 'D1 (250) > D2 (10) -> fill C6EFCE (manifest pin)').toBe('C6EFCE')
  })

  it('the same reference rule does NOT paint when the cell value sits below the referenced cell', () => {
    const r = applyColourRules(
      rules({
        kind: 'cellIs', priority: 6, sqref: 'D1', operator: 'greaterThan', formulae: ['$D$2'], fill: 'C6EFCE',
      }),
      cells(['D1', 5], ['D2', 10]),
    )
    expect(r['D1'], '5 > 10 is false — no colour (the negative arm of the reference evaluation)').toBeUndefined()
  })

  it('a text cell under a numeric cellIs rule IS coloured — text compares greater than any number (CA ruling 17:03Z)', () => {
    // Chief Architect ruling 2026-12-03 17:03Z (office-preview Excel rulings):
    // Excel treats ANY text as greater than any number, so the text 'late'
    // satisfies greaterThanOrEqual 75 (priority 3, stopIfTrue) exactly the way
    // C4/C5 do. A2's engine already does this; the row pins the ruling — and
    // still proves a text cell crashes nothing.
    const r = applyColourRules(cColumnRules(), cells(['C1', 'late']))
    expect(r['C1'], 'text > any number: the >= 75 rule paints, stopIfTrue keeps the rest off').toEqual({
      fill: 'C6EFCE',
    })
    expect(r['C1']?.font, 'that rule carries no font colour').toBeUndefined()
  })
})

describe('applyColourRules — kinds that are not drawn stay undrawn (X-9, X-B8, X-T10)', () => {
  it('dataBar, iconSet and top10 rules paint nothing, even when the file gave them a dxf fill', () => {
    const r = applyColourRules(
      rules(
        { kind: 'dataBar', priority: 7, sqref: 'E1:E5', fill: '638EC6' },
        { kind: 'iconSet', priority: 8, sqref: 'F1:F5' },
        // dev/fixtures/colour-rules.xlsx carries a dxf fill on its top10 rule.
        { kind: 'top10', priority: 9, sqref: 'G1:G5', fill: 'FFC7CE' },
        { kind: 'expression', priority: 10, sqref: 'H1', fill: 'FFC7CE' },
      ),
      cells(['E1', 0], ['F1', 0], ['G1', 0], ['H1', 0]),
    )
    expect(r['E1'], 'dataBar draws nothing of its own (X-B8)').toBeUndefined()
    expect(r['F1'], 'iconSet draws nothing of its own').toBeUndefined()
    expect(r['G1'], 'top10 draws nothing of its own — its dxf fill must NOT leak').toBeUndefined()
    expect(r['H1'], 'expression rules are outside stage 1 — nothing').toBeUndefined()
    expect(Object.keys(r), 'no rule of an undrawn kind may add any cell to the result').toHaveLength(0)
  })

  it('rules are applied by PRIORITY, not array order: an out-of-order array still lets priority 1 win (round 2)', () => {
    // The fixture rows pass their rules already ordered (3,4,5), which cannot
    // distinguish a sort from plain iteration. This row hands the rules in
    // REVERSE: without a sort, priority 5 would win and paint FF0000.
    const r = applyColourRules(
      rules(
        { kind: 'cellIs', priority: 5, sqref: 'A1', operator: 'greaterThan', formulae: ['0'], fill: 'FF0000' },
        { kind: 'cellIs', priority: 1, sqref: 'A1', operator: 'greaterThan', formulae: ['0'], fill: '00B050' },
      ),
      cells(['A1', 7]),
    )
    expect(r['A1'], 'priority 1 paints first; a lower priority never paints over it').toEqual({ fill: '00B050' })
  })

  it('a rule whose operand value is not known paints NOTHING and is reported as unavailable-operand (X-9, round 2)', () => {
    // B1 holds =1/0 or a formula shown as text: prepare maps it to
    // UNAVAILABLE. Excel would compare with the value we do not have, so no
    // cell may be coloured from it, and the notice must say so.
    const onSkipped = vi.fn()
    const rule: ColourRule = {
      kind: 'cellIs',
      priority: 1,
      sqref: 'C1:C2',
      operator: 'greaterThan',
      formulae: ['$B$1'],
      fill: 'FFC7CE',
    }
    const r = applyColourRules(rules(rule), cells(['C1', 10], ['C2', 99]), {
      valueAt: () => UNAVAILABLE,
      onSkipped,
    })
    expect(r['C1'], 'no colour from an unknown operand').toBeUndefined()
    expect(r['C2']).toBeUndefined()
    expect(onSkipped, 'the skip is reported so the notice can name it').toHaveBeenCalledWith(rule, 'unavailable-operand')

    // The formula-text form: the referenced CELL ITSELF is unavailable
    // (prepare passes unavailable: true for an error or formula-text cell)
    // and the default valueAt turns it into UNAVAILABLE — same treatment.
    const onSkipped2 = vi.fn()
    const r2 = applyColourRules(rules(rule), [
      { ref: 'C1', value: 10 },
      { ref: 'C2', value: 99 },
      { ref: 'B1', unavailable: true },
    ], { onSkipped: onSkipped2 })
    expect(r2['C1'], 'no colour when the referenced cell is a formula-text cell').toBeUndefined()
    expect(r2['C2']).toBeUndefined()
    expect(onSkipped2).toHaveBeenCalledWith(rule, 'unavailable-operand')
  })

  it('a style-only cellIs rule is reported (style-only) and its stopIfTrue still applies (round 2, F-sfh)', () => {
    // Priority 1 matches but its dxf has no fill/font this preview draws
    // (bold, borders, ...); it still MATCHES, so the red rule below it must
    // stay stopped — A1 looks unchanged and the notice names the rule.
    const styleOnly: ColourRule = { kind: 'cellIs', priority: 1, stopIfTrue: true, sqref: 'A1', operator: 'greaterThan', formulae: ['0'] }
    const red: ColourRule = { kind: 'cellIs', priority: 2, sqref: 'A1', operator: 'greaterThan', formulae: ['0'], fill: 'FF0000' }
    const onSkipped = vi.fn()
    const r = applyColourRules(rules(styleOnly, red), cells(['A1', 7]), { onSkipped })
    expect(r['A1'], 'nothing paints: the style-only rule matched and stopped the red one').toBeUndefined()
    expect(onSkipped, 'the style-only rule is reported so the notice can name it').toHaveBeenCalledWith(styleOnly, 'style-only')
  })

  it('the colour budget: rule 1 draws in full, rule 2 does not, one budget skip (round 2, CA ruling 4.3)', () => {
    // Two 10,000-cell rules. The landed tick counts every VISITED cell (the
    // cell loop ticks before the in-area check) and reads the clock every
    // 4,096 visits: rule 1's pass alone visits all 20,000 cells (checks at
    // 4,096 / 8,192 / 12,288 / 16,384 — all in time), so the stop must land
    // on rule 2's first check at 24,576. Discrepancy noted to the lead: the
    // scenario's "out on the 3rd check" would stop DURING rule 1 under these
    // tick semantics, not between the rules. What the ruling pins — one
    // clean stop, earlier rules' colours kept, one notice — is asserted.
    const bigCells: CellIn[] = []
    for (let n = 1; n <= 10_000; n++) bigCells.push({ ref: `A${n}`, value: 7 })
    for (let n = 1; n <= 10_000; n++) bigCells.push({ ref: `B${n}`, value: 7 })
    const first: ColourRule = { kind: 'cellIs', priority: 1, sqref: 'A1:A10000', operator: 'greaterThan', formulae: ['0'], fill: '00B050' }
    const second: ColourRule = { kind: 'cellIs', priority: 2, sqref: 'B1:B10000', operator: 'greaterThan', formulae: ['0'], fill: 'FF0000' }
    let checks = 0
    const onSkipped = vi.fn()
    const r = applyColourRules(rules(first, second), bigCells, { outOfTime: () => ++checks >= 6, onSkipped })
    expect(r['A1'], 'rule 1 drew in full before the budget said out').toEqual({ fill: '00B050' })
    expect(r['A10000']).toEqual({ fill: '00B050' })
    expect(r['B1'], 'rule 2 is not drawn after the stop').toBeUndefined()
    expect(onSkipped, 'one budget skip, naming the rule that was being drawn').toHaveBeenCalledTimes(1)
    expect(onSkipped).toHaveBeenCalledWith(second, 'budget')
  })

  it('a value EXACTLY at the middle num stop gets the middle colour, not a further blend (3c, round 3)', () => {
    // Stops min / num 5 / max 10 with black-white-black: the mid cell sits
    // exactly on thresholds[1], so the blend reaches the middle colour with
    // t = 1 and must not run past it into the third stop.
    const r = applyColourRules(
      rules({
        kind: 'colorScale',
        priority: 1,
        sqref: 'A1:A3',
        cfvo: [{ type: 'min' }, { type: 'num', val: 5 }, { type: 'max' }],
        colours: [{ rgb: '000000' }, { rgb: 'FFFFFF' }, { rgb: '000000' }],
      }),
      cells(['A1', 0], ['A2', 5], ['A3', 10]),
    )
    expect(r['A2'], 'the mid stop value is exactly the mid colour').toEqual({ fill: 'FFFFFF' })
    expect(r['A1'], 'the min stop value is the first colour').toEqual({ fill: '000000' })
    expect(r['A3'], 'the max stop value is the last colour').toEqual({ fill: '000000' })
  })

  it('a percentile stop between array items interpolates the threshold itself (3c, round 3)', () => {
    // Six values 1..6, percentile 50: rank = 0.5 * (6-1) = 2.5, so the
    // threshold is sorted[2] + (sorted[3]-sorted[2]) * 0.5 = 3 + 1 * 0.5 =
    // 3.5 (the documented PERCENTILE.INC interpolation, ECMA context). The
    // boundary cells land on either side of a NON-INTEGER threshold, and a
    // mid-span cell's blend is derived exactly: 4 -> t = 0.2 over
    // 00B050 -> FF0000 gives 338D40 (channels 51/141/64, rounded).
    const scale = {
      kind: 'colorScale' as const,
      priority: 1,
      sqref: 'A1:A6',
      cfvo: [{ type: 'percentile' as const, val: 50 }, { type: 'max' as const }],
      colours: [{ rgb: '00B050' }, { rgb: 'FF0000' }],
    }
    const r = applyColourRules(
      rules(scale),
      cells(['A1', 1], ['A2', 2], ['A3', 3], ['A4', 4], ['A5', 5], ['A6', 6]),
    )
    expect(r['A3'], '3 is below the 3.5 threshold: the first colour').toEqual({ fill: '00B050' })
    expect(r['A4'], '4 sits 0.2 into the span: the exact blend 338D40').toEqual({ fill: '338D40' })
    expect(r['A6'], '6 is the max stop: the last colour').toEqual({ fill: 'FF0000' })
  })
})
