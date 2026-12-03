// PowerPoint (.pptx) drawing inside the render host frame (#2054 stage 1,
// part P). The only file that imports @aiden0z/pptx-renderer, so the viewer
// can be swapped here.

import {
  PptxViewer,
  RECOMMENDED_ZIP_LIMITS,
  type PresentationData,
  type SlideNode,
  type ViewerOptions,
} from '@aiden0z/pptx-renderer'
import { NOT_SHOWN_IN_PREVIEW } from './protocol'
import { NOT_SHOWN_CLASS } from './docx'

/** Every renderer option the host passes, in one place (P-5). A test pins
 *  these three; changing one must fail it.
 *  - externalMedia 'block': the renderer's default is 'allow', which would
 *    fetch linked pictures and media named by the file.
 *  - zipLimits: bounds what a small file may expand to.
 *  - pdfjs false: no EMF-PDF fallback (it needs blob workers and PDF.js
 *    assets); such objects get the not-shown mark. */
export const PPTX_VIEWER_OPTIONS = {
  externalMedia: 'block',
  zipLimits: RECOMMENDED_ZIP_LIMITS,
  pdfjs: false,
} as const satisfies ViewerOptions

/** Fit to the frame's width, one scrollable list of slides, no zoom UI
 *  (P-11, ruling 7). Windowed mounting keeps big decks light. */
const LIST_OPTIONS = { windowed: true, batchSize: 8, initialSlides: 4 } as const

/** The texts the renderer itself writes into a box it could not fill. They are
 *  visible already; the host rewrites them to the one product wording. */
const RENDERER_PLACEHOLDER = /^(Image not found|Missing image reference|No image data|Render Error|Unsupported format: .*)$/
/** The renderer's own box for a whole slide that failed ("Slide 3: Render
 *  Error - <reason>"). */
const SLIDE_ERROR = /^Slide (\d+): Render Error/

function setMark(el: HTMLElement): void {
  el.classList.add(NOT_SHOWN_CLASS)
  el.textContent = NOT_SHOWN_IN_PREVIEW
}

interface Rect {
  x: number
  y: number
  w: number
  h: number
}

function pictureRects(nodes: readonly SlideNode[]): Rect[] {
  const rects: Rect[] = []
  for (const node of nodes) {
    if (node.nodeType === 'picture') {
      rects.push({ x: node.position.x, y: node.position.y, w: node.size.w, h: node.size.h })
    }
  }
  return rects
}

function px(value: string): number {
  return Number.parseFloat(value)
}

function sameRect(el: HTMLElement, r: Rect): boolean {
  const close = (a: number, b: number) => Math.abs(a - b) < 0.5
  return (
    close(px(el.style.left), r.x) &&
    close(px(el.style.top), r.y) &&
    close(px(el.style.width), r.w) &&
    close(px(el.style.height), r.h)
  )
}

/**
 * Marks what the renderer left undrawn on one rendered slide and returns how
 * many marks it placed. Two cases:
 * - a box the renderer already labelled (blocked linked picture, unsupported
 *   format, a node that failed): the label becomes the product wording;
 * - a picture that stayed empty because it holds only an EMF/WMF vector or an
 *   EMF-PDF preview (pdfjs is off): found by matching the slide's picture
 *   positions against empty boxes, and marked.
 */
export function markSlide(slideEl: HTMLElement, slide: { nodes: readonly SlideNode[] } | undefined): number {
  let count = markRendererPlaceholders(slideEl)
  if (!slide) return count
  const rects = pictureRects(slide.nodes)
  if (rects.length === 0) return count
  for (const el of Array.from(slideEl.querySelectorAll<HTMLElement>('div'))) {
    if (el.style.position !== 'absolute' || el.childNodes.length !== 0) continue
    if (el.style.backgroundImage) continue
    if (rects.some((r) => sameRect(el, r))) {
      const mark = document.createElement('div')
      setMark(mark)
      el.appendChild(mark)
      count += 1
    }
  }
  return count
}

/** Rewrites the renderer's own placeholder boxes under `root` to the product
 *  wording; returns how many it rewrote (already-marked boxes are skipped). */
