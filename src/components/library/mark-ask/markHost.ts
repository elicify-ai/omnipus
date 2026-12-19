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
//   The text just around it travels too, so the agent finds the right place
//   without a picture (founder, Q136).
// - PowerPoint: a click is hit-tested against the slide's shapes; the
//   smallest shape containing the point wins (hitTest.ts). The click does not
//   reach the deck (no link is followed while marking).
// One mark at a time: a new mark replaces the box. mark-stop removes it.
//
// View-only: nothing here changes the document.

import './markHost.css'
import { pickShapeAtPoint, type MarkAskShapeRect } from './hitTest'
import { MARK_BRIDGE_SOURCE, MARK_CONTEXT_MAX, MARK_TEXT_MAX, SHAPE_NAME_MAX, parseParentMarkMessage, type HostMarkMessage } from './markBridge'
import { MARK_CONTENT_MAX, formatPptxPlace, formatWordPlace } from './place'

/** The parts of the PowerPoint renderer's parsed deck this module reads
 *  (structurally the renderer's PresentationData). */
export interface MarkHostPresentation {
  width: number
  height: number
  slides: ReadonlyArray<{ nodes: ReadonlyArray<MarkHostNode> }>
}

interface MarkHostTextBody {
  paragraphs: ReadonlyArray<{ runs: ReadonlyArray<{ text: string }> }>
}

/** A slide node as the renderer parses it: a shape carries `textBody`, a
 *  table carries `rows` of cells with their own `textBody`. */
export interface MarkHostNode {
  id: string
  name?: string
  hidden?: boolean
  position: { x: number; y: number }
  size: { w: number; h: number }
  textBody?: MarkHostTextBody
  rows?: ReadonlyArray<{ cells: ReadonlyArray<{ textBody?: MarkHostTextBody }> }>
}

function bodyText(body: MarkHostTextBody | undefined): string {
  if (!body) return ''
  return body.paragraphs.map((paragraph) => paragraph.runs.map((run) => run.text).join('')).join('\n')
}

/** The shape's own text as the file holds it (Chief Architect, Q136: the
 *  marked content travels as text). A table gives one line per row, cells
 *  separated by " | ". Cut to MARK_CONTENT_MAX + 1 so the parent can mark
 *  the cut. Empty for a picture, chart or group. */
export function shapeText(node: MarkHostNode): string {
  const text = node.rows
    ? node.rows.map((row) => row.cells.map((cell) => bodyText(cell.textBody).replace(/\n/g, ' ')).join(' | ')).join('\n')
    : bodyText(node.textBody)
  return text.slice(0, MARK_CONTENT_MAX + 1)
}

export type MarkHostOptions =
  | { format: 'docx'; root: HTMLElement }
  | { format: 'pptx'; root: HTMLElement; presentation: () => MarkHostPresentation | null }

const BOX_CLASS = 'omnipus-mark-box'
const MARKING_CLASS = 'omnipus-marking'

function post(message: HostMarkMessage): void {
  // The parent's origin cannot be named from an opaque-origin frame; '*' is
  // the stage-1 host's posture. Only the marked text, the text around it, or
  // the shape's id, name and text cross.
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
export function slideShapes(presentation: MarkHostPresentation, index: number): Array<MarkAskShapeRect & { id: string; node: MarkHostNode }> {
  const slide = presentation.slides[index]
  if (!slide) return []
  return slide.nodes
    .filter((node) => !node.hidden)
    .map((node) => ({ id: node.id, node, x: node.position.x, y: node.position.y, w: node.size.w, h: node.size.h }))
}

const BLOCK = 'p, li, td, th, h1, h2, h3, h4, h5, h6'

/** The text just before and after a Word selection, within the paragraph
 *  (or table cell, list item, heading) that holds each end, so the agent can
 *  find a phrase that occurs more than once (no picture, founder Q136). */
export function selectionContext(range: Range, root: HTMLElement): { before: string; after: string } {
  const blockOf = (node: Node): Node => {
    const el = node instanceof Element ? node : node.parentElement
    const block = el?.closest(BLOCK)
    return block && root.contains(block) ? block : root
  }
  const beforeRange = document.createRange()
  beforeRange.selectNodeContents(blockOf(range.startContainer))
  beforeRange.setEnd(range.startContainer, range.startOffset)
  const afterRange = document.createRange()
  afterRange.selectNodeContents(blockOf(range.endContainer))
  afterRange.setStart(range.endContainer, range.endOffset)
  const before = beforeRange.toString()
  const after = afterRange.toString()
  return { before: before.slice(Math.max(0, before.length - MARK_CONTEXT_MAX)), after: after.slice(0, MARK_CONTEXT_MAX) }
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
    const { before, after } = selectionContext(range, root)
    const rect = range.getBoundingClientRect()
    clearBox()
    box = makeBox(formatWordPlace(text.length < full.length ? `${text}…` : text))
    placeBox(box, rect.left + window.scrollX, rect.top + window.scrollY, rect.width, rect.height)
    document.body.appendChild(box)
    post({ source: MARK_BRIDGE_SOURCE, type: 'marked-text', text, length: full.length, before, after })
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
    post({ source: MARK_BRIDGE_SOURCE, type: 'marked-shape', slide: index + 1, shapeId: shape.id, name: (shape.node.name ?? '').slice(0, SHAPE_NAME_MAX), text: shapeText(shape.node) })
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
