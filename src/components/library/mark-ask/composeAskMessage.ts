// composeAskMessage — the text of a mark-and-ask chat message (#2054 stage 4,
// part-stage4.md M-9 / M-B6). One fixed shape:
//
//   File: <workspace-relative path, exactly as LibraryEntry.path carries it>
//   Place: <place line>
//
//   <the person's request, verbatim>
//
//   [<constant note that names the place again>]
//
// The file and place lines are `Label: value` so the agent reads them without
// guesswork. The same input always gives the same message, whatever model
// answers it.
//
// The picture of the marked area is out of stage 4 until the founder decides
// (Chief Architect ruling, Q136), so the note says nothing about an image: it
// must never claim one was sent or arrived. If the picture is added later, the
// note gains the annotate flow's conditional wording (browserAnnotate.ts),
// never an arrival claim.

export interface AskMessageInput { // not-wire-format: local input of the message builder
  /** LibraryEntry.path: workspace-relative, forward slashes. */
  path: string
  /** The place line (place.ts vocabulary), as the person left it. */
  place: string
  /** The person's request, verbatim. */
  request: string
}

export function composeAskMessage({ path, place, request }: AskMessageInput): string {
  const note = `[Marked in the Library preview: ${place}. Open the file at the path above with your file tools and look at that place before you change anything.]`
  return `File: ${path}\nPlace: ${place}\n\n${request}\n\n${note}`
}
