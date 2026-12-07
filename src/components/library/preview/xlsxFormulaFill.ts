// Excel preview, our piece 1 (#2054 spec part X, X-5/X-6/X-7/X-18): fill in
// formula results the file does not store.
//
// An agent-written workbook (openpyxl and friends) stores a formula but no
// result, and react-xlsx-viewer never calculates: it would draw an empty cell
// with a "Not calculated" mark. This pass calculates those cells with
// fast-formula-parser before the viewer draws the workbook.
//
// It works on a small plain description of the workbook (XlsxWorkbookInput:
// sheets of { ref, formula, value } cells), so it runs in a unit test without
// the reader or a browser. xlsxPrepare.ts builds that description from the
// reader's workbook and writes the answers back.
//
// Rules this file keeps (each one is a spec requirement, not a style choice):
//   - A formula whose result the file stores keeps that result, untouched.
//   - Nothing is written anywhere: the answer is a new record of values.
//   - A cell we cannot calculate shows its formula text ("=XLOOKUP(...)"):
//     unsupported function, external reference, parse error, an error result,
//     a cycle, a dependency on any of those, or a cell past the budget stop.
//   - No formula can reach the network: functions that fetch (WEBSERVICE and
//     the like) are refused before parsing and overridden in the parser too.
//   - Ranges are clamped to the sheet's used range, so SUM(A:A) reads the
//     rows the sheet has, not 1,048,576 of them.
//   - A wall-clock budget stops the pass, checked between formulas and
//     inside range reads and dependency chains, so one big formula cannot run
//     past it. The stop is made at a row boundary: every formula from the
//     start of the row where time ran out shows its formula text, and the
//     result says which row that is. A range too large to read within reason
//     (MAX_RANGE_CELLS) shows formula text instead of being read.
//   - One calculation per workbook (createWorkbookCalculation): every cell is
//     calculated at most once, whichever sheet asks first, so a cell that
//     refers to another sheet's RAND() shows the same number as that cell.
//   - A 1904-date-system workbook: formulas using date functions show their
//     formula text, because the parser works in the 1900 system only and its
//     answer would be a plausible but wrong date (1,462 days off).
//   - Volatile functions (NOW, TODAY, RAND, RANDBETWEEN) are calculated at
//     preview time; their values are never stored (nothing is ever stored).
//     The result says when one was calculated (volatileCalculated), so a
//     picture of it is never kept for a later preview (#2054 AD-9).

import { FormulaParser } from './fastFormulaParser'
import type { CellPosition, ParserRef, ParserValue, RangePosition } from './fastFormulaParser'

/** Default calculation budget. Measured on the 60,000-row fixture; the
 *  stage-1 gate re-measures it on real files (spec X-18). */
export const FORMULA_BUDGET_MS = 3000

/** Deepest chain of not-yet-calculated formulas one parse may wait on. Each
 *  level needs its own parser instance (the parser is not re-entrant), so the
 *  chain is bounded. A deeper chain is not an error: its deepest cell is
 *  calculated first on its own, and the waiting cell is tried again (see
 *  calculateDeep), so only the time budget can stop a long chain. Kept small
 *  because building a parser is slow (about 35 ms each, measured): with 64
 *  levels one deep chain spent 2.2 s of the 3 s budget on parsers, with 16
 *  it takes 0.4 s. */
export const MAX_DEPENDENCY_DEPTH = 16

/** Largest range one formula reference may read (rows x columns after the
 *  used-range clamp). The parser needs the whole range as one array, so a
 *  bigger one would hold the page before any budget check could stop it. */
export const MAX_RANGE_CELLS = 4_000_000

/** Date and time functions whose answer depends on the workbook's date
 *  system. fast-formula-parser 1.0.19 knows the 1900 system only. */
