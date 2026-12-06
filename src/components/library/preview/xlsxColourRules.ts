// Excel preview, our piece 2 (#2054 spec part X, X-8/X-9): turn two kinds of
// conditional-formatting rule into plain cell colours before the viewer
// draws, because react-xlsx-viewer 1.0.0 draws no conditional formatting.
//
//   - colorScale: each numeric cell in the rule's ranges gets the colour
//     interpolated between the rule's stops (min / max / num / percent /
//     percentile). Non-numeric and empty cells get none, as in Excel.
//   - cellIs with greaterThan, greaterThanOrEqual, lessThan or
//     lessThanOrEqual: matching cells get the rule's fill and font colour.
//
// Rules apply in priority order (1 first). A higher-priority rule's fill or
// font colour wins over a lower one; stopIfTrue on a matching rule stops the
// rules below it for that cell. Every other rule kind draws nothing (X-9).
//
// Pure: it works on one sheet's rules and cells as plain data and returns the
// colours to paint, so it runs in a unit test without the reader or a
// browser. xlsxPrepare.ts reads the rules from the file, resolves their theme
// and indexed colours (resolveThemeColour / resolveIndexedColour below, the
// reader's own colour rules), runs this after piece 1 so a rule comparing a
// formula cell sees the calculated value, and writes the colours back.
//
// The colours are the workbook's own data, passed through (design-system
// rule 6: governed data, never Omnipus chrome). They are 6-digit hex, upper
// case, without "#".

import { resolveColor } from 'javascript-excel'

export type CfvoType = 'min' | 'max' | 'num' | 'percent' | 'percentile' | 'formula'

/** One conditional-formatting rule of a sheet, colours already resolved. */
export interface ColourRule {
  /** The rule type from the file: colorScale, cellIs, dataBar, iconSet, top10, expression, … */
  kind: string
  priority: number
  stopIfTrue?: boolean
  /** The cells it covers, space-separated ranges as in the file ("A1:A6 C3"). */
  sqref: string
  /** colorScale: its stops, in order. */
  cfvo?: Array<{ type: CfvoType | string; val?: number | string }>
  /** colorScale: one colour per stop; a stop whose colour could not be resolved has no rgb. */
  colours?: Array<{ rgb?: string }>
  /** cellIs: the comparison and its operand(s). */
  operator?: string
  formulae?: string[]
  /** cellIs: the fill and font colours its format applies. */
  fill?: string
  font?: string
}

/** One cell of the sheet with its value after piece 1. A blank cell inside the
 *  used range is passed with value null; cells left out are never coloured. */
export interface ColourCell {
  ref: string
  value?: number | string | boolean | null
  /** The value is not known here (an error value, or a formula that shows its
   *  text): the cell is never coloured, and a rule comparing with it matches
   *  nothing. A blank is different: it compares as 0. */
  unavailable?: boolean
}

/** What valueAt returns for a cell whose value is not known. */
export const UNAVAILABLE: unique symbol = Symbol('unavailable cell value')

/** Why a rule, or part of it, was not drawn although its kind is (X-9). */
export type SkipReason = 'unsupported-operand' | 'unsupported-stop' | 'unavailable-operand' | 'style-only' | 'budget'

/** How many cells the rules visit between two looks at the clock: reading it
 *  costs more than visiting a cell (the formula calculation's onRange does
 *  the same). */
export const CELLS_PER_BUDGET_CHECK = 4096

export interface ColourRuleOptions {
  /** The value of any cell of the sheet (1-based), for rule operands that
   *  refer to cells not passed in `cells`: null for a blank, UNAVAILABLE for a
   *  value not known here. Default: looked up in `cells`. */
  valueAt?: (row: number, col: number) => Value | typeof UNAVAILABLE
  /** Called for each rule that could not be drawn, or not for every cell. */
  onSkipped?: (rule: ColourRule, why: SkipReason) => void
  /** The workbook's time budget, read every CELLS_PER_BUDGET_CHECK cells.
   *  Once it says true, the rule being drawn and every rule after it are not
   *  drawn, and onSkipped hears 'budget' once for that rule. */
  outOfTime?: () => boolean
}

export interface CellPaint {
  fill?: string
  font?: string
}

/** The colours to paint, by cell ref. Cells no rule paints are absent. */
export type CellColours = Record<string, CellPaint>

/** cellIs operators piece 2 draws (X-8). */
export const DRAWN_OPERATORS: readonly string[] = ['greaterThan', 'greaterThanOrEqual', 'lessThan', 'lessThanOrEqual']