export function markRendererPlaceholders(root: HTMLElement): number {
  let count = 0
  for (const el of Array.from(root.querySelectorAll<HTMLElement>('div'))) {
    if (el.classList.contains(NOT_SHOWN_CLASS) || el.childElementCount !== 0) continue
    const text = (el.textContent ?? '').trim()
    const slideError = SLIDE_ERROR.exec(text)
    if (slideError) {
      el.classList.add(NOT_SHOWN_CLASS)
      el.textContent = `Slide ${slideError[1]}: ${NOT_SHOWN_IN_PREVIEW.toLowerCase()}`
      count += 1
    } else if (RENDERER_PLACEHOLDER.test(text)) {
      setMark(el)
      count += 1
    }
  }
  return count
}

/** How long capture mode waits for every slide to mount before it fails. */
const MOUNT_ALL_TIMEOUT_MS = 60_000

/** Opens and draws the deck into `container`; resolves with the viewer and
 *  the number of marks placed so far. Throws when the file cannot be read.
 *
 *  Every mounted slide carries data-office-page (its 1-based number), which
 *  the document-picture capture reads (#2054 stage 2,
 *  pkg/tools/browser/office_render.go::readOfficeBoxes).
 *
 *  - Library mode (mountAll false): slides mount as the reader scrolls and
 *    are marked when they mount.
 *  - Capture mode (mountAll true): every slide is mounted, and this resolves
 *    only once all of them are, so the capture never counts a partial deck. */
export async function renderPptx(
  bytes: ArrayBuffer,
  container: HTMLElement,
  { mountAll = false }: { mountAll?: boolean } = {},
): Promise<{ viewer: PptxViewer; notShown: number }> {
  let notShown = 0
  const marked = new WeakSet<HTMLElement>()
  const count = (added: number) => {
    notShown += added
  }
  const afterPaint = (fn: () => void) => {
    // Async media (pictures decoded after first paint) settles on the next
    // frames; mark after them so an empty box is really empty.
    requestAnimationFrame(() => requestAnimationFrame(fn))
  }
  const viewer: PptxViewer = new PptxViewer(container, {
    ...PPTX_VIEWER_OPTIONS,
    fitMode: 'contain',
    scrollContainer: container,
    onSlideRendered: (index, element) => {
      element.dataset.officePage = String(index + 1)
      afterPaint(() => {
        if (marked.has(element)) return
        marked.add(element)
        count(markSlide(element, viewer.presentationData?.slides[index]))
      })
    },
    onSlideError: () => afterPaint(() => count(markRendererPlaceholders(container))),
  })
  try {
    await viewer.open(bytes, { renderMode: 'list', listOptions: mountAll ? { windowed: false } : LIST_OPTIONS })
  } catch (err) {
    viewer.destroy()
    throw err
  }
  const presentation: PresentationData | null = viewer.presentationData
  if (!presentation || presentation.slides.length === 0) {
    viewer.destroy()
    throw new Error('pptx: no slides')
  }
  if (mountAll) {
    try {
      await waitForMarkedSlides(container, presentation.slides.length)
    } catch (err) {
      viewer.destroy()
      throw err
    }
  }
  // The marks of the first slides are placed two frames after they mount;
  // wait the same two frames so the count reported includes them.
  await new Promise<void>((resolve) => afterPaint(resolve))
  return { viewer, notShown }
}

/** Resolves once `expected` distinct slides carry data-office-page; rejects
 *  after MOUNT_ALL_TIMEOUT_MS, so a deck that never finishes mounting fails
 *  instead of being captured short. */
function waitForMarkedSlides(container: HTMLElement, expected: number): Promise<void> {
  const counted = () => new Set(Array.from(container.querySelectorAll<HTMLElement>('[data-office-page]'), (el) => el.dataset.officePage)).size
  return new Promise((resolve, reject) => {
    const deadline = Date.now() + MOUNT_ALL_TIMEOUT_MS
    const check = () => {
      if (counted() >= expected) resolve()
      else if (Date.now() > deadline) reject(new Error(`pptx: ${counted()} of ${expected} slides mounted`))
      else requestAnimationFrame(check)
    }
    check()
  })
}
