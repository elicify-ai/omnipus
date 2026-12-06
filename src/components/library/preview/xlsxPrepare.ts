// Excel preview pipeline (#2054 spec part X, X-4/X-12/X-13): bytes → read →
// piece 1 (formula results) → piece 2 (colour rules) → the workbook the
// viewer draws, plus what the preview must say about what it does not show.
//
// The two pieces work on plain per-sheet data; this file turns the reader's
// workbook into that data and writes their answers back into a copy of the
// workbook (copy-on-write per row: the reader's workbook is never changed).
//
// No React here, so the whole pipeline runs in a unit test without a browser.

import { detectFormat, read } from 'javascript-excel/read'
import type { Cell, CellValue, Color, ExcelWarning, Font, Style, Workbook } from 'javascript-excel'
import { isDataLossWarning, isExcelError, resolveColor } from 'javascript-excel'
import { FORMULA_BUDGET_MS, MAX_RANGE_CELLS, createWorkbookCalculation, decodeA1, fillMissingFormulaResults, formulaDisplayText } from './xlsxFormulaFill'
import type { FormulaTextReason, XlsxCellInput, XlsxWorkbookInput } from './xlsxFormulaFill'
import { CELLS_PER_BUDGET_CHECK, UNAVAILABLE, applyColourRules, areasOf, isDrawnRule } from './xlsxColourRules'
import type { Area, CellColours, CellPaint, ColourCell, ColourRule, SkipReason, Value } from './xlsxColourRules'
import { readPackageParts } from './xlsxPackageParts'
import type { ChartPlacement, ConditionalRule, DifferentialStyle } from './xlsxPackageParts'

/** The Office preview input limit: 50 MB, the same number as the gateway's
 *  preview input cap (`pkg/preview/protocol/protocol.go::MaxInputPDF`,
 *  50 << 20). Checked in the browser from `LibraryEntry.size` before any
 *  fetch (chief ruling 2), and again on the bytes that arrive. */
export const XLSX_PREVIEW_LIMIT_BYTES = 50 * 1024 * 1024

/** Read options matching what react-xlsx-viewer uses for its own reads, so a
 *  workbook we read draws exactly as one it read itself (dates as serials,
 *  number formats applied at draw time). The reader's DEFAULT_READ_LIMITS
 *  stay in force: none is raised (X-4). */
const READ_OPTIONS = { dates: 'serial', styles: true, formulas: true, richText: 'runs' } as const

export type XlsxProblem =
  | 'too-large'
  | 'size-unknown'
  | 'empty'
  | 'protected'
  | 'not-workbook'
  | 'damaged'
  | 'limit'
  | 'unknown'

/** One sentence per problem, neutral voice: what happened, and what still works. */
export const XLSX_PROBLEM_TEXT: Readonly<Record<XlsxProblem, string>> = {
  'too-large': 'This workbook is larger than the 50 MB preview limit, so it is not previewed. Download it to open it in Excel.',
  'size-unknown': 'The size of this workbook is not known, so it is not previewed. Download it to open it in Excel.',
  empty: 'This file is empty (0 bytes), so it is not an Excel workbook and there is nothing to show.',
  protected:
    'This workbook is password-protected or saved in the old .xls format, so it cannot be previewed. Download it to open it in Excel.',
  'not-workbook': 'This file is not an Excel workbook, although its name ends in .xlsx. Download it to see what it contains.',
  damaged: 'This workbook is damaged and cannot be read. Download it and try opening it in Excel.',
  limit: 'This workbook goes past a safety limit for previews (files over 50 MB, or too many cells or parts), so it is not previewed. Download it to open it in Excel.',
  unknown: 'This workbook could not be displayed. Download it to open it in Excel.',
}

export class XlsxPreviewError extends Error {
  constructor(readonly problem: XlsxProblem, options?: { cause?: unknown }) {
    super(XLSX_PROBLEM_TEXT[problem], options)
    this.name = 'XlsxPreviewError'
  }
}

