// Types for the part of fast-formula-parser 1.0.19 the Excel preview uses
// (xlsxFormulaFill.ts). The package ships no types. Shapes are taken from
// its README and grammar/hooks.js at the pinned version; positions and
// references are 1-based, as the package uses them.
declare module 'fast-formula-parser' {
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

  export class FormulaError extends Error {
    constructor(error: string, msg?: string, details?: unknown)
    readonly error: string
    static readonly DIV0: FormulaError
    static readonly NA: FormulaError
    static readonly NAME: FormulaError
    static readonly NULL: FormulaError
    static readonly NUM: FormulaError
    static readonly REF: FormulaError
    static readonly VALUE: FormulaError
  }

  export interface FormulaParserConfig {
    functions?: Record<string, (...args: never[]) => unknown>
    onCell?: (ref: CellPosition) => ParserValue
    onRange?: (ref: RangePosition) => ParserValue[][]
    onVariable?: (name: string, sheet: string) => ParserRef | null
  }

  export default class FormulaParser {
    constructor(config?: FormulaParserConfig)
    parse(formula: string, position: CellPosition, allowReturnArray?: boolean): unknown
    static readonly FormulaError: typeof FormulaError
    static readonly MAX_ROW: number
    static readonly MAX_COLUMN: number
  }
}
