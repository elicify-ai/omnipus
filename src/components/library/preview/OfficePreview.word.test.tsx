// OfficePreview.word.test.tsx — the Word path's parent-side contract, Office
// preview #2054 stage 1 (spec part W; chief's rulings 1, 2, 7).
//
// Oracles (never the implementation):
//   - W-3 / row 3: the wrapper fetches via the versioned download read and
//     `fetchLibraryOfficePdf` is never called for `.docx` (ruling 1: the
//     DOWNLOAD route, not the content route; `downloadLibraryFileVersioned`).
//   - W-7 / AS-W4 / row 4: a `.docx` larger than 50 MiB is refused BEFORE any
//     byte download, from `LibraryEntry.size` (ruling 2: client-side only).
//     Boundary rows: 50 MiB exactly fetches; +1 byte refuses; -1 fetches.
//     The 50 MiB number is the spec's own (`preview.MaxInputBytes` =
//     `protocol.MaxInputPDF` = 50 << 20), restated here, never read from code.
//   - W-8 / AS-W3 / row 5: an unshowable file shows an honest error: headed
//     "This document could not be displayed." (W-12's #2035 contract), with
//     the combined damaged/password sentence, Retry and Download preserved,
//     never a blank pane; the content-failure path never blames the network.
//   - W-5 / AS-W5 / row 6: view-only — no Edit, no save affordance.
//   - W-12 / row 10: the plain-`.pdf` pins of the #2035 wording suite stay in
//     place untouched (regression guards; only the office pins may move).
//
// Seam contract as LANDED by A1 (dac145252) — the pack pins it:
//   OfficePreview renders WordPreview -> OfficeRenderFrame (format "docx").
//   The over-limit state is `library-office-too-large` with
//   OFFICE_TOO_LARGE_MESSAGE (today's exact sentence) and the catalogued
//   `library-download-card`. The frame's error card is
//   `library-office-error` (heading OFFICE_ERROR_HEADING + one fixed
//   sentence) with `library-office-retry` and `library-office-download`.
//   The landed protocol carries NO reason text from the frame ('failed' only),
//   so the parent's sentences are component constants — this file imports and
//   pins them.
//
// Baseline note: authored against f5fa94e1d with assumed-seam names; A1
// landed (dac145252) before the pack pushed, so these rows are REGRESSION
// GUARDS for the landed Word contract (green by design), not new RED.
//
// Mocks: only the network edge (@/lib/api). The parse itself happens inside
// the frame (jsdom cannot run it), so honest-failure fixtures are exercised
// through the frame's protocol messages and the fetch edge — the parent
// contract under test. The fixture-level empty/truncated/encrypted parses are
// the host page's rows (src/office-render has no tests yet — reported gap;
// stage-1 manual gate rows).

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent, act } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { OfficePreview } from './OfficePreview'
import {
  OFFICE_ERROR_HEADING,
  OFFICE_STALL_MESSAGE,
  OFFICE_TOO_LARGE_MESSAGE,
} from './OfficeRenderFrame'
import { OFFICE_RENDER_SOURCE } from '@/office-render/protocol'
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

// The spec's number, restated: 50 MiB = 50 * 1024 * 1024 (W-7, ruling 2).
const LIMIT_50_MIB = 50 * 1024 * 1024

const DOCX_ENTRY: LibraryEntry = {
  name: 'report.docx',
  path: 'reports/report.docx',
  is_dir: false,
  is_hidden: false,
  size: 4096,
  modified_at: '2026-08-22T10:15:00Z',
  is_text_editable: false,
}

function entryWithSize(size: number): LibraryEntry {
  return { ...DOCX_ENTRY, size }
}

function renderOffice(entry: LibraryEntry) {
  const onDownload = vi.fn()
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={client}>
      <OfficePreview workspaceId="ws-1" entry={entry} onDownload={onDownload} />
    </QueryClientProvider>,
  )
  return { onDownload }
}

const api = () => import('@/lib/api')

async function downloadSpy() {
  const apiMod = await api()
  return vi.mocked(apiMod.downloadLibraryFileVersioned)
}

async function frame(): Promise<HTMLIFrameElement> {
  return (await screen.findByTestId('library-office-frame')) as HTMLIFrameElement
}