export const DATE_SYSTEM_FUNCTIONS: readonly string[] = [
  'DATE', 'DATEDIF', 'DATEVALUE', 'DAY', 'DAYS', 'DAYS360', 'EDATE', 'EOMONTH', 'HOUR', 'ISOWEEKNUM', 'MINUTE',
  'MONTH', 'NETWORKDAYS', 'NETWORKDAYS.INTL', 'NOW', 'SECOND', 'TEXT', 'TIME', 'TIMEVALUE', 'TODAY', 'WEEKDAY',
  'WEEKNUM', 'WORKDAY', 'WORKDAY.INTL', 'YEAR', 'YEARFRAC',
]

/** Functions that could fetch or call outside the workbook (chief ruling 5,
 *  X-7). Never evaluated. Of these, fast-formula-parser 1.0.19 implements
 *  only WEBSERVICE; the rest are listed so a later parser version cannot
 *  start running them unnoticed. */
export const EXCLUDED_FUNCTIONS: readonly string[] = ['WEBSERVICE', 'RTD', 'CALL', 'REGISTER.ID', 'IMAGE', 'STOCKHISTORY', 'DDE']

/** Functions whose answer changes from one calculation to the next (the
 *  time or a random number). A preview that calculated one of them shows a
 *  value of that moment, so its picture must not be reused (#2054 AD-9). */
export const VOLATILE_FUNCTIONS: readonly string[] = ['NOW', 'TODAY', 'RAND', 'RANDBETWEEN']

export type XlsxScalar = number | string | boolean

/** One non-empty cell. */
export interface XlsxCellInput {
  /** A1-style address within its sheet. */
  ref: string
  /** The formula, with or without the leading "=". */
  formula?: string
  /** The stored value; for a formula cell, the result the file stores. */
  value?: XlsxScalar | null
  /** A stored error value such as "#DIV/0!" (a stored result too). */
  error?: string
  /** The cell holds a value no formula here can use (e.g. a date object). */
  opaque?: boolean
  /** The range of an array formula this cell anchors. */
  arrayRef?: string
}

export interface XlsxSheetInput {
  name: string
  cells: XlsxCellInput[]
  /** The used range: rows and columns from A1. Whole-column and whole-row
   *  ranges are clamped to it. */
  usedRows: number
  usedCols: number
  /** Names defined for this sheet only: name -> reference. */
  definedNames?: Record<string, string>
}

export interface XlsxWorkbookInput {
  sheets: XlsxSheetInput[]
  /** Workbook-wide defined names: name -> reference, e.g. "'Other Data'!$B$2". */
  definedNames?: Record<string, string>
  /** The workbook uses the 1904 date system (workbookPr/@date1904). */
  date1904?: boolean
}

export interface FormulaFillOptions {
  /** Wall-clock budget in milliseconds, for the whole calculation (all
   *  sheets of one createWorkbookCalculation). Default FORMULA_BUDGET_MS. */
  budgetMs?: number
  /** Clock for the budget, in milliseconds. Default performance.now. */
  clock?: () => number
  /** Called once for every formula cell this pass calculates (any sheet). */
  onComputed?: (ref: string, sheet: string) => void
  /** fillMissingFormulaResults only: fill the sheet within this calculation
   *  (createWorkbookCalculation over the same input), sharing its results and
   *  its budget; budgetMs, clock and onComputed are then the calculation's. */
  calculation?: WorkbookCalculation
}

export type FormulaTextReason =
  | 'unsupported-function'
  | 'excluded-function'
  | 'external-reference'
  | 'parse-error'
  | 'error-result'
  | 'cycle'
  | 'dependency'
  | 'too-deep'
  | 'array-formula'
  | 'date-system'
  | 'range-too-large'
  | 'budget'

export interface FormulaFillResult {
  /** Calculated results of the sheet's formula cells that stored none, by ref. */
  values: Record<string, XlsxScalar>
  /** Formula cells of the sheet that show their formula text instead. */
  formulaTextRefs: string[]
  /** Why each of those shows its formula text. */
  reasons: Record<string, FormulaTextReason>
  /** The row (1-based) where the budget stopped the pass, when it did. */
  stoppedAtRow?: number
  /** Function names the parser does not implement, as found so far in this
   *  calculation (gate list, X-18). */
  unsupportedFunctions: string[]
  /** True once this calculation (any sheet, so far) has calculated a formula
   *  that uses a volatile function (VOLATILE_FUNCTIONS). */
  volatileCalculated: boolean
}

