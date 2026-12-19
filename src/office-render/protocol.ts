// The message protocol between the SPA and the Office render host page
// (office-render.html, #2054 stage 1). Both ends are this SPA's own code; the
// messages never cross the gateway, so these are not wire types.
// not-wire-format
//
// The host page runs in the Library's sandboxed frame (sandbox="allow-scripts",
// opaque origin). The parent hands it the file bytes as a transferred
// ArrayBuffer; the host draws them and reports back. Everything that arrives
// from the frame is untrusted: the parent checks the sender window and the
// exact message shape before acting on it, and the frame's messages carry no
// file content back.

/** Path of the render host page, relative to the SPA base. It must stay in
 *  step with vite.config.ts's `office-render` input and with the gateway's
 *  host-page header exception. */
export const OFFICE_RENDER_HOST_FILE = 'office-render.html'

/** Marks every message of this protocol, in both directions. */
export const OFFICE_RENDER_SOURCE = 'omnipus-office-render'

export type OfficeRenderFormat = 'docx' | 'pptx' | 'xlsx'

/** The one message the parent sends: the file to draw. */
export interface OfficeRenderRequest {
  source: typeof OFFICE_RENDER_SOURCE
  type: 'render'
  format: OfficeRenderFormat
  bytes: ArrayBuffer
}

/** What the host page reports. `notShown` counts the objects the viewer could
 *  not draw; each of them carries a visible "not shown in preview" mark in
 *  the frame. `noCache` is true when the drawing shows values of this moment
 *  (an Excel workbook that calculated NOW, TODAY, RAND or RANDBETWEEN, or
 *  whose time budget stopped calculation or colouring early): the gateway
 *  then never keeps its page pictures for a later preview (#2054 AD-9). The
 *  Library frame ignores it. A failure carries no reason text on purpose: the parent shows
 *  its own fixed sentence, never text produced from the file. */
export type OfficeRenderHostMessage =
  | { source: typeof OFFICE_RENDER_SOURCE; type: 'ready' }
  | { source: typeof OFFICE_RENDER_SOURCE; type: 'rendered'; notShown: number; noCache?: boolean }
  | { source: typeof OFFICE_RENDER_SOURCE; type: 'failed' }

/** The visible mark on an object the viewer could not draw (ruling 8). */
export const NOT_SHOWN_IN_PREVIEW = 'Not shown in preview'

export function isOfficeRenderFormat(value: unknown): value is OfficeRenderFormat {
  return value === 'docx' || value === 'pptx' || value === 'xlsx'
}

/** Accepts exactly the three host messages and nothing else. */
export function parseHostMessage(data: unknown): OfficeRenderHostMessage | null {
  if (typeof data !== 'object' || data === null) return null
  const msg = data as Record<string, unknown>
  if (msg.source !== OFFICE_RENDER_SOURCE) return null
  switch (msg.type) {
    case 'ready':
      return { source: OFFICE_RENDER_SOURCE, type: 'ready' }
    case 'failed':
      return { source: OFFICE_RENDER_SOURCE, type: 'failed' }
    case 'rendered': {
      const n = msg.notShown
      if (typeof n !== 'number' || !Number.isInteger(n) || n < 0) return null
      return { source: OFFICE_RENDER_SOURCE, type: 'rendered', notShown: n }
    }
    default:
      return null
  }
}

/** Accepts exactly a render request with real bytes. */
export function parseRenderRequest(data: unknown): OfficeRenderRequest | null {
  if (typeof data !== 'object' || data === null) return null
  const msg = data as Record<string, unknown>
  if (msg.source !== OFFICE_RENDER_SOURCE || msg.type !== 'render') return null
  if (!isOfficeRenderFormat(msg.format) || !(msg.bytes instanceof ArrayBuffer)) return null
  return { source: OFFICE_RENDER_SOURCE, type: 'render', format: msg.format, bytes: msg.bytes }
}
