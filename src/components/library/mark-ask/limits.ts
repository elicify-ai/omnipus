// limits — the pre-capture limits of mark-and-ask (#2054 stage 4,
// part-stage4.md M-10, AS-M7, M-B8). Checked when a mark is taken, before
// anything is sent; "may not exceed" means the limit itself is allowed.

/** Excel: the most cells one ask may mark. The spec fixes it between 2,000
 *  and 10,000 and leaves the final tune to the stage gate. */
export const EXCEL_CELL_LIMIT = 10_000

/** Word: the most characters one ask may mark (pinned by the spec). */
export const WORD_SELECTION_CHAR_LIMIT = 5_000

export const EXCEL_TOO_LARGE_MESSAGE = `This selection is too large for one ask. Mark at most ${EXCEL_CELL_LIMIT.toLocaleString('en-US')} cells.`
export const WORD_TOO_LONG_MESSAGE = `This selection is too long for one ask. Mark at most ${WORD_SELECTION_CHAR_LIMIT.toLocaleString('en-US')} characters.`

const CELL = /^\$?([A-Za-z]{1,3})\$?(\d{1,7})$/

function columnNumber(letters: string): number {
  let n = 0
  for (const ch of letters.toUpperCase()) n = n * 26 + (ch.charCodeAt(0) - 64)
  return n
}

function parseCell(ref: string): { col: number; row: number } | null {
  const m = CELL.exec(ref.trim())
  if (!m) return null
  return { col: columnNumber(m[1]), row: Number(m[2]) }
}

/** Cells in an inclusive A1-style range ("B2:F11" = 50, "B2" = 1). Returns
 *  NaN for a range it cannot read, which every limit check treats as too
 *  large (fail closed). */
export function countRangeCells(range: string): number {
  const parts = range.split(':')
  if (parts.length < 1 || parts.length > 2) return Number.NaN
  const a = parseCell(parts[0])
  const b = parts.length === 2 ? parseCell(parts[1]) : a
  if (!a || !b) return Number.NaN
  return (Math.abs(b.col - a.col) + 1) * (Math.abs(b.row - a.row) + 1)
}

export function isExcelSelectionTooLarge(range: string): boolean {
  const cells = countRangeCells(range)
  return !(cells <= EXCEL_CELL_LIMIT)
}

/** `length` is the selection's character count; a string counts its own. */
export function isWordSelectionTooLong(selection: string | number): boolean {
  const length = typeof selection === 'number' ? selection : selection.length
  return length > WORD_SELECTION_CHAR_LIMIT
}
