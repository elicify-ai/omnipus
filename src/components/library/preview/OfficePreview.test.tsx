// OfficePreview.test.tsx — the viewer-picker seam, Office preview #2054 stage 1
// (spec parts W, P, X; chief's rulings; parallel map: lane A1 owns
// `LibraryPreviewPane.tsx`'s `office` case + `OfficePreview.tsx`).
//
// Oracles (never the implementation):
//   - W-1: a `.docx` entry still classifies as kind `office`, and the pane's
//     `office` case routes it to the Office preview component, which picks
//     the Word wrapper by extension. `.doc` is NOT widened in (unchanged).
//   - P-1 / A1 (pptx): the pane shows the rendered deck in the render frame.
//     `.ppt` keeps today's behaviour.
//   - X-1 / X-T16: `.xlsx` opens the Excel viewer. Stage 3 of #2054 removed
//     the per-format fallback switch; a name with none of the three
//     extensions gets the download card.
//   - Chief ruling 3: the Office viewers mount the render host page in the
//     sandboxed frame; ruling 4: Excel is drawn in the PAGE, not in the
//     frame; XlsxPreview.test.tsx pins the Excel side.
//
// Seam contract as LANDED by A1 (dac145252) — the pack pins it:
//   the frame path renders WordPreview/PptxPreview
//   around OfficeRenderFrame; markers: `library-office-preview` (with
//   data-format), `library-office-frame`.
//
// Baseline note: these tests were authored against f5fa94e1d with
// assumed-seam names; A1 landed (dac145252) before the pack pushed, so the
// seam identifiers above are A1's landed contract and the Word/PPT dispatch
// rows are REGRESSION GUARDS (green by design, like the #2035 plain-PDF
// pins), not new RED.
//
// Mocks: ONLY the network edge (@/lib/api byte fetchers + token minter) and
// the pdfjs module-init edge (jsdom lacks DOMMatrix — the same stand-in the
// #2035 wording suite measured). The seam itself (pane dispatch) is real.

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { LibraryPreviewPane } from '../LibraryPreviewPane'
import type { LibraryEntry } from '@/lib/api'
import { useUiStore } from '@/store/ui'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    downloadLibraryFileVersioned: vi.fn(),
    putLibraryContentBinary: vi.fn(),
    putLibraryContent: vi.fn(),
    fetchLibraryContent: vi.fn(),
    mintLibraryPreviewToken: vi.fn(),
    revokeLibraryPreviewToken: vi.fn().mockResolvedValue(undefined),
  }
})

// Shape-only pdfjs stand-in: the pdf kind
// mounts LibraryPdfPreview, whose mount chain imports pdfjs-dist before any
// byte fetch; jsdom has no DOMMatrix. Bytes never arrive here.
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
  PDFWorker: { create: () => ({ destroy: () => {} }) },
  getDocument: () => ({
    promise: Promise.reject(new Error('OfficePreview.test: no bytes are delivered in this suite')),
    destroy: () => Promise.resolve(),
  }),
  GlobalWorkerOptions: { workerSrc: '' },
}))

const MANIFEST = {
  cmaps: ['78-EUC-H.bcmap'],
  standard_fonts: ['FoxitSans.pfb'],
  wasm: ['openjpeg.wasm'],
  iccs: ['sRGB.icc'],
}

function makeEntry(over: Partial<LibraryEntry> = {}): LibraryEntry {
  return {
    name: 'report.docx',
    path: 'reports/report.docx',
    is_dir: false,
    is_hidden: false,
    size: 4096,
    modified_at: '2026-08-22T10:15:00Z',
    is_text_editable: false,
    ...over,
  }
}

function renderPane(entry: LibraryEntry) {
  const onDownload = vi.fn()
  const onClose = vi.fn()
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={client}>
      <LibraryPreviewPane workspaceId="ws-1" entry={entry} onClose={onClose} onDownload={onDownload} />
    </QueryClientProvider>,
  )
  return { onDownload, onClose }
}

const api = () => import('@/lib/api')

