// The Excel preview's selection as the mark-and-ask layer takes it (#2054
// stage 4, seams-for-a1-a2.md "A2 — XlsxPreview"): the sheet's name as the
// file has it, the range in A1 form, and the displayed text of its cells, row
// by row. The text is what the viewer draws (the same formatter and locale),
// so the ask quotes what the person saw.
//
// Pure apart from building the render model, so it runs in a unit test.

import { encodeRange } from 'javascript-excel'
import type { Cell, Workbook } from 'javascript-excel'
import { formatCell } from 'javascript-excel/format'
import { createRenderSheet, renderCell } from 'javascript-excel/render'
import type { RangeRef, RenderSheet } from 'javascript-excel/render'
import { EXCEL_CELL_LIMIT } from '@/components/library/mark-ask/limits'

export interface ExcelMark {
  sheet: string
  range: string
  /** Absent when the range is over EXCEL_CELL_LIMIT: the ask is refused then
   *  anyway, so no huge array is built. */
  values?: string[][]
}

/** The locale react-xlsx-viewer 1.0.0 formats with when given none. */
export function viewerLocale(): string {
  return (typeof navigator !== 'undefined' && navigator.language) || 'en-US'
}

/** The render model of one sheet, formatted as the viewer formats it. */
export function displaySheet(workbook: Workbook<Cell>, sheet: number, locale: string = viewerLocale()): RenderSheet {
  return createRenderSheet(workbook, sheet, { format: formatCell, locale })
}

/** One selected range (0-based, inclusive) as a mark. */
export function excelMark(display: RenderSheet, range: RangeRef): ExcelMark {
  const start = { row: Math.min(range.start.row, range.end.row), col: Math.min(range.start.col, range.end.col) }
  const end = { row: Math.max(range.start.row, range.end.row), col: Math.max(range.start.col, range.end.col) }
  // encodeRange writes a one-cell range as the cell ("B2").
  const mark: ExcelMark = { sheet: display.name, range: encodeRange({ start, end }) }
  if ((end.row - start.row + 1) * (end.col - start.col + 1) > EXCEL_CELL_LIMIT) return mark
  const values: string[][] = []
  for (let r = start.row; r <= end.row; r++) {
    const line: string[] = []
    // A cell covered by a merge draws nothing, so it reads as empty.
    for (let c = start.col; c <= end.col; c++) line.push(renderCell(display, r, c)?.text ?? '')
    values.push(line)
  }
  mark.values = values
  return mark
}
