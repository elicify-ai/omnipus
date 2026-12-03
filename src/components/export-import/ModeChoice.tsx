// RED stub (lead task 3): the import mode choice on the RadioGroup.
export type ImportMode = 'new' | 'replace' | 'merge'

export const MODE_TEXT = { groupLabel: '' } as const

export function overwriteWarningText(_count: number): string {
  return ''
}

export function ModeChoice(_props: { value: ImportMode; onChange: (mode: ImportMode) => void; disabled?: boolean }) {
  return null
}
