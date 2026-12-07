// OfficePreview.rollback.test.tsx — an Office entry with no picture format
// (Office preview #2054, stage 3). The old converter fallback is gone: an
// office-kind entry outside the three viewer extensions (reached here with a
// legacy .doc) shows the download card with reason "unsupported" and never
// mounts the PDF viewer. This file keeps its name; the row replaces the old
// "reaches LibraryPdfPreview with source office-pdf" test (delete row 51).
//
// LibraryPdfPreview is mocked at the child boundary: this file pins that
// OfficePreview does not hand the entry to it.
// Failability proof (mutation, run and restored byte for byte): in
// OfficePreview.tsx, replace the `format === null` branch with a render of
// <LibraryPdfPreview entry={entry} ... />; both tests below turn red.

import { describe, it, expect, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import { OfficePreview } from './OfficePreview'
import { LibraryPdfPreview } from './LibraryPdfPreview'
import type { LibraryEntry } from '@/lib/api'

vi.mock('./LibraryPdfPreview', () => ({ LibraryPdfPreview: vi.fn(() => null) }))

function entry(name: string): LibraryEntry {
  return {
    name,
    path: `reports/${name}`,
    is_dir: false,
    is_hidden: false,
    size: 4096,
    modified_at: '2026-12-03T08:00:00Z',
    is_text_editable: false,
  }
}

describe('OfficePreview — an entry with no viewer format gets the download card', () => {
  it('an office entry with no renderer format shows the download card (reason unsupported) and never mounts LibraryPdfPreview', () => {
    const onDownload = vi.fn()
    render(<OfficePreview workspaceId="ws-1" entry={entry('old.doc')} onDownload={onDownload} />)
    expect(screen.getByTestId('library-download-card')).toBeTruthy()
    expect(screen.getByText("There's no inline preview for this file type. Download it to view it.")).toBeTruthy()
    expect(vi.mocked(LibraryPdfPreview), 'the PDF viewer is never mounted for this entry').not.toHaveBeenCalled()
  })

  it('the card offers the original file as a download for that entry', () => {
    const onDownload = vi.fn()
    const e = entry('old.doc')
    render(<OfficePreview workspaceId="ws-1" entry={e} onDownload={onDownload} />)
    screen.getByTestId('library-download-card-button').click()
    expect(onDownload).toHaveBeenCalledTimes(1)
    expect(onDownload).toHaveBeenCalledWith(e)
  })
})
