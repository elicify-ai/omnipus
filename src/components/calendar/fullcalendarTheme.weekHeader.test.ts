/**
 * #2068 (visual audit F79): Calendar Week view header.
 *
 *  1. At 1280 "MON 11/30" broke onto two lines while the six other day headers
 *     stayed on one: each header wrapped on its own, depending only on how long
 *     its own label happened to be. The fix makes every header pick its layout
 *     from its COLUMN width (a CSS container query on the header cell's inner
 *     box). All Week columns are equally wide, so all seven always pick the
 *     same layout: one line when the column is wide enough for the widest
 *     label, otherwise weekday-over-date for every column.
 *  2. "all-day" was set larger than the hour labels: FullCalendar's axis
 *     cushion inherited the calendar's base size while the hour labels used
 *     the caption token. Both now come from one rule.
 *
 * jsdom applies no stylesheet layout, so these tests read the theme file's
 * rules (parsed by PostCSS, not by regex). The one-line threshold is checked
 * against the widest label's width computed from the shipped Inter font
 * itself. The pixel result — seven one-line headers at 1280, seven two-line
 * headers in a narrow panel — is a hands-on UAT row.
 */

import { describe, it, expect } from 'vitest'
import { readFileSync } from 'fs'
import { resolve } from 'path'
import { inflateSync } from 'zlib'
import postcss, { type Rule, type AtRule, type Root } from 'postcss'

const cssPath = resolve(process.cwd(), 'src/styles/fullcalendar-theme.css')
const root: Root = postcss.parse(readFileSync(cssPath, 'utf-8'))

const AXIS = '.fc .fc-timegrid-axis-cushion'
const SLOT_LABEL = '.fc .fc-timegrid-slot-label-cushion'
const HEADER_CUSHION = '.fc .fc-col-header-cell-cushion'
const HEADER_INNER = '.fc .fc-col-header-cell .fc-scrollgrid-sync-inner'

/** The parent at-rule of a rule, or null when the rule is top level. */
function parentAtRule(rule: Rule): AtRule | null {
  return rule.parent && rule.parent.type === 'atrule' ? (rule.parent as AtRule) : null
}

/** Last top-level (no media/container) value of `prop` for a selector. */
function topLevelDecl(selector: string, prop: string): string | undefined {
  let value: string | undefined
  root.walkRules((rule) => {
    if (parentAtRule(rule)) return
    if (!rule.selectors.includes(selector)) return
    rule.walkDecls(prop, (decl) => {
      value = decl.value
    })
  })
  return value
}

describe('fullcalendar-theme.css — "all-day" matches the hour labels (#2068 / F79)', () => {
  it('gives the all-day axis label the same type size as the hour labels', () => {
    const slotSize = topLevelDecl(SLOT_LABEL, 'font-size')
    const axisSize = topLevelDecl(AXIS, 'font-size')
    expect(slotSize).toBe('var(--type-caption-size)')
    expect(axisSize).toBe(slotSize)
  })

  it('gives the all-day axis label the same colour and weight as the hour labels', () => {
    expect(topLevelDecl(AXIS, 'color')).toBe(topLevelDecl(SLOT_LABEL, 'color'))
    expect(topLevelDecl(AXIS, 'font-weight')).toBe(topLevelDecl(SLOT_LABEL, 'font-weight'))
  })
})

