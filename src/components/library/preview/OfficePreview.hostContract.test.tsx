// OfficePreview.hostContract.test.tsx — the sandboxed render-frame contract,
// Office preview #2054 stage 1 (chief's rulings 2 and 3; spec W-4, P-6, A11).
//
// Oracles (never the implementation):
//   - Ruling 3: "One static render host page, built with the SPA (a second
//     Vite entry), loaded by src= into the same sandbox="allow-scripts" frame.
//     The bytes go in by postMessage (a transferred ArrayBuffer). No blob URL
//     ... No new route, no preview token. The frame stays an opaque origin."
//   - W-4 / P-6: the frame posture is exactly the existing HTML-preview
//     frame's — sandbox="allow-scripts", referrerPolicy="no-referrer",
//     allow="", NO allow-same-origin (opaque origin) — measured at
//     LibraryPreviewPane.tsx lines 621-630 (release f5fa94e1d).
//   - A11 / P-6: "the parent ignores any frame message not on its
//     allow-list"; everything coming back from the frame is untrusted data.
//     The landed protocol (src/office-render/protocol.ts) is stricter than
//     the spec needed: the frame sends NO text at all ('ready' / 'rendered'
//     / 'failed' only), so no file- or frame-derived string can reach the
//     parent's DOM. This file pins that outcome.
//
// Seam contract as LANDED by A1 (dac145252) — the pack pins it:
//   OfficeRenderFrame renders the `library-office-frame` iframe; the host
//   page is office-render.html (second Vite entry); parent -> frame message
//   { source: 'omnipus-office-render', type: 'render', format, bytes } with
//   transfer [bytes], sent only after the host's 'ready'; frame -> parent
//   'ready' | 'rendered' (notShown) | 'failed'; markers library-office-
//   loading / -error / -retry / -download; constants OFFICE_RENDER_SOURCE,
//   OFFICE_ERROR_HEADING, OFFICE_CONTENT_MESSAGE.
//
// Baseline note: authored against f5fa94e1d with assumed protocol names; the
// identifiers here are A1's landed contract (dac145252). The rows below are
// regression guards for the landed frame contract.
//
// Mocks: only the network edge (@/lib/api). The frame plumbing is real;
// jsdom cannot execute the frame's inner document, which is why the host
// page's own rendering is the stage-1 manual gate, not this suite.

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, act } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { OFFICE_CONTENT_MESSAGE, OFFICE_ERROR_HEADING, OfficeRenderFrame } from './OfficeRenderFrame'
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

const DOCX_ENTRY: LibraryEntry = {
  name: 'report.docx',
  path: 'reports/report.docx',
  is_dir: false,
  is_hidden: false,
  size: 4096,
  modified_at: '2026-08-22T10:15:00Z',
  is_text_editable: false,
}
const PPTX_ENTRY: LibraryEntry = { ...DOCX_ENTRY, name: 'deck.pptx', path: 'decks/deck.pptx' }

function renderFrame(entry: LibraryEntry, format: 'docx' | 'pptx') {
  const onDownload = vi.fn()
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={client}>
      <OfficeRenderFrame workspaceId="ws-1" entry={entry} format={format} onDownload={onDownload} />
    </QueryClientProvider>,
  )
  return { onDownload }
}

const api = () => import('@/lib/api')

async function frame(): Promise<HTMLIFrameElement> {
  return (await screen.findByTestId('library-office-frame')) as HTMLIFrameElement
}

function hostMessage(data: unknown, source: Window | null): void {
  act(() => {
    window.dispatchEvent(new MessageEvent('message', { source, data, origin: 'null' }))
  })
}

function readyFrom(f: HTMLIFrameElement): void {
  hostMessage({ source: OFFICE_RENDER_SOURCE, type: 'ready' }, f.contentWindow)
}

