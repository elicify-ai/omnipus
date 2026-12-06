// place — the place-line vocabulary of mark-and-ask (#2054 stage 4,
// part-stage4.md M-9). The place is what the viewer itself reported, carried
// verbatim: no normalisation, no case change, no number formatting. These
// lines are fact-shaped so the agent can read them without guesswork.

/** Excel: `Sheet "Sales", cells B2:F11`. */
export function formatExcelPlace(sheet: string, range: string): string {
  return `Sheet "${sheet}", cells ${range}`
}

/** PowerPoint: `Slide 4, shape id 12`. The id is the one the agent's
 *  PowerPoint tool sees (the file's own shape id), carried as given. */
export function formatPptxPlace(slide: number, shapeId: number | string): string {
  return `Slide ${slide}, shape id ${shapeId}`
}

/** Word: the selection itself, quoted. The caller enforces the length cap
 *  (limits.ts) before a place is formed. Line breaks and whitespace runs
 *  become one space: the place line is a single-line field, which would
 *  otherwise drop the breaks and glue paragraphs together
 *  ("reportThis document"). */
export function formatWordPlace(selectedText: string): string {
  return `Selected text: "${selectedText.replace(/\s+/g, ' ').trim()}"`
}

/** The most characters of surrounding Word text kept on each side. */
export const WORD_CONTEXT_CHARS = 200

/** Word context line: the text just before and after the selection, with the
 *  selection between [[ ]] (plain characters every font draws), so a phrase that occurs more than once in the
 *  document is still found at the right place (no picture, founder Q136).
 *  Whitespace runs collapse to one space; each side is cut to
 *  WORD_CONTEXT_CHARS, marked with "…" where it was cut. Empty when there is
 *  no text on either side. */
export function formatWordContext(before: string, selected: string, after: string): string {
  const squash = (s: string) => s.replace(/\s+/g, ' ')
  let b = squash(before).trimStart()
  let a = squash(after).trimEnd()
  if (b.length > WORD_CONTEXT_CHARS) b = `…${b.slice(b.length - WORD_CONTEXT_CHARS)}`
  if (a.length > WORD_CONTEXT_CHARS) a = `${a.slice(0, WORD_CONTEXT_CHARS)}…`
  if (b.trim() === '' && a.trim() === '') return ''
  return `"${b}[[${squash(selected)}]]${a}"`
}

/** The most characters of marked content (cell values, shape text) one ask
 *  carries; longer content is cut and says so. */
export const MARK_CONTENT_MAX = 8_000

/** The marked content as plain text, cut to MARK_CONTENT_MAX with a visible
 *  note (Chief Architect, Q136: the marked content travels as text). */
export function capMarkedContent(text: string): string {
  if (text.length <= MARK_CONTENT_MAX) return text
  return `${text.slice(0, MARK_CONTENT_MAX)}\n… (cut at ${MARK_CONTENT_MAX.toLocaleString('en-US')} characters)`
}

/** Excel: the marked cells' displayed values, one line per row, cells
 *  separated by " | " (an empty cell stays empty between separators). */
export function formatExcelContent(values: ReadonlyArray<ReadonlyArray<string>>): string {
  return capMarkedContent(values.map((row) => row.join(' | ')).join('\n'))
}

/** PowerPoint context line: the shape's name as the file carries it. */
export function formatPptxContext(shapeName: string): string {
  const name = shapeName.trim()
  return name ? `shape name "${name}"` : ''
}
