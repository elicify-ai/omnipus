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
import { OFFICE_RENDER_SOURCE, parseRenderRequest, type OfficeRenderHostMessage } from './protocol'

const root = document.getElementById('office-render-root')

function post(message: OfficeRenderHostMessage): void {
  // The parent's origin cannot be named from an opaque-origin frame; '*' is
  // safe because the messages carry no file content.
  window.parent.postMessage(message, '*')
}

let started = false

async function render(format: 'docx' | 'pptx', bytes: ArrayBuffer, target: HTMLElement): Promise<number> {
  if (format === 'docx') {
    const { renderDocx } = await import('./docx')
    const notShown = await renderDocx(bytes, target)
    fitWidth(target)
    return notShown
  }
  const { renderPptx } = await import('./pptx')
  const { viewer, notShown } = await renderPptx(bytes, target)
  window.addEventListener('pagehide', () => viewer.destroy(), { once: true })
  return notShown
}

/** Word pages have a fixed paper width; on a narrow frame the whole document
 *  is scaled down to fit instead of scrolling sideways. Never scaled up. */
function fitWidth(target: HTMLElement): void {
  const apply = () => {
    target.style.zoom = ''
    const natural = target.scrollWidth
    const available = document.documentElement.clientWidth
    if (natural > available && natural > 0) {
      target.style.zoom = String(available / natural)
    }
  }
  apply()
  window.addEventListener('resize', apply)
}

window.addEventListener('message', (event: MessageEvent) => {
  if (event.source !== window.parent || started) return
  const request = parseRenderRequest(event.data)
  if (!request || !root) return
  started = true
  root.dataset.format = request.format
  render(request.format, request.bytes, root)
    .then((notShown) => post({ source: OFFICE_RENDER_SOURCE, type: 'rendered', notShown }))
    .catch((err: unknown) => {
      // Kept for the frame's own console (developer tools); the parent shows
      // its fixed sentence and Try again.
      console.error('office preview: the file could not be drawn', err)
      root.replaceChildren()
      post({ source: OFFICE_RENDER_SOURCE, type: 'failed' })
    })
})

post({ source: OFFICE_RENDER_SOURCE, type: 'ready' })
