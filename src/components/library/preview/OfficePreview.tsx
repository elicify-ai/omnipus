// OfficePreview — picks the viewer for a Library Office file (#2054 stage 1).
//
// The pane's `office` kind (libraryPreviewKind.ts, exactly docx/xlsx/pptx)
// lands here. OFFICE_VIEWER is the plain code switch the stage-1 gate uses:
// a format set to 'libreoffice' keeps today's path (the gateway's office-pdf
// conversion drawn by LibraryPdfPreview), exactly as before. No setting and no
// feature flag.
//
// The 50 MB limit is checked here from the entry's size, before any byte is
// fetched (ruling 2). Over the limit the pane says so and offers the original
// as a download.

import type { LibraryEntry } from '@/lib/api'
import { LibraryPdfPreview } from './LibraryPdfPreview'
import { LibraryDownloadCard } from './LibraryDownloadCard'
import { libraryEntryExt } from './libraryPreviewKind'
import { OFFICE_PREVIEW_MAX_BYTES, OFFICE_TOO_LARGE_MESSAGE } from './OfficeRenderFrame'
import { WordPreview } from './WordPreview'
import { PptxPreview } from './PptxPreview'

export type OfficeFormat = 'docx' | 'xlsx' | 'pptx'
export type OfficeViewer = 'renderer' | 'libreoffice'

/** The per-format code switch. Excel stays on LibreOffice until its viewer
 *  (XlsxPreview, lane A2) is wired in here. */
export const OFFICE_VIEWER: Readonly<Record<OfficeFormat, OfficeViewer>> = {
  docx: 'renderer',
  pptx: 'renderer',
  xlsx: 'libreoffice',
}

export function officeFormatOf(name: string): OfficeFormat | null {
  const ext = libraryEntryExt(name)
  return ext === 'docx' || ext === 'xlsx' || ext === 'pptx' ? ext : null
}

export interface OfficePreviewProps {
  workspaceId: string
  entry: LibraryEntry
  onDownload: (entry: LibraryEntry) => void
}

export function OfficePreview({ workspaceId, entry, onDownload }: OfficePreviewProps) {
  const format = officeFormatOf(entry.name)
  if (format === null || OFFICE_VIEWER[format] === 'libreoffice') {
    return <LibraryPdfPreview workspaceId={workspaceId} entry={entry} source="office-pdf" />
  }
  if (entry.size > OFFICE_PREVIEW_MAX_BYTES) {
    return (
      <div className="flex min-h-0 flex-1 flex-col" data-testid="library-office-too-large">
        <p
          role="status"
          className="shrink-0 px-[var(--space-3)] pt-[var(--space-3)] text-center text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]"
        >
          {OFFICE_TOO_LARGE_MESSAGE}
        </p>
        <LibraryDownloadCard entry={entry} reason="too_large" onDownload={onDownload} />
      </div>
    )
  }
  switch (format) {
    case 'docx':
      return <WordPreview workspaceId={workspaceId} entry={entry} onDownload={onDownload} />
    case 'pptx':
      return <PptxPreview workspaceId={workspaceId} entry={entry} onDownload={onDownload} />
    case 'xlsx':
      // Unreachable while OFFICE_VIEWER.xlsx is 'libreoffice' (handled above).
      return <LibraryPdfPreview workspaceId={workspaceId} entry={entry} source="office-pdf" />
  }
}