/** Whether piece 2 draws this rule at all (X-8); everything else is X-9. */
export function isDrawnRule(rule: Pick<ColourRule, 'kind' | 'operator'>): boolean {
  return rule.kind === 'colorScale' || (rule.kind === 'cellIs' && DRAWN_OPERATORS.includes(rule.operator ?? ''))
}

/** A theme colour with its tint (ECMA-376 §18.8.19 / MS-OI29500, on HSL
 *  luminance), by the reader's own resolver. */
export function resolveThemeColour(baseRgb: string, tint: number): string {
  // Every theme slot holds the base, so whichever slot the reader maps
  // theme index 0 to, the base is what gets tinted.
  const colors = Array.from({ length: 12 }, () => `FF${baseRgb}`)
  return resolveColor({ theme: 0, tint }, { theme: { colors } }).slice(2)
}

/** A colour of the legacy indexed palette, by the reader's own resolver. */
export function resolveIndexedColour(index: number, indexedColors?: readonly string[]): string {
  return resolveColor({ indexed: index }, { indexedColors }).slice(2)
}

export type Value = number | string | boolean | null

export interface Area {
  r1: number
  c1: number
  r2: number
  c2: number
}

const NUMBER = /^[+-]?(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?$/
const CELL = /^\$?([A-Za-z]{1,3})\$?(\d+)$/
const OPERAND_REF = /^(\$?)([A-Za-z]{1,3})(\$?)(\d+)$/
const HEX6 = /^[0-9A-Fa-f]{6}$/

function colNumber(letters: string): number {
  let n = 0
  for (const ch of letters.toUpperCase()) n = n * 26 + (ch.charCodeAt(0) - 64)
  return n
}

function decode(ref: string): { r: number; c: number } | null {
  const m = CELL.exec(ref.trim())
  return m ? { r: Number(m[2]), c: colNumber(m[1]) } : null
}

/** The areas of an sqref. Whole columns ("B:B") and whole rows ("3:5") reach
 *  to the end of the sheet; only cells passed in are ever coloured. */
export function areasOf(sqref: string): Area[] {
  const out: Area[] = []
  for (const part of sqref.trim().split(/\s+/)) {
    const ref = part.replace(/\$/g, '').toUpperCase()
    const cols = /^([A-Z]{1,3}):([A-Z]{1,3})$/.exec(ref)
    if (cols) {
      out.push({ r1: 1, r2: Infinity, c1: colNumber(cols[1]), c2: colNumber(cols[2]) })
      continue
    }
    const rows = /^(\d+):(\d+)$/.exec(ref)
    if (rows) {
      out.push({ r1: Number(rows[1]), r2: Number(rows[2]), c1: 1, c2: Infinity })
      continue
    }
    const [a, b = a] = ref.split(':')
    const from = decode(a)
    const to = decode(b)
    // A part that names no cell colours nothing, like a rule outside the
    // sheet's cells; there is nothing the person could act on.
    if (from && to) out.push({ r1: Math.min(from.r, to.r), r2: Math.max(from.r, to.r), c1: Math.min(from.c, to.c), c2: Math.max(from.c, to.c) })
  }
  return out
}

function inAreas(areas: Area[], r: number, c: number): boolean {
  return areas.some((a) => r >= a.r1 && r <= a.r2 && c >= a.c1 && c <= a.c2)
}

/** Excel's comparison order: numbers < text < booleans; text is case-insensitive.
 *  A blank cell compares as 0 (or as "" against text). */
function compare(a: Value, b: Value): number {
  const rank = (v: Value) => (typeof v === 'boolean' ? 2 : typeof v === 'string' ? 1 : 0)
  const x = a === null ? (typeof b === 'string' ? '' : 0) : a
  const y = b === null ? (typeof a === 'string' ? '' : 0) : b
  if (rank(x) !== rank(y)) return rank(x) - rank(y)
  if (typeof x === 'string' && typeof y === 'string') {
    const p = x.toLowerCase()
    const q = y.toLowerCase()
    return p < q ? -1 : p > q ? 1 : 0
  }
  return Number(x) - Number(y)
}

function percentileInc(sorted: number[], p: number): number {
  const rank = (p / 100) * (sorted.length - 1)
  const lo = Math.floor(rank)
  const hi = Math.ceil(rank)
  return sorted[lo] + (sorted[hi] - sorted[lo]) * (rank - lo)
}

function numberOf(val: number | string | undefined): number | undefined {
  if (typeof val === 'number') return Number.isFinite(val) ? val : undefined
  if (typeof val === 'string' && NUMBER.test(val.trim())) return Number(val)
  return undefined
}

function rgbOf(hex: string): [number, number, number] {
  return [parseInt(hex.slice(0, 2), 16), parseInt(hex.slice(2, 4), 16), parseInt(hex.slice(4, 6), 16)]
}

function hexOf(rgb: number[]): string {
  return rgb.map((n) => Math.round(n).toString(16).padStart(2, '0')).join('').toUpperCase()
}

interface Located {
  ref: string
  r: number
  c: number
  value: Value
  unavailable: boolean
}

type Skip = (why: SkipReason) => void
/** Counts one visited cell; true when the time budget has run out. */
type Tick = () => boolean

function colourScalePaint(rule: ColourRule, cells: Located[], skip: Skip, tick: Tick): Map<string, CellPaint> | null {
  const stops = rule.cfvo ?? []
  const colours = rule.colours ?? []
  if (stops.length < 2 || colours.length !== stops.length || colours.some((c) => !c.rgb || !HEX6.test(c.rgb))) {
    skip('unsupported-stop')
    return null
  }
  const areas = areasOf(rule.sqref)
  const numeric: Array<Located & { value: number }> = []
  let unavailable = false
  for (const x of cells) {
    if (tick()) return null
    if (!inAreas(areas, x.r, x.c)) continue
    if (x.unavailable) unavailable = true
    else if (typeof x.value === 'number') numeric.push(x as Located & { value: number })
  }
  // A cell whose value is not known may be the scale's lowest or highest
  // value, so every colour of the scale could differ from Excel's.
  if (unavailable) skip('unavailable-operand')
  const out = new Map<string, CellPaint>()
  if (numeric.length === 0) return out
  const sorted = numeric.map((x) => x.value).sort((p, q) => p - q)
  const min = sorted[0]
  const max = sorted[sorted.length - 1]
  const thresholds: number[] = []
  const unsupportedStop = () => {
    skip('unsupported-stop')
    return null
  }
  for (const stop of stops) {
    const val = numberOf(stop.val)
    switch (stop.type) {
      case 'min':
        thresholds.push(min)
        break
      case 'max':
        thresholds.push(max)
        break
      case 'num':
      case 'formula':
        // A formula stop is drawn only when it is a plain number.
        if (val === undefined) return unsupportedStop()
        thresholds.push(val)
        break
      case 'percent':
        if (val === undefined) return unsupportedStop()
        thresholds.push(min + ((max - min) * val) / 100)
        break
      case 'percentile':
        if (val === undefined) return unsupportedStop()
        thresholds.push(percentileInc(sorted, val))
        break
      default:
        return unsupportedStop()
    }
  }
  const rgbs = colours.map((c) => rgbOf(c.rgb as string))
  for (const { ref, value: v } of numeric) {
    if (tick()) return null
    let colour: number[]
    if (v <= thresholds[0]) colour = rgbs[0]
    else if (v >= thresholds[thresholds.length - 1]) colour = rgbs[rgbs.length - 1]
    else {
      let i = 0
      while (i < thresholds.length - 2 && v > thresholds[i + 1]) i++
      const span = thresholds[i + 1] - thresholds[i]
      const t = span === 0 ? 0 : (v - thresholds[i]) / span
      colour = [0, 1, 2].map((k) => rgbs[i][k] + (rgbs[i + 1][k] - rgbs[i][k]) * t)
    }
    const paint: CellPaint = {}
    paint.fill = hexOf(colour)
    out.set(ref, paint)
  }
  return out
}

type ValueAt = (row: number, col: number) => Value | typeof UNAVAILABLE

/** A cellIs operand the preview understands: a constant, or one cell
 *  reference on the same sheet whose relative parts move with the cell,
 *  measured from the rule's first cell. Anything else (a function, a range,
 *  another sheet) is null: the rule is not drawn and the notice says so. */
type Operand = { constant: Value } | { ref: RegExpExecArray }

function parseOperand(text: string): Operand | null {
  const t = text.trim().replace(/^=/, '')
  if (NUMBER.test(t)) return { constant: Number(t) }
  if (/^"(?:[^"]|"")*"$/.test(t)) return { constant: t.slice(1, -1).replace(/""/g, '"') }
  if (/^(TRUE|FALSE)$/i.test(t)) return { constant: t.toUpperCase() === 'TRUE' }
  const m = OPERAND_REF.exec(t)
  return m ? { ref: m } : null
}