/** One workbook's calculation: shared results, one budget for all sheets. */
export interface WorkbookCalculation {
  /** Calculates the formula cells of one sheet that store no result. */
  fillSheet(sheetName: string): FormulaFillResult
  /** True once the workbook's time budget has run out (it reads the clock).
   *  The budget starts with the first fillSheet; later passes over the
   *  workbook, such as the colour rules, share it. */
  outOfTime(): boolean
}

class Uncomputable extends Error {
  constructor(readonly reason: FormulaTextReason) {
    super(reason)
  }
}

type CellState = { kind: 'computing' } | { kind: 'done'; value: XlsxScalar } | { kind: 'failed'; reason: FormulaTextReason }

interface SheetIndex {
  name: string
  input: XlsxSheetInput
  cells: Map<number, XlsxCellInput>
}

const STRING_LITERAL = /"(?:[^"]|"")*"/g
const FUNCTION_CALL = /(?:^|[^A-Za-z0-9_.$])((?:_xlfn\.|_xlws\.)?[A-Za-z][A-Za-z0-9_.]*)\s*\(/g
// [1]Sheet1!A1 or '[Book.xlsx]Sheet'!A1 or a path-qualified book.
const EXTERNAL_REF = /\[[^\]]*\]/
const A1 = /^\$?([A-Za-z]{1,3})\$?(\d+)$/
const DEFINED_NAME_REF =
  /^(?:'((?:[^']|'')+)'|([^!'[\]]+))?!?\$?([A-Za-z]{1,3})\$?(\d+)(?::\$?([A-Za-z]{1,3})\$?(\d+))?$/
const COLS = 16_384

function colNumber(letters: string): number {
  let n = 0
  for (const ch of letters.toUpperCase()) n = n * 26 + (ch.charCodeAt(0) - 64)
  return n
}

/** "B11" -> { row: 11, col: 2 } (1-based), or null. */
export function decodeA1(ref: string): { row: number; col: number } | null {
  const m = A1.exec(ref.trim())
  return m ? { row: Number(m[2]), col: colNumber(m[1]) } : null
}

const keyOf = (row: number, col: number) => row * COLS + col

function bareFormula(formula: string): string {
  return formula.startsWith('=') ? formula.slice(1) : formula
}

/** A formula cell with no stored result. */
export function isMissingResult(cell: XlsxCellInput | undefined): cell is XlsxCellInput & { formula: string } {
  return (
    cell !== undefined &&
    typeof cell.formula === 'string' &&
    bareFormula(cell.formula).length > 0 &&
    (cell.value === undefined || cell.value === null) &&
    cell.error === undefined &&
    !cell.opaque
  )
}

/** The text shown in place of a result we cannot calculate. */
export function formulaDisplayText(formula: string): string {
  return `=${bareFormula(formula).replace(/_xl(?:fn|ws)\./gi, '')}`
}

function functionNames(formula: string): string[] {
  const names: string[] = []
  const bare = formula.replace(STRING_LITERAL, '""')
  for (const m of bare.matchAll(FUNCTION_CALL)) {
    names.push(m[1].replace(/^_xl(?:fn|ws)\./i, '').toUpperCase())
  }
  return names
}

// The cell index of a workbook description, built once per description.
const indexCache = new WeakMap<XlsxWorkbookInput, Map<string, SheetIndex>>()

function indexWorkbook(input: XlsxWorkbookInput): Map<string, SheetIndex> {
  const cached = indexCache.get(input)
  if (cached) return cached
  const out = new Map<string, SheetIndex>()
  for (const sheet of input.sheets) {
    const cells = new Map<number, XlsxCellInput>()
    for (const cell of sheet.cells) {
      const at = decodeA1(cell.ref)
      if (at) cells.set(keyOf(at.row, at.col), cell)
    }
    out.set(sheet.name.toLowerCase(), { name: sheet.name, input: sheet, cells })
  }
  indexCache.set(input, out)
  return out
}