describe('fullcalendar-theme.css — day headers lay out the same way (#2068 / F79)', () => {
  it('makes each header cell\'s inner box a named inline-size container', () => {
    expect(topLevelDecl(HEADER_INNER, 'container-type')).toBe('inline-size')
    expect(topLevelDecl(HEADER_INNER, 'container-name')).toBe('fc-day-header')
  })

  it('stacks weekday over date by default (narrow columns), for every header alike', () => {
    // min-content breaks at every space, so ALL labels wrap the same way
    // ("MON" / "11/30") instead of only the longest one.
    expect(topLevelDecl(HEADER_CUSHION, 'width')).toBe('min-content')
  })

  it('lets the label size alone set the query\'s em: the cushion sets no font-size of its own', () => {
    // The container query's `em` is the CONTAINER's font size. The label
    // inherits it; a font-size on the cushion would make the threshold measure
    // a different size than the text it is meant to fit.
    expect(topLevelDecl(HEADER_INNER, 'font-size')).toBe('var(--type-utility-xs-size)')
    expect(topLevelDecl(HEADER_CUSHION, 'font-size')).toBeUndefined()
  })

  it('switches to one unbroken line only once the widest possible Week label fits, and still at a 1280 window', () => {
    const query = oneLineQuery()
    const match = /^fc-day-header \(min-width: ([0-9.]+)em\)$/.exec(query.params)
    expect(match, `unexpected container query: ${query.params}`).not.toBeNull()
    const thresholdEm = Number(match![1])

    const oneLine = declsIn(query, HEADER_CUSHION)
    expect(oneLine['white-space']).toBe('nowrap')
    expect(oneLine.width).toBe('auto')

    // What one line needs, from the font itself (independent of the CSS
    // under test): the widest label FullCalendar can print in Week view
    // (en-US "Mon 11/30", uppercased by the theme), in Inter 600 advance
    // widths, plus the one-line form's own letter-spacing and side padding.
    const letterSpacingEm = lengthToEm(resolveToken(oneLine['letter-spacing'] ?? '0em'))
    const paddingEm = lengthToEm(resolveToken(oneLine['padding-inline'] ?? oneLine.padding ?? '0px'))
    let widest = { label: '', em: 0 }
    for (const label of allWeekLabels()) {
      const em = labelAdvanceEm(label) + letterSpacingEm * label.length + 2 * paddingEm
      if (em > widest.em) widest = { label, em }
    }
    // Lower bound: single line must not switch on before every label fits.
    expect(
      thresholdEm,
      `one line switches on at ${thresholdEm}em but "${widest.label}" needs ${widest.em.toFixed(3)}em`,
    ).toBeGreaterThanOrEqual(widest.em)
    // Upper bound: the goal is one line in the docked panel at a 1280 window
    // (572px panel, audit screenshot F79), whose day columns are 68px wide
    // inside — measured in Chromium with the real FullCalendar.
    expect(thresholdEm, 'one line would no longer be reached in the 1280 docked panel').toBeLessThanOrEqual(
      DOCKED_1280_COLUMN_PX / LABEL_PX,
    )
  })
})

// ---------------------------------------------------------------------------
// Helpers for the threshold test
// ---------------------------------------------------------------------------

/** The one `@container fc-day-header (...)` rule. */
function oneLineQuery(): AtRule {
  const queries: AtRule[] = []
  root.walkAtRules('container', (at) => {
    if (at.params.startsWith('fc-day-header')) queries.push(at)
  })
  expect(queries).toHaveLength(1)
  return queries[0]
}

/** Declarations for `selector` inside an at-rule, last value wins. */
function declsIn(at: AtRule, selector: string): Record<string, string> {
  const out: Record<string, string> = {}
  at.walkRules((rule) => {
    if (!rule.selectors.includes(selector)) return
    rule.walkDecls((d) => {
      out[d.prop] = d.value
    })
  })
  return out
}

// --type-utility-xs-size is max(12px, 0.75rem): 12px at the default 14px root
// (and every root up to 16px). The label is set at this size.
const LABEL_PX = 12
// Inner width of one Week day column in the docked Calendar panel at a 1280px
// window, measured in Chromium (2026-12-03, real FullCalendar, 572px panel).
const DOCKED_1280_COLUMN_PX = 68

const tokensCss = readFileSync(resolve(process.cwd(), 'src/styles/tokens.generated.css'), 'utf-8')