/** The frame reports a reader failure — the protocol's one failure shape. */
async function frameFails(): Promise<void> {
  const iframe = await frame()
  act(() => {
    window.dispatchEvent(
      new MessageEvent('message', {
        source: iframe.contentWindow,
        data: { source: OFFICE_RENDER_SOURCE, type: 'failed' },
        origin: 'null',
      }),
    )
  })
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

describe('OfficePreview Word — bytes come from the versioned download read (W-3, ruling 1)', () => {
  it('fetches (workspaceId, entry.path, signal) via downloadLibraryFileVersioned and NEVER the office-pdf route', async () => {
    renderOffice(DOCX_ENTRY)
    const spy = await downloadSpy()
    await vi.waitFor(() => expect(spy).toHaveBeenCalled())
    expect(spy.mock.calls[0]?.[0], 'the workspace id').toBe('ws-1')
    expect(spy.mock.calls[0]?.[1], 'the entry path (the versioned download read)').toBe('reports/report.docx')
    expect(spy.mock.calls[0]?.[2], 'the abort signal is passed through (P-3 sibling requirement)').toBeInstanceOf(AbortSignal)
    const apiMod = await api()
    expect(vi.mocked(apiMod.fetchLibraryOfficePdf), 'W-9: the office-pdf route stays for the fallback only').not.toHaveBeenCalled()
  })
})

describe('OfficePreview Word — the 50 MiB size gate is client-side and pre-fetch (W-7, AS-W4, ruling 2)', () => {
  it('refuses 50 MiB + 1 byte BEFORE any fetch, with the limit named and the download card kept', async () => {
    const spy = await downloadSpy()
    renderOffice(entryWithSize(LIMIT_50_MIB + 1))
    const card = await screen.findByTestId('library-office-too-large')
    expect(
      card.textContent,
      'W-7 pins today’s sentence verbatim (officePDFMsgTooLarge — the exact wording the person already knows)',
    ).toContain(OFFICE_TOO_LARGE_MESSAGE)
    expect(screen.getByTestId('library-download-card'), 'the download card fallback is preserved (W-7)').toBeInTheDocument()
    expect(spy, 'no byte download may start for a file that cannot be shown (AS-W4)').not.toHaveBeenCalled()
  })

  it('boundary: exactly 50 MiB still downloads (W-7: "larger than 50 MiB")', async () => {
    const spy = await downloadSpy()
    renderOffice(entryWithSize(LIMIT_50_MIB))
    await vi.waitFor(() => expect(spy).toHaveBeenCalled())
    expect(screen.queryByTestId('library-office-too-large')).toBeNull()
  })

  it('boundary: 50 MiB - 1 still downloads', async () => {
    const spy = await downloadSpy()
    renderOffice(entryWithSize(LIMIT_50_MIB - 1))
    await vi.waitFor(() => expect(spy).toHaveBeenCalled())
    expect(screen.queryByTestId('library-office-too-large')).toBeNull()
  })
})

describe('OfficePreview Word — the honest failure state (W-8, W-12, AS-W3)', () => {
  it("a frame 'failed' report shows the #2035 heading, the combined damaged/password sentence, Retry and Download", async () => {
    const { onDownload } = renderOffice(DOCX_ENTRY)
    await frame()
    await frameFails()
    const card = await screen.findByTestId('library-office-error')
    expect(card.textContent, 'W-12: the #2035 error-card heading carries over to the Word error state').toContain(
      OFFICE_ERROR_HEADING,
    )
    expect(card.textContent, 'W-8: the combined sentence names password-protection as a possibility').toMatch(
      /password/i,
    )
    expect(card.textContent, 'W-8: ...and damaged').toMatch(/damaged/i)
    expect(screen.getByTestId('library-office-retry'), 'Retry is offered (W-8)').toBeInTheDocument()
    expect(screen.getByTestId('library-office-download'), 'the original download is preserved (W-8)').toBeInTheDocument()
    fireEvent.click(screen.getByTestId('library-office-download'))
    expect(onDownload, 'Download hands over the ORIGINAL entry (AS-W3)').toHaveBeenCalledWith(DOCX_ENTRY)
    expect(
      card.textContent,
      'W-8: a content failure must not blame the network — that blame is reserved for the stall sentence',
    ).not.toMatch(/network|connection/i)
    expect(card.textContent, 'W-12: the card shows the sentence without a status number').not.toMatch(/\b\d{3}:\s/)
    expect(
      card.textContent,
      'the landed protocol carries no frame text, so no reader detail can leak into the card',
    ).not.toMatch(/zip|package|parse/i)
  })

  it('a download failure shows the server’s own sentence without a status number (#2035 1a), card shape intact', async () => {
    const spy = await downloadSpy()
    const { ApiError } = await import('@/lib/api-error')
    spy.mockRejectedValue(new ApiError(404, 'There is no file at reports/report.docx.', { code: 'not_found' }))
    renderOffice(DOCX_ENTRY)
    const card = await screen.findByTestId('library-office-error')
    expect(card.textContent, 'the server’s user-facing sentence is shown').toContain(
      'There is no file at reports/report.docx.',
    )
    expect(card.textContent, 'no raw status number in the card (#2035 1a)').not.toMatch(/\b404\b/)
    expect(card.textContent, 'the heading is shared across failure classes (W-12)').toContain(OFFICE_ERROR_HEADING)
    expect(screen.getByTestId('library-office-retry')).toBeInTheDocument()
    expect(screen.getByTestId('library-office-download')).toBeInTheDocument()
  })

  it('a non-API (network) download failure shows an honest sentence, never a blank pane (W-8)', async () => {
    const spy = await downloadSpy()
    spy.mockRejectedValue(new Error('getaddrinfo EAI_AGAIN gateway.internal'))
    renderOffice(DOCX_ENTRY)
    const card = await screen.findByTestId('library-office-error')
    expect(card.textContent.length, 'an honest sentence, not a blank pane').toBeGreaterThan(20)
    expect(card.textContent, 'the heading is shared across failure classes (W-12)').toContain(OFFICE_ERROR_HEADING)
    expect(
      card.textContent,
      'the raw error detail (getaddrinfo/errno) never reaches the person (the #2035 card family: honest, human sentences only)',
    ).not.toMatch(/getaddrinfo|EAI_AGAIN/)
    expect(screen.getByTestId('library-office-retry')).toBeInTheDocument()
    expect(screen.getByTestId('library-office-download')).toBeInTheDocument()
  })

  it('a stalled open (120 s) lands on the stall sentence — no infinite spinner (W-8, ruling 1c)', async () => {
    vi.useFakeTimers()
    try {
      const spy = await downloadSpy()
      spy.mockImplementation((() => new Promise(() => {})) as unknown as typeof spy) // never settles
      renderOffice(DOCX_ENTRY)
      await act(async () => {
        await vi.advanceTimersByTimeAsync(120_000)
      })
      const card = screen.getByTestId('library-office-error')
      expect(card.textContent, 'the stall sentence is the component’s own (imported constant)').toContain(
        OFFICE_STALL_MESSAGE,
      )
      expect(card.textContent, 'the stall sentence offers the way out (Try again)').toMatch(/Try again/)
      expect(screen.getByTestId('library-office-retry')).toBeInTheDocument()
    } finally {
      vi.useRealTimers()
    }
  })

  it('Retry re-attempts the open: the byte fetch runs again (W-8: "a Retry control re-attempts")', async () => {
    const spy = await downloadSpy()
    renderOffice(DOCX_ENTRY)
    await frame()
    await frameFails()
    await screen.findByTestId('library-office-error')
    fireEvent.click(screen.getByTestId('library-office-retry'))
    await vi.waitFor(() => expect(spy.mock.calls.length).toBeGreaterThanOrEqual(2))
    expect(spy.mock.calls[1]?.[1], 'the retry re-fetches the same file').toBe('reports/report.docx')
    expect(spy.mock.calls[1]?.[2], 'the retry’s fetch carries its own fresh signal').toBeInstanceOf(AbortSignal)
  })
})

describe('OfficePreview Word — view-only holds (W-5, AS-W5)', () => {
  it('no Edit, save or signature affordance mounts on the Word path', async () => {
    renderOffice(DOCX_ENTRY)
    await frame()
    expect(screen.queryByRole('button', { name: /^edit$/i }), 'no Edit control (W-5)').toBeNull()
    expect(screen.queryByRole('button', { name: /save/i }), 'no save path for the rendered document (W-5)').toBeNull()
    expect(screen.queryByTestId('library-pdf-mode-edit'), 'no inherited pdf edit mode').toBeNull()
  })
})

describe('OfficePreview Word — the plain-PDF wording guards stay in place (W-12, row 10)', () => {
  it('the #2035 wording suite still pins the plain-PDF sentences (regression guards untouched)', () => {
    const root = resolve(process.cwd())
    const suite = readFileSync(`${root}/src/components/library/preview/LibraryPdfPreview.office-wording-2035.test.tsx`, 'utf8')
    expect(suite, 'the plain-PDF heading pin stays (Team B pin)').toContain("'This PDF could not be displayed.'")
    expect(suite, 'the plain-PDF stall sentence stays').toContain("'This PDF did not finish downloading within '")
    expect(
      suite,
      'the office pins may move to the new component — if they were removed from this file, the new home must pin them (checked by the tests above)',
    ).toBeTruthy()
  })
})
