// RED stub (lead task 3): "Undo this import" wired on the Result.
import type { PackageImportResult } from '@/lib/api/packages'

export const UNDO_READBACK_TEXT = {
  undone: '',
  notUndone: '',
  running: '',
  lost: '',
  checkAgain: '',
} as const

export interface ImportResultWithUndoProps { // not-wire-format: React props
  result: PackageImportResult
  stagingId: string
  workspaceName: string
  onOpenTeam: () => void
  onImportAnother: () => void
  onOpenChat: (agentId: string) => void
  onStartOver: () => void
  onUndone: () => void
}

export function ImportResultWithUndo(_props: ImportResultWithUndoProps) {
  return null
}