/** The operand's value for one cell; undefined when the reference moves off
 *  the sheet, UNAVAILABLE when the referenced value is not known. */
function operandFor(operand: Operand, valueAt: ValueAt, origin: { r: number; c: number }, at: { r: number; c: number }): Value | typeof UNAVAILABLE | undefined {
  if ('constant' in operand) return operand.constant
  const m = operand.ref
  const col = colNumber(m[2]) + (m[1] === '$' ? 0 : at.c - origin.c)
  const row = Number(m[4]) + (m[3] === '$' ? 0 : at.r - origin.r)
  if (row < 1 || col < 1) return undefined
  return valueAt(row, col)
}

function cellIsPaint(rule: ColourRule, cells: Located[], valueAt: ValueAt, skip: Skip, tick: Tick): Map<string, CellPaint> | null {
  const text = rule.formulae?.[0]
  if (!DRAWN_OPERATORS.includes(rule.operator ?? '') || text === undefined) return null
  const operand = parseOperand(text)
  if (operand === null) {
    skip('unsupported-operand')
    return null
  }
  const paint: CellPaint = {}
  if (rule.fill && HEX6.test(rule.fill)) paint.fill = rule.fill.toUpperCase()
  if (rule.font && HEX6.test(rule.font)) paint.font = rule.font.toUpperCase()
  // Its format has no fill or font colour this preview can draw (only bold,
  // italics, borders and the like): its cells look unchanged, so the notice
  // names it. It still matches, so its stopIfTrue still applies below.
  if (paint.fill === undefined && paint.font === undefined) skip('style-only')
  const areas = areasOf(rule.sqref)
  const out = new Map<string, CellPaint>()
  if (areas.length === 0) return out
  const origin = { r: areas[0].r1, c: areas[0].c1 }
  let unavailable = false
  for (const cell of cells) {
    if (tick()) return null
    if (cell.unavailable || !inAreas(areas, cell.r, cell.c)) continue
    const rhs = operandFor(operand, valueAt, origin, cell)
    if (rhs === undefined) continue
    if (rhs === UNAVAILABLE) {
      // Excel compares with a value we do not have: no colour, and the
      // notice says some cells are not coloured.
      unavailable = true
      continue
    }
    const d = compare(cell.value, rhs)
    const match =
      rule.operator === 'greaterThan' ? d > 0 : rule.operator === 'greaterThanOrEqual' ? d >= 0 : rule.operator === 'lessThan' ? d < 0 : d <= 0
    if (match) out.set(cell.ref, paint)
  }
  if (unavailable) skip('unavailable-operand')
  return out
}

