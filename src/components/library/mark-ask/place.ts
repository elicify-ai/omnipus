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
 *  (limits.ts) before a place is formed. */
export function formatWordPlace(selectedText: string): string {
  return `Selected text: "${selectedText}"`
}
