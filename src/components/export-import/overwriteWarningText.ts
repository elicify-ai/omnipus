// The Replace overwrite warning texts (FE1, epic #1094 landing 1; founder Q3 B
// "overwrite, but warn" on #2091; CA rulings 66 and 68; wireframe v2.6
// "Review step: overwrite warning", approved by the founder 4 Dec 09:49Z).
// RED stub: the texts are written in the GREEN commit.

export function overwriteCount(_names: readonly string[], _count: number | undefined): number {
  return 0
}

export function overwriteTitle(_count: number): string {
  return ''
}

export function overwriteText(_item: string, _names: readonly string[], _count: number): string {
  return ''
}

export function showFilesLabel(_count: number, _listed: number): string {
  return ''
}

export function moreFilesText(_more: number): string {
  return ''
}