beforeEach(async () => {
  vi.clearAllMocks()
  useUiStore.setState({ toasts: [] })
  // The renderer-path rows mount OfficeRenderFrame, whose effect reads the
  // byte fetch: hand it a small buffer so the chain never crashes on an
  // unresolved mock (undefined.then would throw inside the effect).
  const apiMod = await api()
  vi.mocked(apiMod.downloadLibraryFileVersioned).mockResolvedValue({
    data: new TextEncoder().encode('OOXML bytes parse inside the frame, never here').buffer as ArrayBuffer,
    version: 'v1:etag',
  })
  const pdfMod = await import('./LibraryPdfPreview')
  pdfMod.__resetPdfAssetProbeForTests()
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
        return Promise.resolve(new Response(new Uint8Array(8), { status: 200 }))
      }
      return Promise.reject(new Error(`OfficePreview.test: unexpected fetch: ${url}`))
    }),
  )
  vi.stubGlobal('Worker', class FakeWorker { terminate() {} })
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null)
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe('OfficePreview seam — the office case dispatches by extension (W-1, P-1, X-T16)', () => {
  it("a .docx renders through the Office preview's Word path in the render frame, not the bare PDF viewer", async () => {
    renderPane(makeEntry())
    const root = await screen.findByTestId('library-office-preview')
    expect(root.getAttribute('data-format'), 'the picker chose the Word format (W-1)').toBe('docx')
    expect(
      screen.getByTestId('library-office-frame'),
      'ruling 3: the Word viewer draws in the static render-host frame',
    ).toBeInTheDocument()
    expect(screen.queryByTestId('library-pdf-preview'), 'the bare PDF viewer must not mount').toBeNull()
  })

  it('a .pptx renders through the PowerPoint path (P-1, A1, T3)', async () => {
    renderPane(makeEntry({ name: 'deck.pptx', path: 'decks/deck.pptx' }))
    const root = await screen.findByTestId('library-office-preview')
    expect(root.getAttribute('data-format'), '.pptx must pick the PowerPoint format (P-1)').toBe('pptx')
    expect(screen.getByTestId('library-office-frame')).toBeInTheDocument()
  })

  it('a .xlsx opens in the in-page Excel viewer (X-1: the gate passed, A2 landed)', async () => {
    renderPane(makeEntry({ name: 'book.xlsx', path: 'books/book.xlsx' }))
    const xlsx = await screen.findByTestId('office-preview-xlsx')
    expect(xlsx, 'the Excel viewer draws in the page (ruling 4, A2)')
      .toBeInTheDocument()
    expect(screen.queryByTestId('library-pdf-preview'), 'the bare PDF viewer is not used for .xlsx')
      .toBeNull()
  })

  it('legacy .ppt is NOT widened into the office preview — it stays a download card (P-1)', () => {
    renderPane(makeEntry({ name: 'old.ppt', path: 'decks/old.ppt', is_text_editable: false }))
    expect(screen.queryByTestId('library-office-preview'), '.ppt is not in OFFICE_EXTS; no widening (P-1)').toBeNull()
    expect(
      screen.getByTestId('library-download-card'),
      'unchanged behaviour: a download card, not a viewer',
    ).toBeInTheDocument()
  })

  it('legacy .doc is NOT widened either (W-1)', () => {
    renderPane(makeEntry({ name: 'old.doc', path: 'docs/old.doc', is_text_editable: false }))
    expect(screen.queryByTestId('library-office-preview'), '.doc is out of stage-1 scope (W-1)').toBeNull()
    expect(screen.getByTestId('library-download-card')).toBeInTheDocument()
  })

  it('control: a .md still classifies as markdown — the office case must not swallow other extensions', () => {
    const md = makeEntry({ name: 'note.md', path: 'notes/note.md', is_text_editable: true })
    renderPane(md)
    expect(screen.queryByTestId('library-office-preview'), '.md is not an office kind').toBeNull()
    expect(screen.queryByTestId('library-office-frame')).toBeNull()
  })
})

describe('OfficePreview seam — an Office preview is view-only and never writes (B3, stage 3 of #2054)', () => {
  // Replaces the old LibraryPdfPreview row "captures no version token, offers
  // no edit or signature entry, and issues no write to the library API"
  // (delete row 52). Word and Excel already pin their missing edit controls;
  // what was missing is PowerPoint, and one write check for all three formats.
  // Failability proof (mutation, restored byte for byte): add an Edit button
  // to PptxPreview (or call putLibraryContent in WordPreview) and the matching
  // row turns red.
  const CASES: { label: string; over: Partial<LibraryEntry>; testId: string }[] = [
    { label: 'Word', over: {}, testId: 'library-office-preview' },
    { label: 'PowerPoint', over: { name: 'deck.pptx', path: 'decks/deck.pptx' }, testId: 'library-office-preview' },
    { label: 'Excel', over: { name: 'book.xlsx', path: 'books/book.xlsx' }, testId: 'office-preview-xlsx' },
  ]
  for (const c of CASES) {
    it(`${c.label}: no Edit, save or signature entry, no save call, and no non-GET request to the library API`, async () => {
      const apiMod = await api()
      renderPane(makeEntry(c.over))
      await screen.findByTestId(c.testId)
      // The viewer has fetched its bytes by now; give any misuse a beat to surface.
      await vi.waitFor(() => expect(vi.mocked(apiMod.downloadLibraryFileVersioned)).toHaveBeenCalled())
      await new Promise((r) => setTimeout(r, 25))

      expect(screen.queryByRole('button', { name: /edit/i }), 'no Edit entry').toBeNull()
      expect(screen.queryByRole('button', { name: /save/i }), 'no save entry').toBeNull()
      expect(screen.queryByRole('button', { name: /sign/i }), 'no signature entry').toBeNull()
      expect(screen.queryByRole('button', { name: /fill/i }), 'no Fill control').toBeNull()
      expect(screen.queryByTestId('library-pdf-mode-edit'), 'no PDF edit-mode test id').toBeNull()
      expect(screen.queryByTestId('library-pdf-add-signature'), 'no PDF add-signature test id').toBeNull()
      expect(vi.mocked(apiMod.putLibraryContentBinary), 'no binary save').not.toHaveBeenCalled()
      expect(vi.mocked(apiMod.putLibraryContent), 'no text save').not.toHaveBeenCalled()
      const writes = vi
        .mocked(fetch)
        .mock.calls.filter(([url, init]) => String(url).includes('/api/v1/library/') && init?.method !== undefined && init.method !== 'GET')
      expect(writes, 'no non-GET request reaches the library API').toEqual([])
    })
  }
})
