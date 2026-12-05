// OfficePreview.pptx.test.tsx — the PowerPoint path's parent-side contract,
// Office preview #2054 stage 1 (spec part P; chief's rulings 2, 7, 12).
//
// Oracles (never the implementation):
//   - P-4 / A3 / T4 / ruling 2: the 50 MB limit stays real on the new path —
//     a KNOWN size over 50 MiB is refused before any parse with TODAY'S
//     EXACT sentence "This file is larger than the 50 MB preview limit."
//     (`rest_library_office_pdf.go::officePDFMsgTooLarge`, quoted from the
//     spec part, not read from code). Boundaries: 50 MiB exactly and
//     50 MiB - 1 open; +1 refuses. A listing that under-states the size is
//     still caught: the received byte count is capped too, same sentence.
//   - P-9 / A8 / T7: closing the pane or switching files aborts an in-flight
//     open (the fetch is handed an AbortSignal that actually aborts on
//     unmount); re-opening starts fresh. (The `viewer.destroy()` half runs in
//     the frame — jsdom cannot drive it; that half is the gate's, reported.)
//   - P-5's untrusted-input options are pinned separately in
//     PptxPreview.options.test.ts.
//
// Seam contract as LANDED by A1 (dac145252) — the pack pins it:
//   OfficePreview renders PptxPreview -> OfficeRenderFrame (format "pptx");
//   over-limit is `library-office-too-large` + OFFICE_TOO_LARGE_MESSAGE +
//   the catalogued `library-download-card`; the received-byte cap lands on
//   `library-office-error` with the same sentence and
//   `library-office-download`. The constants are imported, not restated.
//
// Baseline note: authored against f5fa94e1d with assumed-seam names; A1
// landed (dac145252) before the pack pushed, so these rows are REGRESSION
// GUARDS for the landed PowerPoint contract (green by design), not new RED.
//
// Mocks: only the network edge (@/lib/api).

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { OfficePreview } from './OfficePreview'
import { OFFICE_TOO_LARGE_MESSAGE } from './OfficeRenderFrame'
import type { LibraryEntry } from '@/lib/api'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    downloadLibraryFileVersioned: vi.fn(),
    fetchLibraryOfficePdf: vi.fn(),
    mintLibraryPreviewToken: vi.fn(),
    revokeLibraryPreviewToken: vi.fn().mockResolvedValue(undefined),
  }
})

// The spec's number, restated: 50 MiB = 50 * 1024 * 1024 (P-4, ruling 2).
const LIMIT_50_MIB = 50 * 1024 * 1024

const PPTX_ENTRY: LibraryEntry = {
  name: 'deck.pptx',
  path: 'decks/deck.pptx',
  is_dir: false,
  is_hidden: false,
  size: 4096,
  modified_at: '2026-08-22T10:15:00Z',
  is_text_editable: false,
}

function entryWithSize(size: number): LibraryEntry {
  return { ...PPTX_ENTRY, size }
}

function renderOffice(entry: LibraryEntry) {
  const onDownload = vi.fn()
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const view = render(
    <QueryClientProvider client={client}>
      <OfficePreview workspaceId="ws-1" entry={entry} onDownload={onDownload} />
    </QueryClientProvider>,
  )
  return { onDownload, view }
}

const api = () => import('@/lib/api')

async function downloadSpy() {
  const apiMod = await api()
  return vi.mocked(apiMod.downloadLibraryFileVersioned)
}

