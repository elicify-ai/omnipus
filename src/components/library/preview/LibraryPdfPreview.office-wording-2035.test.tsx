// LibraryPdfPreview.office-wording-2035.test.tsx — the Library PDF card's
// wording contract (epic #2035 spec section 4 items 1a, 1b, 1c and T-09),
// plain-PDF half. Stage 3 of #2054 removed the Office source from this
// viewer, so the Office-only rows left with it (delete rows 57 and the
// matching DELETE-NOREPL rows of stage3-delete-rows-matched-20261205.md) and
// the status-number rows now run through the plain download edge (the
// CHANGE row of the old-test list: re-point to the download path).
//
//   - 1a: the card shows the server's sentence WITHOUT the status number;
//     only a genuine ApiError loses its number, an ordinary Error stays verbatim.
//   - 1b: a plain PDF keeps "This PDF could not be displayed." exactly.
//   - 1c: a plain PDF that stalls keeps today's exact network sentence.
//
// Harness: bytes NEVER arrive in this file, so nothing below pdfjs-dist's
// module init ever runs — a shape-only pdfjs stand-in keeps that init alive
// on jsdom (see the vi.mock('pdfjs-dist') note below for why it is needed).
// Mocks sit at the module byte-fetch edge (@/lib/api) and the process edges
// the mount chain touches (asset fetch, Worker, canvas).

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, within, act } from '@testing-library/react'
import { ApiError } from '@/lib/api-error'
import type { LibraryEntry } from '@/lib/api'
import { useUiStore } from '@/store/ui'
import { OFFICE_ERROR_HEADING } from './OfficeRenderFrame'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    // The byte-fetch function, spied with NO default behaviour: every test
    // below configures its own rejection or stall before triggering a load.
    downloadLibraryFileVersioned: vi.fn(),
  }
})

// The mount chain imports pdfjs-dist BEFORE the byte fetch (the load
// pipeline is mount→pool→assets→import→fetch), and the modern build's init
// needs DOMMatrix, which jsdom lacks — measured 2026-12-01: without this
// mock every load dies with "DOMMatrix is not defined" before the byte
// fetch is reached (logs at .cache/tmp/g3j0/red2035/run6-t02t09-vitest.log).
// Bytes never arrive in this file, so no PDF.js call below module init ever
// runs: a stand-in with the shape the component reads is enough. The full
// PDF.js behaviour stand-in lives in LibraryPdfPreview.test.tsx, which owns
// the rendering contract.
vi.mock('pdfjs-dist', () => ({
  AnnotationMode: { DISABLE: 0, ENABLE: 1, ENABLE_FORMS: 2, ENABLE_STORAGE: 3 },
  AnnotationEditorType: { INK: 15 },
  AnnotationLayer: class {
    render() {
      return Promise.resolve()
    }
  },
  TextLayer: class {
    render() {
      return Promise.resolve()
    }
    cancel() {}
  },
  PDFWorker: {
    create: () => ({ destroy: () => {} }),
  },
  getDocument: () => ({
    promise: Promise.reject(new Error('office-wording-2035: no bytes are ever delivered in this suite')),
    destroy: () => Promise.resolve(),
  }),
  GlobalWorkerOptions: { workerSrc: '' },
}))

// Spec §4 item 1b — the plain-PDF heading (Team B pin).
const HEADING_PDF = 'This PDF could not be displayed.'
// Spec §4 item 1c, "Old" column, verbatim (plain PDF keeps it; Team B pin).
const PDF_TIMEOUT_START = 'This PDF did not finish downloading within '
const PDF_TIMEOUT_BLAME =
  'That is the network connection, not the PDF parser — check the connection and try again.'

const PDF_ENTRY: LibraryEntry = {
  name: 'doc.pdf',
  path: 'reports/doc.pdf',
  is_dir: false,
  is_hidden: false,
  size: 4096,
  modified_at: '2026-08-22T10:15:00Z',
  is_text_editable: false,
}

const MANIFEST = {
  cmaps: ['78-EUC-H.bcmap'],
  standard_fonts: ['FoxitSans.pfb'],
  wasm: ['openjpeg.wasm'],
  iccs: ['sRGB.icc'],
}

/** Renders the component for a plain PDF. Bytes never arrive here, so the
 *  load stops before PDF.js is ever imported. */
async function renderCard(entry: LibraryEntry = PDF_ENTRY) {
  const mod = await import('./LibraryPdfPreview')
  const api = await import('@/lib/api')
  render(<mod.LibraryPdfPreview workspaceId="ws-1" entry={entry} />)
  return { mod, api }
}

