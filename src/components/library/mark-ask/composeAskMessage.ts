// composeAskMessage — the text of a mark-and-ask chat message (#2054 stage 4,
// part-stage4.md M-9 / M-B6). One fixed shape:
//
//   File: <workspace-relative path, exactly as LibraryEntry.path carries it>
//   Place: <place line>
//   Context: <optional: text that pins the place down>
//   Content:
//   > <optional: the marked content itself, one quoted line per line>
//
//   <the person's request, verbatim>
//
//   [<constant note that names the place again>]
//
// The labelled lines are `Label: value` so the agent reads them without
// guesswork. The same input always gives the same message, whatever model
// answers it.
//
// No picture (founder, Q136, 3 Dec 10:54Z; Chief Architect 10:59Z): the text
// is enough for the agent — the path, the exact place (sheet and cells, slide
// and shape id, or the selected Word text with the text around it) and the
// marked content itself (cell values, the shape's text; for Word the place
// line already quotes it). The note says nothing about an image and never
// claims one was sent or arrived (M-B6).

export interface AskMessageInput { // not-wire-format: local input of the message builder
  /** LibraryEntry.path: workspace-relative, forward slashes. */
  path: string
  /** The place line (place.ts vocabulary), as the person left it. */
  place: string
  /** Optional context line (place.ts: formatWordContext / formatPptxContext). */
  context?: string
  /** Optional marked content as text (place.ts: formatExcelContent, or the
   *  shape's text capped by capMarkedContent). */
  content?: string
  /** The person's request, verbatim. */
  request: string
}

export function composeAskMessage({ path, place, context, content, request }: AskMessageInput): string {
  const contextLine = context ? `\nContext: ${context}` : ''
  const contentBlock = content ? `\nContent:\n${content.split('\n').map((line) => `> ${line}`).join('\n')}` : ''
  const note = `[Marked in the Library preview: ${place}. Open the file at the path above with your file tools and find that place before you change anything.]`
  return `File: ${path}\nPlace: ${place}${contextLine}${contentBlock}\n\n${request}\n\n${note}`
}
