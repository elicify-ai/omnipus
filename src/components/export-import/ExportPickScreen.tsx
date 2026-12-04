// ExportPickScreen: RED stub (step 3). The real screen follows in the GREEN commit.
import type { ExportSelection } from './exportSelection'

export const EXPORT_STALE_NOTICE = 'Your items changed. Pick again.'

export interface ExportPickScreenProps {
  scope?: string
  preselect?: string
  notice?: string
  initialSelection?: ExportSelection
  onPlan: (planId: string, selection: ExportSelection) => void
}

export function ExportPickScreen(_props: ExportPickScreenProps) {
  return null
}