/** Refuses a file before any fetch when its listed size is over the limit or unknown. */
export function sizeProblem(size: unknown): XlsxProblem | null {
  if (typeof size !== 'number' || !Number.isFinite(size) || size < 0) return 'size-unknown'
  if (size > XLSX_PREVIEW_LIMIT_BYTES) return 'too-large'
  return null
}

/** The problem a reader error code stands for (X-13), before looking at the bytes. */
export function problemForCode(code: string): XlsxProblem {
  if (code === 'UNSUPPORTED_FORMAT' || code === 'ZIP_ENCRYPTED') return 'protected'
  if (code === 'NOT_XLSX') return 'not-workbook'
  if (code === 'LIMIT_EXCEEDED') return 'limit'
  if (code.startsWith('ZIP_') || code.startsWith('XML_')) return 'damaged'
  return 'unknown'
}

/** Maps what javascript-excel's `read` threw to one honest problem. 'unknown'
 *  means the error says nothing about the file (prepareXlsx rethrows it). */
export async function classifyReadError(err: unknown, bytes: Uint8Array): Promise<XlsxProblem> {
  if (bytes.byteLength === 0) return 'empty'
  if (!isExcelError(err)) return 'unknown'
  if (err.code === 'UNSUPPORTED_FORMAT') {
    // The same code covers encrypted files and old .xls files (both an OLE
    // container, 'cfb') and anything that is no zip at all; the bytes tell
    // them apart.
    return (await detectFormat(bytes)) === 'cfb' ? 'protected' : 'not-workbook'
  }
  return problemForCode(err.code)
}

const RULE_WORDS: Readonly<Record<string, string>> = {
  colorScale: 'colour scales',
  dataBar: 'data bars',
  iconSet: 'icon sets',
  top10: 'top and bottom rules',
  aboveAverage: 'above and below average rules',
  expression: 'formula rules',
  duplicateValues: 'duplicate value rules',
  uniqueValues: 'unique value rules',
  containsText: 'text rules',
  notContainsText: 'text rules',
  beginsWith: 'text rules',
  endsWith: 'text rules',
  containsBlanks: 'blank cell rules',
  notContainsBlanks: 'blank cell rules',
  containsErrors: 'error rules',
  notContainsErrors: 'error rules',
  timePeriod: 'date rules',
}

function ruleWords(rule: Pick<ColourRule, 'kind' | 'operator'>): string {
  // "dataBar (extension)", "colorScale (unreadable)": the words of the kind.
  const kind = rule.kind.replace(/ \(.*\)$/, '')
  if (kind === 'cellIs') return `"${rule.operator ?? 'cell value'}" rules`
  return RULE_WORDS[kind] ?? `${kind} rules`
}

/** Most empty cells one sheet's greater/less-than rules may colour. Empty
 *  cells compare as 0, so a rule over a big empty range would otherwise make
 *  one colour entry per empty cell. Past it, the notice says so. */
export const MAX_COLOURED_BLANKS = 200_000

/** Why a colour rule was drawn in kind but not in full, as the notice names
 *  it: piece 2's reasons, plus 'unavailable-scale' (a colour scale with a
 *  cell whose value is not known: its other colours may differ, not only that
 *  cell) and 'blanks' (the MAX_COLOURED_BLANKS cap). */
type NoticeReason = SkipReason | 'unavailable-scale' | 'blanks'