beforeEach(async () => {
  const spy = await downloadSpy()
  spy.mockClear() // call history must not leak between rows
  spy.mockResolvedValue({
    data: new TextEncoder().encode('OOXML bytes parse inside the frame, never here').buffer as ArrayBuffer,
    version: 'v1:etag',
  })
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('OfficePreview PowerPoint — the 50 MB limit stays real on the new path (P-4, A3, ruling 2)', () => {
  it('a KNOWN size over the limit (60 MB deck) is refused with TODAY’S exact sentence, Download intact, nothing fetched', async () => {
    const spy = await downloadSpy()
    renderOffice(entryWithSize(60 * 1024 * 1024))
    const card = await screen.findByTestId('library-office-too-large')
    expect(card.textContent, 'P-4 pins today’s sentence verbatim (officePDFMsgTooLarge)').toContain(
      OFFICE_TOO_LARGE_MESSAGE,
    )
    expect(screen.getByTestId('library-download-card'), 'Download intact (A3)').toBeInTheDocument()
    expect(spy, 'nothing is fetched for a known over-limit size (refusal before any parse)').not.toHaveBeenCalled()
  })

  it('boundary: 50 MiB + 1 byte refuses with the exact sentence', async () => {
    const spy = await downloadSpy()
    renderOffice(entryWithSize(LIMIT_50_MIB + 1))
    const card = await screen.findByTestId('library-office-too-large')
    expect(card.textContent).toContain(OFFICE_TOO_LARGE_MESSAGE)
    expect(spy).not.toHaveBeenCalled()
  })

  it('boundary: 50 MiB exactly proceeds (fetch runs, no refusal)', async () => {
    const spy = await downloadSpy()
    renderOffice(entryWithSize(LIMIT_50_MIB))
    await vi.waitFor(() => expect(spy).toHaveBeenCalled())
    expect(screen.queryByTestId('library-office-too-large')).toBeNull()
  })

  it('boundary: 50 MiB - 1 proceeds (A3: "Given a 49.9 MB deck, it opens normally")', async () => {
    const spy = await downloadSpy()
    renderOffice(entryWithSize(LIMIT_50_MIB - 1))
    await vi.waitFor(() => expect(spy).toHaveBeenCalled())
    expect(screen.queryByTestId('library-office-too-large')).toBeNull()
  })

  it('a listing that under-states the size is caught by the received-byte cap, same sentence (P-4)', async () => {
    // The listing's size can be older than the file: a small listed size with
    // more than 50 MiB actually arriving must still be refused before the
    // frame parses a byte of it.
    const spy = await downloadSpy()
    const bigBytes = new ArrayBuffer(LIMIT_50_MIB + 1) // received byte count over the cap
    spy.mockResolvedValue({ data: bigBytes, version: 'v1:etag' })
    renderOffice(PPTX_ENTRY) // listed as 4 KiB
    await vi.waitFor(() => expect(spy).toHaveBeenCalled())
    const card = await screen.findByTestId('library-office-error')
    expect(card.textContent, 'the same sentence guards the received-byte path').toContain(OFFICE_TOO_LARGE_MESSAGE)
    expect(screen.getByTestId('library-office-download'), 'Download intact on the received-byte path').toBeInTheDocument()
  })
})

describe('OfficePreview PowerPoint — closing aborts an in-flight open (P-9, A8)', () => {
  it('unmounting while the fetch is in flight aborts the AbortSignal handed to the byte read', async () => {
    const spy = await downloadSpy()
    let handedSignal: AbortSignal | undefined
    spy.mockImplementation((_ws: string, _path: string, signal?: AbortSignal) => {
      handedSignal = signal
      signal?.addEventListener('abort', () => {
        // The open dies with the pane; the rejection path itself is not
        // exercised in this row (the test unmounts and checks the flag).
      })
      return new Promise<never>(() => {})
    })
    const { view } = renderOffice(PPTX_ENTRY)
    await vi.waitFor(() => expect(handedSignal).toBeDefined())
    expect(handedSignal?.aborted, 'the open is in flight: not aborted yet').toBe(false)
    view.unmount()
    expect(handedSignal?.aborted, 'P-9: closing the pane aborts the in-flight open').toBe(true)
  })

  it('re-opening the same file starts fresh: a new, un-aborted fetch (A8 tail)', async () => {
    const spy = await downloadSpy()
    const { view } = renderOffice(PPTX_ENTRY)
    await vi.waitFor(() => expect(spy).toHaveBeenCalledTimes(1))
    view.unmount()
    const second = renderOffice(PPTX_ENTRY)
    await vi.waitFor(() => expect(spy).toHaveBeenCalledTimes(2))
    const [, , secondSignal] = spy.mock.calls[1] as [string, string, AbortSignal]
    expect(secondSignal?.aborted, 'the fresh open gets its own live signal').toBe(false)
    second.view.unmount()
  })
})
