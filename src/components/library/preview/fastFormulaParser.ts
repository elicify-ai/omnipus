// Types for the part of fast-formula-parser 1.0.19 the Excel preview uses
// (xlsxFormulaFill.ts). The package ships no types. Shapes are taken from
// its README and grammar/hooks.js at the pinned version; positions and
// references are 1-based, as the package uses them.
//
// A typed module, not an ambient `declare module`: an ambient file reaches
// only the TypeScript projects that include it, and the tests project reaches
// this code through the lazy import in OfficePreview without including src/.

// @ts-expect-error -- fast-formula-parser 1.0.19 ships no types; they are declared below.
import Untyped from 'fast-formula-parser'

export interface CellPosition {
  sheet: string
  row: number
  col: number
}
export interface RangePosition {
  sheet: string
  from: { row: number; col: number }
  to: { row: number; col: number }
}
export type ParserRef = CellPosition | RangePosition
export type ParserValue = number | string | boolean | null | FormulaError

export interface FormulaError extends Error {
  readonly error: string
}

export interface FormulaErrorConstructor {
  new (error: string, msg?: string, details?: unknown): FormulaError
  readonly DIV0: FormulaError
  readonly NA: FormulaError
  readonly NAME: FormulaError
  readonly NULL: FormulaError
  readonly NUM: FormulaError
  readonly REF: FormulaError
  readonly VALUE: FormulaError
}

export interface FormulaParserConfig {
  functions?: Record<string, (...args: never[]) => unknown>
  onCell?: (ref: CellPosition) => ParserValue
  onRange?: (ref: RangePosition) => ParserValue[][]
  onVariable?: (name: string, sheet: string) => ParserRef | null
}

export interface FormulaParser {
  parse(formula: string, position: CellPosition, allowReturnArray?: boolean): unknown
}

export interface FormulaParserConstructor {
  new (config?: FormulaParserConfig): FormulaParser
  readonly FormulaError: FormulaErrorConstructor
  readonly MAX_ROW: number
  readonly MAX_COLUMN: number
}

export const FormulaParser = Untyped as FormulaParserConstructor
