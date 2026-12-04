// ImportApplyReadback — RED stub (FE1, epic #1094 landing 1; spec-b8 B8R-16).
// The read-back of a lost Import answer is not built yet: this stub only shows
// the stored places, like the screen it will replace.
import type { PackageImportResult } from '@/lib/api/packages'
import { ItemsOutcomeUnknown } from './ItemRows'
import type { OutcomePlace } from './itemRowsText'

export const APPLY_READBACK_TEXT = {
  checking: 'Checking whether the import finished…',
  running: 'The import is still running. Check again in a moment.',
  undone: 'This import was undone.',
  checkAgain: 'Check again',
} as const

export interface ImportApplyReadbackProps {
  stagingId: string
  places: OutcomePlace[] | undefined
  onOpenTeam?: () => void
  onResult: (result: PackageImportResult) => void
  onStartOver: () => void
}

export function ImportApplyReadback({ places, onOpenTeam, onStartOver }: ImportApplyReadbackProps) {
  return <ItemsOutcomeUnknown places={places} onOpenTeam={onOpenTeam} onStartOver={onStartOver} />
}
