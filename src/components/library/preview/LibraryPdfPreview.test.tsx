// LibraryPdfPreview.test.tsx — the hardening and wiring contract of the PDF.js
// preview (ADR-067 spec tests 67, 74, and the component half of FR-018a/b and
// FR-019c).
//
// What this file can and cannot prove, stated up front, because the spec is
// explicit that a security test which cannot fail is worse than none:
//
//  CAN prove — the options this component actually hands PDF.js (XFA off,
//  read-only annotation mode, the four runtime-asset URLs), that a real Worker
//  is constructed and handed over as the transport (so PDF.js's silent
//  fake-worker fallback is unreachable), that a worker failure surfaces as a
//  visible error instead of a silent main-thread degrade, that a missing asset
//  directory produces an error naming it, that the bytes come from the
//  AUTHENTICATED Library endpoint, and that pdfjs-dist is not in the eager
//  module graph.
//
//  CANNOT prove — that the shipped bundle carries no eval path, that
//  pdf.sandbox*.mjs is absent, or that parsing genuinely ran off the main
//  thread in a real browser. Those are properties of the BUILT ARTEFACT and of
//  a live engine; they belong to spec tests 121, 84 and 96. Nothing here should
//  be read as covering them.

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { useState } from 'react'
import type { ReactNode } from 'react'
import { render, screen, waitFor, fireEvent, act } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { LibraryVersionedResult } from '@/lib/api'
import type { PreviewHeaderSlotProvider as PreviewHeaderSlotProviderType } from './previewHeaderSlot'

// Rebound fresh in beforeEach, from the SAME `vi.resetModules()` generation
// as `./LibraryPdfPreview` — React Context identity is per-module-instance,
// and `LibraryPdfPreview.tsx`'s `PreviewHeaderPortal` reads
// `previewHeaderSlot.ts`'s context object from whichever module generation
// IT was imported under. A `PreviewHeaderSlotProvider` captured once at
// file-load time (before the first reset) would write into a stale, DIFFERENT
// context object than the fresh one the freshly-reset component reads from —
// the portal would then always see the default (`null`) value and never
// render its children. Same reasoning as `mockedPutBinary` below.
let PreviewHeaderSlotProvider: typeof PreviewHeaderSlotProviderType

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    putLibraryContentBinary: vi.fn(),
    // Epic #2034 T-0/T-15/T-16 — passthrough spies, added additively: each one
    // delegates to the real module function so every pre-existing test keeps
    // its exact behaviour, while the office tests can count calls (the
    // versioned download fetch is the only version-token source, so "zero
    // calls" is the no-token-captured oracle). `fetchLibraryOfficePdf` does
    // not exist in the real module yet (that absence is the RED); the
    // optional call keeps the stub inert until the implementation lands, at
    // which point the passthrough reaches the real bytes fetch.
    downloadLibraryFileVersioned: vi.fn(
      (workspaceId: string, path: string, signal?: AbortSignal) =>
        actual.downloadLibraryFileVersioned(workspaceId, path, signal),
    ),
    fetchLibraryOfficePdf: vi.fn(
      (workspaceId: string, path: string, signal?: AbortSignal) =>
        (
          actual as {
            fetchLibraryOfficePdf?: (
              workspaceId: string,
              path: string,
              signal?: AbortSignal,
            ) => Promise<ArrayBuffer>
          }
        ).fetchLibraryOfficePdf?.(workspaceId, path, signal),
    ),
  }
})

import { libraryDownloadUrl, LibraryVersionConflictError } from '@/lib/api'
import { ApiError } from '@/lib/api-error'
import type { LibraryEntry } from '@/lib/api'
import { useUiStore } from '@/store/ui'

// Rebound fresh in beforeEach after `vi.resetModules()` — like the
// `pdfjs-dist` mock, `vi.mock('@/lib/api', ...)`'s factory re-runs on every
// reset, so a binding captured once at file-load time would silently detach
// from the instance the component under test actually calls after the first
// test's reset.
let mockedPutBinary: ReturnType<typeof vi.fn>


// Real PDF.js values, copied from pdfjs-dist 6.2.108's AnnotationMode so the
// read-only assertion is against the library's own numbering rather than
// against whatever the component happens to pass.
const ANNOTATION_MODE = { DISABLE: 0, ENABLE: 1, ENABLE_FORMS: 2, ENABLE_STORAGE: 3 }
// Arbitrary but fixed test-only value — LibraryPdfPreview only ever reads
// this constant back off the SAME mocked module and forwards it verbatim
// into an ink annotationStorage entry, so its real pdfjs-dist numbering is
// irrelevant to what this suite can prove.
const ANNOTATION_EDITOR_TYPE = { INK: 15 }

const h = vi.hoisted(() => ({
  /** How many times the pdfjs-dist module was actually imported. Stays 0 until
   *  something renders — that is the laziness assertion. */
  moduleLoads: 0,
  /** Never reset. Guards the laziness test against being reordered — see it. */
  everLoaded: false,
  getDocumentArgs: [] as Record<string, unknown>[],
  renderArgs: [] as Record<string, unknown>[],
  textLayerArgs: [] as Record<string, unknown>[],
  pdfWorkerCreateArgs: [] as Record<string, unknown>[],
  lastPdfWorker: null as unknown,
  numPages: 1,
  /** Per-page raw annotation data `page.getAnnotations()` resolves with —
   *  what a real AcroForm widget's `getAnnotations({intent:'display'})`
   *  entry looks like is irrelevant here: the component only ever forwards
   *  this array untouched into `AnnotationLayer.render()`. */
  pageAnnotations: [] as unknown[],
  /** `doc.getFieldObjects()` resolution — null models "no AcroForm fields". */
  fieldObjects: null as Record<string, unknown[]> | null,
  /** When set, `doc.getFieldObjects()` REJECTS with this. Distinct from
   *  `fieldObjects: null`: one is "this document has no fields", the other is
   *  "we could not find out", and the component used to render both as the
   *  same nothing. */
  fieldObjectsError: null as Error | null,
  /** Page numbers whose `AnnotationLayer.render()` must reject. Keyed by page
   *  (read off the div's own `data-page-number`) because the mocked `page`
   *  object is shared by every page and cannot tell them apart. */
  annotationLayerFailPages: [] as number[],
  /** `doc.saveDocument()` resolution. */
  savedBytes: new Uint8Array([1, 2, 3]),
  saveDocumentCalls: 0,
  annotationStorageSetValueCalls: [] as { key: string; value: unknown }[],
  annotationStorageRemoveCalls: [] as string[],
  annotationLayerConstructorArgs: [] as Record<string, unknown>[],
  annotationLayerRenderArgs: [] as Record<string, unknown>[],
}))

vi.mock('pdfjs-dist', () => {
  h.moduleLoads++
  h.everLoaded = true

  function makeAnnotationStorage() {
    let modified = false
    const storage = {
      onSetModified: null as (() => void) | null,
      onResetModified: null as (() => void) | null,
      setValue: (key: string, value: unknown) => {
        h.annotationStorageSetValueCalls.push({ key, value })
        modified = true
        storage.onSetModified?.()
      },
      remove: (key: string) => {
        h.annotationStorageRemoveCalls.push(key)
      },
      resetModified: () => {
        if (modified) {
          modified = false
          storage.onResetModified?.()
        }
      },
      get size() {
        return h.annotationStorageSetValueCalls.length - h.annotationStorageRemoveCalls.length
      },
    }
    return storage
  }

  const page = {
    getViewport: ({ scale }: { scale: number }) => ({
      width: 600 * scale,
      height: 800 * scale,
      rotation: 0,
      rawDims: { pageWidth: 600, pageHeight: 800 },
      clone: () => page.getViewport({ scale }),
      convertToPdfPoint: (x: number, y: number) => [x, y],
      convertToViewportPoint: (x: number, y: number) => [x, y],
    }),
    render: (args: Record<string, unknown>) => {
      h.renderArgs.push(args)
      return { promise: Promise.resolve(), cancel: () => {} }
    },
    streamTextContent: () => 'text-content-stream',
    getAnnotations: () => Promise.resolve(h.pageAnnotations),
  }
  class TextLayer {
    constructor(args: Record<string, unknown>) {
      h.textLayerArgs.push(args)
    }
    render() {
      return Promise.resolve()
    }
    cancel() {}
  }
  class AnnotationLayer {
    constructor(args: Record<string, unknown>) {
      h.annotationLayerConstructorArgs.push(args)
    }
    render(args: Record<string, unknown>) {
      h.annotationLayerRenderArgs.push(args)
      const div = args.div as HTMLElement | undefined
      const pageNumber = Number(div?.getAttribute('data-page-number') ?? '0')
      if (h.annotationLayerFailPages.includes(pageNumber)) {
        return Promise.reject(new Error(`annotation layer exploded on page ${pageNumber}`))
      }
      return Promise.resolve()
    }
  }
  return {
    AnnotationMode: ANNOTATION_MODE,
    AnnotationEditorType: ANNOTATION_EDITOR_TYPE,
    AnnotationLayer,
    TextLayer,
    PDFWorker: {
      create: (args: Record<string, unknown>) => {
        h.pdfWorkerCreateArgs.push(args)
        h.lastPdfWorker = { destroy: () => {} }
        return h.lastPdfWorker
      },
    },
    getDocument: (args: Record<string, unknown>) => {
      h.getDocumentArgs.push(args)
      return {
        promise: Promise.resolve({
          numPages: h.numPages,
          getPage: () => Promise.resolve(page),
          annotationStorage: makeAnnotationStorage(),
          getFieldObjects: () =>
            h.fieldObjectsError ? Promise.reject(h.fieldObjectsError) : Promise.resolve(h.fieldObjects),
          saveDocument: () => {
            h.saveDocumentCalls++
            return Promise.resolve(h.savedBytes)
          },
        }),
        destroy: () => Promise.resolve(),
      }
    },
  }
})

