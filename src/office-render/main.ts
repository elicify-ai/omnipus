// The Office preview render host (#2054 stage 1): the page office-render.html
// loads. It runs inside the Library's sandboxed frame (sandbox="allow-scripts",
// opaque origin, no network of its own), receives one file as a transferred
// ArrayBuffer from the parent window, draws it, and reports the outcome.
//
// Rules this page keeps:
// - It accepts exactly one render request, only from its parent window. A
//   second request is ignored: the parent remounts the frame to retry.
// - It sends the parent only the protocol's three messages, never any text
//   from the file or from a library error.
// - Each viewer is loaded only for its own format (dynamic import), so a Word
//   file never downloads the PowerPoint chunk.

import './office-render.css'
import { installMarkHost } from '@/components/library/mark-ask/markHost'
import { OFFICE_RENDER_SOURCE, parseRenderRequest, type OfficeRenderFormat, type OfficeRenderHostMessage } from './protocol'

const root = document.getElementById('office-render-root')

function post(message: OfficeRenderHostMessage): void {
  // The parent's origin cannot be named from an opaque-origin frame; '*' is
  // safe because the messages carry no file content.
  window.parent.postMessage(message, '*')
}

let started = false

/** Capture mode: the page is open as a top-level tab, as the gateway's
 *  document-picture renderer opens it (#2054 stage 2,
 *  pkg/tools/browser/office_render.go). Its parent is then itself. In the
 *  Library the page is always a framed child, so this is false there.
 *  Capture mode mounts every slide and lets the document, not the root,
 *  scroll, so each page's position is a position in the document. */
const captureMode = window.parent === window

/** The "rendered" report: the not-shown count and, for Excel, whether the
 *  pictures show values of this moment only (protocol.ts, noCache). */
interface Drawn {
  notShown: number
  noCache: boolean
}

async function render(format: OfficeRenderFormat, bytes: ArrayBuffer, target: HTMLElement): Promise<Drawn> {
  // Excel reaches the host page only for the agent's page capture; in the
  // Library it is drawn in the page and marked through excelSelection, so no
  // marking host is installed here.
  if (format === 'xlsx') {
    const { renderXlsxPages } = await import('./xlsx')
    return renderXlsxPages(bytes, target)
  }
  if (format === 'docx') {
    const { renderDocx } = await import('./docx')
    const notShown = await renderDocx(bytes, target)
    fitWidth(target)
    installMarkHost({ format: 'docx', root: target })
    return { notShown, noCache: false }
  }
  const { renderPptx } = await import('./pptx')
  const { viewer, notShown } = await renderPptx(bytes, target, { mountAll: captureMode })
  installMarkHost({ format: 'pptx', root: target, presentation: () => viewer.presentationData })
  window.addEventListener('pagehide', () => viewer.destroy(), { once: true })
  return { notShown, noCache: false }
}

/** Word pages have a fixed paper width; on a narrow frame the whole document
 *  is scaled down to fit instead of scrolling sideways. Never scaled up. */
function fitWidth(target: HTMLElement): void {
  const apply = () => {
    target.style.zoom = ''
    const natural = docxContentWidth(target)
    const available = document.documentElement.clientWidth
    if (natural > available && natural > 0) {
      target.style.zoom = String(available / natural)
    }
  }
  apply()
  window.addEventListener('resize', apply)
}

/** The width the drawn Word document needs: its widest page plus the
 *  wrapper's side padding. docx-preview centres the pages in a flex column,
 *  so a page wider than the frame spills out on BOTH sides, and scrollWidth
 *  only counts the right-hand spill; the left part would be cut off. */
function docxContentWidth(target: HTMLElement): number {
  let widest = 0
  let padding = 0
  for (const wrapper of Array.from(target.children)) {
    if (!(wrapper instanceof HTMLElement)) continue
    const style = getComputedStyle(wrapper)
    const sidePadding = Number.parseFloat(style.paddingLeft) + Number.parseFloat(style.paddingRight)
    for (const page of Array.from(wrapper.children)) {
      if (page instanceof HTMLElement && page.offsetWidth > widest) {
        widest = page.offsetWidth
        padding = Number.isFinite(sidePadding) ? sidePadding : 0
      }
    }
  }
  return Math.max(widest + padding, target.scrollWidth)
}

window.addEventListener('message', (event: MessageEvent) => {
  if (event.source !== window.parent || started) return
  const request = parseRenderRequest(event.data)
  if (!request || !root) return
  started = true
  root.dataset.format = request.format
  if (captureMode) root.dataset.mode = 'capture'
  render(request.format, request.bytes, root)
    .then(({ notShown, noCache }) => post({ source: OFFICE_RENDER_SOURCE, type: 'rendered', notShown, noCache }))
    .catch((err: unknown) => {
      // Kept for the frame's own console (developer tools); the parent shows
      // its fixed sentence and Try again.
      console.error('office preview: the file could not be drawn', err)
      root.replaceChildren()
      post({ source: OFFICE_RENDER_SOURCE, type: 'failed' })
    })
})

post({ source: OFFICE_RENDER_SOURCE, type: 'ready' })
