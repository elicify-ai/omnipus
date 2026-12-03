// OfficePreview.test.tsx — the viewer-picker seam, Office preview #2054 stage 1
// (spec parts W, P, X; chief's rulings; parallel map: lane A1 owns
// `LibraryPreviewPane.tsx`'s `office` case + `OfficePreview.tsx`).
//
// Oracles (never the implementation):
//   - W-1: a `.docx` entry still classifies as kind `office`, and the pane's
//     `office` case routes it to the Office preview component, which picks
//     the Word wrapper by extension. `.doc` is NOT widened in (unchanged).
//   - P-1 / A1 (pptx): the pane shows the rendered deck "without a LibreOffice
//     wait ... no office-pdf request is made". `.ppt` keeps today's behaviour.
//   - X-1 / X-T16: `.xlsx` opens the Excel viewer WHEN Excel passes the
//     stage-1 gate; until then the plain per-format code switch keeps it on
//     today's path. The switch is a plain code constant — no setting, no
//     feature flag (W-9 / P-12 / A9 / X-B14); while a format sits in the
//     LibreOffice position the person sees exactly today's behaviour (the
//     existing pane suite + the #2035 wording pins hold that contract, per
//     P's placement note).
//   - Chief ruling 3: the Office viewers mount the render host page in the
//     sandboxed frame; ruling 4: Excel is drawn in the PAGE, not in the
//     frame — the wiring for that is lane A2's landing (XlsxPreview +
//     OFFICE_VIEWER.xlsx -> 'renderer'); this file pins the switch's shape
//     and today's position, XlsxPreview.test.tsx pins the Excel side.
//
// Seam contract as LANDED by A1 (dac145252) — the pack pins it:
//   OfficePreview exports OFFICE_VIEWER: Record<'docx'|'xlsx'|'pptx',
//   'renderer' | 'libreoffice'>; the frame path renders WordPreview/PptxPreview
//   around OfficeRenderFrame; markers: `library-office-preview` (with
//   data-format), `library-office-frame`.
//
// Baseline note: these tests were authored against f5fa94e1d with
// assumed-seam names; A1 landed (dac145252) before the pack pushed, so the
// seam identifiers above are A1's landed contract and the Word/PPT dispatch
// rows are REGRESSION GUARDS (green by design, like the #2035 plain-PDF
// pins), not new RED. The Excel rows keep their live RED (XlsxPreview and
// the OFFICE_VIEWER.xlsx flip are lane A2's pending work).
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
    fetchLibraryOfficePdf: vi.fn(),
    fetchLibraryContent: vi.fn(),
    mintLibraryPreviewToken: vi.fn(),
    revokeLibraryPreviewToken: vi.fn().mockResolvedValue(undefined),
  }
})

// Shape-only pdfjs stand-in: the LibreOffice position (and the pdf kind)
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
  it("a .docx renders through the Office preview's Word path in the render frame, not the bare office-pdf PDF viewer", async () => {
    renderPane(makeEntry())
    const root = await screen.findByTestId('library-office-preview')
    expect(root.getAttribute('data-format'), 'the picker chose the Word format (W-1)').toBe('docx')
    expect(
      screen.getByTestId('library-office-frame'),
      'ruling 3: the Word viewer draws in the static render-host frame',
    ).toBeInTheDocument()
    expect(screen.queryByTestId('library-pdf-preview'), 'the old bare office-pdf surface must not mount').toBeNull()
    const apiMod = await api()
    expect(
      vi.mocked(apiMod.fetchLibraryOfficePdf),
      'A1: the new path makes "no office-pdf request" (W-3: the wrapper reads the download read instead)',
    ).not.toHaveBeenCalled()
  })

  it('a .pptx renders through the PowerPoint path with no office-pdf request (P-1, A1, T3)', async () => {
    renderPane(makeEntry({ name: 'deck.pptx', path: 'decks/deck.pptx' }))
    const root = await screen.findByTestId('library-office-preview')
    expect(root.getAttribute('data-format'), '.pptx must pick the PowerPoint format (P-1)').toBe('pptx')
    expect(screen.getByTestId('library-office-frame')).toBeInTheDocument()
    const apiMod = await api()
    expect(vi.mocked(apiMod.fetchLibraryOfficePdf), 'A1: no office-pdf request is made').not.toHaveBeenCalled()
  })

  it('a .xlsx stays on TODAY\'S path while the switch holds it there (X-1: the gate has not passed)', async () => {
    renderPane(makeEntry({ name: 'book.xlsx', path: 'books/book.xlsx' }))
    const pdf = await screen.findByTestId('library-pdf-preview')
    expect(pdf, 'OFFICE_VIEWER.xlsx is "libreoffice" -> exactly today\'s surface (X-B14, ruling 10: .xlsx only)')
      .toBeInTheDocument()
    const apiMod = await api()
    expect(
      vi.mocked(apiMod.fetchLibraryOfficePdf),
      'today\'s behaviour: the office-pdf route IS called for .xlsx while the switch sits at libreoffice',
    ).toHaveBeenCalled()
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

describe('OfficePreview seam — the fallback switch is plain code, per format (W-9, P-12, A9, X-B14)', () => {
  it('OFFICE_VIEWER is an exported per-format constant with only renderer/libreoffice values (W-9/P-12: not a setting or flag)', async () => {
    const mod = await import('./OfficePreview')
    expect(mod.OFFICE_VIEWER, 'the switch is a plain code constant keyed by format').toEqual(
      expect.objectContaining({ docx: expect.any(String), xlsx: expect.any(String), pptx: expect.any(String) }),
    )
    for (const value of Object.values(mod.OFFICE_VIEWER)) {
      expect(
        ['renderer', 'libreoffice'],
        `the only two positions are 'renderer' and 'libreoffice' (no third mode, no flag machinery), got ${String(value)}`,
      ).toContain(value)
    }
    expect(mod.OFFICE_VIEWER.docx, 'Word is on the renderer path (the landed stage-1 position)').toBe('renderer')
    expect(mod.OFFICE_VIEWER.pptx, 'PowerPoint is on the renderer path (the landed stage-1 position)').toBe('renderer')
    expect(
      mod.OFFICE_VIEWER.xlsx,
      'Excel stays on today\'s path until A2 lands the viewer (X-1: it opens in the Excel viewer WHEN the gate passes). This row flips to "renderer" together with XlsxPreview.test.tsx\'s gate-wiring row when A2 lands — same test author reconciles both.',
    ).toBe('libreoffice')
  })
})