beforeEach(async () => {
  const apiMod = await api()
  vi.clearAllMocks() // call history must not leak between rows
  vi.mocked(apiMod.downloadLibraryFileVersioned).mockResolvedValue({
    data: new TextEncoder().encode('OOXML bytes would parse in the frame, not here').buffer as ArrayBuffer,
    version: 'v1:etag',
  })
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('OfficeRenderFrame — the frame posture is the existing opaque-origin sandbox (W-4, P-6)', () => {
  it('a docx frame is sandbox="allow-scripts" with referrerPolicy no-referrer and allow=""', async () => {
    renderFrame(DOCX_ENTRY, 'docx')
    const iframe = await frame()
    expect(
      iframe.getAttribute('sandbox'),
      'W-4: exactly allow-scripts — adding allow-same-origin would hand the frame the app origin',
    ).toBe('allow-scripts')
    expect(iframe.getAttribute('sandbox'), 'no allow-same-origin token: the origin must stay opaque').not.toContain(
      'allow-same-origin',
    )
    expect(iframe.getAttribute('referrerpolicy')).toBe('no-referrer')
    expect(iframe.getAttribute('allow')).toBe('')
  })

  it('a pptx frame gets the same posture (P-6)', async () => {
    renderFrame(PPTX_ENTRY, 'pptx')
    const iframe = await frame()
    expect(iframe.getAttribute('sandbox')).toBe('allow-scripts')
    expect(iframe.getAttribute('sandbox')).not.toContain('allow-same-origin')
    expect(iframe.getAttribute('referrerpolicy')).toBe('no-referrer')
    expect(iframe.getAttribute('allow')).toBe('')
  })

  it('the frame loads the STATIC host page by src= — no blob:, no data:, no preview token (ruling 3)', async () => {
    const createObjectURL = vi.fn()
    vi.spyOn(URL, 'createObjectURL').mockImplementation(createObjectURL)
    const apiMod = await api()
    renderFrame(DOCX_ENTRY, 'docx')
    const iframe = await frame()
    const src = iframe.getAttribute('src') ?? ''
    expect(src, 'ruling 3: loaded by src= into the frame').toMatch(/^\/.*/)
    expect(src, 'the src must point at the render host page (the second Vite entry)').toContain('office-render.html')
    expect(src.startsWith('blob:'), 'ruling 3: NO blob URL (it would lose the response-header CSP sandbox layer)').toBe(
      false,
    )
    expect(src.startsWith('data:'), 'no data: URL either').toBe(false)
    expect(src, 'no preview token in the URL (ruling 3: "no preview token")').not.toMatch(/[?&]token=/)
    expect(createObjectURL, 'no blob URL may be created for the frame').not.toHaveBeenCalled()
    expect(
      vi.mocked(apiMod.mintLibraryPreviewToken),
      'ruling 3: no preview token — the token path is the HTML viewer’s, not this one',
    ).not.toHaveBeenCalled()
  })

  it('the host page exists as a second Vite entry: office-render.html at the repo root, wired in vite.config.ts', () => {
    // Read as files — this is a build-contract assertion, the honest unit-level
    // check for "built with the SPA (a second Vite entry)". vitest runs from
    // the repo root, so process.cwd() is the root.
    const root = resolve(process.cwd())
    expect(() => readFileSync(`${root}/office-render.html`, 'utf8'), 'office-render.html must exist at the repo root').not.toThrow()
    const viteConfig = readFileSync(`${root}/vite.config.ts`, 'utf8')
    expect(viteConfig, 'vite.config.ts must carry the office-render entry (the second Vite entry)').toContain(
      'office-render',
    )
  })
})

describe('OfficeRenderFrame — the bytes go in by postMessage with transfer (ruling 3)', () => {
  it('after the host signals ready, the fetched ArrayBuffer is posted with a transfer list containing it', async () => {
    const bytes = new TextEncoder().encode('PK\u0003\u0004 real-bytes-shape').buffer as ArrayBuffer
    const apiMod = await api()
    vi.mocked(apiMod.downloadLibraryFileVersioned).mockResolvedValue({ data: bytes, version: 'v1:etag' })
    renderFrame(DOCX_ENTRY, 'docx')
    const iframe = await frame()
    const postMessage = vi.fn()
    const frameWindow = iframe.contentWindow as unknown as { postMessage: (m: unknown, t?: unknown) => void }
    vi.spyOn(frameWindow, 'postMessage').mockImplementation(postMessage)

    // The parent waits for the host's ready before handing over bytes.
    await vi.waitFor(() => expect(vi.mocked(apiMod.downloadLibraryFileVersioned)).toHaveBeenCalled())
    readyFrom(iframe)
    await vi.waitFor(() => expect(postMessage, 'the parent must deliver the bytes into the frame').toHaveBeenCalled())

    const [message, , transfer] = postMessage.mock.calls[0] as [
      { source?: string; type?: string; format?: string; bytes?: unknown },
      string,
      unknown[],
    ]
    expect(message.source, 'every protocol message is source-marked').toBe(OFFICE_RENDER_SOURCE)
    expect(message.type, 'the one parent message type is "render"').toBe('render')
    expect(message.format, 'the format tells the host page which wrapper to run').toBe('docx')
    expect(message.bytes, 'the bytes ride in the message as the fetched ArrayBuffer').toBe(bytes)
    expect(
      Array.from(transfer as ArrayBufferLike[]),
      'ruling 3: "a transferred ArrayBuffer" — the transfer list must carry it',
    ).toContain(bytes)
  })

  it('a pptx is delivered with format "pptx" (the host page picks the wrapper off this field)', async () => {
    const bytes = new ArrayBuffer(8)
    const apiMod = await api()
    vi.mocked(apiMod.downloadLibraryFileVersioned).mockResolvedValue({ data: bytes, version: 'v1:etag' })
    renderFrame(PPTX_ENTRY, 'pptx')
    const iframe = await frame()
    const postMessage = vi.fn()
    const frameWindow = iframe.contentWindow as unknown as { postMessage: (m: unknown, t?: unknown) => void }
    vi.spyOn(frameWindow, 'postMessage').mockImplementation(postMessage)
    readyFrom(iframe)
    await vi.waitFor(() => expect(postMessage).toHaveBeenCalled())
    const [message] = postMessage.mock.calls[0] as [{ type?: string; format?: string }]
    expect(message.format).toBe('pptx')
    expect(message.type).toBe('render')
  })

  it('no bytes are posted before the host signals ready (the host accepts one request per load)', async () => {
    const apiMod = await api()
    vi.mocked(apiMod.downloadLibraryFileVersioned).mockResolvedValue({
      data: new ArrayBuffer(8),
      version: 'v1:etag',
    })
    renderFrame(DOCX_ENTRY, 'docx')
    const iframe = await frame()
    const postMessage = vi.fn()
    const frameWindow = iframe.contentWindow as unknown as { postMessage: (m: unknown, t?: unknown) => void }
    vi.spyOn(frameWindow, 'postMessage').mockImplementation(postMessage)
    await vi.waitFor(() => expect(vi.mocked(apiMod.downloadLibraryFileVersioned)).toHaveBeenCalled())
    await new Promise((r) => setTimeout(r, 25))
    expect(postMessage, 'bytes wait for the host’s ready — never posted into an unprepared frame').not.toHaveBeenCalled()
  })
})

describe('OfficeRenderFrame — the parent consumes only its allow-list, as untrusted data (P-6, A11)', () => {
  it("a 'failed' message from the real frame renders the FIXED sentences — never text from the message", async () => {
    renderFrame(DOCX_ENTRY, 'docx')
    const iframe = await frame()
    hostMessage(
      { source: OFFICE_RENDER_SOURCE, type: 'failed', message: '<img src=x onerror=alert(1)> server said X' },
      iframe.contentWindow,
    )
    const card = await screen.findByTestId('library-office-error')
    expect(card.textContent, 'the #2035 heading carries over (W-12)').toContain(OFFICE_ERROR_HEADING)
    expect(
      card.textContent,
      'the parent shows its own fixed sentence for a failed render — the landed protocol deliberately carries NO reason text from the frame',
    ).toContain(OFFICE_CONTENT_MESSAGE)
    expect(document.querySelector('img[src="x"]'), 'A11: hostile markup never becomes elements').toBeNull()
    expect(card.textContent, 'no frame-supplied text lands in the DOM').not.toContain('server said X')
  })

  it('the same type from a foreign source window is IGNORED — no error card', async () => {
    renderFrame(DOCX_ENTRY, 'docx')
    await frame()
    hostMessage({ source: OFFICE_RENDER_SOURCE, type: 'failed' }, {} as Window)
    expect(screen.queryByTestId('library-office-error'), 'a non-frame source is off the allow-list (A11)').toBeNull()
  })

  it('a message without the protocol source mark, or of an unknown type, is ignored even from the real frame', async () => {
    renderFrame(DOCX_ENTRY, 'docx')
    const iframe = await frame()
    hostMessage({ type: 'failed' }, iframe.contentWindow)
    hostMessage({ source: OFFICE_RENDER_SOURCE, type: 'render', format: 'docx', bytes: new ArrayBuffer(4) }, iframe.contentWindow)
    hostMessage({ source: OFFICE_RENDER_SOURCE, type: 'totally-unrelated' }, iframe.contentWindow)
    await new Promise((r) => setTimeout(r, 25))
    expect(screen.queryByTestId('library-office-error'), 'non-host messages cause no parent state change').toBeNull()
    expect(screen.queryByTestId('library-office-frame'), 'the pane is still up (no blank pane, no crash)').not.toBeNull()
  })

  it("a 'rendered' message with a malformed notShown is ignored (the shape check rejects it)", async () => {
    renderFrame(DOCX_ENTRY, 'docx')
    const iframe = await frame()
    hostMessage({ source: OFFICE_RENDER_SOURCE, type: 'rendered', notShown: 'three' }, iframe.contentWindow)
    await new Promise((r) => setTimeout(r, 25))
    expect(
      screen.getByTestId('library-office-loading'),
      'a malformed message must not flip the pane to ready — it stays in loading',
    ).toBeInTheDocument()
  })

  it("a valid 'rendered' message clears the loading state without an error card", async () => {
    renderFrame(DOCX_ENTRY, 'docx')
    const iframe = await frame()
    hostMessage({ source: OFFICE_RENDER_SOURCE, type: 'rendered', notShown: 0 }, iframe.contentWindow)
    await vi.waitFor(() => expect(screen.queryByTestId('library-office-loading')).toBeNull())
    expect(screen.queryByTestId('library-office-error'), 'a successful render shows no error').toBeNull()
  })

  it('Try again re-runs the open: the byte fetch runs again (W-8)', async () => {
    const spy = vi.mocked((await api()).downloadLibraryFileVersioned)
    renderFrame(DOCX_ENTRY, 'docx')
    const iframe = await frame()
    hostMessage({ source: OFFICE_RENDER_SOURCE, type: 'failed' }, iframe.contentWindow)
    await screen.findByTestId('library-office-error')
    fireEvent.click(screen.getByTestId('library-office-retry'))
    await vi.waitFor(() => expect(spy.mock.calls.length).toBeGreaterThanOrEqual(2))
    expect(spy.mock.calls[1]?.[1], 'the retry re-fetches the same file').toBe('reports/report.docx')
  })

  it('the error card’s Download hands the ORIGINAL entry to the pane’s download (W-5/W-8)', async () => {
    const { onDownload } = renderFrame(DOCX_ENTRY, 'docx')
    const iframe = await frame()
    hostMessage({ source: OFFICE_RENDER_SOURCE, type: 'failed' }, iframe.contentWindow)
    await screen.findByTestId('library-office-error')
    fireEvent.click(screen.getByTestId('library-office-download'))
    expect(onDownload, 'Download still delivers the original (AS-W3)').toHaveBeenCalledWith(DOCX_ENTRY)
  })
})

// fireEvent import kept at the bottom of the import block (hoisted anyway).
import { fireEvent } from '@testing-library/react'
