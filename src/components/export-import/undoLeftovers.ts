// undoLeftovers — what an undo kept on purpose, and the partly-undone texts
// (FE1, epic #1094; CA rulings 77, 78 and 80; contract 2d500c2fb).
//
// leftovers entries (PackageImportUndoResult.leftovers and
// PackageImportUndoneDetails.leftovers, at most 50; leftover_count is the full
// number):
//   unverified_addition:<ref>/<path>  a file kept because the import could not
//                                     prove it added it (path relative, "/")
//   unverified_item:<ref>             an item kept as it is; it may now be the
//                                     imported version
// A ref never holds "/", so an entry splits at the first "/" after the code
// prefix (ruling 80). The person sees the path and the item's name, never the
// raw ref; the name is looked up by ref in the same answer's rows, the ref is
// the fallback only when no row names it (ruling 80 Q-G2b).
//
// RED stub: the functions below are not built yet.

/** One parsed leftovers entry. */
export type Leftover = // not-wire-format: page state parsed from the generated leftovers strings
  | { code: 'unverified_addition'; ref: string; path: string }
  | { code: 'unverified_item'; ref: string }
  | { code: 'other'; entry: string }

/** A row of the same answer that can name a ref. */
export interface NamedRow { // not-wire-format: a view of generated rows
  ref: string
  name: string
}

// DRAFT texts (FE1, 4 Dec 2026): awaiting the voice check and the PM wording
// page; the code does not land before the wording is accepted. A later change
// touches these constants and their pins only.
export const UNDO_PARTLY_TEXT = {
  partlyUndone: 'This import was partly undone. Some items were kept because they, or something in them, changed after the import.',
  filesOne: (file: string) => `This file was kept because Omnipus could not prove this import added it: ${file}.`,
  filesMany: (files: string) => `These files were kept because Omnipus could not prove this import added them: ${files}.`,
  itemsOne: (item: string) =>
    `This item was kept as it is because Omnipus could not prove what this import changed in it, so it may now be the imported version: ${item}.`,
  itemsMany: (items: string) =>
    `These items were kept as they are because Omnipus could not prove what this import changed in them, so they may now be the imported version: ${items}.`,
  fileIn: (path: string, item: string) => `${path} in ${item}`,
  more: (n: number) => (n === 1 ? '1 more was kept and is not listed here.' : `${n} more were kept and are not listed here.`),
} as const

export function parseLeftover(entry: string): Leftover {
  void entry
  return { code: 'other', entry: '' }
}

/**
 * The sentences for the kept leftovers: files, then items, then the "more"
 * line when leftover_count is larger than the list. Entries of other codes
 * (an incomplete rollback) are not named here.
 */
export function leftoverSentences(leftovers: readonly string[] | undefined, count: number | undefined, rows: readonly NamedRow[]): string[] {
  void leftovers
  void count
  void rows
  return []
}
