// WordPreview — the Library's .docx preview (#2054 stage 1, part W). A thin
// wrapper: the drawing itself happens in the render host frame with
// docx-preview (src/office-render/docx.ts), so swapping the viewer touches
// that file and the picker only.

import type { LibraryEntry } from '@/lib/api'
import { OfficeRenderFrame } from './OfficeRenderFrame'

export function WordPreview({
  workspaceId,
  entry,
  onDownload,
}: {
  workspaceId: string
  entry: LibraryEntry
  onDownload: (entry: LibraryEntry) => void
}) {
  return <OfficeRenderFrame workspaceId={workspaceId} entry={entry} format="docx" onDownload={onDownload} />
}