beforeEach(async () => {
  useUiStore.setState({ toasts: [] })
  const mod = await import('./LibraryPdfPreview')
  mod.__resetPdfAssetProbeForTests()

  // This file does not reset the module registry, so the spy's call
  // LOG would carry earlier tests' calls into the drain-to-in-flight
  // instrument below (measured: 3 after two error-card tests). mockClear
  // wipes only the log — there is no passthrough implementation to keep.
  const api = await import('@/lib/api')
  vi.mocked(api.downloadLibraryFileVersioned).mockClear()

  // The mount chain loads the PDF.js runtime assets BEFORE the byte fetch;
  // these stand-ins keep that step green so the tests below observe the
  // byte-fetch edge they mock, never an asset failure.
  vi.stubGlobal(
    'fetch',
    vi.fn((input: RequestInfo | URL) => {
      const url = String(input)
      if (url.startsWith('/pdfjs/')) {
        const rel = url.slice('/pdfjs/'.length)
        if (rel === 'asset-manifest.json') {
          return Promise.resolve(
            new Response(JSON.stringify(MANIFEST), { status: 200, headers: { 'content-type': 'application/json' } }),
          )
        }
        return Promise.resolve(
          new Response(new Uint8Array(8), { status: 200, headers: { 'content-type': 'application/octet-stream' } }),
        )
      }
      return Promise.reject(new Error(`office-wording-2035: unexpected fetch: ${url}`))
    }),
  )
  vi.stubGlobal(
    'Worker',
    class FakeWorker {
      terminate() {}
    },
  )
  // No page ever renders in this file (bytes never arrive), but the mount
  // path touches canvas setup defensively — a null-context stub is enough.
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null)
})

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe('LibraryPdfPreview #2035 — the card carries the server sentence without the status number (1a)', () => {
  it('a non-Office error loses the status number on this card too (T-09 status-number case)', async () => {
    const { api } = await renderCard()
    vi.mocked(api.downloadLibraryFileVersioned).mockRejectedValueOnce(
      new ApiError(404, 'There is no file at reports/doc.pdf.', { code: 'not_found' }),
    )
    const card = await screen.findByTestId('library-pdf-error')
    expect(card).toHaveTextContent('There is no file at reports/doc.pdf.')
    expect(
      card,
      'the strip is the Library PDF card\'s, not an Office-only branch (spec §5 T-09: "includes the status-number case for a non-Office error")',
    ).not.toHaveTextContent('404:')
  })
})

// Round 3 (silent-failure finding): the strip in item 1a exists for the
// SERVER's status envelope — api-error.ts's legacy `${status}: ${message}`
// contract, where status is a three-digit HTTP status. An ordinary Error is
// not that envelope: there is no server status to strip, so its message
// must reach the card verbatim, prefix included. "12" is not an HTTP
// status, so "12: invalid object reference" survives; a genuine ApiError
// still loses its number on the same card. The card swallowing or mangling
// a non-API error's diagnostic text is the silent failure this guards.
//
// Round 4 (delta D2): the card's strip WAS TYPE-BLIND — it stripped any
// leading `\d{3}: ` shape, so an ordinary Error whose DIAGNOSTIC text merely
// looks status-shaped ("404: invalid xref table" from a PDF parser) also
// lost its prefix. The spec's strip is scoped to api-error.ts's envelope
// only, and the type-aware production fix is in: the card strips a genuine
// ApiError's envelope only, so these two cases pin the ordinary Error's
// verbatim diagnostic, and the genuine-ApiError case below pins that the
// fix did not drop the envelope strip either.
describe('LibraryPdfPreview #2035 — an ordinary Error reaches the card verbatim; only a genuine ApiError loses its status number', () => {
  it('a plain Error whose message starts "12: " keeps that prefix on the card', async () => {
    const { api } = await renderCard()
    vi.mocked(api.downloadLibraryFileVersioned).mockRejectedValueOnce(new Error('12: invalid object reference'))
    const card = await screen.findByTestId('library-pdf-error')
    expect(
      card,
      'an ordinary Error carries no server status envelope, so the card must show its message verbatim — the "12: " prefix is the diagnostic, not a status to strip (spec §4 item 1a: the strip is for api-error.ts\'s "${status}: ${message}")',
    ).toHaveTextContent('12: invalid object reference')
  })

  // Round 4 (delta D2): a THREE-digit ordinary diagnostic — the card strips
  // only a genuine ApiError's envelope, so a parser diagnostic keeps its
  // prefix verbatim.
  it('a plain Error whose message starts "404: " (a parser diagnostic, not a status envelope) keeps that prefix on the card', async () => {
    const { api } = await renderCard()
    vi.mocked(api.downloadLibraryFileVersioned).mockRejectedValueOnce(new Error('404: invalid xref table'))
    const card = await screen.findByTestId('library-pdf-error')
    expect(
      card,
      'an ordinary Error is not api-error.ts\'s "${status}: ${message}" envelope even when its diagnostic LOOKS status-shaped — "404" here is the PDF parser\'s own code, and the card must show the message verbatim (spec §4 item 1a; delta D2)',
    ).toHaveTextContent('404: invalid xref table')
  })

  // Round 4 (delta D2): the same on the plain-PDF download edge — the
  // type-aware strip is the card's, not an office-only branch (T-09).
  it('a plain Error whose message starts "999: " keeps that prefix on the plain-PDF card too', async () => {
    const { api } = await renderCard()
    vi.mocked(api.downloadLibraryFileVersioned).mockRejectedValueOnce(new Error('999: bad object'))
    const card = await screen.findByTestId('library-pdf-error')
    expect(
      card,
      'the strip must not swallow a non-API diagnostic on the download edge either — "999: bad object" is a parser diagnostic, not a server status envelope (spec §4 item 1a; delta D2)',
    ).toHaveTextContent('999: bad object')
  })

  it('a genuine ApiError 403 still loses its "403: " prefix on the same card', async () => {
    const { api } = await renderCard()
    vi.mocked(api.downloadLibraryFileVersioned).mockRejectedValueOnce(
      new ApiError(403, 'You do not have access to this file.', { code: 'forbidden' }),
    )
    const card = await screen.findByTestId('library-pdf-error')
    expect(card, 'the ApiError\'s user message must still reach the card (spec §4 item 1a)').toHaveTextContent(
      'You do not have access to this file.',
    )
    expect(
      card,
      'a genuine ApiError keeps losing the status number on this card — the strip must survive the ordinary-Error case above (spec §4 item 1a)',
    ).not.toHaveTextContent('403:')
  })
})