/** Notice lines for colour rules that are drawn in kind but not in full. */
const SKIP_TEXT: Readonly<Record<NoticeReason, string>> = {
  'unsupported-operand': 'Some colour rules compare with a formula this preview cannot work out, so they are not shown.',
  'unsupported-stop': 'Some colour scales use a formula threshold this preview cannot work out, so they are not shown.',
  'unavailable-operand':
    'Some colour rules depend on cells whose value is not known here (errors, or formulas shown as text), so those cells are not coloured.',
  'unavailable-scale':
    "Some colour scales include cells whose value is not known here (errors, or formulas shown as text), so those cells are not coloured and the other colours shown in those scales may differ from Excel's.",
  'style-only':
    'Some greater-than or less-than rules change only bold, italics, borders or similar, which this preview does not draw, so their cells look unchanged.',
  budget: 'The preview ran out of time while colouring cells, so colour rules are not shown from that point on.',
  blanks: `Colour rules are checked on the first ${MAX_COLOURED_BLANKS.toLocaleString('en-US')} empty cells of a sheet only; the remaining empty cells are not coloured, even where Excel colours them.`,
}

/** Notice line for formulas piece 1 refuses because they read a range over
 *  MAX_RANGE_CELLS cells (formula text reason 'range-too-large'). */
const RANGE_CAP_LINE = `Formulas that read a range of more than ${MAX_RANGE_CELLS.toLocaleString('en-US')} cells are not calculated in this preview, so they show their formula text; Excel shows their results.`

/** Notice line for pictures, shapes and text boxes on a sheet (charts have
 *  their own notice). */
const PICTURES_LINE = 'Pictures and shapes are not shown.'

/** Notice text for warnings that mean the reader lost data (javascript-excel's
 *  isDataLossWarning), by code. UNSUPPORTED_PART has its own lines. */
const DATA_LOSS_WORDS: Readonly<Partial<Record<string, string>>> = {
  INVALID_SHARED_STRING: 'text',
  MISSING_PART: 'parts of the file',
  BROKEN_OPTIONAL_PART: 'parts of the file',
  CELL_OUT_OF_BOUNDS: 'cells',
  INVALID_CELL_REF: 'cells',
  DUPLICATE_CELL: 'cells',
  SHARED_FORMULA_UNRESOLVED: 'formulas',
  ROWS_TRUNCATED: 'rows',
  NON_FINITE_NUMBER: 'numbers',
  HYPERLINK_RANGE_REDUCED: 'links',
  HYPERLINK_DROPPED: 'links',
}

export interface FormulaSummary {
  /** Formula cells calculated by piece 1. */
  calculated: number
  /** Formula cells that show their formula text instead, by reason. */
  formulaText: Partial<Record<FormulaTextReason, number>>
  /** Where the budget stopped piece 1 (1-based row), or null. */
  stoppedAt: { sheet: string; row: number } | null
  /** Function names the parser does not implement, as found (gate list, X-18). */
  unsupportedFunctions: string[]
  /** Piece 1 calculated a formula using NOW, TODAY, RAND or RANDBETWEEN: the
   *  drawn values are of this moment (VOLATILE_FUNCTIONS). */
  volatileCalculated: boolean
}

export interface PreparedWorkbook {
  workbook: Workbook<Cell>
  /** Per-sheet chart placements and chart sheets, for the chart notice (X-10). */
  charts: ChartPlacement[]
  /** Lines for the "not shown in this preview" notice (X-9). */
  notShown: string[]
  formulas: FormulaSummary
  /** The shared time budget stopped piece 2 (colour rules) early, so how
   *  much is coloured depends on the machine's speed at that moment. */
  coloursStopped: boolean
}

export interface PrepareOptions {
  /** Piece 1's wall-clock budget for the whole workbook. Default FORMULA_BUDGET_MS. */
  budgetMs?: number
  /** Clock for the budget, in milliseconds. Default performance.now. */
  clock?: () => number
  /** Stops the work between steps when the preview closes or moves on. */
  signal?: AbortSignal
}

// ---- reader workbook <-> piece 1 ------------------------------------------

function encodeA1(r: number, c: number): string {
  let n = c + 1
  let letters = ''
  while (n > 0) {
    const m = (n - 1) % 26
    letters = String.fromCharCode(65 + m) + letters
    n = Math.floor((n - 1) / 26)
  }
  return `${letters}${r + 1}`
}