// Building a fast-formula-parser is expensive (about 300 ms for the first one,
// measured in node), so parsers are built once per nesting level and reused by
// every call. Each parser's callbacks reach the cells through the context of
// the level's current call, which is set for the duration of one parse.
interface ParserContext {
  onCell(ref: CellPosition): ParserValue
  onRange(ref: RangePosition): ParserValue[][]
  onVariable(name: string, currentSheet: string): ParserRef | null
}

interface SharedParser {
  parser: FormulaParser
  context: ParserContext | null
}

const sharedParsers: SharedParser[] = []
let sharedKnownFunctions: Set<string> | null = null

function activeContext(slot: SharedParser): ParserContext {
  if (!slot.context) throw new Error('fast-formula-parser called back outside a parse')
  return slot.context
}

function parserSlot(level: number): SharedParser {
  let slot = sharedParsers[level]
  if (!slot) {
    const created: SharedParser = { parser: undefined as unknown as FormulaParser, context: null }
    const refuse = () => {
      throw new Uncomputable('excluded-function')
    }
    created.parser = new FormulaParser({
      onCell: (ref: CellPosition) => activeContext(created).onCell(ref),
      onRange: (ref: RangePosition) => activeContext(created).onRange(ref),
      onVariable: (name: string, sheet: string) => activeContext(created).onVariable(name, sheet),
      // Defence in depth behind the text check in evaluate(): even if a
      // fetch-capable name slipped past it, these never run.
      functions: Object.fromEntries(EXCLUDED_FUNCTIONS.map((n) => [n, refuse])),
    })
    sharedParsers[level] = created
    slot = created
  }
  return slot
}

/** The parser of one nesting level, bound to `context` while it parses. */
function sharedParser(level: number, context: ParserContext): Pick<FormulaParser, 'parse'> {
  return {
    parse(formula: string, position: CellPosition) {
      const slot = parserSlot(level)
      const previous = slot.context
      slot.context = context
      try {
        return slot.parser.parse(formula, position)
      } finally {
        slot.context = previous
      }
    },
  }
}

function knownFunctionNames(): Set<string> {
  sharedKnownFunctions ??= new Set(Object.keys((parserSlot(0).parser as unknown as { functions: object }).functions))
  return sharedKnownFunctions
}

/**
 * Calculates the formula cells of one sheet that store no result. Formulas on
 * other sheets are calculated too when this sheet's formulas need them. Pure:
 * the input is not changed; the answer is a new record. For several sheets of
 * one workbook use createWorkbookCalculation, so they share results.
 */
export function fillMissingFormulaResults(
  input: XlsxWorkbookInput,
  sheetName: string,
  options: FormulaFillOptions = {},
): FormulaFillResult {
  return (options.calculation ?? createWorkbookCalculation(input, options)).fillSheet(sheetName)
}

/** Keeps the first few unexpected failures on the console, with where they
 *  happened; the cell still shows its formula text (X-6). */
const MAX_LOGGED_FAILURES = 5

/** The errors fast-formula-parser's grammar (chevrotain) throws for a formula
 *  it cannot read, such as "=SUM(B2:": the formula's fault, not a bug. */
const UNREADABLE_FORMULA_ERRORS: ReadonlySet<string> = new Set([
  'NoViableAltException',
  'MismatchedTokenException',
  'EarlyExitException',
  'NotAllInputParsedException',
])

function isUnreadableFormula(err: Error): boolean {
  return err instanceof SyntaxError || UNREADABLE_FORMULA_ERRORS.has(err.name)
}

/** Reasons a referenced cell passes up unchanged instead of turning the
 *  waiting cell into a dependency failure. */
const PASS_THROUGH: ReadonlySet<FormulaTextReason> = new Set<FormulaTextReason>(['cycle', 'budget', 'too-deep'])

/** One formula cell without a stored result, where it is. */
interface PendingCell {
  sheet: SheetIndex
  row: number
  col: number
  cell: XlsxCellInput & { formula: string }
}

/**
 * One calculation for a whole workbook: each missing result is calculated at
 * most once, whichever sheet needs it first, under one budget for all sheets.
 */
