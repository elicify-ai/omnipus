// Word (.docx) drawing inside the render host frame (#2054 stage 1, part W).
// The only file that imports docx-preview, so the viewer can be swapped here.

import { parseAsync, renderDocument, type Options } from 'docx-preview'
import { NOT_SHOWN_IN_PREVIEW } from './protocol'

/** Every option the host passes, in one place.
 *
 *  - renderAltChunks: false. An "alt chunk" is HTML stored inside the file;
 *    docx-preview would put it into a nested srcdoc frame. It is never drawn,
 *    and gets the not-shown mark instead (markUndrawnObjects).
 *  - renderComments / renderChanges stay off (docx-preview defaults): the
 *    preview shows the document as it reads, view-only.
 *  - breakPages: page sheets only where the file stores a break; no page
 *    count, continuous scroll (ruling 7). */
export const DOCX_PREVIEW_OPTIONS: Partial<Options> = {
  renderAltChunks: false,
  renderComments: false,
  renderChanges: false,
  breakPages: true,
  ignoreLastRenderedPageBreak: true,
  useBase64URL: false,
  experimental: false,
}

/** The class the host stylesheet draws as the not-shown mark. */
export const NOT_SHOWN_CLASS = 'omnipus-not-shown'

/** One node of docx-preview's parsed document tree. Only the fields this
 *  module reads; the tree is docx-preview's own plain-object model. */
interface DocxNode {
  type?: string
  className?: string
  cssStyle?: Record<string, string>
  children?: DocxNode[]
  text?: string
}

function markNode(node: DocxNode): void {
  node.type = 'drawing'
  node.className = NOT_SHOWN_CLASS
  node.children = [{ type: 'text', text: NOT_SHOWN_IN_PREVIEW }]
}

/**
 * Turns every object docx-preview would leave out into a visible mark
 * (ruling 8: never a silent gap) and returns how many there are.
 *
 * - A drawing whose graphic is not a picture (a chart, SmartArt, a shape
 *   group) parses to a `drawing` with no children: docx-preview keeps its
 *   size and draws an empty box. The mark goes into that box.
 * - An alt chunk is replaced by the mark (renderAltChunks is off).
 */
export function markUndrawnObjects(root: DocxNode | undefined): number {
  if (!root?.children) return 0
  let count = 0
  const walk = (nodes: DocxNode[]) => {
    for (const node of nodes) {
      if (node.type === 'altChunk') {
        node.cssStyle = {}
        markNode(node)
        count += 1
        continue
      }
      if (node.type === 'drawing' && (node.children?.length ?? 0) === 0) {
        markNode(node)
        count += 1
        continue
      }
      if (node.children) walk(node.children)
    }
  }
  walk(root.children)
  return count
}

interface ParsedWordDocument {
  documentPart?: { body?: DocxNode }
}

/** Parses and draws the document into `container`; returns the number of
 *  objects shown as not drawn. Throws when the file cannot be read (empty,
 *  not a zip, encrypted, damaged). */
export async function renderDocx(bytes: ArrayBuffer, container: HTMLElement): Promise<number> {
  const doc = (await parseAsync(bytes, DOCX_PREVIEW_OPTIONS)) as ParsedWordDocument
  const body = doc.documentPart?.body
  if (!body) throw new Error('docx: no document body')
  const notShown = markUndrawnObjects(body)
  const nodes = await renderDocument(doc, DOCX_PREVIEW_OPTIONS)
  container.replaceChildren(...nodes)
  markPages(container)
  return notShown
}

/**
 * Marks each drawn page for the document-picture capture (#2054 stage 2,
 * pkg/tools/browser/office_render.go::readOfficeBoxes): data-office-page is
 * the 1-based page number, data-page-aspect the page's height divided by its
 * width, from the page size docx-preview writes (width and min-height in one
 * unit). A page without a usable size gets no aspect.
 */
export function markPages(container: HTMLElement): number {
  const pages = Array.from(container.querySelectorAll<HTMLElement>('section.docx'))
  pages.forEach((page, i) => {
    page.dataset.officePage = String(i + 1)
    const aspect = pageAspect(page.style.width, page.style.minHeight)
    if (aspect !== null) page.dataset.pageAspect = String(aspect)
  })
  return pages.length
}

function pageAspect(width: string, height: string): number | null {
  const unit = (v: string) => v.replace(/[0-9.]/g, '')
  const w = Number.parseFloat(width)
  const h = Number.parseFloat(height)
  if (!(w > 0) || !(h > 0) || unit(width) !== unit(height)) return null
  return h / w
}