describe('LibraryPdfPreview #2035 — the error-card heading stays the plain-PDF heading (1b)', () => {
  it('a plain PDF keeps the exact heading "This PDF could not be displayed." (Team B pin)', async () => {
    const { api } = await renderCard()
    vi.mocked(api.downloadLibraryFileVersioned).mockRejectedValueOnce(
      new ApiError(404, 'There is no file at reports/doc.pdf.', { code: 'not_found' }),
    )
    const card = await screen.findByTestId('library-pdf-error')
    expect(
      within(card).getByText(HEADING_PDF),
      'a plain PDF keeps today\'s heading exactly (spec §4 item 1b; Team B note)',
    ).toBeTruthy()
    expect(
      within(card).queryByText(OFFICE_ERROR_HEADING),
      'a plain PDF card never shows the Office heading (Opus CHECK findings 7 Dec 2026, F1)',
    ).toBeNull()
  })
})

describe('LibraryPdfPreview #2035 — the stalled-load sentence keeps the plain-PDF network sentence (1c)', () => {
  /** A byte-fetch stand-in that never settles on its own and rejects with
   *  the caller's AbortError when the component's download clock fires. */
  function stalledFetch<T>(signal?: AbortSignal): { promise: Promise<T>; aborts: () => boolean } {
    let aborted = false
    const promise = new Promise<T>((_resolve, reject) => {
      signal?.addEventListener('abort', () => {
        aborted = true
        reject(new DOMException('The operation was aborted.', 'AbortError'))
      })
    })
    return { promise, aborts: () => aborted }
  }

  /** Drains the mount→pool→assets chain until the byte fetch is in flight,
   *  without advancing the fake clock past 0. */
  async function drainToInFlightFetch(mockCalls: unknown[]): Promise<void> {
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0)
      await vi.advanceTimersByTimeAsync(0)
    })
    expect(mockCalls, 'instrument: the byte fetch must be in flight before any clock is advanced').toHaveLength(1)
  }

  it('a plain PDF that stalls keeps today\'s exact network sentence (Team B pin)', async () => {
    vi.useFakeTimers()
    const { mod, api } = await renderCard()
    vi.mocked(api.downloadLibraryFileVersioned).mockImplementationOnce((_ws, _path, signal) =>
      stalledFetch<never>(signal).promise as unknown as ReturnType<typeof api.downloadLibraryFileVersioned>,
    )
    await drainToInFlightFetch(vi.mocked(api.downloadLibraryFileVersioned).mock.calls)
    await act(async () => {
      await vi.advanceTimersByTimeAsync(120_000)
    })
    const card = screen.getByTestId('library-pdf-error')
    const pdfTimeoutMs = (mod as { PDF_DOWNLOAD_TIMEOUT_MS: number }).PDF_DOWNLOAD_TIMEOUT_MS
    expect(pdfTimeoutMs, 'instrument: the download clock must be unchanged (120_000)').toBe(120_000)
    const expected = `${PDF_TIMEOUT_START}${Math.round(pdfTimeoutMs / 1000)} seconds. ${PDF_TIMEOUT_BLAME}`
    expect(
      card,
      'a plain PDF keeps today\'s exact sentence, network blame included (spec §4 item 1c; Team B note)',
    ).toHaveTextContent(expected)
  })
})
