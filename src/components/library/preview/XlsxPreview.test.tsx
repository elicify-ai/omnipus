// XlsxPreview.test.tsx — the Excel wrapper's contract, Office preview #2054
// stage 1 (spec part X; chief's rulings 1, 2, 4, 5, 9, 10, 11).
//
// Oracles (never the implementation):
//   - X-2 / X-T16: bytes from the versioned download read exactly as the PDF
//     viewer's `download` source does (ruling 1: DOWNLOAD route); never the
//     office-pdf route. No new route, no new wire type.
//   - X-12 / X-B12 / AS-X7 / ruling 2: an entry whose listed size exceeds
//     50 MB is refused BEFORE the fetch; the sentence names the limit.
//     Boundary: 50 MiB + 1 refuses; 50 MiB exactly fetches.
//   - X-13 / X-B10 / X-B11 / X-T13/T14: every reader failure maps to one
//     honest sentence keyed off the reader's codes — UNSUPPORTED_FORMAT
//     (incl. encrypted) -> a sentence saying the file is protected (AS-X6);
//     ZIP_*/XML_*/NOT_XLSX -> a damaged-file sentence; LIMIT_EXCEEDED ->
//     names the limit; fetch failures (403/404/500/network) -> honest
//     sentence. Download stays available in every error state; no blank pane,
//     no raw error text.
//   - X-10 / X-B9 / X-T11 / ruling 9a: a workbook with charts shows a
//     placeholder naming the sheet(s) holding charts, saying the preview
//     cannot draw it, saying to open the file in Excel — per sheet.
//   - X-3 / X-T17 / X-B13: view-only is structural — no Edit/save/filter/
//     sort affordance; the version token is captured but never consumed
//     (no put call ever fires with it).
//   - X-4 / X-T12 / X-8: the pipeline is read -> piece 1 -> piece 2 -> draw;
//     the reader's own DEFAULT_READ_LIMITS stay (the wrapper raises none).
//   - X-15 fixtures: agent-written with no stored results; Excel-saved with
//     stored results; encrypted; empty; not-a-zip; truncated; charts.
//
// Assumed seam (reported to the lead; lane A2 owns the file):
//   XlsxPreview.tsx exports the `XlsxPreview` component (props workspaceId,
//   entry, onDownload — same shape as its sibling previews) and
//   `xlsxErrorMessage(code: string, fileName: string): string` — the X-13
//   mapping. Marker: `office-preview-xlsx` (the root, also asserted by the
//   seam suite) and `office-preview-error` for error states.
//
// REAL fixtures: the committed tiny workbooks under ./testdata/ (built by
// testdata/make_xlsx_fixtures.py; testdata/fixtures.json lists what each
// holds, but no test reads it) are read as bytes and handed to the
// mocked byte read — the reader, the viewer, piece 1 and piece 2 all run for
// real in jsdom.
//
// RED reason (baseline f5fa94e1d): XlsxPreview.tsx and the three pinned
// packages do not exist yet (lane A2 starts after A1's pin commit) — the
// file fails on the missing module until then.

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent, act } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { XlsxPreview, xlsxErrorMessage } from './XlsxPreview'
import { MAX_RANGE_CELLS } from './xlsxFormulaFill'
import { OFFICE_VIEWER } from './OfficePreview'
import { LibraryDownloadCard } from './LibraryDownloadCard'
import { buildXlsxBytes, buildXlsxBytesWithChart, patchXlsxPart } from './testdata/xlsxTestBytes'
import type { LibraryEntry } from '@/lib/api'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    downloadLibraryFileVersioned: vi.fn(),
    fetchLibraryOfficePdf: vi.fn(),
    putLibraryContentBinary: vi.fn(),
    putLibraryContent: vi.fn(),
    mintLibraryPreviewToken: vi.fn(),
    revokeLibraryPreviewToken: vi.fn().mockResolvedValue(undefined),
  }
})

const root = resolve(process.cwd())
function fixtureBytes(name: string): ArrayBuffer {
  const buf = readFileSync(`${root}/src/components/library/preview/testdata/${name}`)
  // Node pools small read buffers: .buffer is a shared 8 KiB/64 KiB slab and
  // the file's bytes start at byteOffset. Slice out exactly the file — a
  // reader handed the raw slab would parse slab garbage, which is why the
  // empty and not-a-zip rows passed only by accident before this slice.
  return buf.buffer.slice(buf.byteOffset, buf.byteOffset + buf.byteLength) as ArrayBuffer
}

// The spec's number, restated: 50 MiB = 50 * 1024 * 1024 (X-12, ruling 2).
const LIMIT_50_MIB = 50 * 1024 * 1024

const XLSX_ENTRY: LibraryEntry = {
  name: 'book.xlsx',
  path: 'books/book.xlsx',
  is_dir: false,
  is_hidden: false,
  size: 4096,
  modified_at: '2026-08-22T10:15:00Z',
  is_text_editable: false,
}

