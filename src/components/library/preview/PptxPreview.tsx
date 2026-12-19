// PptxPreview — the Library's .pptx preview (#2054 stage 1, part P). A thin
// wrapper: the drawing itself happens in the render host frame with
// @aiden0z/pptx-renderer (src/office-render/pptx.ts, which also holds the
// pinned untrusted-input options), so swapping the viewer touches that file
// and the picker only.

import type { LibraryEntry } from '@/lib/api'
import { OfficeRenderFrame } from './OfficeRenderFrame'

export function PptxPreview({
  workspaceId,
  entry,
  onDownload,
}: {
  workspaceId: string
  entry: LibraryEntry
  onDownload: (entry: LibraryEntry) => void
}) {
  return <OfficeRenderFrame workspaceId={workspaceId} entry={entry} format="pptx" onDownload={onDownload} />
}
