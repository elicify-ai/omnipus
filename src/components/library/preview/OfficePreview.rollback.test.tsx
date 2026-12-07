// OfficePreview.rollback.test.tsx — the LibreOffice ROLLBACK path (Office
// preview #2054). OfficePreview.tsx renders LibraryPdfPreview with
// source="office-pdf" when the entry has no renderer format (an office-kind
// entry outside the three renderer extensions — reached here with a legacy
// .doc, no OFFICE_VIEWER mutation) or when its format is set back to
// 'libreoffice'. The contract under test: that child receives
// source="office-pdf", so the gateway's office-pdf route serves it — not the
// plain pdf source (ruling 1: the rollback keeps today's path exactly).
//
// LibraryPdfPreview is mocked at the child boundary: its own contract is the
// #2035 suite's; what THIS file pins is the prop OfficePreview hands it.
// Failability proof (lead-ordered): removing the source prop locally turns
// the row red; reverted immediately after (log saved with the report).

import { describe, it, expect, vi } from 'vitest'
import { render } from '@testing-library/react'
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

describe('OfficePreview — the rollback path hands over source="office-pdf"', () => {
  it('an entry with no renderer format reaches LibraryPdfPreview with source office-pdf', () => {
    render(<OfficePreview workspaceId="ws-1" entry={entry('old.doc')} onDownload={vi.fn()} />)
    expect(vi.mocked(LibraryPdfPreview), 'the rollback path mounts the pdf viewer').toHaveBeenCalled()
    const props = vi.mocked(LibraryPdfPreview).mock.calls.at(-1)?.[0] as { entry: LibraryEntry; source?: string }
    expect(props.source, 'the gateway office-pdf source, not the plain pdf one').toBe('office-pdf')
    expect(props.entry.name).toBe('old.doc')
  })
})