const ENTRY: LibraryEntry = {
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

interface FetchLog {
  url: string
  init?: RequestInit
}

let fetchLog: FetchLog[] = []
/** Epic #2034 gate fix (test-analysis F3): when set, the fake server answers
 *  /office-pdf fetches with exactly these bytes (no ETag — the office route
 *  carries no version token), so a test can assert byte identity across the
 *  API → getDocument boundary. Null keeps the shared binaryResponse default,
 *  so every existing test keeps its exact behaviour. */
let officePdfBody: ArrayBuffer | null = null
/** Asset paths (relative to /pdfjs/) the fake server should answer with the
 *  SPA's index.html and HTTP 200 — the FR-018b trap. */
let htmlShellFor: string[] = []
let workerConstructions: { url: string; options?: WorkerOptions }[] = []
let workerThrows: Error | null = null

function jsonResponse(body: unknown): Response {
  return {
    ok: true,
    status: 200,
    headers: new Headers({ 'content-type': 'application/json' }),
    json: () => Promise.resolve(body),
  } as unknown as Response
}

// ADR-083 EMB-007 — the `ETag` default here is what fetchPdfBytes's
// downloadLibraryFileVersioned call reads as this document's version token.
// Every existing test (asset probes, the initial PDF fetch) goes through
// this same helper, so it always carries one — a test asserting a SPECIFIC
// token (the version-token suite below) passes its own header via `etag`.
function binaryResponse(etag: string | null = '"v1:initial"'): Response {
  return {
    ok: true,
    status: 200,
    headers: new Headers({
      'content-type': 'application/octet-stream',
      ...(etag ? { ETag: etag } : {}),
    }),
    arrayBuffer: () => Promise.resolve(new ArrayBuffer(8)),
  } as unknown as Response
}

function htmlShellResponse(): Response {
  return {
    ok: true,
    status: 200,
    headers: new Headers({ 'content-type': 'text/html; charset=utf-8' }),
    text: () => Promise.resolve('<!doctype html><div id="root"></div>'),
  } as unknown as Response
}

// LibraryPreviewPane normally owns the ONE header row every editable preview
// body portals its View/Edit/Save controls into (see previewHeaderSlot.tsx) —
// without a real slot element, PreviewHeaderPortal renders nothing at all,
// which would make every Edit-mode test below unable to find its own
// buttons. This harness reproduces just that slot, not the rest of the pane.
function HeaderSlotHarness({ children }: { children: ReactNode }) {
  const [slot, setSlot] = useState<HTMLDivElement | null>(null)
  return (
    <div>
      <div ref={setSlot} data-testid="header-slot" />
      <PreviewHeaderSlotProvider slot={slot}>{children}</PreviewHeaderSlotProvider>
    </div>
  )
}

async function renderPreview() {
  const mod = await import('./LibraryPdfPreview')
  return {
    mod,
    ...render(
      <HeaderSlotHarness>
        <mod.LibraryPdfPreview workspaceId="ws-1" entry={ENTRY} />
      </HeaderSlotHarness>,
    ),
  }
}

beforeEach(async () => {
  // A mocked module's factory runs once per module registry. Without a reset
  // the laziness counter would be stuck at 1 from whichever test ran first,
  // and the laziness assertion would be measuring test order rather than the
  // import graph.
  vi.resetModules()
  h.moduleLoads = 0
  h.getDocumentArgs = []
  h.renderArgs = []
  h.textLayerArgs = []
  h.pdfWorkerCreateArgs = []
  h.lastPdfWorker = null
  h.numPages = 1
  h.pageAnnotations = []
  h.fieldObjects = null
  h.fieldObjectsError = null
  h.annotationLayerFailPages = []
  h.savedBytes = new Uint8Array([1, 2, 3])
  h.saveDocumentCalls = 0
  h.annotationStorageSetValueCalls = []
  h.annotationStorageRemoveCalls = []
  h.annotationLayerConstructorArgs = []
  h.annotationLayerRenderArgs = []
  fetchLog = []
  officePdfBody = null
  htmlShellFor = []
  workerConstructions = []
  workerThrows = null
  useUiStore.setState({ toasts: [] })

  const mod = await import('./LibraryPdfPreview')
  mod.__resetPdfAssetProbeForTests()

  // Same module-registry generation as `mod` above — see the `let
  // PreviewHeaderSlotProvider` doc comment for why this must be re-imported
  // per test rather than bound once at file load.
  const headerSlotModule = await import('./previewHeaderSlot')
  PreviewHeaderSlotProvider = headerSlotModule.PreviewHeaderSlotProvider

  const api = await import('@/lib/api')
  mockedPutBinary = vi.mocked(api.putLibraryContentBinary)
  mockedPutBinary.mockReset()

  // Epic #2034 T-0/T-16 — the `vi.mock('@/lib/api')` factory's passthrough
  // spies are created once per file and `vi.resetModules()` does not re-run
  // the factory, so their call history would carry every earlier test's calls
  // into the office tests: T-0's "zero versioned-download calls" oracle and
  // T-16's "exactly two office calls" oracle each counted other tests'
  // traffic (measured: 29 and 4). `mockClear` wipes ONLY the call log —
  // `mockReset` here would also strip the passthrough implementation and
  // break every default-source test that rides it.
  vi.mocked(api.downloadLibraryFileVersioned).mockClear()
  vi.mocked(api.fetchLibraryOfficePdf).mockClear()
  // ADR-083 EMB-007 — putLibraryContentBinary now returns the wrapped
  // {data, version} shape; `version` here is deliberately DIFFERENT from the
  // load's own "v1:initial" (binaryResponse's default ETag) so a test can
  // tell "sent the token from the READ" apart from "sent the token from a
  // PRIOR SAVE".
  mockedPutBinary.mockResolvedValue({
    data: {
      name: 'doc.pdf',
      path: 'reports/doc.pdf',
      is_dir: false,
      is_hidden: false,
      size: 4096,
      modified_at: '2026-08-22T10:15:00Z',
      is_text_editable: false,
    },
    version: 'v1:after-save',
  })

  vi.stubGlobal(
    'fetch',
    vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      fetchLog.push({ url, init })
      if (url.startsWith('/pdfjs/')) {
        const rel = url.slice('/pdfjs/'.length)
        if (htmlShellFor.includes(rel)) return Promise.resolve(htmlShellResponse())
        if (rel === 'asset-manifest.json') return Promise.resolve(jsonResponse(MANIFEST))
        return Promise.resolve(binaryResponse())
      }
      if (url.includes('/office-pdf')) {
        // The office route serves BYTES with no version token (FR-019): no
        // ETag header, and the body the test planted when it needs a
        // distinctive one (the bytes-to-canvas contract row below).
        return Promise.resolve({
          ok: true,
          status: 200,
          headers: new Headers({ 'content-type': 'application/pdf' }),
          arrayBuffer: () => Promise.resolve(officePdfBody ?? new ArrayBuffer(8)),
        } as unknown as Response)
      }
      if (url.includes('/api/v1/library/')) return Promise.resolve(binaryResponse())
      return Promise.reject(new Error(`unexpected fetch: ${url}`))
    }),
  )

  vi.stubGlobal(
    'Worker',
    class FakeWorker {
      constructor(url: string | URL, options?: WorkerOptions) {
        if (workerThrows) throw workerThrows
        workerConstructions.push({ url: String(url), options })
      }
      terminate() {}
    },
  )

  // jsdom has no 2D canvas implementation. The main page canvas only needs a
  // context object to hand to PDF.js (mocked, never calls back into it), but
  // LibrarySignaturePad's freehand drawing and LibraryPdfPreview's own
  // signature-preview overlay both draw with REAL Canvas 2D calls — so this
  // stub needs every method/property either actually touches.
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue({
    scale: () => {},
    beginPath: () => {},
    moveTo: () => {},
    lineTo: () => {},
    stroke: () => {},
    clearRect: () => {},
    lineCap: '',
    lineJoin: '',
    lineWidth: 0,
    strokeStyle: '',
  } as unknown as CanvasRenderingContext2D)

  // jsdom does not implement the Pointer Events capture methods at all (not
  // even as a throwing stub `vi.spyOn` could wrap) — the real
  // signature-drawing canvas calls them directly (setPointerCapture on
  // pointerdown, release/has on pointerup) so drawing keeps tracking a
  // pointer that leaves the canvas mid-stroke.
  const elementProto = HTMLElement.prototype as unknown as {
    setPointerCapture: (id: number) => void
    releasePointerCapture: (id: number) => void
    hasPointerCapture: (id: number) => boolean
  }
  elementProto.setPointerCapture = () => {}
  elementProto.releasePointerCapture = () => {}
  elementProto.hasPointerCapture = () => true
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

/** The single getDocument() call the component made. */
async function documentOptions(): Promise<Record<string, unknown>> {
  await waitFor(() => expect(h.getDocumentArgs).toHaveLength(1))
  return h.getDocumentArgs[0]
}

describe('LibraryPdfPreview — laziness (FR-018)', () => {
  // MUST BE THE FIRST describe IN THIS FILE. Vitest instantiates a mocked
  // module once per file and `vi.resetModules()` does not re-run the factory,
  // so `moduleLoads` can only be observed transitioning 0 -> 1 on the very
  // first render. Reordering this block does NOT make it pass silently — the
  // guard below fails with this explanation.
  it('does not load pdfjs-dist until a PDF is actually opened', async () => {
    expect(
      h.everLoaded,
      'pdfjs-dist was already loaded before this test ran — move this describe block back to the top of the file (see the comment above it)',
    ).toBe(false)

    // Importing the component module must not drag the parser in with it.
    await import('./LibraryPdfPreview')
    // MUTATION THIS DIES ON: convert the `await import('pdfjs-dist')` inside
    // the effect into a top-level `import ... from 'pdfjs-dist'`. The mock
    // factory then runs at module-import time and this count is 1 before
    // anything rendered — which is exactly the ~1.6 MB of parser landing in
    // the initial payload.
    expect(h.moduleLoads).toBe(0)

    await renderPreview()
    await documentOptions()
    expect(h.moduleLoads).toBe(1)
  })
})

describe('LibraryPdfPreview — hardening at the call site (spec test 67)', () => {
  it('disables XFA on getDocument', async () => {
    await renderPreview()
    // MUTATION THIS DIES ON: delete `enableXfa: false` from the getDocument
    // options (or flip it to true) in LibraryPdfPreview.tsx. XFA is a scripting
    // surface and D15.7 requires it off.
    expect(await documentOptions()).toMatchObject({ enableXfa: false })
  })

  it('does not pass isEvalSupported, which no longer exists in pdfjs-dist 6.2.108', async () => {
    await renderPreview()
    // MUTATION THIS DIES ON: adding `isEvalSupported: false` back to the
    // getDocument options. It reads like hardening and is not: the option was
    // removed upstream, so PDF.js ignores the key and any assertion on it
    // passes forever. The no-eval property belongs to the build gate over the
    // shipped artefact (spec test 121), not here.
    expect(await documentOptions()).not.toHaveProperty('isEvalSupported')
  })
})

describe('LibraryPdfPreview — read-only rendering (spec test 74, NB-17)', () => {
  it('renders annotations read-only: never ENABLE_FORMS, never ENABLE_STORAGE, never editing', async () => {
    await renderPreview()
    await waitFor(() => expect(h.renderArgs).toHaveLength(1))
    const opts = h.renderArgs[0]
    // MUTATION THIS DIES ON: change `annotationMode` to
    // AnnotationMode.ENABLE_FORMS (or ENABLE_STORAGE), or set
    // `isEditing: true`. Those are the modes that turn a read-only page into
    // live, editable form widgets — the capability NB-17 keeps out of this
    // release.
    expect(opts.annotationMode).toBe(ANNOTATION_MODE.ENABLE)
    expect(opts.annotationMode).not.toBe(ANNOTATION_MODE.ENABLE_FORMS)
    expect(opts.annotationMode).not.toBe(ANNOTATION_MODE.ENABLE_STORAGE)
    expect(opts.isEditing).toBe(false)
  })

  it('builds a text layer over every page so text can be selected and searched', async () => {
    h.numPages = 2
    await renderPreview()
    // MUTATION THIS DIES ON: delete the `new pdfjs.TextLayer({...})` block.
    // The canvas alone renders a picture of a document: no selection, no
    // in-page search, nothing for a screen reader.
    await waitFor(() => expect(h.textLayerArgs).toHaveLength(2))
    expect(h.textLayerArgs[0]).toMatchObject({ textContentSource: 'text-content-stream' })
    expect(h.textLayerArgs[0].container).toBeInstanceOf(HTMLElement)
  })
})

describe('LibraryPdfPreview — runtime assets (FR-018a/b)', () => {
  it('points PDF.js at all four runtime asset directories', async () => {
    await renderPreview()
    const opts = await documentOptions()
    // MUTATION THIS DIES ON: drop any one of cMapUrl / standardFontDataUrl /
    // wasmUrl / iccUrl (or cMapPacked / useWasm). Each omission degrades
    // SILENTLY and specifically — no cmaps means a CJK PDF renders blank, no
    // standard_fonts means wrong metrics, no wasm means a scanned PDF loses
    // its images. None of them raises an error on its own.
    expect(opts).toMatchObject({
      cMapUrl: '/pdfjs/cmaps/',
      cMapPacked: true,
      standardFontDataUrl: '/pdfjs/standard_fonts/',
      wasmUrl: '/pdfjs/wasm/',
      useWasm: true,
      iccUrl: '/pdfjs/iccs/',
    })
  })

  it('names the missing directory when an asset 404s, instead of rendering blank', async () => {
    vi.mocked(fetch).mockImplementation((input: RequestInfo | URL) => {
      const url = String(input)
      if (url === '/pdfjs/asset-manifest.json') return Promise.resolve(jsonResponse(MANIFEST))
      if (url === '/pdfjs/cmaps/78-EUC-H.bcmap') {
        return Promise.resolve({ ok: false, status: 404, headers: new Headers() } as unknown as Response)
      }
      return Promise.resolve(binaryResponse())
    })
    await renderPreview()
    // MUTATION THIS DIES ON: delete the `if (!res.ok)` branch in fetchAsset, or
    // stop probing the asset directories at all. The pane would then show a
    // blank page with no indication that character maps are missing.
    const alert = await screen.findByRole('alert')
    expect(alert.textContent).toContain('cmaps')
    expect(alert.textContent).toContain('404')
    expect(h.getDocumentArgs).toHaveLength(0)
  })

  it('treats an HTTP 200 index.html for an asset as a failure, not a success', async () => {
    // The exact FR-018b trap: newSPAHandler answers any unknown path with
    // index.html and HTTP 200, so `res.ok` is true for a file that does not
    // exist.
    htmlShellFor = ['standard_fonts/FoxitSans.pfb']
    await renderPreview()
    // MUTATION THIS DIES ON: delete the `content-type: text/html` check in
    // fetchAsset. With only `res.ok` consulted, this scenario reports success
    // and the PDF renders with wrong metrics and no error anywhere.
    const alert = await screen.findByRole('alert')
    expect(alert.textContent).toContain('standard_fonts')
    expect(h.getDocumentArgs).toHaveLength(0)
  })
})

describe('LibraryPdfPreview — the parser runs on a real worker (FR-019c)', () => {
  it('constructs a module Worker and hands it to PDF.js as the transport', async () => {
    await renderPreview()
    await documentOptions()
    // MUTATION THIS DIES ON: remove `worker: pdfWorker` from the getDocument
    // options (or stop constructing the Worker and let PDF.js bootstrap its
    // own). PDF.js's own bootstrap has a fallback branch that silently moves
    // parsing to the main thread with `warn("Setting up fake worker.")` as the
    // only symptom. Handing it a port removes that branch entirely.
    expect(workerConstructions).toHaveLength(1)
    expect(workerConstructions[0].url).toBe('/pdfjs/pdf.worker.min.mjs')
    expect(workerConstructions[0].options).toMatchObject({ type: 'module' })
    expect(h.pdfWorkerCreateArgs).toHaveLength(1)
    expect(h.pdfWorkerCreateArgs[0].port).toBeInstanceOf(Worker)
    expect(h.getDocumentArgs[0].worker).toBe(h.lastPdfWorker)
  })

  it('fails visibly when the worker cannot start, rather than parsing on the main thread', async () => {
    workerThrows = new Error('Refused to create a worker: violates Content-Security-Policy')
    await renderPreview()
    // MUTATION THIS DIES ON: swallow the Worker constructor failure and call
    // getDocument without a worker. That is the silent main-thread fallback
    // FR-019c forbids — it looks like success and is the slowest, least
    // isolated path through the parser.
    const alert = await screen.findByRole('alert')
    expect(alert.textContent).toContain('worker')
    expect(h.getDocumentArgs).toHaveLength(0)
  })
})

describe('LibraryPdfPreview — where the bytes come from', () => {
  it('reads the PDF over the authenticated Library endpoint with credentials', async () => {
    await renderPreview()
    await documentOptions()
    const expected = libraryDownloadUrl('ws-1', 'reports/doc.pdf')
    const call = fetchLog.find((f) => f.url === expected)
    // MUTATION THIS DIES ON: switch the byte fetch to the unauthenticated
    // /library-preview/<token>/ path, or drop `credentials: 'include'`. The
    // token path exists for sandboxed DOCUMENTS; a PDF is never a document
    // here, and §10.4 deliberately leaves .pdf off the inline allow-list.
    expect(call, `no fetch of ${expected} in ${JSON.stringify(fetchLog.map((f) => f.url))}`).toBeTruthy()
    expect(call?.init?.credentials).toBe('include')
    expect(fetchLog.some((f) => f.url.includes('/library-preview/'))).toBe(false)
  })

  it('surfaces a failed read instead of an empty pane', async () => {
    vi.mocked(fetch).mockImplementation((input: RequestInfo | URL) => {
      const url = String(input)
      if (url.startsWith('/pdfjs/')) {
        const rel = url.slice('/pdfjs/'.length)
        return Promise.resolve(rel === 'asset-manifest.json' ? jsonResponse(MANIFEST) : binaryResponse())
      }
      return Promise.resolve({ ok: false, status: 403, headers: new Headers() } as unknown as Response)
    })
    await renderPreview()
    // MUTATION THIS DIES ON: drop the `if (!res.ok)` check in fetchPdfBytes.
    // PDF.js would then be handed the error page's bytes and fail with an
    // opaque parser message, or with nothing at all — no alert ever renders.
    const alert = await screen.findByRole('alert')
    // Spec §4 item 1a: this card shows the server's sentence WITHOUT the
    // status number. A 403 read maps to the permission sentence (api-error
    // line for status 403), and the number itself must not appear on the
    // card — including the heading and button, which never carry it.
    expect(alert.textContent).toContain("You don't have permission to perform this action.")
    expect(alert.textContent).not.toContain('403')
  })
})

// ── Feature B — PDF form-fill and drawn signature ──────────────────────────
// (library-b-c-design-2026-09-07.md). These tests exercise the boundary this
// component actually owns: the Edit-mode toggle, wiring a REAL
// `annotationStorage` object into PDF.js's `AnnotationLayer` so a widget's
// own change listener can mark the document dirty, the honest "no fields"
// state, and the save round-trip to `putLibraryContentBinary`. What PDF.js
// itself does inside a real `<input>` once `AnnotationLayer.render()` runs is
// out of this suite's reach (that mechanism is measured separately — ADR-067
// D15.3 — against a real pdfjs-dist build, not this mock).

async function enterEditMode() {
  const editButton = await screen.findByTestId('library-pdf-mode-edit')
  await waitFor(() => expect(editButton).not.toBeDisabled())
  fireEvent.click(editButton)
}

describe('LibraryPdfPreview — Edit mode toggle', () => {
  it('starts in View mode and offers a disabled Edit toggle while the document is still loading', async () => {
    await renderPreview()
    const viewButton = screen.getByTestId('library-pdf-mode-view')
    const editButton = screen.getByTestId('library-pdf-mode-edit')
    expect(viewButton).toHaveAttribute('aria-pressed', 'true')
    expect(editButton).toHaveAttribute('aria-pressed', 'false')
    // No Save/Add-signature affordance outside Edit mode.
    expect(screen.queryByTestId('library-pdf-save')).not.toBeInTheDocument()
    expect(screen.queryByTestId('library-pdf-add-signature')).not.toBeInTheDocument()
  })

  it('switches to Edit mode and mounts a real PDF.js AnnotationLayer, wired to the document\'s own annotationStorage', async () => {
    await renderPreview()
    await enterEditMode()

    expect(screen.getByTestId('library-pdf-mode-edit')).toHaveAttribute('aria-pressed', 'true')
    // MUTATION THIS DIES ON: entering Edit mode without ever constructing an
    // AnnotationLayer — AcroForm fields would render, but stay inert.
    await waitFor(() => expect(h.annotationLayerConstructorArgs).toHaveLength(1))
    await waitFor(() => expect(h.annotationLayerRenderArgs).toHaveLength(1))
    expect(h.annotationLayerRenderArgs[0]).toMatchObject({ renderForms: true, enableScripting: false })
    // MUTATION THIS DIES ON: constructing the layer with a FRESH
    // AnnotationStorage instead of the document's own — a widget's fill
    // would then never reach saveDocument().
    expect(h.annotationLayerConstructorArgs[0].annotationStorage).toBeTruthy()

    // "Add signature" is offered the moment Edit mode is entered.
    expect(screen.getByTestId('library-pdf-add-signature')).toBeInTheDocument()
  })

  it('tears the AnnotationLayer back down when returning to View, without touching annotationStorage', async () => {
    await renderPreview()
    await enterEditMode()
    await waitFor(() => expect(h.annotationLayerConstructorArgs).toHaveLength(1))

    fireEvent.click(screen.getByTestId('library-pdf-mode-view'))

    // MUTATION THIS DIES ON: leaving the annotation-layer <div> mounted in
    // View mode — the read-only pane must show a flat picture, not live
    // widgets (NB-17's base-render contract still applies in View mode).
    await waitFor(() => expect(document.querySelector('.omnipus-pdf-annotation-layer')).toBeNull())
    expect(h.annotationStorageRemoveCalls).toHaveLength(0)
  })
})

describe('LibraryPdfPreview — no AcroForm fields (honest state)', () => {
  it('offers no fill affordance but still offers a signature when the PDF has no fields', async () => {
    h.fieldObjects = null
    await renderPreview()
    await enterEditMode()

    await waitFor(() =>
      expect(screen.getByTestId('library-pdf-no-fields-note').textContent).toContain('no fillable form fields'),
    )
    // MUTATION THIS DIES ON: hiding "Add signature" whenever there are no
    // form fields — library-b-c-design-2026-09-07.md is explicit that the
    // two are independent: "a drawn signature is still offered."
    expect(screen.getByTestId('library-pdf-add-signature')).toBeInTheDocument()
  })

  it('does not show the no-fields note when the PDF does have AcroForm fields', async () => {
    h.fieldObjects = { name: [{ id: '1' }] }
    h.pageAnnotations = [{ id: '1', fieldName: 'name', rect: [0, 0, 10, 10] }]
    await renderPreview()
    await enterEditMode()

    await waitFor(() => expect(h.annotationLayerRenderArgs).toHaveLength(1))
    expect(screen.queryByTestId('library-pdf-no-fields-note')).not.toBeInTheDocument()
  })
})

// ── Edit mode, when something in it FAILS ──────────────────────────────────
// Everything above tests Edit mode working. The three tests below are the
// cases where a piece of it did not, all of which used to end in an overlay
// that looked exactly like "this PDF has no fields".

/**
 * The toast store as the COMPONENT sees it.
 *
 * `vi.resetModules()` in beforeEach gives every test a fresh module registry,
 * so the `useUiStore` imported at the top of this FILE is a different store
 * object than the one the freshly-imported component pushes toasts into —
 * exactly the hazard the `PreviewHeaderSlotProvider` and `mockedPutBinary`
 * comments above describe. Reading the stale one always reports an empty
 * list, i.e. an assertion that cannot fail; this was caught by writing the
 * assertion first and watching it fail against working code.
 */
async function currentToastMessages(): Promise<string[]> {
  const { useUiStore: liveStore } = await import('@/store/ui')
  return liveStore.getState().toasts.map((t) => t.message)
}

/** How many times an AnnotationLayer render was attempted for a given page —
 *  read off the div the component passed, since the mocked `page` object is
 *  shared by every page. */
function annotationRendersForPage(pageNumber: number): number {
  return h.annotationLayerRenderArgs.filter(
    (args) => (args.div as HTMLElement | undefined)?.getAttribute('data-page-number') === String(pageNumber),
  ).length
}

describe('LibraryPdfPreview — a page whose form layer fails (F5)', () => {
  it('says so, still builds the LATER pages, and retries that page the next time Edit is entered', async () => {
    h.numPages = 2
    h.annotationLayerFailPages = [1]
    await renderPreview()
    await enterEditMode()

    // MUTATION THIS DIES ON: no try/catch around the layer render — the
    // rejection escapes the bare `void (async () => …)()`, the loop ends, and
    // nothing is ever said.
    const note = await screen.findByTestId('library-pdf-edit-layer-error')
    expect(note.textContent).toMatch(/page 1/i)
    expect(note.textContent).toMatch(/annotation layer exploded/i)
    expect(await currentToastMessages()).toEqual(
      expect.arrayContaining([expect.stringMatching(/page 1/i)]),
    )

    // MUTATION THIS DIES ON: letting one page's failure end the loop — page 2
    // is a perfectly good page and must still get its interactive layer.
    await waitFor(() =>
      expect(
        document.querySelector('[data-testid="library-pdf-annotation-layer"][data-page-number="2"]'),
      ).not.toBeNull(),
    )
    // The failed page's empty overlay is removed, not left floating over the
    // page pretending to be a form layer.
    expect(
      document.querySelector('[data-testid="library-pdf-annotation-layer"][data-page-number="1"]'),
    ).toBeNull()

    expect(annotationRendersForPage(1)).toBe(1)
    expect(annotationRendersForPage(2)).toBe(1)

    // Leave Edit and come back.
    fireEvent.click(screen.getByTestId('library-pdf-mode-view'))
    await waitFor(() => expect(document.querySelector('.omnipus-pdf-annotation-layer')).toBeNull())
    fireEvent.click(screen.getByTestId('library-pdf-mode-edit'))

    // A failed page is retried on the next Edit entry.
    //
    // HONESTY NOTE, because this assertion is weaker than it looks: moving
    // the `annotationLayerDivsRef` registration back BEFORE the render (the
    // old order) does NOT break this — measured, not assumed. Leaving Edit
    // mode clears that whole map (the `mode !== 'edit'` teardown), so the
    // `has()` guard never survives a toggle either way. The review note that
    // prompted this fix claimed early registration made the skip permanent;
    // against this code it does not. Registering only after a successful
    // render is still the right shape — the map's entries then mean what
    // their name says — but this line is NOT what proves it.
    //
    // MUTATION THIS DIES ON: dropping the `.clear()` from that teardown, or
    // leaving a failed page's div registered and in the DOM — either makes a
    // page that failed once stay broken with no way back.
    await waitFor(() => expect(annotationRendersForPage(1)).toBe(2))
  })
})

describe('LibraryPdfPreview — the fillable-fields probe failed (F6)', () => {
  it('says the check could not be made, rather than rendering the same nothing as "no fields"', async () => {
    h.fieldObjectsError = new Error('field objects unavailable')
    await renderPreview()
    await enterEditMode()

    // MUTATION THIS DIES ON: `.catch(() => setHasFormFields(null))` — the
    // error is discarded and `null` is indistinguishable from "not asked
    // yet", so the reader is told nothing at all.
    const note = await screen.findByTestId('library-pdf-field-probe-error')
    expect(note.textContent).toMatch(/could not check/i)
    // And it must NOT claim the document has no fields — that is a different,
    // and here unknown, fact.
    expect(screen.queryByTestId('library-pdf-no-fields-note')).not.toBeInTheDocument()
  })
})

describe('LibraryPdfPreview — a signature that cannot be drawn (F7)', () => {
  it('is not written into the document at all, and says why', async () => {
    await renderPreview()
    await enterEditMode()
    await waitFor(() => expect(h.annotationLayerConstructorArgs).toHaveLength(1))

    fireEvent.click(screen.getByTestId('library-pdf-add-signature'))
    const canvas = await screen.findByTestId('library-pdf-signature-canvas')
    fireEvent.pointerDown(canvas, { clientX: 10, clientY: 10, pointerId: 1 })
    fireEvent.pointerMove(canvas, { clientX: 40, clientY: 30, pointerId: 1 })
    fireEvent.pointerUp(canvas, { clientX: 40, clientY: 30, pointerId: 1 })

    // The preview canvas now fails to give up a 2D context — one of the three
    // ways `renderSignaturePreview` can bail, every one of which used to bail
    // AFTER the ink had already been committed to annotationStorage.
    vi.mocked(HTMLCanvasElement.prototype.getContext).mockReturnValue(
      null as unknown as CanvasRenderingContext2D,
    )
    fireEvent.click(screen.getByTestId('library-pdf-signature-insert'))

    // MUTATION THIS DIES ON: calling `annotationStorage.setValue` before
    // drawing (the old order) — an invisible ink annotation would be in the
    // document, and in the next saved file, with nothing on screen to show
    // for it or to remove it with.
    expect(h.annotationStorageSetValueCalls).toHaveLength(0)
    expect(screen.queryByTestId('library-pdf-signature-preview')).not.toBeInTheDocument()
    expect(screen.queryByTestId('library-pdf-signature-list')).not.toBeInTheDocument()

    // Pressing Insert produced a signature or a reason — never silence.
    await waitFor(async () =>
      expect(await currentToastMessages()).toEqual(
        expect.arrayContaining([expect.stringMatching(/could not be drawn/i)]),
      ),
    )
  })
})

describe('LibraryPdfPreview — a fill interaction marks the document dirty', () => {
  it('enables Save once the wired annotationStorage reports a field was filled', async () => {
    h.fieldObjects = { name: [{ id: '1' }] }
    h.pageAnnotations = [{ id: '1', fieldName: 'name', rect: [0, 0, 10, 10] }]
    await renderPreview()
    await enterEditMode()
    await waitFor(() => expect(h.annotationLayerConstructorArgs).toHaveLength(1))

    const saveButton = screen.getByTestId('library-pdf-save')
    expect(saveButton).toBeDisabled()

    // Exactly what a real AcroForm text widget's own `input` listener does
    // internally (verified against pdf.mjs's TextWidgetAnnotationElement.render:
    // `storage.setValue(id, { value: event.target.value })`) — called here on
    // the SAME storage object the component wired into AnnotationLayer.
    const annotationStorage = h.annotationLayerConstructorArgs[0].annotationStorage as {
      setValue: (key: string, value: unknown) => void
    }
    fireEvent.click(screen.getByTestId('library-pdf-mode-edit')) // no-op, already in edit; keeps intent explicit
    act(() => annotationStorage.setValue('1', { value: 'Jane Doe' }))

    // MUTATION THIS DIES ON: not wiring `annotationStorage.onSetModified` to
    // dirty state — a filled field would silently fail to enable Save.
    await waitFor(() => expect(saveButton).not.toBeDisabled())
  })
})

describe('LibraryPdfPreview — signature placement', () => {
  it('places a drawn signature into the SAME annotationStorage the AnnotationLayer uses, and marks the document dirty', async () => {
    await renderPreview()
    await enterEditMode()
    await waitFor(() => expect(h.annotationLayerConstructorArgs).toHaveLength(1))

    fireEvent.click(screen.getByTestId('library-pdf-add-signature'))
    const canvas = await screen.findByTestId('library-pdf-signature-canvas')

    fireEvent.pointerDown(canvas, { clientX: 10, clientY: 10, pointerId: 1 })
    fireEvent.pointerMove(canvas, { clientX: 40, clientY: 30, pointerId: 1 })
    fireEvent.pointerUp(canvas, { clientX: 40, clientY: 30, pointerId: 1 })

    fireEvent.click(screen.getByTestId('library-pdf-signature-insert'))

    // MUTATION THIS DIES ON: building the ink entry against a DIFFERENT
    // AnnotationStorage than the one AnnotationLayer/saveDocument share —
    // the signature would be invisible to saveDocument().
    expect(h.annotationStorageSetValueCalls).toHaveLength(1)
    const [{ key, value }] = h.annotationStorageSetValueCalls as [{ key: string; value: Record<string, unknown> }]
    expect(key.startsWith('pdfjs_internal_editor_')).toBe(true)
    expect(value.annotationType).toBe(15)
    expect(value.deleted).toBe(false)

    // A visible, removable preview appears, and Save is now enabled.
    expect(screen.getByTestId('library-pdf-signature-preview')).toBeInTheDocument()
    await waitFor(() => expect(screen.getByTestId('library-pdf-save')).not.toBeDisabled())

    // Removing it clears both the preview and the storage entry.
    fireEvent.click(screen.getByTestId(`library-pdf-signature-remove-${key}`))
    expect(h.annotationStorageRemoveCalls).toEqual([key])
    expect(screen.queryByTestId('library-pdf-signature-preview')).not.toBeInTheDocument()
  })
})

describe('LibraryPdfPreview — Save', () => {
  it('saves via doc.saveDocument() -> base64 -> putLibraryContentBinary, and keeps entries on failure', async () => {
    h.fieldObjects = { name: [{ id: '1' }] }
    h.pageAnnotations = [{ id: '1', fieldName: 'name', rect: [0, 0, 10, 10] }]
    h.savedBytes = new Uint8Array([1, 2, 3])
    await renderPreview()
    await enterEditMode()
    await waitFor(() => expect(h.annotationLayerConstructorArgs).toHaveLength(1))

    const annotationStorage = h.annotationLayerConstructorArgs[0].annotationStorage as {
      setValue: (key: string, value: unknown) => void
    }
    act(() => annotationStorage.setValue('1', { value: 'Jane Doe' }))
    const saveButton = await screen.findByTestId('library-pdf-save')
    await waitFor(() => expect(saveButton).not.toBeDisabled())

    // --- failure path first: entries must survive it ---
    mockedPutBinary.mockRejectedValueOnce(new Error('network down'))
    fireEvent.click(saveButton)
    await screen.findByText(/network down/i)
    // MUTATION THIS DIES ON: clearing dirty state or annotationStorage on a
    // failed save — library-b-c-design-2026-09-07.md requires the entry
    // survive a failed save for a retry.
    expect(screen.getByTestId('library-pdf-save')).not.toBeDisabled()
    expect(screen.getByTestId('library-pdf-mode-edit')).toHaveAttribute('aria-pressed', 'true')

    // --- retry, succeeds ---
    mockedPutBinary.mockResolvedValueOnce({
      data: {
        name: 'doc.pdf',
        path: 'reports/doc.pdf',
        is_dir: false,
        is_hidden: false,
        size: 3,
        modified_at: '2026-08-22T10:15:00Z',
        is_text_editable: false,
      },
      version: 'v1:after-save',
    })
    fireEvent.click(screen.getByTestId('library-pdf-save'))

    // 2, not 1: the earlier failed attempt also called doc.saveDocument() —
    // building the bytes and encoding them is not what failed, the PUT was.
    await waitFor(() => expect(h.saveDocumentCalls).toBe(2))
    // 2, not 1: the earlier failed attempt also called putLibraryContentBinary
    // — it rejected, it wasn't skipped. Index [1] is that SECOND, successful
    // call.
    await waitFor(() => expect(mockedPutBinary).toHaveBeenCalledTimes(2))
    type PutBinaryBody = { path: string; content_base64: string; expect_version: string }
    const [wsArg, bodyArg] = mockedPutBinary.mock.calls[1] as [string, PutBinaryBody]
    expect(wsArg).toBe('ws-1')
    expect(bodyArg.path).toBe('reports/doc.pdf')
    // ADR-083 EMB-007 (spec test 101) — the FIRST attempt (network failure,
    // not a version conflict) already sent the token the load's ETag
    // returned (binaryResponse's default "v1:initial", stripped of quotes);
    // the retry sends the SAME one, since nothing invalidated it.
    const [, firstBodyArg] = mockedPutBinary.mock.calls[0] as [string, PutBinaryBody]
    expect(firstBodyArg.expect_version).toBe('v1:initial')
    expect(bodyArg.expect_version).toBe('v1:initial')
    // Independent oracle: decode the base64 back to bytes via the platform's
    // own atob, rather than re-deriving it with the encoder under test.
    const decoded = Uint8Array.from(atob(bodyArg.content_base64), (c) => c.charCodeAt(0))
    expect(Array.from(decoded)).toEqual([1, 2, 3])

    // A saved PDF re-opens showing the entered values: the component
    // re-parses the just-saved bytes (no extra network fetch for them) and
    // returns to View mode.
    await waitFor(() => expect(h.getDocumentArgs).toHaveLength(2))
    expect(h.getDocumentArgs[1].data).toBe(h.savedBytes)
    await waitFor(() => expect(screen.getByTestId('library-pdf-mode-view')).toHaveAttribute('aria-pressed', 'true'))
    const libraryGetCount = fetchLog.filter((f) => f.url.includes('/api/v1/library/')).length
    expect(libraryGetCount).toBe(1)
  })

  // ADR-083 EMB-004/EMB-007 (spec test 101, "reads-token-from-download-and-
  // sends-it", paired half) — the version-token round trip this component's
  // loader/save exist for: a stale token surfaces a distinguishable
  // CONFLICT (never the generic error path), a refused save is never
  // resent automatically, and a retry sends the token the 409 body handed
  // back — never the stale one that was refused, and never the original
  // load's token either.
  it("surfaces a stale-token save as a conflict, and a retry sends the FRESH token from the 409 — not the original load's", async () => {
    h.fieldObjects = { name: [{ id: '1' }] }
    h.pageAnnotations = [{ id: '1', fieldName: 'name', rect: [0, 0, 10, 10] }]
    await renderPreview()
    await enterEditMode()
    await waitFor(() => expect(h.annotationLayerConstructorArgs).toHaveLength(1))

    const annotationStorage = h.annotationLayerConstructorArgs[0].annotationStorage as {
      setValue: (key: string, value: unknown) => void
    }
    act(() => annotationStorage.setValue('1', { value: 'Jane Doe' }))
    const saveButton = await screen.findByTestId('library-pdf-save')
    await waitFor(() => expect(saveButton).not.toBeDisabled())

    // --- first save: the file changed under us since the load ---
    mockedPutBinary.mockRejectedValueOnce(
      new LibraryVersionConflictError(
        {
          error: 'Someone else edited reports/doc.pdf since you opened it.',
          code: 'library_version_conflict',
          path: 'reports/doc.pdf',
          expected_version: 'v1:initial',
          actual_version: 'v1:fresh-from-conflict',
        },
        JSON.stringify({ error: 'Someone else edited reports/doc.pdf since you opened it.' }),
      ),
    )
    fireEvent.click(saveButton)

    // Distinguishable from the generic error path (the round-trip test
    // above): the exact conflict message renders, not the generic
    // "Save failed" fallback a network error produces.
    await screen.findByText(/someone else edited reports\/doc\.pdf/i)
    expect(screen.queryByText(/^save failed$/i)).not.toBeInTheDocument()
    // The entry survives, same as any other refused save
    // (library-b-c-design-2026-09-07.md) — never discarded, always
    // available for the user's own retry.
    expect(screen.getByTestId('library-pdf-save')).not.toBeDisabled()
    // MUTATION THIS DIES ON: auto-retrying the refused save — EMB-004
    // forbids the system resending on its own. Only ONE call so far.
    expect(mockedPutBinary).toHaveBeenCalledTimes(1)
    const [, firstBody] = mockedPutBinary.mock.calls[0] as [string, { expect_version: string }]
    expect(firstBody.expect_version).toBe('v1:initial')

    // --- retry: the user presses the SAME Save button again ---
    mockedPutBinary.mockResolvedValueOnce({
      data: {
        name: 'doc.pdf',
        path: 'reports/doc.pdf',
        is_dir: false,
        is_hidden: false,
        size: 5,
        modified_at: '2026-08-22T10:20:00Z',
        is_text_editable: false,
      },
      version: 'v1:after-retry',
    })
    fireEvent.click(screen.getByTestId('library-pdf-save'))

    await waitFor(() => expect(mockedPutBinary).toHaveBeenCalledTimes(2))
    const [, retryBody] = mockedPutBinary.mock.calls[1] as [string, { expect_version: string }]
    // The load-bearing assertion (CANNOT already be true — see the spec's
    // own review of this phase): the retry sends the token the 409 handed
    // back, never the stale "v1:initial" the refused attempt sent.
    expect(retryBody.expect_version).toBe('v1:fresh-from-conflict')
    expect(retryBody.expect_version).not.toBe('v1:initial')

    await waitFor(() => expect(screen.getByTestId('library-pdf-mode-view')).toHaveAttribute('aria-pressed', 'true'))
  })

  // ADR-083 EMB-007, founder ruling N2 — "no exemption" also means: never
  // fall back to an empty/omitted token just because the read didn't carry
  // one. Exercises exactly the risk this task's own brief names: the
  // backend landing the ETag header concurrently — this is what happens if
  // a build is queried before that lands.
  it('refuses to save with a clear error — never an empty token — when the download carried no ETag', async () => {
    h.fieldObjects = { name: [{ id: '1' }] }
    h.pageAnnotations = [{ id: '1', fieldName: 'name', rect: [0, 0, 10, 10] }]
    vi.mocked(fetch).mockImplementation((input: RequestInfo | URL) => {
      const url = String(input)
      if (url.startsWith('/pdfjs/')) {
        const rel = url.slice('/pdfjs/'.length)
        return Promise.resolve(rel === 'asset-manifest.json' ? jsonResponse(MANIFEST) : binaryResponse())
      }
      if (url.includes('/api/v1/library/')) return Promise.resolve(binaryResponse(null))
      return Promise.reject(new Error(`unexpected fetch: ${url}`))
    })
    await renderPreview()
    await enterEditMode()
    await waitFor(() => expect(h.annotationLayerConstructorArgs).toHaveLength(1))

    const annotationStorage = h.annotationLayerConstructorArgs[0].annotationStorage as {
      setValue: (key: string, value: unknown) => void
    }
    act(() => annotationStorage.setValue('1', { value: 'Jane Doe' }))
    const saveButton = await screen.findByTestId('library-pdf-save')
    await waitFor(() => expect(saveButton).not.toBeDisabled())

    fireEvent.click(saveButton)

    await screen.findByText(/current version/i)
    // MUTATION THIS DIES ON: sending '' or any placeholder token instead of
    // refusing locally — putLibraryContentBinary must never be called.
    expect(mockedPutBinary).not.toHaveBeenCalled()
  })
})


// ── UAT 2026-09-13: D-37 zoom, D-63 signature page default, D-43 dialog width ─
// Scope extension 2026-09-21 (docs/internal/design/components/
// zoomable-view.md, D18): the D-37 zoom control now rides the shared
// `ZoomPill` (`src/components/ui/zoomable-view.tsx`) and its 25%-400%
// `clampZoomScale` range, in place of the old fixed 50%-200% six-step
// ladder and its own bespoke pill JSX — both deleted. These assertions were
// rewritten against `ZoomPill`'s own test ids (`zoomable-view-*`), never
// against the deleted `library-pdf-zoom-*` ids or `nextPdfZoom`.
describe('LibraryPdfPreview — D-37 the reader can magnify a page', () => {
  it('offers zoom out / percent menu / zoom in on the shared ZoomPill; Ctrl+wheel zooms too', async () => {
    const user = userEvent.setup()
    await renderPreview()
    const pages = await screen.findByTestId('library-pdf-pages')
    expect(pages).toHaveAttribute('data-zoom', '1')
    expect(screen.getByTestId('zoomable-view-percent')).toHaveTextContent('100%')

    fireEvent.click(screen.getByTestId('zoomable-view-zoom-in'))
    expect(pages).toHaveAttribute('data-zoom', '1.25')
    expect(screen.getByTestId('zoomable-view-percent')).toHaveTextContent('125%')

    // The percent trigger opens a menu offering Fit and 100% — both reset
    // this reader zoom to 1, since it is a pure multiplier on top of the
    // already-fitted per-page render (there is no separate "fit" scale to
    // reach here). Opened with `userEvent`, per the shared ZoomPill's own
    // precedent (zoomable-view.test.tsx) — Radix's DropdownMenuTrigger opens
    // on a real pointer-event sequence, which a bare `fireEvent.click` does
    // not reproduce.
    await user.click(screen.getByTestId('zoomable-view-percent'))
    await user.click(await screen.findByTestId('zoomable-view-menu-100'))
    expect(pages).toHaveAttribute('data-zoom', '1')

    fireEvent.click(screen.getByTestId('zoomable-view-zoom-in'))
    expect(pages).toHaveAttribute('data-zoom', '1.25')
    await user.click(screen.getByTestId('zoomable-view-percent'))
    await user.click(await screen.findByTestId('zoomable-view-menu-fit'))
    expect(pages).toHaveAttribute('data-zoom', '1')

    fireEvent.click(screen.getByTestId('zoomable-view-zoom-out'))
    expect(pages).toHaveAttribute('data-zoom', '0.8')

    // Ctrl+wheel up = in; a plain wheel is scrolling and must not zoom.
    fireEvent.wheel(pages, { deltaY: -100, ctrlKey: true })
    expect(pages).toHaveAttribute('data-zoom', '1')
    fireEvent.wheel(pages, { deltaY: -100 })
    expect(pages).toHaveAttribute('data-zoom', '1')

    // The shared range's ceiling (400%) disables the zoom-in button.
    for (let i = 0; i < 20; i++) fireEvent.click(screen.getByTestId('zoomable-view-zoom-in'))
    expect(pages).toHaveAttribute('data-zoom', '4')
    expect(screen.getByTestId('zoomable-view-zoom-in')).toBeDisabled()

    // The shared range's floor (25%) disables the zoom-out button.
    for (let i = 0; i < 20; i++) fireEvent.click(screen.getByTestId('zoomable-view-zoom-out'))
    expect(pages).toHaveAttribute('data-zoom', '0.25')
    expect(screen.getByTestId('zoomable-view-zoom-out')).toBeDisabled()
  })

  it('binds the shared +, -, 0, 1 keyboard shortcuts to the pages container', async () => {
    await renderPreview()
    const pages = await screen.findByTestId('library-pdf-pages')
    expect(pages).toHaveAttribute('data-zoom', '1')

    fireEvent.keyDown(pages, { key: '+' })
    expect(pages).toHaveAttribute('data-zoom', '1.25')

    fireEvent.keyDown(pages, { key: '-' })
    expect(pages).toHaveAttribute('data-zoom', '1')

    fireEvent.keyDown(pages, { key: '+' })
    fireEvent.keyDown(pages, { key: '0' })
    expect(pages).toHaveAttribute('data-zoom', '1')

    fireEvent.keyDown(pages, { key: '-' })
    fireEvent.keyDown(pages, { key: '1' })
    expect(pages).toHaveAttribute('data-zoom', '1')
  })

  // Claude review 2026-09-14, cut-list: the zoom gesture called preventDefault
  // inside React's onWheel, which React attaches PASSIVELY at the root — the
  // call is a no-op-with-console-error there, so Ctrl/Cmd+wheel zoomed the
  // PDF *and* the whole browser page. The gesture must be a native
  // non-passive wheel listener on the pages container itself, where
  // preventDefault actually cancels the browser zoom.
  it('registers the Ctrl/Cmd+wheel zoom as a non-passive native wheel listener, and the gesture still zooms', async () => {
    const addEventListenerSpy = vi.spyOn(HTMLElement.prototype, 'addEventListener')
    try {
      await renderPreview()
      const pages = await screen.findByTestId('library-pdf-pages')
      // SOME wheel listener must be registered with passive: false — the
      // React-prop form never registers one at all (React delegates wheel
      // passively at the root), which is exactly the defect.
      const nonPassiveWheel = addEventListenerSpy.mock.calls.filter((call) => {
        if (call[0] !== 'wheel') return false
        const opts = call[2] as AddEventListenerOptions | undefined
        return !!opts && opts.passive === false
      })
      expect(nonPassiveWheel.length).toBeGreaterThan(0)

      // The gesture itself still works through the native listener, and a
      // Ctrl+wheel still calls preventDefault (cancelable event, cancelled).
      expect(pages).toHaveAttribute('data-zoom', '1')
      const wheelEvent = new WheelEvent('wheel', { deltaY: -100, ctrlKey: true, bubbles: true, cancelable: true })
      act(() => {
        pages.dispatchEvent(wheelEvent)
      })
      expect(pages).toHaveAttribute('data-zoom', '1.25')
      expect(wheelEvent.defaultPrevented).toBe(true)
      // A plain wheel (no Ctrl/Cmd) is scrolling, not zooming, and is never
      // cancelled.
      const plainEvent = new WheelEvent('wheel', { deltaY: -100, bubbles: true, cancelable: true })
      act(() => {
        pages.dispatchEvent(plainEvent)
      })
      expect(pages).toHaveAttribute('data-zoom', '1.25')
      expect(plainEvent.defaultPrevented).toBe(false)
    } finally {
      addEventListenerSpy.mockRestore()
    }
  })
})

// ── Sharp zoom (2026-09-22): the canvas backing store follows the reader's
// zoom, capped for memory ─────────────────────────────────────────────────
// Before this, a page's canvas was drawn ONCE at fit-width x device pixel
// ratio and the D-37 zoom above was pure CSS `zoom` on the already-drawn
// bitmap — text softened progressively above 100%. `targetRasterScale` is
// the pure function deciding how many device pixels per CSS pixel a page's
// canvas should carry for a given zoom; these tests prove it (a) tracks
// zoom 1:1 once zoom exceeds 100%, (b) is a no-op at/below 100% (zero
// regression from the pre-existing baseline), (c) is capped, and (d) the
// component actually applies it to a real canvas, not just computes it.
describe('LibraryPdfPreview — sharp zoom: the canvas backing store follows zoom, capped', () => {
  it('targetRasterScale is unchanged (deviceRatio) at and below 100% zoom, and grows 1:1 with zoom until the cap engages', async () => {
    const { targetRasterScale } = await import('./LibraryPdfPreview')
    // A representative fit-width viewport.
    const fitW = 768
    const fitH = 1024
    expect(targetRasterScale(fitW, fitH, 1, 2)).toBe(2)
    expect(targetRasterScale(fitW, fitH, 0.25, 2)).toBe(2)
    // 200% is still comfortably under either cap: exact 1:1 tracking.
    expect(targetRasterScale(fitW, fitH, 2, 2)).toBe(4)
    // 400% on a 2x display is where the area cap engages even for this
    // ordinary page size — less than the naive 8, but still sharper than
    // the flat `deviceRatio` (2) every zoom level rendered at before this
    // fix, and sharper again than the untouched 200% case above.
    const at400 = targetRasterScale(fitW, fitH, 4, 2)
    expect(at400).toBeLessThan(8)
    expect(at400).toBeGreaterThan(4)
  })

  it('caps the backing store so a large page at 400% zoom on a 2x display never exceeds the dimension/area ceiling', async () => {
    const { targetRasterScale, MAX_CANVAS_DIMENSION_PX, MAX_CANVAS_PIXELS } = await import('./LibraryPdfPreview')
    // A wide pane on a large monitor. The NAIVE (uncapped) backing store
    // here would be 1600*2*4 = 12800px wide and 2064*2*4 = 16512px tall —
    // both already past MAX_CANVAS_DIMENSION_PX, at roughly 211 megapixels —
    // far past MAX_CANVAS_PIXELS (4096 * 4096, Safari's canvas-area limit).
    const fitW = 1600
    const fitH = 2064
    const deviceRatio = 2
    const zoom = 4
    const scale = targetRasterScale(fitW, fitH, zoom, deviceRatio)
    const naive = deviceRatio * zoom
    // The cap actually engaged — the result is well below the naive value —
    // but never below the pre-existing, already-shipped baseline (deviceRatio
    // alone): a capped page is still sharper than before the fix, never
    // regressed by it.
    expect(scale).toBeLessThan(naive)
    expect(scale).toBeGreaterThanOrEqual(deviceRatio)
    const backingWidth = fitW * scale
    const backingHeight = fitH * scale
    expect(backingWidth).toBeLessThanOrEqual(MAX_CANVAS_DIMENSION_PX + 1)
    expect(backingHeight).toBeLessThanOrEqual(MAX_CANVAS_DIMENSION_PX + 1)
    expect(backingWidth * backingHeight).toBeLessThanOrEqual(MAX_CANVAS_PIXELS * 1.001)
  })

  it('re-rasterises the visible page so its canvas backing-store width tracks the zoom level, not just the CSS box', async () => {
    const { mod } = await renderPreview()
    const pages = await screen.findByTestId('library-pdf-pages')
    const pageEl = await screen.findByTestId('library-pdf-page')
    const readCanvas = () => pageEl.querySelector('canvas') as HTMLCanvasElement
    const widthAt100 = readCanvas().width
    // The mock `page.getViewport` (top of this file) returns
    // `600 * scale` / `800 * scale`; `measureRenderWidth`'s jsdom fallback
    // (clientWidth is always 0 in jsdom) fits at `(800 - 32) / 600 = 1.28`,
    // so the FIT viewport is 768 x 1024 CSS px — independently confirming
    // the 100% baseline before asserting how it changes.
    expect(widthAt100).toBe(Math.floor(768 * 1))

    // Three 1.25x steps on the shared pill land above 100% without needing
    // an exact 200% (the shared range steps multiplicatively, never lands on
    // a round number) — the assertion below computes the RIGHT answer for
    // whatever zoom is actually reached, from the same formula the module
    // documents and exports, rather than assuming a specific value.
    fireEvent.click(screen.getByTestId('zoomable-view-zoom-in'))
    fireEvent.click(screen.getByTestId('zoomable-view-zoom-in'))
    fireEvent.click(screen.getByTestId('zoomable-view-zoom-in'))
    const zoomNow = Number(pages.getAttribute('data-zoom'))
    expect(zoomNow).toBeGreaterThan(1)

    // The redraw is debounced (RERASTER_DEBOUNCE_MS) and then async
    // (page.render()'s mocked promise) — real time, no fake timers, matching
    // every other timing test in this file.
    await waitFor(
      () => {
        const expectedScale = mod.targetRasterScale(768, 1024, zoomNow, 1)
        expect(readCanvas().width).toBe(Math.floor(768 * expectedScale))
      },
      { timeout: mod.RERASTER_DEBOUNCE_MS + 1000 },
    )
    // Directly against the acceptance criterion: the backing-store width
    // grew in step with zoom, not by magnifying a fixed bitmap.
    expect(readCanvas().width).toBeGreaterThan(widthAt100)
    expect(readCanvas().width / widthAt100).toBeCloseTo(zoomNow, 1)

    // The CSS box itself — what CSS `zoom` on the container multiplies — is
    // UNCHANGED by the redraw: it is the thing that must stay put so the
    // text layer, annotation layer and signature overlays keep lining up at
    // every zoom level.
    expect(readCanvas().style.width).toBe('768px')
    expect(readCanvas().style.height).toBe('1024px')
  })
})

describe('LibraryPdfPreview — D-63 the signature dialog defaults to the page on screen', () => {
  it('a 3-page document defaults to page 1 (the first visible), not the last page', async () => {
    h.numPages = 3
    await renderPreview()
    await enterEditMode()
    await waitFor(() => expect(screen.getByTestId('library-pdf-add-signature')).not.toBeDisabled())
    fireEvent.click(screen.getByTestId('library-pdf-add-signature'))
    const pageInput = (await screen.findByTestId('library-pdf-signature-page')) as HTMLInputElement
    expect(pageInput.value).toBe('1')
    expect(pageInput).toHaveAttribute('max', '3')
  })

  it('firstVisiblePdfPage picks the first page whose bottom is below the scroll top', async () => {
    const { firstVisiblePdfPage } = await import('./LibraryPdfPreview')
    const container = document.createElement('div')
    // Visual rectangles, scrolled 900px down: page 1 has scrolled fully past
    // the container's top edge, page 2's bottom is still below it.
    const mk = (n: number, rectTop: number, height: number) => {
      const el = document.createElement('div')
      el.setAttribute('data-page-number', String(n))
      Object.defineProperty(el, 'getBoundingClientRect', {
        value: () => ({ top: rectTop, bottom: rectTop + height, height, left: 0, right: 0, width: 0, x: 0, y: rectTop, toJSON: () => ({}) }),
      })
      container.appendChild(el)
    }
    Object.defineProperty(container, 'getBoundingClientRect', {
      value: () => ({ top: 300, bottom: 1200, height: 900, left: 0, right: 0, width: 0, x: 0, y: 300, toJSON: () => ({}) }),
    })
    mk(1, -600, 800)
    mk(2, 216, 800)
    mk(3, 1032, 800)
    expect(firstVisiblePdfPage(container)).toBe(2)
    expect(firstVisiblePdfPage(document.createElement('div'))).toBe(1)
  })

  // Claude review 2026-09-14, cut-list: offsetTop is measured against the
  // nearest POSITIONED ancestor, which in the real layout is a wrapper well
  // above the scroll container (the preview header sits between them), so
  // comparing it against scrollTop over-reports every page's position and
  // the signature default lands on an EARLIER page than the one on screen.
  // The function must measure relative to the scroll container itself.
  it('firstVisiblePdfPage measures against the scroll container, not a distant positioned ancestor', async () => {
    const { firstVisiblePdfPage } = await import('./LibraryPdfPreview')
    const container = document.createElement('div')
    // The positioned ancestor starts 44px above the scroll container, so
    // offsetTop is inflated by 44 relative to the container's own
    // coordinate space. The reader has scrolled 830px: page 1's bottom sits
    // at 800 inside the container — fully scrolled past — but 800 + 44 > 830,
    // so an offsetTop-based check would still answer page 1.
    const mk = (n: number, offsetTop: number, rectTop: number, height: number) => {
      const el = document.createElement('div')
      el.setAttribute('data-page-number', String(n))
      Object.defineProperty(el, 'offsetTop', { value: offsetTop })
      Object.defineProperty(el, 'offsetHeight', { value: height })
      Object.defineProperty(el, 'getBoundingClientRect', {
        value: () => ({ top: rectTop, bottom: rectTop + height, height, left: 0, right: 0, width: 0, x: 0, y: rectTop, toJSON: () => ({}) }),
      })
      container.appendChild(el)
    }
    Object.defineProperty(container, 'scrollTop', { value: 830, writable: true })
    Object.defineProperty(container, 'getBoundingClientRect', {
      value: () => ({ top: 300, bottom: 1200, height: 900, left: 0, right: 0, width: 0, x: 0, y: 300, toJSON: () => ({}) }),
    })
    mk(1, 44, -530, 800)
    mk(2, 860, 286, 800)
    mk(3, 1676, 1102, 800)
    expect(firstVisiblePdfPage(container)).toBe(2)
  })
})

describe('LibrarySignaturePad — D-43 the dialog is wide enough for its own canvas', () => {
  it('uses a max-width that fits the 480px drawing area rather than sm:max-w-md', async () => {
    await renderPreview()
    await enterEditMode()
    await waitFor(() => expect(screen.getByTestId('library-pdf-add-signature')).not.toBeDisabled())
    fireEvent.click(screen.getByTestId('library-pdf-add-signature'))
    const dialog = await screen.findByTestId('library-pdf-signature-dialog')
    expect(dialog.className).toContain('sm:max-w-xl')
    expect(dialog.className).not.toContain('sm:max-w-md')
  })
})

// ===========================================================================
// Epic #2034 landing 1 — the office source (spec §10 T-0, T-15, T-16)
//
// Oracles come from office-library-pdf-route-spec.md only: with
// `source="office-pdf"` the component (a) fetches the office route, not the
// versioned download (FR-017), (b) captures NO version token — the token's
// only source is downloadLibraryFileVersioned, so zero calls to it is the
// no-token oracle (FR-019, addendum point 6), (c) offers no edit/fill/sign
// entry (FR-019, S-16), (d) issues no non-GET request to the library API —
// the converted PDF must never be saved over the source .docx (S-28, the
// chief addendum's "failing test written first"), and (e) on failure shows
// the ONE error card with the server's sentence and a working Retry (FR-021,
// S-5/S-10). The default (download) source keeps its byte-identical /download
// fetch (FR-017's regression half, T-15).
//
// These tests were written BEFORE the `source` prop exists; the RED reason for
// each is named in the report at /workspace/.cache/tmp/g3j0/review-2034-tests/.
// ===========================================================================

const OFFICE_ENTRY: LibraryEntry = {
  name: 'report.docx',
  path: 'reports/report.docx',
  is_dir: false,
  is_hidden: false,
  size: 4096,
  modified_at: '2026-08-22T10:15:00Z',
  is_text_editable: false,
}

/** Renders the component with an optional `source` prop and the same module
 *  generation discipline the shared harness uses. Returns the api module so a
 *  test can configure its passthrough spies BEFORE asserting. */
async function renderOfficePreview(source?: 'download' | 'office-pdf') {
  const mod = await import('./LibraryPdfPreview')
  const api = await import('@/lib/api')
  const rendered = render(
    <HeaderSlotHarness>
      <mod.LibraryPdfPreview workspaceId="ws-1" entry={OFFICE_ENTRY} {...(source ? { source } : {})} />
    </HeaderSlotHarness>,
  )
  return { api, ...rendered }
}

/** Library-API fetches that are not plain GETs. The converted PDF must never
 *  be PUT back over the source file, so any such entry fails the test. */
function nonGetLibraryFetches(): FetchLog[] {
  return fetchLog.filter(
    (l) => l.url.includes('/api/v1/library/') && l.init?.method !== undefined && l.init.method !== 'GET',
  )
}

describe('LibraryPdfPreview — the office source is strictly view-only (spec T-0, S-28/S-16)', () => {
  it('captures no version token, offers no edit or signature entry, and issues no write to the library API', async () => {
    const { api } = await renderOfficePreview('office-pdf')
    const mockedVersioned = vi.mocked(api.downloadLibraryFileVersioned)
    const mockedPut = vi.mocked(api.putLibraryContentBinary)

    await documentOptions()
    await act(async () => {
      await Promise.resolve()
    })

    // (b) No version token: the only token source is the versioned download
    // fetch. Dies on: the office path reusing downloadLibraryFileVersioned
    // (which would capture the source file's ETag as a save token).
    expect(
      mockedVersioned.mock.calls,
      'the office fetch must not go through downloadLibraryFileVersioned — it is the only version-token source, so a call here means the office path captured a token (FR-019)',
    ).toHaveLength(0)

    // (c) No edit/fill/sign entry — ABSENT, not merely disabled (CHECK
    // finding 3, fix round 2). The spec (FR-019, S-16) says the View/Edit
    // switch "is not rendered" and no fill/sign control exists; a rendered
    // but disabled control would ship a dead Edit affordance on a view-only
    // converted PDF and still pass the old `if (edit) toBeDisabled()` shape
    // (measured in the CHECK audit: the disabled-switch mutant stayed green
    // at 39/39). Absence strictly subsumes "not enabled": this acceptance
    // set is a strict subset of the old one.
    expect(
      screen.queryByTestId('library-pdf-mode-edit'),
      'the office source must not render the View/Edit switch at all — disabled is not enough (FR-019, S-16)',
    ).toBeNull()
    expect(
      screen.queryByTestId('library-pdf-add-signature'),
      'the office source must not render a signature entry at all (FR-019, S-16)',
    ).toBeNull()

    // (d) The save path is unreachable: no PUT anywhere, and the binary save
    // (putLibraryContentBinary, the write that would corrupt the .docx) was
    // never invoked.
    expect(nonGetLibraryFetches(), 'no non-GET library request may be issued from the office source (FR-019, S-28)').toEqual([])
    expect(mockedPut, 'the converted PDF must never be saved over the source .docx (addendum point 6)').not.toHaveBeenCalled()
  })
})

describe('LibraryPdfPreview — where the office bytes come from (spec T-15, FR-017/FR-018)', () => {
  it('source="office-pdf" fetches /library/{id}/office-pdf?path=… with credentials', async () => {
    await renderOfficePreview('office-pdf')
    await documentOptions()

    const officeFetches = fetchLog.filter((l) => l.url.includes('/office-pdf'))
    expect(
      officeFetches,
      'with source="office-pdf" the component must fetch the office route (FR-017) — it fetched none, so the prop is not wired',
    ).not.toHaveLength(0)
    const target = new URL(officeFetches[0].url, 'http://localhost')
    expect(target.pathname).toBe('/api/v1/library/ws-1/office-pdf')
    expect(target.searchParams.get('path')).toBe('reports/report.docx')
    expect(officeFetches[0].init?.credentials, 'the office fetch carries the session cookie (FR-017)').toBe('include')
  })

  it('the default source still fetches /download and never the office route (regression half)', async () => {
    await renderOfficePreview(undefined)
    await documentOptions()

    const libraryFetches = fetchLog.filter((l) => l.url.includes('/api/v1/library/'))
    expect(libraryFetches, 'the pdf kind keeps its versioned /download fetch').not.toHaveLength(0)
    expect(libraryFetches.some((l) => l.url.includes('/download')), 'the default source fetches /download (FR-017)').toBe(true)
    expect(libraryFetches.some((l) => l.url.includes('/office-pdf')), 'the default source must not touch the office route').toBe(false)
  })

  // The bytes-to-canvas contract (test-analysis finding F3, FR-017/FR-021):
  // the office bytes the route serves must reach getDocument({ data })
  // UNCHANGED. The URL/credentials row above proves the request is right;
  // this row proves the PAYLOAD is — a broken byte handoff would stop every
  // Office file from opening while a "a viewer rendered" assertion stayed
  // green, and the PDF.js stand-in accepts any data. Dies on: any
  // substitution of the bytes between fetchLibraryOfficePdf's ArrayBuffer
  // and PDF.js's input, confined to the office branch or not.
  it('delivers the office bytes unchanged into getDocument({ data })', async () => {
    // Distinctive from the download body (8 zero bytes) and from any
    // constant: squares, planted through the office fetch only.
    const officeBytes = new Uint8Array([1, 4, 9, 16, 25, 36, 49, 64])
    officePdfBody = officeBytes.buffer
    await renderOfficePreview('office-pdf')
    const args = await documentOptions()
    expect(args.data, 'the office payload reaches PDF.js as an ArrayBuffer (FR-021)').toBeInstanceOf(ArrayBuffer)
    expect(new Uint8Array(args.data as ArrayBuffer)).toEqual(officeBytes)
  })
})

describe('LibraryPdfPreview — the office error card (spec T-16, S-5/S-10)', () => {
  it('a 503 envelope renders the server sentence as the error text with exactly one card, and Retry re-issues the same request', async () => {
    // The server's purpose-written sentence (spec §5.3: the card shows the
    // envelope's error field; the exact wording is the server's, the test
    // asserts it lands verbatim rather than as generic text).
    const sentence = 'Office preview is not set up. Re-run the Omnipus installer, or register LibreOffice with "omnipus office register <folder>".'
    const { api } = await renderOfficePreview('office-pdf')
    const mockedOffice = vi.mocked(api.fetchLibraryOfficePdf)
    mockedOffice.mockRejectedValueOnce(new ApiError(503, sentence, { code: 'office_preview_not_set_up' }))

    const card = await screen.findByTestId('library-pdf-error')
    // The legacy Error.message contract prefixes "503: " to the sentence;
    // the spec's "verbatim" oracle is that the server's sentence itself is
    // on the card, not a generic substitute for it.
    expect(card, 'the server sentence must land on the one error card (FR-021)').toHaveTextContent(sentence)

    // Exactly one card (S-10): no second error surface, no toast for the
    // load failure itself.
    expect(screen.getAllByTestId('library-pdf-error')).toHaveLength(1)
    expect(useUiStore.getState().toasts.filter((t) => t.variant === 'error')).toHaveLength(0)

    // Retry re-issues the SAME office request once (FR-021).
    fireEvent.click(screen.getByTestId('library-pdf-retry'))
    await waitFor(() => expect(mockedOffice).toHaveBeenCalledTimes(2))
    expect(mockedOffice.mock.calls[1].slice(0, 2)).toEqual(mockedOffice.mock.calls[0].slice(0, 2))
  })
})

// ===========================================================================
// Epic #2034 landing 1, fix round 2 — the office fetch waits for the SERVER,
// not for the 120 s download clock (CHECK finding 1; chief ruling, binding).
//
// The server's conversion budget is preview.CallTimeout = 120 s INCLUDING the
// wait for the single office slot, and the server's 504 sentence is what the
// person must see. The client's byte-download clock (PDF_DOWNLOAD_TIMEOUT_MS
// = 120_000) starts FIRST, so on a stalled conversion the client wins: the
// viewer aborts at 120 s and renders "That is the network connection…"
// instead of the server's 504 sentence. The ruling gives the OFFICE fetch its
// own deadline — OFFICE_PDF_TIMEOUT_MS = 150_000, placed next to
// PDF_DOWNLOAD_TIMEOUT_MS in LibraryPdfPreview.tsx — long enough for the
// server's 504 to arrive first; the network message may then never mask it.
//
// RED reasons, 2026-11-30 (all three office-clock tests fail now):
//   1. the constants test — OFFICE_PDF_TIMEOUT_MS does not exist yet
//      ("expected undefined to be 150000"); this is the named RED reason.
//   2. the 120 s / 150 s clock test — downloadTimeoutMs() guards the office
//      fetch too today, so the fetch IS aborted at 120 s.
//   3. the stalled-then-504 test — that abort lands the network message on
//      the card, so the server's 504 sentence never shows.
// The fourth test (the default source still times out at 120 s) passes by
// design today and is the regression guard: fix round 2's new clock must not
// move the DOWNLOAD source's shipped 120 s deadline.
//
// Fake timers drive the REAL constants — no __setPdfDownloadTimeoutForTests
// override, which would erase the very number under test. RTL's waitFor is
// never used here (it cannot see fake-timer advancement under Vitest); every
// step is act() + advanceTimersByTimeAsync + synchronous queries. The fetch
// stand-ins sit at the process edge (the api module's byte fetch), model a
// STALLED server the way a real fetch does — never settling on their own,
// rejecting only when the caller's abort signal fires — so the only thing
// that can end the wait is the component's own clock.
// ===========================================================================

describe('LibraryPdfPreview — the office fetch waits for the server, not the download clock (fix round 2, finding 1)', () => {
  // The route's one fixed 504 sentence (spec §3.2; the Go side pins the same
  // string in rest_library_office_pdf_test.go::officePdfTimeoutSentence).
  const TIMEOUT_SENTENCE = 'The conversion to PDF took longer than the 120-second limit.'
  // The fragment that identifies the component's own network-blame message
  // ("…That is the network connection, not the PDF parser…") — the text the
  // ruling forbids on a stalled-then-504 load.
  const NETWORK_MESSAGE_FRAGMENT = 'That is the network connection'

  afterEach(() => {
    vi.useRealTimers()
  })

  /** A byte-fetch stand-in for one stalled load: never settles on its own,
   *  records whether the caller's abort fired, and can be handed the
   *  server's late 504 (which a real server answers in exactly the window
   *  this ruling is about — after the old 120 s client clock, inside the
   *  150 s one). Generic over the fetch's own resolved shape, so the same
   *  stand-in models both the office bytes fetch and the versioned
   *  download. */
  function stalledFetch<T>(signal?: AbortSignal): {
    promise: Promise<T>
    aborts: () => boolean
    answer504: () => void
  } {
    let aborted = false
    let rejectPending: ((err: unknown) => void) | undefined
    const promise = new Promise<T>((_resolve, reject) => {
      rejectPending = reject
      signal?.addEventListener('abort', () => {
        aborted = true
        reject(new DOMException('The operation was aborted.', 'AbortError'))
      })
    })
    return {
      promise,
      aborts: () => aborted,
      answer504: () => rejectPending?.(new ApiError(504, TIMEOUT_SENTENCE, { code: 'office_preview_timed_out' })),
    }
  }

  /** Drains the mount→pool→assets→import chain until the byte fetch is
   *  genuinely in flight (the instrument gate every clock step below relies
   *  on), without advancing the fake clock past 0. Takes the mock's call
   *  list itself. */
  async function drainToInFlightFetch(mockCalls: unknown[]): Promise<void> {
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0)
      await vi.advanceTimersByTimeAsync(0)
    })
    expect(
      mockCalls,
      'instrument: the byte fetch must be in flight before any clock is advanced',
    ).toHaveLength(1)
  }

  it('declares OFFICE_PDF_TIMEOUT_MS = 150_000 beside the download timeout (chief ruling)', async () => {
    const mod = await import('./LibraryPdfPreview')
    const officeTimeout = (mod as { OFFICE_PDF_TIMEOUT_MS?: number }).OFFICE_PDF_TIMEOUT_MS
    expect(
      officeTimeout,
      'OFFICE_PDF_TIMEOUT_MS does not exist yet — the named RED reason of fix round 2. Declare it (150_000, ms) next to PDF_DOWNLOAD_TIMEOUT_MS in LibraryPdfPreview.tsx and make it the office fetch\'s byte-download deadline (chief ruling: server budget preview.CallTimeout = 120 s including the slot queue, plus a 30 s margin)',
    ).toBe(150_000)
    expect(
      mod.PDF_DOWNLOAD_TIMEOUT_MS,
      'the download clock itself is unchanged — the office clock is a separate constant, not a raise of the shared one',
    ).toBe(120_000)
  })

  it('does not abort the office fetch at 120 s; aborts it by 150 s when the server never answers', async () => {
    vi.useFakeTimers()
    const { api } = await renderOfficePreview('office-pdf')
    let stalled: { promise: Promise<ArrayBuffer>; aborts: () => boolean; answer504: () => void } | undefined
    vi.mocked(api.fetchLibraryOfficePdf).mockImplementationOnce((_ws, _path, signal) => {
      stalled = stalledFetch<ArrayBuffer>(signal)
      return stalled.promise
    })
    await drainToInFlightFetch(vi.mocked(api.fetchLibraryOfficePdf).mock.calls)
    if (!stalled) throw new Error('instrument: the office fetch never started')

    await act(async () => {
      await vi.advanceTimersByTimeAsync(120_000)
    })
    expect(
      stalled.aborts(),
      'the office fetch must NOT be aborted at 120 s — the download clock (PDF_DOWNLOAD_TIMEOUT_MS) guards it today, so the client wins the race against the server\'s own 120 s budget and its 504 sentence never arrives (chief ruling, finding 1)',
    ).toBe(false)
    expect(
      screen.queryByTestId('library-pdf-error'),
      'no error card at 120 s — the server still has time to answer its 504',
    ).toBeNull()
    expect(screen.queryByTestId('library-pdf-loading')).not.toBeNull()

    await act(async () => {
      await vi.advanceTimersByTimeAsync(30_000)
    })
    expect(
      stalled.aborts(),
      'when the server never answers at all, the office fetch must abort by OFFICE_PDF_TIMEOUT_MS (150 s) — the viewer may not wait forever either',
    ).toBe(true)
    expect(
      screen.getByTestId('library-pdf-error'),
      'the pure-timeout card states the clock that actually fired, so the card and the clock cannot disagree',
    ).toHaveTextContent('150 seconds')
  })

  it("shows the server's 504 sentence — never the network message — when the stalled server answers just past 120 s", async () => {
    vi.useFakeTimers()
    const { api } = await renderOfficePreview('office-pdf')
    let stalled: { promise: Promise<ArrayBuffer>; aborts: () => boolean; answer504: () => void } | undefined
    vi.mocked(api.fetchLibraryOfficePdf).mockImplementationOnce((_ws, _path, signal) => {
      stalled = stalledFetch<ArrayBuffer>(signal)
      return stalled.promise
    })
    await drainToInFlightFetch(vi.mocked(api.fetchLibraryOfficePdf).mock.calls)
    if (!stalled) throw new Error('instrument: the office fetch never started')

    await act(async () => {
      await vi.advanceTimersByTimeAsync(120_000)
    })
    expect(
      screen.queryByTestId('library-pdf-error'),
      'precondition: at 120 s the viewer must still be waiting — aborting here is what lands the network message instead of the server\'s 504 sentence (chief ruling, finding 1)',
    ).toBeNull()

    stalled.answer504()
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0)
    })
    const card = screen.getByTestId('library-pdf-error')
    expect(card, "the server's 504 sentence must land verbatim on the one error card (FR-021, S-8)").toHaveTextContent(TIMEOUT_SENTENCE)
    expect(
      card,
      'the network message must never replace the server\'s 504 sentence — "the person must always see the server\'s 504 sentence, never the network message" (chief ruling)',
    ).not.toHaveTextContent(NETWORK_MESSAGE_FRAGMENT)
  })

  it("the default source's download still times out at 120 s (regression guard on the shipped clock)", async () => {
    vi.useFakeTimers()
    const { api } = await renderOfficePreview(undefined)
    let stalledDownload:
      | { promise: Promise<LibraryVersionedResult<ArrayBuffer>>; aborts: () => boolean; answer504: () => void }
      | undefined
    vi.mocked(api.downloadLibraryFileVersioned).mockImplementationOnce((_ws, _path, signal) => {
      stalledDownload = stalledFetch<LibraryVersionedResult<ArrayBuffer>>(signal)
      return stalledDownload.promise
    })
    await drainToInFlightFetch(vi.mocked(api.downloadLibraryFileVersioned).mock.calls)
    if (!stalledDownload) throw new Error('instrument: the download fetch never started')

    await act(async () => {
      await vi.advanceTimersByTimeAsync(119_999)
    })
    expect(stalledDownload.aborts(), 'one millisecond inside the boundary, the download must still be waiting').toBe(false)
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1)
    })
    expect(
      stalledDownload.aborts(),
      'a normal PDF download still aborts at exactly PDF_DOWNLOAD_TIMEOUT_MS (120 s) — the office clock must not have moved it',
    ).toBe(true)
    expect(
      screen.getByTestId('library-pdf-error'),
      'the download timeout card names the 120 s clock that fired (SILENT-FAILURES-pdf-pool finding 3, unchanged)',
    ).toHaveTextContent('120 seconds')
  })
})
