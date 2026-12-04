// OfficePreview — picks the viewer for a Library Office file (#2054 stage 1).
//
// The pane's `office` kind (libraryPreviewKind.ts, exactly docx/xlsx/pptx)
// lands here. Word and PowerPoint are drawn by the render frame
// (OfficeRenderFrame); Excel by the in-page viewer (XlsxPreview).
//
// The 50 MB limit is checked here from the entry's size, before any byte is
// fetched (ruling 2). Over the limit the pane says so and offers the original
// as a download.

import { Suspense, lazy } from 'react'
import { SpinnerGap } from '@phosphor-icons/react'
import type { LibraryEntry } from '@/lib/api'
import { MarkAsk } from '@/components/library/mark-ask/MarkAsk'
import { LibraryDownloadCard } from './LibraryDownloadCard'
import { libraryEntryExt } from './libraryPreviewKind'
import { OFFICE_PREVIEW_MAX_BYTES, OFFICE_TOO_LARGE_MESSAGE } from './OfficeRenderFrame'
import { WordPreview } from './WordPreview'
import { PptxPreview } from './PptxPreview'

// The Excel viewer draws in the page (ruling 4), so its libraries (reader,
// viewer, formula parser) load only when a workbook opens.
const XlsxPreview = lazy(() => import('./XlsxPreview'))

export type OfficeFormat = 'docx' | 'xlsx' | 'pptx'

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
  if (format === null) {
    // Unreachable through the pane (its `office` kind is exactly these three
    // extensions); an honest download card rather than an empty pane.
    return <LibraryDownloadCard entry={entry} reason="unsupported" onDownload={onDownload} />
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
      return (
        <Suspense
          fallback={
            // Mark & ask shows while the viewer's code loads too, as it does
            // while a Word or PowerPoint file is drawn (nothing to mark yet).
            <div className="relative flex min-h-0 flex-1 flex-col">
              <div
                className="flex flex-1 items-center justify-center gap-[var(--space-2)] text-[length:var(--type-body-compact-size)] text-[var(--color-muted)]"
                data-testid="xlsx-preview-loading"
              >
                <SpinnerGap className="h-4 w-4 animate-spin" aria-hidden />
                <span>Opening {entry.name}…</span>
              </div>
              <MarkAsk workspaceId={workspaceId} entry={entry} format="xlsx" excelSelection={null} />
            </div>
          }
        >
          <XlsxPreview workspaceId={workspaceId} entry={entry} onDownload={onDownload} />
        </Suspense>
      )
  }
}