function renderXlsx(entry: LibraryEntry = XLSX_ENTRY) {
  const onDownload = vi.fn()
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const view = render(
    <QueryClientProvider client={client}>
      <XlsxPreview workspaceId="ws-1" entry={entry} onDownload={onDownload} />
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
  // downloadLibraryFileVersioned is ONE module-level vi.fn shared by every
  // row; vi.restoreAllMocks (afterEach) restores spies but leaves plain
  // vi.fn mocks' call history alone, so calls carry over between rows and
  // ".not.toHaveBeenCalled" counts a previous row's traffic. Clear them.
  vi.clearAllMocks()
  const spy = await downloadSpy()
  spy.mockImplementation(async () => ({ data: fixtureBytes('agent-formulas.xlsx'), version: 'v1:etag' }))
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('XlsxPreview — the gate wiring (X-1, X-T16, X-B14)', () => {
  it('OFFICE_VIEWER.xlsx is "renderer": the picker routes .xlsx here once the Excel viewer exists', () => {
    // The X-1 end state: .xlsx opens in the Excel viewer WHEN the gate has
    // passed. The wiring is this one constant flip (W-9/P-12: plain code, no
    // flag). Today it still reads 'libreoffice' (A1's landed stage-1
    // position, pinned from the other side in OfficePreview.test.tsx) — this
    // row is the live RED that defines lane A2's remaining work, and the
    // OfficePreview.test.tsx row flips with it (same test author reconciles
    // both).
    expect(
      OFFICE_VIEWER.xlsx,
      'X-1: .xlsx must open in the Excel viewer — flip OFFICE_VIEWER.xlsx to "renderer" when XlsxPreview lands',
    ).toBe('renderer')
  })
})

describe('XlsxPreview — bytes from the versioned download read (X-2, X-T16, ruling 1)', () => {
  it('fetches (workspaceId, path, signal) via downloadLibraryFileVersioned; never the office-pdf route', async () => {
    const spy = await downloadSpy()
    renderXlsx()
    await screen.findByTestId('office-preview-xlsx')
    expect(spy.mock.calls[0]?.[0]).toBe('ws-1')
    expect(spy.mock.calls[0]?.[1]).toBe('books/book.xlsx')
    const apiMod = await api()
    expect(vi.mocked(apiMod.fetchLibraryOfficePdf), 'AS-X1: no call to the office-pdf route').not.toHaveBeenCalled()
  })
})

describe('XlsxPreview — the 50 MB guard is pre-fetch, on the listed size (X-12, X-B12, AS-X7)', () => {
  it('refuses an entry listed over 50 MB with a sentence that names the limit; no bytes fetched', async () => {
    const spy = await downloadSpy()
    renderXlsx({ ...XLSX_ENTRY, size: LIMIT_50_MIB + 1 })
    const card = await screen.findByTestId('office-preview-error')
    expect(card.textContent, 'the sentence names the 50 MB preview limit').toMatch(/50 ?MB/i)
    expect(screen.getByTestId('library-download-card'), 'Download remains (X-B12)').toBeInTheDocument()
    expect(spy, 'no bytes are fetched (X-B12)').not.toHaveBeenCalled()
  })

  it('boundary: exactly 50 MiB still fetches', async () => {
    const spy = await downloadSpy()
    renderXlsx({ ...XLSX_ENTRY, size: LIMIT_50_MIB })
    await vi.waitFor(() => expect(spy).toHaveBeenCalled())
    expect(screen.queryByTestId('office-preview-error')).toBeNull()
  })
})

describe('XlsxPreview — the reader-code -> sentence mapping (X-13, X-B10, X-B11)', () => {
  it('UNSUPPORTED_FORMAT (encrypted files land here) -> a sentence saying the file is protected (AS-X6)', () => {
    const msg = xlsxErrorMessage('UNSUPPORTED_FORMAT', 'secret.xlsx')
    expect(msg, 'AS-X6: "a sentence saying the file is protected"').toMatch(/protect/i)
    expect(msg, 'no raw error text (X-13)').not.toMatch(/UNSUPPORTED_FORMAT/)
  })

  it('ZIP_* and XML_* -> a damaged-file sentence (X-B11)', () => {
    expect(xlsxErrorMessage('ZIP_CORRUPT', 'book.xlsx')).toMatch(/damaged/i)
    expect(xlsxErrorMessage('XML_PARSE_ERROR', 'book.xlsx')).toMatch(/damaged/i)
  })

  it('NOT_XLSX -> its own sentence, not the damaged one (X-13: the empty file is "named as such")', () => {
    const notXlsx = xlsxErrorMessage('NOT_XLSX', 'empty.xlsx')
    expect(notXlsx.length, 'a real sentence, never an empty string').toBeGreaterThan(0)
    expect(notXlsx, 'NOT_XLSX is not presented as damage').not.toBe(xlsxErrorMessage('ZIP_CORRUPT', 'empty.xlsx'))
  })

  it('LIMIT_EXCEEDED -> names the 50 MB limit', () => {
    expect(xlsxErrorMessage('LIMIT_EXCEEDED', 'big.xlsx')).toMatch(/50 ?MB/i)
  })

  it('an unknown code still yields an honest sentence (never undefined, never a stack)', () => {
    const msg = xlsxErrorMessage('SOMETHING_NEW', 'book.xlsx')
    expect(msg.length).toBeGreaterThan(0)
    expect(msg).not.toMatch(/undefined|at .+:\d+/)
  })
})

describe('XlsxPreview — rendered error states over REAL fixtures (X-T13, X-T14)', () => {
  it('the encrypted fixture renders the protected sentence and keeps Download (X-B10)', async () => {
    const spy = await downloadSpy()
    spy.mockImplementation(async () => ({ data: fixtureBytes('encrypted.xlsx'), version: 'v1:etag' }))
    renderXlsx({ ...XLSX_ENTRY, name: 'secret.xlsx', path: 'books/secret.xlsx' })
    const card = await screen.findByTestId('office-preview-error')
    expect(card.textContent).toMatch(/protect/i)
    expect(screen.getByTestId('library-download-card')).toBeInTheDocument()
  })

  it('the truncated fixture renders a damaged sentence; the pane never goes blank (X-B11)', async () => {
    const spy = await downloadSpy()
    spy.mockImplementation(async () => ({ data: fixtureBytes('truncated.xlsx'), version: 'v1:etag' }))
    renderXlsx({ ...XLSX_ENTRY, name: 'cut.xlsx', path: 'books/cut.xlsx' })
    const card = await screen.findByTestId('office-preview-error')
    expect(card.textContent).toMatch(/damaged/i)
    expect(screen.getByTestId('library-download-card')).toBeInTheDocument()
  })

  it('the empty (0-byte) fixture lands on the not-a-workbook sentence, named as such (X-13)', async () => {
    const spy = await downloadSpy()
    spy.mockImplementation(async () => ({ data: fixtureBytes('empty.xlsx'), version: 'v1:etag' }))
    renderXlsx({ ...XLSX_ENTRY, name: 'empty.xlsx', path: 'books/empty.xlsx' })
    const card = await screen.findByTestId('office-preview-error')
    expect(card.textContent, 'the not-a-workbook sentence differs from the damaged one (X-13)').not.toMatch(/damaged/i)
    expect(screen.getByTestId('library-download-card')).toBeInTheDocument()
  })

  it('the not-a-zip fixture (CSV renamed .xlsx) lands on the same honest path (X-13)', async () => {
    const spy = await downloadSpy()
    spy.mockImplementation(async () => ({ data: fixtureBytes('not-a-zip.xlsx'), version: 'v1:etag' }))
    renderXlsx({ ...XLSX_ENTRY, name: 'csvrenamed.xlsx', path: 'books/csvrenamed.xlsx' })
    expect(await screen.findByTestId('office-preview-error')).toBeInTheDocument()
    expect(screen.getByTestId('library-download-card')).toBeInTheDocument()
  })

  it('fetch failures (404 / 500 / network) render an honest sentence with Download retained (X-T13)', async () => {
    const spy = await downloadSpy()
    const { ApiError } = await import('@/lib/api-error')
    for (const failure of [
      () => Promise.reject(new ApiError(404, 'There is no file at books/gone.xlsx.', { code: 'not_found' })),
      () => Promise.reject(new ApiError(500, 'Server error', { code: 'internal' })),
      () => Promise.reject(new Error('Network unavailable. Check your connection.')),
    ]) {
      spy.mockImplementation(failure as unknown as typeof spy)
      const { view } = renderXlsx({ ...XLSX_ENTRY, name: 'gone.xlsx', path: 'books/gone.xlsx' })
      const card = await screen.findByTestId('office-preview-error')
      expect(card.textContent.length, 'an honest sentence, not a blank pane').toBeGreaterThan(0)
      expect(screen.getByTestId('library-download-card')).toBeInTheDocument()
      view.unmount()
    }
  })
})

describe('XlsxPreview — the chart placeholder (X-10, X-B9, X-T11, ruling 9a)', () => {
  it('charts.xlsx shows a per-sheet placeholder naming Sales and Costs, saying to open it in Excel', async () => {
    const spy = await downloadSpy()
    spy.mockImplementation(async () => ({ data: fixtureBytes('charts.xlsx'), version: 'v1:etag' }))
    renderXlsx({ ...XLSX_ENTRY, name: 'charts.xlsx', path: 'books/charts.xlsx' })
    const body = await screen.findByTestId('office-preview-xlsx')
    await vi.waitFor(
      () => {
        expect(body.textContent, 'the placeholder names the sheets holding charts').toMatch(/Sales/)
        expect(body.textContent).toMatch(/Costs/)
      },
      { timeout: 10_000 },
    )
    expect(body.textContent, 'X-10: it says to open the file in Excel to see the chart').toMatch(/Excel/)
    expect(body.textContent, 'it states the preview cannot draw it (X-10)').toMatch(/cannot|not be drawn|can't/i)
  })
})

describe('XlsxPreview — view-only is structural (X-3, X-T17, X-B13)', () => {
  it('no Edit/save/filter/sort affordance; the version token is never consumed by any put call', async () => {
    const apiMod = await api()
    renderXlsx()
    await screen.findByTestId('office-preview-xlsx')
    expect(screen.queryByRole('button', { name: /^edit$/i })).toBeNull()
    expect(screen.queryByRole('button', { name: /save/i })).toBeNull()
    expect(screen.queryByRole('button', { name: /filter|sort/i })).toBeNull()
    await vi.waitFor(async () => {
      const spy = await downloadSpy()
      expect(spy).toHaveBeenCalled()
    })
    // Give any misuse a beat to surface, then assert the save path never fired.
    await new Promise((r) => setTimeout(r, 25))
    expect(vi.mocked(apiMod.putLibraryContentBinary), 'no save can consume the captured version token (X-B13)').not.toHaveBeenCalled()
    expect(vi.mocked(apiMod.putLibraryContent)).not.toHaveBeenCalled()
  })
})

describe('XlsxPreview — the pipeline runs read -> piece 1 -> piece 2 -> draw (X-T12, X-8)', () => {
  it('piece 1 runs before piece 2, and both after the byte read', async () => {
    const fillMod = await import('./xlsxFormulaFill')
    const colourMod = await import('./xlsxColourRules')
    const fillSpy = vi.spyOn(fillMod, 'fillMissingFormulaResults')
    const colourSpy = vi.spyOn(colourMod, 'applyColourRules')
    renderXlsx()
    await vi.waitFor(() => expect(colourSpy).toHaveBeenCalled())
    expect(fillSpy, 'piece 1 runs (after the read)').toHaveBeenCalled()
    expect(
      fillSpy.mock.invocationCallOrder[0],
      'piece 1 (formula fill) runs BEFORE piece 2 (colour rules) — X-8: "Piece 2 runs after piece 1"',
    ).toBeLessThan(colourSpy.mock.invocationCallOrder[0])
  })

  it('piece 2 sees piece 1’s calculated value: the Scores D1 reference rule paints on the computed 250', async () => {
    // testdata/colour-rules.xlsx Scores!D1 = SUM(A1:A5) is UNSTORED; the
    // fixture's cellIs rule (greaterThan $D$2, D2 = 10) must see 250. If the
    // pipeline ever ran the colour pass on raw values, D1 would have no value
    // and the colour would be lost — the pipeline-order product oracle.
    const colourMod = await import('./xlsxColourRules')
    const colourSpy = vi.spyOn(colourMod, 'applyColourRules')
    const spy = await downloadSpy()
    spy.mockImplementation(async () => ({ data: fixtureBytes('colour-rules.xlsx'), version: 'v1:etag' }))
    renderXlsx({ ...XLSX_ENTRY, name: 'rules.xlsx', path: 'books/rules.xlsx' })
    await vi.waitFor(() => expect(colourSpy).toHaveBeenCalled(), { timeout: 10_000 })
    const cellsArg = (colourSpy.mock.calls[0]?.[1] ?? []) as Array<{ ref: string; value?: unknown }>
    const d1 = cellsArg.find((c) => c.ref === 'D1')
    expect(d1?.value, 'D1 arrives at piece 2 already carrying its computed value 250').toBe(250)
  })
})

// ---------------------------------------------------------------------------
// The drawn sheet — the Mac test reviewer's coverage gaps: a component test
// must assert what a person actually SEES (a grid cell, its final colours, a
// formula shown as text), the file switch, a late result arriving after the
// switch, and the Retry affordance. Oracles are the expected values written
// in each row (restated from testdata/fixtures.json, which no test reads) and
// the viewer's real DOM (div[role=gridcell] with inline styles), never the
// implementation.
describe('XlsxPreview — the drawn sheet (what a person sees)', () => {
  it('a computed formula result is displayed as a grid cell text (piece 1 feeds the sheet)', async () => {
    // Manifest pins: Sales!B11 = 179, Sales!F11 = 1360 — both UNSTORED in
    // agent-formulas.xlsx; only a real piece-1 run can display them.
    renderXlsx()
    await screen.findByTestId('office-preview-xlsx')
    expect(await screen.findByText('1360', undefined, { timeout: 10_000 })).toBeInTheDocument()
    expect(screen.getByText('179')).toBeInTheDocument()
  })

  it('a formula that cannot compute shows its formula text in the sheet (X-6)', async () => {
    // Manifest formulaText pin: Sales!H18 = "=SUM(B2:" (a broken formula) —
    // the person sees the formula text, never a fabricated value.
    renderXlsx()
    await screen.findByTestId('office-preview-xlsx')
    expect(await screen.findByText('=SUM(B2:', undefined, { timeout: 10_000 })).toBeInTheDocument()
    expect(screen.queryByText('NaN')).toBeNull()
  })

  it('unsupported-function, cyclic and external-reference formulas show their formula text on the drawn sheet (pta2-1c, X-6)', async () => {
    // Manifest formulaText pins (testdata/fixtures.json, agent-formulas.xlsx,
    // restated): Sales!H6 = XLOOKUP (not a function this preview knows),
    // Sales!H4 = I4 and Sales!I4 = H4 (a cycle), Sales!H7 = [1]Sheet1!A1 (an
    // external reference). A person must see each formula's text in its grid
    // cell, never an empty cell or a made-up value.
    // Instrument check (PM, round 5): the fixture must reach these cells by
    // their OWN reasons, not through the range cap or a calculation stop,
    // which would also show formula text and hide a broken reason path.
    const prepMod = await import('./xlsxPrepare')
    const prepareSpy = vi.spyOn(prepMod, 'prepareXlsx')
    renderXlsx()
    await screen.findByTestId('office-preview-xlsx')
    const expected = ['=XLOOKUP("North",A2:A10,F2:F10)', '=I4', '=H4', '=[1]Sheet1!A1']
    for (const text of expected) {
      const shown = await screen.findAllByText(text, undefined, { timeout: 10_000 })
      expect(shown.some((el) => el.closest('[role="gridcell"]') !== null), `${text} is drawn inside a grid cell`).toBe(true)
    }
    expect(prepareSpy, 'the real prepare ran').toHaveBeenCalled()
    const prepared = await prepareSpy.mock.results[0]?.value
    expect(prepared.formulas.stoppedAt, 'no calculation stop on the fixture').toBeNull()
    expect(prepared.formulas.formulaText['range-too-large'], 'no range-cap refusal on the fixture').toBeUndefined()
    expect(prepared.formulas.formulaText['budget'], 'no budget fallback on the fixture').toBeUndefined()
    expect(prepared.formulas.formulaText['cycle'], 'the loop cells fall by their own reason').toBeGreaterThanOrEqual(1)
    expect(prepared.formulas.formulaText['unsupported-function'], 'XLOOKUP falls by its own reason').toBeGreaterThanOrEqual(1)
    expect(prepared.formulas.formulaText['external-reference'], 'the external reference falls by its own reason').toBeGreaterThanOrEqual(1)
  })

  it('final colours from the rules engine are visible on the drawn cells', async () => {
    // Manifest cellIs pins for colour-rules.xlsx: Scores!D1 (the computed
    // 250) paints C6EFCE; Scores!C1 paints FFC7CE fill with 9C0006 font.
    // The viewer renders solid fills as inline backgroundColor on the
    // gridcell and colour as inline style — assert the real style. jsdom
    // normalizes the assigned hex to rgb(), so match either spelling.
    const showsFill = (el: HTMLElement, hex: string): boolean => {
      const got = el.style.backgroundColor.toLowerCase().replace(/\s+/g, '')
      const r = parseInt(hex.slice(0, 2), 16)
      const g = parseInt(hex.slice(2, 4), 16)
      const b = parseInt(hex.slice(4, 6), 16)
      return got === `#${hex.toLowerCase()}` || got === hex.toLowerCase() || got === `rgb(${r},${g},${b})`
    }
    const spy = await downloadSpy()
    spy.mockImplementation(async () => ({ data: fixtureBytes('colour-rules.xlsx'), version: 'v1:etag' }))
    renderXlsx({ ...XLSX_ENTRY, name: 'rules.xlsx', path: 'books/rules.xlsx' })
    await screen.findByTestId('office-preview-xlsx')
    const painted = await screen.findByText('250', undefined, { timeout: 10_000 })
    const d1 = painted.closest('[role="gridcell"]') as HTMLElement | null
    expect(d1, 'the computed cell draws inside a gridcell').not.toBeNull()
    expect(showsFill(d1!, 'C6EFCE'), 'Scores!D1 shows the final C6EFCE fill').toBe(true)
    // BY POSITION (round 2): Scores!C1 is the gridcell at data-r=0, data-c=2
    // (the viewer numbers both from 0) — not "some cell somewhere with this
    // fill", which would pass with the fill on any cell of the sheet.
    const c1 = document.querySelector<HTMLElement>('[data-r="0"][data-c="2"]')
    expect(c1, 'Scores!C1 draws as the gridcell at row 0, column C').not.toBeNull()
    expect(showsFill(c1!, 'FFC7CE'), 'Scores!C1 shows the FFC7CE fill at its own position').toBe(true)
    // The viewer draws the font colour inline on the cell or a child run
    // element; jsdom normalizes to rgb().
    const fontEl = [c1!, ...Array.from(c1!.querySelectorAll<HTMLElement>('[style*="color"]'))].find((el) =>
      /rgb\(156,\s*0,\s*6\)|#9c0006|9c0006/i.test(el.style.color),
    )
    expect(fontEl, `Scores!C1 shows the 9C0006 font colour at its position (cell or child), got "${c1!.style.color}"`).not.toBeUndefined()
    expect(c1!.textContent, 'the painted cell still shows its own value, not blanks').not.toBe('')
  })

  it('switching files re-reads: a DIFFERENT workbook draws and the old sheet is gone (round 2)', async () => {
    // Two DIFFERENT workbooks: the old version returned the same fixture for
    // every path, so the row passed even if the component never re-read and
    // simply re-rendered the first sheet. The new workbook is built here with
    // a value (777) that exists in neither committed fixture, so the only way
    // it can display is a real second read.
    const alt = await buildXlsxBytes({ sheets: [{ name: 'Other', rows: [[777]] }] })
    const spy = await downloadSpy()
    spy.mockImplementation(((_wsId: string, path: string) => {
      if (path === 'books/two.xlsx') return Promise.resolve({ data: alt.buffer.slice(0) as ArrayBuffer, version: 'v1:etag' })
      return Promise.resolve({ data: fixtureBytes('agent-formulas.xlsx'), version: 'v1:etag' })
    }) as typeof import('@/lib/api').downloadLibraryFileVersioned)
    const { view } = renderXlsx({ ...XLSX_ENTRY, name: 'one.xlsx', path: 'books/one.xlsx' })
    await screen.findByText('1360', undefined, { timeout: 10_000 })
    view.rerender(
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <XlsxPreview
          workspaceId="ws-1"
          entry={{ ...XLSX_ENTRY, name: 'two.xlsx', path: 'books/two.xlsx' }}
          onDownload={vi.fn()}
        />
      </QueryClientProvider>,
    )
    const drawn = await screen.findAllByText('777', undefined, { timeout: 10_000 })
    expect(
      drawn.some((el) => el.closest('[role="gridcell"]')),
      'the workbook re-draws for the new entry — 777 exists only in the second file (the formula bar shows it too)',
    ).toBe(true)
    expect(screen.queryByText('1360'), 'the first sheet is gone, not stacked under the new one').toBeNull()
    expect(screen.queryByTestId('office-preview-error')).toBeNull()
  })

  it('a late result for the switched-away file never draws and never errors the pane', async () => {
    let releaseA: (v: { data: ArrayBuffer; version: string }) => void = () => {}
    const gateA = new Promise<{ data: ArrayBuffer; version: string }>((res) => {
      releaseA = res
    })
    const alt = await buildXlsxBytes({ sheets: [{ name: 'Late', rows: [[888]] }] })
    const spy = await downloadSpy()
    spy.mockImplementation(((_ws: string, path: string) => {
      if (path === 'books/slow.xlsx') return gateA
      return Promise.resolve({ data: fixtureBytes('agent-formulas.xlsx'), version: 'v1:etag' })
    }) as typeof import('@/lib/api').downloadLibraryFileVersioned)
    const { view } = renderXlsx({ ...XLSX_ENTRY, name: 'slow.xlsx', path: 'books/slow.xlsx' })
    await screen.findByTestId('xlsx-preview-loading')
    view.rerender(
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <XlsxPreview
          workspaceId="ws-1"
          entry={{ ...XLSX_ENTRY, name: 'fast.xlsx', path: 'books/fast.xlsx' }}
          onDownload={vi.fn()}
        />
      </QueryClientProvider>,
    )
    expect(await screen.findByText('1360', undefined, { timeout: 10_000 })).toBeInTheDocument()
    // The old read's bytes arrive after the abort — DIFFERENT bytes (round 2:
    // the old version released the same fixture, so a wrong draw of the old
    // file was indistinguishable from the kept sheet). The component must
    // drop them (signal.aborted): the late workbook's 888 never appears.
    // Round 3 (N3): the drop is awaited deterministically (act flushes the
    // aborted promise's microtasks), never by a wall-clock sleep.
    releaseA({ data: alt.buffer.slice(0) as ArrayBuffer, version: 'v1:etag' })
    await act(async () => {})
    await act(async () => {})
    expect(screen.queryByTestId('office-preview-error'), 'no error from a dropped late read').toBeNull()
    expect(screen.queryByText('888'), 'the late workbook never draws').toBeNull()
    expect(screen.getAllByText('1360'), 'the new sheet is the only content').toHaveLength(1)
  })

  it('a network failure names the neutral preview_failed sentence, never the unsupported one (F7)', async () => {
    const spy = await downloadSpy()
    spy.mockImplementation(() => Promise.reject(new Error('Network unavailable. Check your connection.')))
    renderXlsx({ ...XLSX_ENTRY, name: 'gone.xlsx', path: 'books/gone.xlsx' })
    const card = await screen.findByTestId('office-preview-error')
    expect(card.textContent, 'the error itself is stated honestly').toContain('Network unavailable')
    // The neutral sentence lives on the download card the pane shows beside
    // the error — reason preview_failed (F7), never the unsupported one.
    expect(screen.getByTestId('library-download-card').textContent).toContain(
      'Download the original file to open it in another application.',
    )
    expect(screen.getByTestId('library-download-card').textContent).not.toContain('no inline preview for this file type')
  })

  it('the download card itself renders the neutral preview_failed sentence (F7)', () => {
    render(<LibraryDownloadCard entry={XLSX_ENTRY} reason="preview_failed" onDownload={vi.fn()} />)
    expect(screen.getByTestId('library-download-card').textContent).toContain(
      'Download the original file to open it in another application.',
    )
    expect(screen.getByTestId('library-download-card').textContent).not.toContain('no inline preview for this file type')
  })

  it('a charts-only workbook shows the chart notice and NO pictures line (round 2)', async () => {
    // One chart drawing, no pictures or shapes: only the chart callout.
    const bytes = await buildXlsxBytesWithChart({ sheets: [{ name: 'Sheet1', rows: [[1], [2]] }] }, 0)
    const spy = await downloadSpy()
    spy.mockImplementation(async () => ({ data: bytes.buffer.slice(0) as ArrayBuffer, version: 'v1:etag' }))
    renderXlsx({ ...XLSX_ENTRY, name: 'chartonly.xlsx', path: 'books/chartonly.xlsx' })
    const body = await screen.findByTestId('office-preview-xlsx')
    await vi.waitFor(() => {
      expect(body.textContent, 'the chart notice names Excel').toContain('Charts cannot be drawn in this preview')
      expect(body.textContent).toContain('Sheet1')
      expect(body.textContent, 'no pictures sentence when the drawings were only charts').not.toContain(
        'Pictures and shapes are not shown.',
      )
    })
  })

  it('the SAME filename in a different folder draws its own bytes (N2, round 3)', async () => {
    // Two entries named one.xlsx under books/a and books/b with different
    // content: only the PATH disambiguates them, so a name-keyed read or
    // cache would draw the first file again. The second file holds 777.
    const alt = await buildXlsxBytes({ sheets: [{ name: 'SameName', rows: [[777]] }] })
    const spy = await downloadSpy()
    spy.mockImplementation(((_wsId: string, path: string) => {
      if (path === 'books/b/one.xlsx') return Promise.resolve({ data: alt.buffer.slice(0) as ArrayBuffer, version: 'v1:etag' })
      return Promise.resolve({ data: fixtureBytes('agent-formulas.xlsx'), version: 'v1:etag' })
    }) as typeof import('@/lib/api').downloadLibraryFileVersioned)
    const { view } = renderXlsx({ ...XLSX_ENTRY, name: 'one.xlsx', path: 'books/a/one.xlsx' })
    await screen.findByText('1360', undefined, { timeout: 10_000 })
    view.rerender(
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <XlsxPreview
          workspaceId="ws-1"
          entry={{ ...XLSX_ENTRY, name: 'one.xlsx', path: 'books/b/one.xlsx' }}
          onDownload={vi.fn()}
        />
      </QueryClientProvider>,
    )
    const drawn = await screen.findAllByText('777', undefined, { timeout: 10_000 })
    expect(drawn.some((el) => el.closest('[role="gridcell"]')), 'books/b/one.xlsx draws its own 777 sheet').toBe(true)
    expect(screen.queryByText('1360'), 'the other folder sheet is gone').toBeNull()
    expect(screen.queryByTestId('office-preview-error')).toBeNull()
  })

  it('a fetch failure keeps Try again; pressing it re-reads and the sheet appears', async () => {
    const spy = await downloadSpy()
    spy.mockRejectedValueOnce(new TypeError('network gone'))
    spy.mockImplementation(async () => ({ data: fixtureBytes('agent-formulas.xlsx'), version: 'v1:etag' }))
    renderXlsx({ ...XLSX_ENTRY, name: 'retry.xlsx', path: 'books/retry.xlsx' })
    await screen.findByTestId('office-preview-error')
    fireEvent.click(screen.getByTestId('xlsx-preview-retry'))
    expect(await screen.findByText('1360', undefined, { timeout: 10_000 })).toBeInTheDocument()
    expect(spy, 'the retry re-read the file').toHaveBeenCalledTimes(2)
    expect(screen.queryByTestId('office-preview-error')).toBeNull()
  })
})

// ---------------------------------------------------------------------------
// N4b (round-3 silent-failure review, sfh-r3-707d74838.md section 2): one
// calculation covers the whole workbook, so once time runs out on one sheet,
// every LATER sheet's formulas also fall to formula text. The callout names
// only the first sheet and row today. RED until it says the later sheets are
// affected too; the regex accepts several phrasings.
describe('XlsxPreview — round-3 calculation-stop wording (N4b)', () => {
  it('RED (N4b): calculation that expires on one sheet says the later sheets are affected too', async () => {
    const prepMod = await import('./xlsxPrepare')
    const realPrepare = prepMod.prepareXlsx
    // The TEST controls the budget: the clock reads 0 once, then 1000 ms, so
    // the 50 ms budget is out at the first check on the first sheet.
    vi.spyOn(prepMod, 'prepareXlsx').mockImplementation((data, opts) => {
      let calls = 0
      const clock = (): number => (calls++ === 0 ? 0 : 1000)
      return realPrepare(data, { ...opts, budgetMs: 50, clock })
    })
    const bytes = await buildXlsxBytes({
      sheets: [
        { name: 'First', rows: [[1], [2], [3]], extraCells: { B1: '<f>A1*2</f>', B2: '<f>A2*2</f>', B3: '<f>A3*2</f>' } },
        { name: 'Second', rows: [[4], [5]], extraCells: { B1: '<f>A1*2</f>', B2: '<f>A2*2</f>' } },
      ],
    })
    const spy = await downloadSpy()
    spy.mockImplementation(async () => ({
      data: bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength) as ArrayBuffer,
      version: 'v1:etag',
    }))
    renderXlsx({ ...XLSX_ENTRY, name: 'two-sheets.xlsx', path: 'books/two-sheets.xlsx' })
    const callout = await screen.findByTestId('xlsx-preview-calc-stopped', undefined, { timeout: 10_000 })
    // Precondition: the stop happened on the FIRST sheet, so Second is a
    // later sheet whose formulas also show formula text.
    expect(callout.textContent, 'the callout names the sheet where time ran out').toContain('First')
    // RED: today it says only "Formulas from there on show their formula text".
    expect(
      callout.textContent,
      'N4b: the callout must say the later sheets are affected too (e.g. "later sheets", "other sheets", "remaining sheets")',
    ).toMatch(/(later|other|remaining|following|next|subsequent) sheets/i)
  })
})

// ---------------------------------------------------------------------------
// Review item C1 (round 3, test coverage): the reader-data-loss warning is
// the FIRST thing in the visible notice, ahead of ordinary omissions, and the
// workbook is still drawn (warn and continue, Chief Architect ruling 4.2).
// Oracles: the values restated below from testdata/fixtures.json
// ("data-loss.xlsx": Sheet1!A3 loses its text, INVALID_SHARED_STRING,
// noticeWords "text"; no test reads the manifest itself) and
// the ruling (lost category named, calculated results may be wrong, said
// first, plainly visible).
describe('XlsxPreview — a reader data-loss warning comes first and is visible (C1, round 3)', () => {
  it('data-loss.xlsx plus a data bar: grid drawn; the data-loss line is first, names "text", says results may be wrong, needs no expanding', async () => {
    // Real bytes: the committed data-loss fixture with one data-bar rule
    // added on B2:B3 — conditional formatting the preview does not draw, so
    // the notice also carries an ordinary omission line.
    const DATA_BAR =
      '<conditionalFormatting sqref="B2:B3"><cfRule type="dataBar" priority="1"><dataBar>' +
      '<cfvo type="min"/><cfvo type="max"/><color rgb="FF638EC6"/></dataBar></cfRule></conditionalFormatting>'
    const bytes = await patchXlsxPart(new Uint8Array(fixtureBytes('data-loss.xlsx')), 'xl/worksheets/sheet1.xml', (xml) => {
      if (!xml.includes('<pageMargins')) throw new Error('data-loss.xlsx sheet1.xml has no <pageMargins> anchor')
      return xml.replace('<pageMargins', `${DATA_BAR}<pageMargins`)
    })
    const spy = await downloadSpy()
    spy.mockImplementation(async () => ({
      data: bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength) as ArrayBuffer,
      version: 'v1:etag',
    }))
    // Preparation reports the lost data on the console on purpose; keep the
    // output clean and assert that it did.
    const logged = vi.spyOn(console, 'error').mockImplementation(() => {})
    renderXlsx({ ...XLSX_ENTRY, name: 'data-loss.xlsx', path: 'books/data-loss.xlsx' })

    // The grid still renders: A2 keeps "North", and C1 = SUM(B2:B3), stored
    // empty in the file, is calculated to 15.
    const north = await screen.findAllByText('North', undefined, { timeout: 10_000 })
    expect(north.some((el) => el.closest('[role="gridcell"]')), 'the grid is drawn, not refused').toBe(true)
    const fifteen = await screen.findAllByText('15', undefined, { timeout: 10_000 })
    expect(fifteen.some((el) => el.closest('[role="gridcell"]')), 'C1 is calculated in the drawn grid').toBe(true)
    expect(screen.queryByTestId('office-preview-error'), 'no refusal card').toBeNull()

    const notice = await screen.findByTestId('xlsx-preview-not-shown')
    const lines = Array.from(notice.querySelectorAll('li')).map((li) => li.textContent ?? '')
    expect(
      lines.some((l) => l.includes('data bars')),
      `the ordinary omission line (the undrawn data bar) is in the notice too; got ${JSON.stringify(lines)}`,
    ).toBe(true)

    const first = notice.querySelector('li') as HTMLElement
    expect(first.textContent, 'the FIRST line is the data-loss warning, naming the lost category').toMatch(
      /^Parts of this workbook could not be read \(text\)/,
    )
    expect(first.textContent, 'it says calculated results may be wrong').toContain('results calculated in this preview may be wrong')
    expect(first.textContent).toContain('Open the file in Excel')

    // Visible without expanding anything: shown as rendered, no closed
    // disclosure around it, no collapsed control in the notice.
    expect(first).toBeVisible()
    expect(first.closest('details:not([open])'), 'not inside a closed <details>').toBeNull()
    expect(notice.querySelector('[aria-expanded="false"]'), 'no collapsed disclosure in the notice').toBeNull()
    // And no other notice item on the pane comes before it.
    const pane = screen.getByTestId('office-preview-xlsx')
    const items = Array.from(pane.querySelectorAll('[data-testid^="xlsx-preview-"] li'))
    expect(items[0], 'the data-loss line is the first notice item on the pane').toBe(first)

    expect(logged, 'the lost data is reported on the console for a bug report').toHaveBeenCalledWith(
      'Excel preview: the reader lost data from this workbook',
      expect.anything(),
    )
  })
})

// ---------------------------------------------------------------------------
// pta3-cap-notice on the Library page: the person must SEE why a formula
// over 4,000,000 cells shows its text. The visible notice list must contain
// the exact range-cap sentence (built from MAX_RANGE_CELLS, checked once
// against the literal; fixed in c33b71cbb).
// A workbook whose ONE formula reads a range over MAX_RANGE_CELLS
// (4,000,000): Wide!A1 = SUM(A2:XFD1000); the used range is 250 rows (a value
// at XFD250) x 16,384 columns, so the clamped read is 249 x 16,384 =
// 4,079,616 cells -> refused as range-too-large (xlsxFormulaFill.ts), and A1
// shows its formula text. Same shape as the unit row "SUM(A2:XFD1000) is a
// range-too-large read".
describe('XlsxPreview — the 4,000,000-cell range cap is named on screen (pta3-cap-notice)', () => {
  it('pta3-cap-notice: the pane shows the exact range-cap notice when a range is refused', async () => {
    const bytes = await buildXlsxBytes({
      sheets: [{ name: 'Wide', rows: [[null], [1]] }],
      extraCells: { A1: '<f>SUM(A2:XFD1000)</f>', XFD250: '<v>1</v>' },
    })
    const spy = await downloadSpy()
    spy.mockImplementation(async () => ({
      data: bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength) as ArrayBuffer,
      version: 'v1:etag',
    }))
    renderXlsx({ ...XLSX_ENTRY, name: 'wide.xlsx', path: 'books/wide.xlsx' })
    // Precondition: the sheet is drawn and the refused cell shows its text.
    const shown = await screen.findAllByText('=SUM(A2:XFD1000)', undefined, { timeout: 10_000 })
    expect(shown.some((el) => el.closest('[role="gridcell"]') !== null), 'A1 shows its formula text in its grid cell').toBe(true)
    const pane = screen.getByTestId('office-preview-xlsx')
    // Pinned EXACTLY after XD's fix (c33b71cbb): one visible notice line
    // carries the whole sentence, built from MAX_RANGE_CELLS and checked once
    // against the literal.
    const rangeCapLine = `Formulas that read a range of more than ${MAX_RANGE_CELLS.toLocaleString('en-US')} cells are not calculated in this preview, so they show their formula text; Excel shows their results.`
    expect(rangeCapLine, 'the constant-built sentence is the ruled literal').toBe(
      'Formulas that read a range of more than 4,000,000 cells are not calculated in this preview, so they show their formula text; Excel shows their results.',
    )
    const notice = screen.getByTestId('xlsx-preview-not-shown')
    const lines = Array.from(notice.querySelectorAll('li')).map((li) => li.textContent)
    expect(lines, `the visible notice lists the exact range-cap sentence; got: ${JSON.stringify(lines)}`).toContain(rangeCapLine)
    expect(pane.contains(notice), 'the notice is inside the Excel pane').toBe(true)
  })
})