function scalarOf(value: CellValue | null | undefined): Pick<XlsxCellInput, 'value' | 'error' | 'opaque'> {
  if (value === undefined || value === null) return {}
  if (typeof value === 'number' || typeof value === 'string' || typeof value === 'boolean') return { value }
  if (value instanceof Date) return { opaque: true }
  if ('error' in value) return { error: value.error }
  if ('richText' in value) return { value: value.richText.map((run) => run.text).join('') }
  return { opaque: true }
}

/** The reader's workbook as piece 1's plain description. */
export function toFormulaInput(workbook: Workbook<Cell>): XlsxWorkbookInput {
  const global: Record<string, string> = {}
  const local: Array<Record<string, string>> = workbook.sheets.map(() => ({}))
  for (const d of workbook.definedNames ?? []) {
    if (d.sheet === undefined) global[d.name] = d.ref
    else if (local[d.sheet]) local[d.sheet][d.name] = d.ref
  }
  return {
    definedNames: global,
    sheets: workbook.sheets.map((sheet, si) => {
      const cells: XlsxCellInput[] = []
      let usedCols = 0
      sheet.rows.forEach((row, r) => {
        if (!row) return
        usedCols = Math.max(usedCols, row.length)
        row.forEach((cell, c) => {
          if (!cell || (cell.formula === undefined && (cell.value === undefined || cell.value === null))) return
          cells.push({ ref: encodeA1(r, c), formula: cell.formula, arrayRef: cell.arrayRef, ...scalarOf(cell.value) })
        })
      })
      return { name: sheet.name, cells, usedRows: sheet.rows.length, usedCols, definedNames: local[si] }
    }),
    date1904: workbook.date1904 === true,
  }
}

/** Copy-on-write writer over the reader's workbook. */
function cowWriter(input: Workbook<Cell>) {
  let output: Workbook<Cell> | null = null
  const copiedRows = new Set<string>()
  return {
    get(si: number, r: number, c: number): Cell | undefined {
      return (output ?? input).sheets[si].rows[r]?.[c] ?? undefined
    },
    set(si: number, r: number, c: number, cell: Cell): void {
      output ??= { ...input, sheets: input.sheets.map((s) => ({ ...s, rows: s.rows.slice() })) }
      const rows = output.sheets[si].rows
      const key = `${si}:${r}`
      if (!copiedRows.has(key)) {
        rows[r] = (rows[r] ?? []).slice()
        copiedRows.add(key)
      }
      ;(rows[r] as Array<Cell | undefined>)[c] = cell
    },
    result: (): Workbook<Cell> => output ?? input,
  }
}

// ---- reader workbook <-> piece 2 ------------------------------------------

function hex6(color: Color | undefined, workbook: Workbook<Cell>): string | undefined {
  if (color === undefined || (typeof color === 'object' && 'auto' in color)) return undefined
  return resolveColor(color, { theme: workbook.theme, indexedColors: workbook.indexedColors }).slice(2)
}

/** A rule read from the package, colours resolved, as piece 2 takes it. */
export function toColourRule(rule: ConditionalRule, dxfs: readonly DifferentialStyle[], workbook: Workbook<Cell>): ColourRule {
  const base = { kind: rule.type, priority: rule.priority, sqref: rule.sqref }
  if ('stops' in rule) {
    return { ...base, cfvo: rule.stops, colours: rule.colors.map((c) => ({ rgb: hex6(c, workbook) })) }
  }
  if ('operator' in rule) {
    const dxf = rule.dxfId === undefined ? undefined : dxfs[rule.dxfId]
    const out: ColourRule = { ...base, stopIfTrue: rule.stopIfTrue, operator: rule.operator, formulae: rule.formulas }
    out.fill = hex6(dxf?.fill, workbook)
    out.font = hex6(dxf?.fontColor, workbook)
    return out
  }
  return base
}

type Rows = ReadonlyArray<ReadonlyArray<Cell | undefined> | undefined>

/** A cell's value for piece 2: null for a blank, UNAVAILABLE when it is not
 *  known (an error value, an object value, or a formula showing its text). */