export function createWorkbookCalculation(input: XlsxWorkbookInput, options: FormulaFillOptions = {}): WorkbookCalculation {
  const budgetMs = options.budgetMs ?? FORMULA_BUDGET_MS
  const clock = options.clock ?? (() => performance.now())

  const sheets = indexWorkbook(input)
  const state = new Map<string, CellState>()
  const stateKey = (sheet: SheetIndex, row: number, col: number) => `${sheet.name}\u0000${keyOf(row, col)}`
  const unsupported = new Set<string>()
  let volatileCalculated = false
  let loggedFailures = 0

  // The budget starts with the first sheet's calculation; once it has run
  // out, it stays out for every later sheet.
  let start: number | null = null
  let outOfTime = false
  function budgetSpent(): boolean {
    if (!outOfTime && start !== null && clock() - start > budgetMs) outOfTime = true
    return outOfTime
  }
  function checkBudget(): void {
    if (budgetSpent()) throw new Uncomputable('budget')
  }

  let depth = 0
  // The cell where the last chain grew too deep, for calculateDeep.
  let tooDeepAt: PendingCell | null = null

  function sheetOf(name: string | undefined): SheetIndex {
    const s = name === undefined || name === null ? undefined : sheets.get(String(name).toLowerCase())
    if (!s) throw new Uncomputable('dependency')
    return s
  }

  function parserValue(sheet: SheetIndex, row: number, col: number): ParserValue {
    const cell = sheet.cells.get(keyOf(row, col))
    if (cell === undefined) return null
    if (isMissingResult(cell)) {
      try {
        return evaluate(sheet, row, col, cell)
      } catch (err) {
        // A referenced cell that cannot be calculated makes this one a
        // dependency failure; a cycle, the budget stop and a too-deep chain
        // (retried by calculateDeep) keep their reason.
        if (err instanceof Uncomputable && !PASS_THROUGH.has(err.reason)) throw new Uncomputable('dependency')
        throw err
      }
    }
    if (cell.opaque) throw new Uncomputable('dependency')
    if (cell.error !== undefined) return new FormulaParser.FormulaError(cell.error)
    return cell.value ?? null
  }

  function onCell(ref: CellPosition): ParserValue {
    return parserValue(sheetOf(ref.sheet), ref.row, ref.col)
  }

  function onRange(ref: RangePosition): ParserValue[][] {
    const sheet = sheetOf(ref.sheet)
    const lastRow = Math.min(ref.to.row, sheet.input.usedRows)
    const lastCol = Math.min(ref.to.col, sheet.input.usedCols)
    const toRow = Math.max(lastRow, ref.from.row)
    const toCol = Math.max(lastCol, ref.from.col)
    if ((toRow - ref.from.row + 1) * (toCol - ref.from.col + 1) > MAX_RANGE_CELLS) throw new Uncomputable('range-too-large')
    const out: ParserValue[][] = []
    let read = 0
    for (let r = ref.from.row; r <= toRow; r++) {
      const line: ParserValue[] = []
      for (let c = ref.from.col; c <= toCol; c++) {
        // The clock is read now and then, not per cell: reading it costs
        // more than reading a cell.
        if (++read % 4096 === 0) checkBudget()
        line.push(r <= lastRow && c <= lastCol ? parserValue(sheet, r, c) : null)
      }
      out.push(line)
    }
    return out
  }

  function onVariable(name: string, currentSheet: string): ParserRef | null {
    const wanted = name.toLowerCase()
    const pick = (names: Record<string, string> | undefined) =>
      names ? Object.entries(names).find(([n]) => n.toLowerCase() === wanted)?.[1] : undefined
    const ref = pick(sheets.get(currentSheet.toLowerCase())?.input.definedNames) ?? pick(input.definedNames)
    if (ref === undefined) return null
    const m = DEFINED_NAME_REF.exec(ref.trim())
    if (!m) return null
    const refSheetName = m[1] !== undefined ? m[1].replace(/''/g, "'") : m[2]
    const sheet = sheets.get((refSheetName ?? currentSheet).toLowerCase())
    if (!sheet) return null
    const from = { row: Number(m[4]), col: colNumber(m[3]) }
    if (m[5] === undefined) return { sheet: sheet.name, ...from }
    return { sheet: sheet.name, from, to: { row: Number(m[6]), col: colNumber(m[5]) } }
  }

  const context: ParserContext = { onCell, onRange, onVariable }
  const parserAt = (level: number) => sharedParser(level, context)

  function evaluate(sheet: SheetIndex, row: number, col: number, cell: XlsxCellInput & { formula: string }): XlsxScalar {
    const k = stateKey(sheet, row, col)
    const st = state.get(k)
    if (st?.kind === 'done') return st.value
    if (st?.kind === 'computing') throw new Uncomputable('cycle')
    if (st?.kind === 'failed') throw new Uncomputable('dependency')

    const fail = (reason: FormulaTextReason): never => {
      state.set(k, { kind: 'failed', reason })
      throw new Uncomputable(reason)
    }

    const formula = bareFormula(cell.formula)
    if (cell.arrayRef !== undefined && !isSingleCellRange(cell.arrayRef, cell.ref)) fail('array-formula')
    if (EXTERNAL_REF.test(formula.replace(STRING_LITERAL, '""'))) fail('external-reference')

    const known = knownFunctionNames()
    const used = functionNames(formula)
    for (const fn of used) {
      if (EXCLUDED_FUNCTIONS.includes(fn)) fail('excluded-function')
      if (!known.has(fn)) {
        unsupported.add(fn)
        fail('unsupported-function')
      }
    }
    if (input.date1904 && used.some((fn) => DATE_SYSTEM_FUNCTIONS.includes(fn))) fail('date-system')
    if (depth >= MAX_DEPENDENCY_DEPTH) {
      // Not a property of this cell (N1): nothing is cached, so the cell is
      // calculated when calculateDeep starts it on its own.
      tooDeepAt ??= { sheet, row, col, cell }
      throw new Uncomputable('too-deep')
    }
    checkBudget()

    if (used.some((fn) => VOLATILE_FUNCTIONS.includes(fn))) volatileCalculated = true
    state.set(k, { kind: 'computing' })
    let result: unknown
    depth++
    try {
      result = parserAt(depth - 1).parse(formula, { sheet: sheet.name, row, col })
    } catch (err) {
      // The parser wraps whatever was thrown inside it (including our own
      // Uncomputable from a dependency) into its own error; keep our reason
      // when it is there.
      const inner = (err as { details?: unknown }).details
      const ours = inner instanceof Uncomputable ? inner : err instanceof Uncomputable ? err : null
      if (ours?.reason === 'budget' || ours?.reason === 'too-deep') {
        // Not a property of this cell: after the budget stop it shows
        // formula text as past the stop; after a too-deep chain calculateDeep
        // tries it again once the deeper cell has its value.
        state.delete(k)
        throw ours
      }
      const notImplemented = /Function (\S+) is not implemented/.exec(err instanceof Error ? err.message : '')
      if (notImplemented) {
        unsupported.add(notImplemented[1].toUpperCase())
        fail('unsupported-function')
      }
      if (ours) fail(ours.reason)
      // Anything else that is not the parser's own formula error or a
      // formula it cannot read is a fault in the parser or in this file: the
      // cell shows its formula text (X-6), and the cause stays on the console
      // for a bug report.
      const cause = inner instanceof Error ? inner : err
      if (!(cause instanceof FormulaParser.FormulaError) && cause instanceof Error && !isUnreadableFormula(cause) && loggedFailures < MAX_LOGGED_FAILURES) {
        loggedFailures++
        console.error(`Excel preview: calculating ${sheet.name}!${cell.ref} failed unexpectedly`, cause)
      }
      fail('parse-error')
    } finally {
      depth--
    }

    let value: XlsxScalar
    if (result === null || result === undefined) value = 0
    else if (typeof result === 'number' || typeof result === 'string' || typeof result === 'boolean') value = result
    else return fail('error-result')

    state.set(k, { kind: 'done', value })
    options.onComputed?.(cell.ref, sheet.name)
    return value
  }

  /**
   * Calculates one cell however long its chain of uncalculated formulas is
   * (N1). When the chain grows deeper than the parsers allow, the cell where
   * it stopped is calculated first on its own, then the waiting cell is tried
   * again; nothing is cached as failed on the way. Coming back to a cell that
   * is already waiting means the chain loops: that cell fails as a cycle.
   * Throws the cell's own Uncomputable (its failure is cached in `state`) or
   * the budget stop.
   */
  function calculateDeep(first: PendingCell): void {
    const waiting: PendingCell[] = [first]
    const waitingKeys = new Set([stateKey(first.sheet, first.row, first.col)])
    while (waiting.length > 0) {
      const next = waiting[waiting.length - 1]
      tooDeepAt = null
      try {
        evaluate(next.sheet, next.row, next.col, next.cell)
      } catch (err) {
        if (!(err instanceof Uncomputable) || err.reason === 'budget') throw err
        if (err.reason === 'too-deep') {
          const deeper = tooDeepAt as PendingCell | null
          if (deeper === null) throw new Error('Excel preview: a too-deep chain did not say where it stopped', { cause: err })
          const k = stateKey(deeper.sheet, deeper.row, deeper.col)
          if (waitingKeys.has(k)) state.set(k, { kind: 'failed', reason: 'cycle' })
          else {
            waiting.push(deeper)
            waitingKeys.add(k)
          }
          continue
        }
        // Any other reason is cached for that cell; the cell waiting on it
        // sees the failure when it is tried again.
        if (waiting.length === 1) throw err
      }
      waitingKeys.delete(stateKey(next.sheet, next.row, next.col))
      waiting.pop()
    }
  }

  function fillSheet(sheetName: string): FormulaFillResult {
    const target = sheets.get(sheetName.toLowerCase())
    if (!target) throw new Error(`fillMissingFormulaResults: no sheet named "${sheetName}"`)

    // The sheet's formula cells without a stored result, top to bottom.
    const pending: Array<{ row: number; col: number; cell: XlsxCellInput & { formula: string } }> = []
    for (const cell of target.input.cells) {
      if (!isMissingResult(cell)) continue
      const at = decodeA1(cell.ref)
      if (at) pending.push({ ...at, cell })
    }
    pending.sort((a, b) => a.row - b.row || a.col - b.col)

    // The budget covers calculation, not indexing and ordering the cells.
    start ??= clock()

    let stoppedAtRow: number | undefined
    for (const { row, col, cell } of pending) {
      try {
        checkBudget()
        calculateDeep({ sheet: target, row, col, cell })
      } catch (err) {
        // Not swallowed: a failure is in `state` and becomes visible formula
        // text below. Anything that is not our own signal is a bug in this
        // file or the parser and must surface.
        if (!(err instanceof Uncomputable)) throw err
        if (err.reason === 'budget') {
          // Stop at the start of this row: cells already calculated in it are
          // shown as formula text too, so the split is a clean row boundary.
          stoppedAtRow = row
          break
        }
      }
    }

    const values: Record<string, XlsxScalar> = {}
    const formulaTextRefs: string[] = []
    const reasons: Record<string, FormulaTextReason> = {}
    for (const { row, col, cell } of pending) {
      const st = state.get(stateKey(target, row, col))
      if (st?.kind === 'done' && (stoppedAtRow === undefined || row < stoppedAtRow)) {
        values[cell.ref] = st.value
        continue
      }
      formulaTextRefs.push(cell.ref)
      reasons[cell.ref] = st?.kind === 'failed' ? st.reason : 'budget'
    }

    return { values, formulaTextRefs, reasons, stoppedAtRow, unsupportedFunctions: [...unsupported].sort(), volatileCalculated }
  }

  return { fillSheet, outOfTime: budgetSpent }
}

function isSingleCellRange(range: string, self: string): boolean {
  const [from, to] = range.replace(/\$/g, '').toUpperCase().split(':')
  const me = self.replace(/\$/g, '').toUpperCase()
  return from === me && (to === undefined || to === me)
}
