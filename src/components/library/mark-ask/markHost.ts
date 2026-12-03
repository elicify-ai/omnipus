// markHost — the mark-and-ask side that runs INSIDE the Office render host
// page (#2054 stage 4, part-stage4.md M-3 / M-4). Word and PowerPoint draw in
// the sandboxed frame, so marking happens there too; the frame's opaque origin
// means the parent cannot read it, so this module reports the mark over the
// bridge (markBridge.ts).
//
// Installed by the host page after the document is drawn
// (src/office-render/main.ts, owned by lane A1):
//   installMarkHost({ format: 'docx', root })
//   installMarkHost({ format: 'pptx', root, presentation: () => viewer.presentationData })
//
// While marking is on (parent sent mark-start):
// - Word: the browser's own text selection inside the document is the mark,
//   taken when the pointer or a key is released (keyboard selection works);
//   a selection that already exists when marking starts is taken at once.
// - PowerPoint: a click is hit-tested against the slide's shapes; the
//   smallest shape containing the point wins (hitTest.ts). The click does not
//   reach the deck (no link is followed while marking).
// One mark at a time: a new mark replaces the box. mark-stop removes it.
//
// View-only: nothing here changes the document.

import './markHost.css'
import { pickShapeAtPoint, type MarkAskShapeRect } from './hitTest'
import { MARK_BRIDGE_SOURCE, MARK_TEXT_MAX, parseParentMarkMessage, type HostMarkMessage } from './markBridge'
import { formatPptxPlace, formatWordPlace } from './place'

/** The parts of the PowerPoint renderer's parsed deck this module reads
 *  (structurally the renderer's PresentationData). */
export interface MarkHostPresentation {
  width: number
  height: number
  slides: ReadonlyArray<{
    nodes: ReadonlyArray<{ id: string; hidden?: boolean; position: { x: number; y: number }; size: { w: number; h: number } }>
  }>
}

export type MarkHostOptions =
  | { format: 'docx'; root: HTMLElement }
  | { format: 'pptx'; root: HTMLElement; presentation: () => MarkHostPresentation | null }

const BOX_CLASS = 'omnipus-mark-box'
const MARKING_CLASS = 'omnipus-marking'

function post(message: HostMarkMessage): void {
  // The parent's origin cannot be named from an opaque-origin frame; '*' is
  // the stage-1 host's posture. Only the marked text or the shape id crosses.
  window.parent.postMessage(message, '*')
}

/** Places the box. Positions are computed per mark, so they are set on the
 *  element directly rather than through a class. */
function placeBox(box: HTMLElement, left: number, top: number, width: number, height: number): void {
  box.style.left = `${left}px`
  box.style.top = `${top}px`
  box.style.width = `${width}px`
  box.style.height = `${height}px`
}

function makeBox(label: string): HTMLElement {
  const box = document.createElement('div')
  box.className = BOX_CLASS
  box.setAttribute('role', 'note')
  box.setAttribute('aria-label', `Marked: ${label}`)
  return box
}

/** Shapes of one slide in slide coordinates; hidden shapes cannot be marked. */
export function slideShapes(presentation: MarkHostPresentation, index: number): Array<MarkAskShapeRect & { id: string }> {
  const slide = presentation.slides[index]
  if (!slide) return []
  return slide.nodes
    .filter((node) => !node.hidden)
    .map((node) => ({ id: node.id, x: node.position.x, y: node.position.y, w: node.size.w, h: node.size.h }))
}

/** Installs marking for one drawn document; returns the uninstall. */
export function installMarkHost(options: MarkHostOptions): () => void {
  const { root } = options
  let active = false
  let box: HTMLElement | null = null

  const clearBox = () => {
    box?.remove()
    box = null
  }

  const takeSelection = () => {
    const selection = document.getSelection()
    if (!selection || selection.isCollapsed || selection.rangeCount === 0) return
    const range = selection.getRangeAt(0)
    if (!root.contains(range.commonAncestorContainer)) return
    const full = selection.toString()
    if (full.trim().length === 0) return
    const text = full.slice(0, MARK_TEXT_MAX)
    const rect = range.getBoundingClientRect()
    clearBox()
    box = makeBox(formatWordPlace(text.length < full.length ? `${text}…` : text))
    placeBox(box, rect.left + window.scrollX, rect.top + window.scrollY, rect.width, rect.height)
    document.body.appendChild(box)
    post({ source: MARK_BRIDGE_SOURCE, type: 'marked-text', text, length: full.length })
  }

  const onShapeClick = (event: MouseEvent) => {
    if (options.format !== 'pptx') return
    event.preventDefault()
    event.stopPropagation()
    const presentation = options.presentation()
    const item = (event.target as Element | null)?.closest<HTMLElement>('[data-slide-index]')
    const wrapper = item?.firstElementChild as HTMLElement | null | undefined
    const index = Number(item?.dataset.slideIndex ?? Number.NaN)
    if (!presentation || !wrapper || !Number.isInteger(index) || presentation.width <= 0) {
      post({ source: MARK_BRIDGE_SOURCE, type: 'no-shape' })
      return
    }
    const rect = wrapper.getBoundingClientRect()
    const scale = rect.width / presentation.width
    const point = { x: (event.clientX - rect.left) / scale, y: (event.clientY - rect.top) / scale }
    const shape = pickShapeAtPoint(slideShapes(presentation, index), point)
    if (!shape) {
      post({ source: MARK_BRIDGE_SOURCE, type: 'no-shape' })
      return
    }
    clearBox()
    box = makeBox(formatPptxPlace(index + 1, shape.id))
    placeBox(box, shape.x * scale, shape.y * scale, shape.w * scale, shape.h * scale)
    wrapper.appendChild(box)
    post({ source: MARK_BRIDGE_SOURCE, type: 'marked-shape', slide: index + 1, shapeId: shape.id })
  }

  const onRelease = () => {
    if (active && options.format === 'docx') takeSelection()
  }

  const start = () => {
    if (active) return
    active = true
    root.classList.add(MARKING_CLASS)
    if (options.format === 'docx') {
      document.addEventListener('pointerup', onRelease)
      document.addEventListener('keyup', onRelease)
      takeSelection()
    } else {
      // Capture phase: the deck's own link handling never sees a marking click.
      root.addEventListener('click', onShapeClick, true)
    }
  }

  const stop = () => {
    active = false
    root.classList.remove(MARKING_CLASS)
    document.removeEventListener('pointerup', onRelease)
    document.removeEventListener('keyup', onRelease)
    root.removeEventListener('click', onShapeClick, true)
    clearBox()
  }

  const onMessage = (event: MessageEvent) => {
    if (event.source !== window.parent) return
    const message = parseParentMarkMessage(event.data)
    if (!message) return
    if (message.type === 'mark-start') start()
    else stop()
  }
  window.addEventListener('message', onMessage)

  return () => {
    stop()
    window.removeEventListener('message', onMessage)
  }
}