function colourValue(cell: Cell | undefined, ref: string, formulaText: ReadonlySet<string>): Value | typeof UNAVAILABLE {
  if (!cell) return null
  if (formulaText.has(ref)) return UNAVAILABLE
  const { value, error, opaque } = scalarOf(cell.value)
  if (error !== undefined || opaque) return UNAVAILABLE
  return value ?? null
}

function inAreas(areas: readonly Area[], r: number, c: number): boolean {
  return areas.some((a) => r >= a.r1 && r <= a.r2 && c >= a.c1 && c <= a.c2)
}

/** One sheet's cells for piece 2: only the cells the rules cover. Cells the
 *  sheet holds are visited sparsely (never the whole used rectangle); empty
 *  cells are added only inside greater/less-than rules, up to
 *  MAX_COLOURED_BLANKS. Rule operands that point elsewhere are read through
 *  valueAt, from the sheet itself. */
function colourInput(rows: Rows, rules: readonly ColourRule[], formulaText: ReadonlySet<string>, outOfTime: () => boolean) {
  const areas = rules.filter(isDrawnRule).flatMap((rule) => areasOf(rule.sqref))
  const cells: ColourCell[] = []
  const seen = new Set<number>()
  let visited = 0
  // The workbook's time budget, read every CELLS_PER_BUDGET_CHECK cells.
  const late = () => ++visited % CELLS_PER_BUDGET_CHECK === 0 && outOfTime()
  const add = (r: number, c: number, cell: Cell | undefined) => {
    const ref = encodeA1(r - 1, c - 1)
    const value = colourValue(cell, ref, formulaText)
    cells.push(value === UNAVAILABLE ? { ref, unavailable: true } : { ref, value })
    seen.add(r * 16_384 + c)
  }
  for (let ri = 0; ri < rows.length; ri++) {
    const row = rows[ri]
    if (!row) continue
    for (let ci = 0; ci < row.length; ci++) {
      if (late()) return null
      const cell = row[ci]
      if (cell && inAreas(areas, ri + 1, ci + 1)) add(ri + 1, ci + 1, cell)
    }
  }

  const usedRows = rows.length
  const usedCols = rows.reduce((m, row) => Math.max(m, row?.length ?? 0), 0)
  let blanks = 0
  let blanksLeftOut = false
  for (const rule of rules) {
    if (rule.kind !== 'cellIs' || !isDrawnRule(rule)) continue
    for (const a of areasOf(rule.sqref)) {
      for (let r = a.r1; r <= Math.min(a.r2, usedRows) && !blanksLeftOut; r++) {
        for (let c = a.c1; c <= Math.min(a.c2, usedCols); c++) {
          if (late()) return null
          if (seen.has(r * 16_384 + c)) continue
          if (++blanks > MAX_COLOURED_BLANKS) {
            blanksLeftOut = true
            break
          }
          add(r, c, undefined)
        }
      }
    }
  }

  const valueAt = (row: number, col: number) => colourValue(rows[row - 1]?.[col - 1], encodeA1(row - 1, col - 1), formulaText)
  return { cells, valueAt, blanksLeftOut }
}

// The writer of the file's colours into the workbook model. The colours are
// the workbook's own (design-system rule 6), passed through unchanged as the
// 6-digit hex the reader's model accepts; a string fill is the model's
// shorthand for a solid cell colour.
function withFontColour(font: Font | undefined, hex: string): Font {
  return { ...font, color: hex }
}

function painted(cell: Cell | undefined, paint: CellPaint): Cell {
  const base: Cell = cell ?? {}
  const style: Style = { ...base.style }
  if (paint.fill) style.fill = paint.fill
  if (paint.font) style.font = withFontColour(style.font, paint.font)
  return { ...base, style }
}

/**
 * Turns the bytes of a .xlsx into the workbook the viewer draws.
 * Throws XlsxPreviewError with the problem when the file cannot be shown.
 */
