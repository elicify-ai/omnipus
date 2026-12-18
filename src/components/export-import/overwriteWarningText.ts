// The Replace overwrite warning texts (FE1, epic #1094 landing 1; founder Q3 B
// "overwrite, but warn" on #2091; CA rulings 66 and 68; wireframe v2.6
// "Review step: overwrite warning", approved by the founder 4 Dec 09:49Z).
// The 7 days are the server's undo window (spec-b8 B8R-22, UndoWindow).

/** Names written into the sentence before "and N more" (v2.6: the first three). */
const NAMES_IN_TEXT = 3

/**
 * The full number of files a row overwrites: overwrite_count (CA ruling 66),
 * never below the names the server listed, so a missing or short count cannot
 * make the screen claim fewer files than it shows.
 */
export function overwriteCount(names: readonly string[], count: number | undefined): number {
  return Math.max(count ?? 0, names.length)
}

export function overwriteTitle(count: number): string {
  return count === 1 ? '1 work file will be overwritten' : `${count} work files will be overwritten`
}

function joinNames(names: readonly string[]): string {
  if (names.length <= 1) return names.join('')
  return `${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}`
}

export function overwriteText(item: string, names: readonly string[], count: number): string {
  const shown = names.slice(0, NAMES_IN_TEXT)
  const more = count - shown.length
  const list = more > 0 ? `${shown.join(', ')} and ${more} more` : joinNames(shown)
  if (count === 1) {
    return `Replace puts the file's copy in place of this file in ${item}'s work files: ${list}. Undo this import brings your old copy back for 7 days.`
  }
  return `Replace puts the file's copies in place of these files in ${item}'s work files: ${list}. Undo this import brings your old copies back for 7 days.`
}

/** The button that opens the list: all of them, or the first 50 the server sent. */
export function showFilesLabel(count: number, listed: number): string {
  return listed < count ? `Show the first ${listed} files` : `Show all ${count} files`
}

export function moreFilesText(more: number): string {
  return `and ${more} more`
}

/** Whether the text already names every file, so no list button is needed. */
export function namesAllInText(count: number): boolean {
  return count <= NAMES_IN_TEXT
}