/**
 * The cell colours the sheet's colour-scale and greater/less-than rules give,
 * in priority order with stopIfTrue. Pure.
 */
export function applyColourRules(rules: readonly ColourRule[], cells: readonly ColourCell[], options: ColourRuleOptions = {}): CellColours {
  const located: Located[] = []
  const byKey = new Map<number, Located>()
  for (const cell of cells) {
    const at = decode(cell.ref)
    if (!at) continue
    const unavailable = cell.unavailable === true
    const entry = { ref: cell.ref, r: at.r, c: at.c, value: unavailable ? null : (cell.value ?? null), unavailable }
    located.push(entry)
    byKey.set(at.r * 16_384 + at.c, entry)
  }
  const valueAt: ValueAt =
    options.valueAt ??
    ((row, col) => {
      const entry = byKey.get(row * 16_384 + col)
      return entry?.unavailable ? UNAVAILABLE : (entry?.value ?? null)
    })

  const ordered = [...rules].sort((a, b) => a.priority - b.priority)
  const result: CellColours = {}
  const stopped = new Set<string>()
  let visited = 0
  let outOfTime = false
  const tick: Tick = () => {
    if (!outOfTime && ++visited % CELLS_PER_BUDGET_CHECK === 0 && options.outOfTime?.()) outOfTime = true
    return outOfTime
  }
  for (const rule of ordered) {
    const skip: Skip = (why) => options.onSkipped?.(rule, why)
    let paint: Map<string, CellPaint> | null = null
    if (rule.kind === 'colorScale') paint = colourScalePaint(rule, located, skip, tick)
    else if (rule.kind === 'cellIs') paint = cellIsPaint(rule, located, valueAt, skip, tick)
    if (outOfTime) {
      // Rules are drawn in priority order, so the colours so far are right
      // for the rules before this one; this rule and the rest are not drawn.
      skip('budget')
      break
    }
    if (paint === null) continue
    for (const [ref, p] of paint) {
      if (stopped.has(ref)) continue
      // A rule that matches but sets no colour still matches (and can stop
      // the rules below it); a higher-priority colour is never painted over.
      const cur = result[ref] ?? {}
      const next: CellPaint = { ...cur }
      if (next.fill === undefined && p.fill !== undefined) next.fill = p.fill
      if (next.font === undefined && p.font !== undefined) next.font = p.font
      if (next.fill !== undefined || next.font !== undefined) result[ref] = next
      if (rule.stopIfTrue) stopped.add(ref)
    }
  }
  return result
}