/** `var(--x)` → the token's registered value (one level), else the input. */
function resolveToken(value: string): string {
  const v = /^var\((--[a-z0-9-]+)\)$/.exec(value.trim())
  if (!v) return value.trim()
  const m = new RegExp(`${v[1]}:\\s*([^;]+);`).exec(tokensCss)
  if (!m) throw new Error(`token ${v[1]} not found in tokens.generated.css`)
  return resolveToken(m[1])
}

function lengthToEm(value: string): number {
  const m = /^(-?[0-9.]+)(px|em)?$/.exec(value)
  if (!m) throw new Error(`cannot convert "${value}" to em`)
  const n = Number(m[1])
  return m[2] === 'px' ? n / LABEL_PX : n
}

/** Every Week header label en-US FullCalendar can print, uppercased. */
function allWeekLabels(): string[] {
  const out: string[] = []
  for (const day of ['MON', 'TUE', 'WED', 'THU', 'FRI', 'SAT', 'SUN']) {
    for (let month = 1; month <= 12; month++) {
      for (let date = 1; date <= 31; date++) out.push(`${day} ${month}/${date}`)
    }
  }
  return out
}

// Inter 600 (latin), the face the app loads for the header's semibold label.
// Read from the WOFF the app ships: cmap (format 4) + hmtx advance widths.
// Kerning is ignored; for these labels the advance sum matched Chromium's
// rendered width to 0.01em ("MON 10/30": 5.459em vs 5.46em measured).
const interFont = loadWoffTables(
  resolve(process.cwd(), 'node_modules/@fontsource/inter/files/inter-latin-600-normal.woff'),
)

function loadWoffTables(path: string): Record<string, Buffer> {
  const buf = readFileSync(path)
  const tables: Record<string, Buffer> = {}
  const numTables = buf.readUInt16BE(12)
  for (let i = 0; i < numTables; i++) {
    const o = 44 + i * 20
    const tag = buf.toString('latin1', o, o + 4)
    const offset = buf.readUInt32BE(o + 4)
    const compLength = buf.readUInt32BE(o + 8)
    const origLength = buf.readUInt32BE(o + 12)
    const raw = buf.subarray(offset, offset + compLength)
    tables[tag] = compLength < origLength ? inflateSync(raw) : raw
  }
  return tables
}

function glyphId(code: number): number {
  const cmap = interFont.cmap
  let sub = -1
  for (let i = 0; i < cmap.readUInt16BE(2); i++) {
    const off = cmap.readUInt32BE(8 + i * 8)
    if (cmap.readUInt16BE(off) === 4) sub = off
  }
  if (sub < 0) throw new Error('Inter has no format-4 cmap')
  const segX2 = cmap.readUInt16BE(sub + 6)
  const endO = sub + 14
  const startO = endO + segX2 + 2
  const deltaO = startO + segX2
  const rangeO = deltaO + segX2
  for (let s = 0; s < segX2 / 2; s++) {
    if (code > cmap.readUInt16BE(endO + 2 * s)) continue
    const start = cmap.readUInt16BE(startO + 2 * s)
    if (code < start) break
    const delta = cmap.readInt16BE(deltaO + 2 * s)
    const ro = cmap.readUInt16BE(rangeO + 2 * s)
    if (ro === 0) return (code + delta) & 0xffff
    const g = cmap.readUInt16BE(rangeO + 2 * s + ro + 2 * (code - start))
    return g ? (g + delta) & 0xffff : 0
  }
  throw new Error(`Inter has no glyph for U+${code.toString(16)}`)
}

function labelAdvanceEm(label: string): number {
  const unitsPerEm = interFont.head.readUInt16BE(18)
  const longMetrics = interFont.hhea.readUInt16BE(34)
  let units = 0
  for (const ch of label) {
    const g = glyphId(ch.codePointAt(0)!)
    units += interFont.hmtx.readUInt16BE(4 * Math.min(g, longMetrics - 1))
  }
  return units / unitsPerEm
}