export async function prepareXlsx(data: ArrayBuffer | Uint8Array, options: PrepareOptions = {}): Promise<PreparedWorkbook> {
  const bytes = data instanceof Uint8Array ? data : new Uint8Array(data)
  if (bytes.byteLength > XLSX_PREVIEW_LIMIT_BYTES) throw new XlsxPreviewError('too-large')

  let workbook: Workbook<Cell>
  let warnings: ExcelWarning[]
  try {
    ;({ workbook, warnings } = await read(bytes, { ...READ_OPTIONS, signal: options.signal }))
  } catch (err) {
    if (options.signal?.aborted) throw err
    const problem = await classifyReadError(err, bytes)
    // An error that says nothing about the file goes on as itself, so the
    // preview logs it and offers Retry.
    if (problem === 'unknown') throw err
    throw new XlsxPreviewError(problem, { cause: err })
  }

  options.signal?.throwIfAborted()

  // Piece 1, sheet by sheet, as one calculation: a cell another sheet needed
  // is calculated once and shows the same value everywhere, and one budget
  // covers the whole workbook (it starts with the calculation, not with
  // turning the workbook into its input).
  const input = toFormulaInput(workbook)
  const calculation = createWorkbookCalculation(input, {
    budgetMs: options.budgetMs ?? FORMULA_BUDGET_MS,
    clock: options.clock ?? (() => performance.now()),
  })
  const out = cowWriter(workbook)
  const summary: FormulaSummary = { calculated: 0, formulaText: {}, stoppedAt: null, unsupportedFunctions: [], volatileCalculated: false }
  const unsupported = new Set<string>()
  const formulaTextBySheet: Array<Set<string>> = []
  workbook.sheets.forEach((sheet, si) => {
    const filled = fillMissingFormulaResults(input, sheet.name, { calculation })
    for (const [ref, value] of Object.entries(filled.values)) {
      const at = decodeA1(ref)
      if (!at) continue
      const cell = out.get(si, at.row - 1, at.col - 1)
      out.set(si, at.row - 1, at.col - 1, { ...cell, value, type: typeof value === 'number' ? 'number' : typeof value === 'boolean' ? 'boolean' : 'string' })
      summary.calculated++
    }
    for (const ref of filled.formulaTextRefs) {
      const at = decodeA1(ref)
      const cell = at ? out.get(si, at.row - 1, at.col - 1) : undefined
      if (!at || !cell?.formula) continue
      out.set(si, at.row - 1, at.col - 1, { ...cell, value: formulaDisplayText(cell.formula), type: 'string' })
      const reason = filled.reasons[ref]
      summary.formulaText[reason] = (summary.formulaText[reason] ?? 0) + 1
    }
    if (filled.stoppedAtRow !== undefined && summary.stoppedAt === null) summary.stoppedAt = { sheet: sheet.name, row: filled.stoppedAtRow }
    filled.unsupportedFunctions.forEach((fn) => unsupported.add(fn))
    if (filled.volatileCalculated) summary.volatileCalculated = true
    formulaTextBySheet[si] = new Set(filled.formulaTextRefs)
  })
  summary.unsupportedFunctions = [...unsupported].sort()

  const notShown: string[] = []
  if ((summary.formulaText['range-too-large'] ?? 0) > 0) notShown.push(RANGE_CAP_LINE)
  const lost = new Set<string>()
  // The reader's own drawings line also covers charts, which have their own
  // notice; it is replaced below once the package says what else is there.
  let drawings = false
  for (const w of warnings) {
    if (w.code === 'UNSUPPORTED_PART' && w.partKind === 'drawing') {
      drawings = true
    } else if (w.code === 'UNSUPPORTED_PART') {
      const line = /VBA|macro/i.test(w.message) ? 'Macros in this workbook are not run.' : w.message
      if (!notShown.includes(line)) notShown.push(line)
    } else if (isDataLossWarning(w)) {
      lost.add(DATA_LOSS_WORDS[w.code] ?? 'some content')
    }
  }
  if (lost.size > 0) {
    // Said first, and plainly: what looks empty may not be, and results
    // calculated here may have used the missing values.
    console.error('Excel preview: the reader lost data from this workbook', warnings.filter((w) => isDataLossWarning(w)))
    notShown.unshift(
      `Parts of this workbook could not be read (${[...lost].join(', ')}), so some cells may look empty and results calculated in this preview may be wrong. Open the file in Excel to see all of it.`,
    )
  }

  options.signal?.throwIfAborted()

  // Piece 2, sheet by sheet, on piece 1's values.
  let charts: ChartPlacement[] = []
  let coloursStopped = false
  try {
    const parts = await readPackageParts(bytes)
    options.signal?.throwIfAborted()
    charts = parts.charts
    if (drawings && parts.otherDrawings) notShown.push(PICTURES_LINE)
    const filledBook = out.result()
    const undrawn = new Set<string>()
    const skipped = new Set<NoticeReason>()
    workbook.sheets.forEach((sheet, si) => {
      const rules = (parts.rules.get(sheet.name) ?? []).map((rule) => toColourRule(rule, parts.dxfs, workbook))
      rules.filter((rule) => !isDrawnRule(rule)).forEach((rule) => undrawn.add(ruleWords(rule)))
      // One time budget for formulas and colours (CA ruling 4.3): once it has
      // run out, this sheet and the ones after it get no colours.
      if (skipped.has('budget')) return
      const outOfTime = () => calculation.outOfTime()
      // The one deadline is read before each pass that colours (the cells,
      // then the rules), not only every CELLS_PER_BUDGET_CHECK cells inside
      // a pass: a sheet smaller than that would otherwise never see a budget
      // that has already run out. Only sheets with a rule to draw read it,
      // so a workbook with nothing to colour never says colouring stopped.
      const drawsColours = rules.some(isDrawnRule)
      const late = () => {
        if (!drawsColours || !outOfTime()) return false
        skipped.add('budget')
        return true
      }
      if (late()) return
      // Otherwise called for every sheet, rules or not, so the order read →
      // piece 1 → piece 2 holds for each; the cells are only gathered when
      // needed.
      const given = rules.length > 0 ? colourInput(filledBook.sheets[si].rows, rules, formulaTextBySheet[si], outOfTime) : undefined
      if (given === null) {
        skipped.add('budget')
        return
      }
      if (late()) return
      if (given?.blanksLeftOut) skipped.add('blanks')
      const colours: CellColours = applyColourRules(rules, given?.cells ?? [], {
        valueAt: given?.valueAt,
        onSkipped: (rule, why) => skipped.add(why === 'unavailable-operand' && rule.kind === 'colorScale' ? 'unavailable-scale' : why),
        outOfTime,
      })
      for (const [ref, paint] of Object.entries(colours)) {
        const at = decodeA1(ref)
        if (!at) continue
        out.set(si, at.row - 1, at.col - 1, painted(out.get(si, at.row - 1, at.col - 1), paint))
      }
    })
    if (undrawn.size > 0) notShown.push(`Some conditional formatting is not shown: ${[...undrawn].join(', ')}.`)
    for (const why of skipped) notShown.push(SKIP_TEXT[why])
    coloursStopped = skipped.has('budget')
  } catch (err) {
    // A closed preview is not a file problem.
    if (options.signal?.aborted) throw err
    // The workbook itself was read and is shown; only the extras failed.
    // Said on screen, never dropped (the cause stays on the console for a
    // bug report).
    console.error('Excel preview: colour rules and charts could not be read', err)
    notShown.push('Colour rules and charts in this workbook could not be read, so they are not shown.')
    // Not known whether the drawings were only charts: say it.
    if (drawings && !notShown.includes(PICTURES_LINE)) notShown.push(PICTURES_LINE)
  }

  return { workbook: out.result(), charts, notShown, formulas: summary, coloursStopped }
}
