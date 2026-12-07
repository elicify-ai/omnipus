// markBridge — the mark-and-ask messages between the Library pane and the
// Office render host page (#2054 stage 4, part-stage4.md M-3 / M-B3).
// not-wire-format: both ends are this SPA's own code in the same browser; the
// messages never cross the gateway.
//
// It rides the stage-1 render host (src/office-render/, static page in the
// sandboxed frame, postMessage) and uses its own `source` tag, so the
// stage-1 render protocol (src/office-render/protocol.ts) and this one never
// read each other's messages.
//
// Parent -> host: start marking, stop marking (clears the box).
// Host -> parent: one mark (Word: the selected text and a little text on
// each side of it; PowerPoint: the slide, the shape id, the shape's name and
// its text),
// or a "no shape here" hint. No picture (founder, Q136): only this text
// crosses.
//
// Everything from the frame is untrusted: the parent checks the sender window
// and parses with parseHostMarkMessage, which accepts the exact shapes below
// and nothing else.

import { WORD_SELECTION_CHAR_LIMIT } from './limits'
import { MARK_CONTENT_MAX } from './place'

export const MARK_BRIDGE_SOURCE = 'omnipus-office-mark'

export type ParentMarkMessage =
  | { source: typeof MARK_BRIDGE_SOURCE; type: 'mark-start' }
  | { source: typeof MARK_BRIDGE_SOURCE; type: 'mark-stop' }

export type HostMarkMessage =
  /** Word: `text` is the selection cut to the limit + 1 characters; `length`
   *  is the full selection length, so the parent can refuse an over-long one.
   *  `before` / `after`: the text just around it, at most MARK_CONTEXT_MAX
   *  characters each. */
  | { source: typeof MARK_BRIDGE_SOURCE; type: 'marked-text'; text: string; length: number; before: string; after: string }
  /** PowerPoint: 1-based slide number, the shape id the file carries, the
   *  shape's name and its text (both may be empty; text at most
   *  MARK_CONTENT_MAX + 1 characters, the parent marks a cut). */
  | { source: typeof MARK_BRIDGE_SOURCE; type: 'marked-shape'; slide: number; shapeId: string; name: string; text: string }
  /** PowerPoint: a click that hit no shape. */
  | { source: typeof MARK_BRIDGE_SOURCE; type: 'no-shape' }

/** The longest text a host message may carry. */
export const MARK_TEXT_MAX = WORD_SELECTION_CHAR_LIMIT + 1
/** The most surrounding text the host sends on each side of a selection. */
export const MARK_CONTEXT_MAX = 400
/** Shape ids are the file's own small integers; anything longer is refused. */
const SHAPE_ID_MAX = 32
/** Shape names ("Title 1", "Rectangle 4"); longer ones are refused. */
export const SHAPE_NAME_MAX = 256

function isShortString(value: unknown, max: number): value is string {
  return typeof value === 'string' && value.length <= max
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}

function isCount(value: unknown): value is number {
  return typeof value === 'number' && Number.isInteger(value) && value >= 0
}

export function parseHostMarkMessage(data: unknown): HostMarkMessage | null {
  if (!isRecord(data) || data.source !== MARK_BRIDGE_SOURCE) return null
  switch (data.type) {
    case 'marked-text': {
      const { text, length, before, after } = data
      if (typeof text !== 'string' || text.length === 0 || text.length > MARK_TEXT_MAX) return null
      if (!isCount(length) || length < text.length) return null
      if (!isShortString(before, MARK_CONTEXT_MAX) || !isShortString(after, MARK_CONTEXT_MAX)) return null
      return { source: MARK_BRIDGE_SOURCE, type: 'marked-text', text, length, before, after }
    }
    case 'marked-shape': {
      const { slide, shapeId, name, text } = data
      if (!isCount(slide) || slide < 1) return null
      if (typeof shapeId !== 'string' || shapeId.length === 0 || shapeId.length > SHAPE_ID_MAX) return null
      if (!isShortString(name, SHAPE_NAME_MAX)) return null
      if (!isShortString(text, MARK_CONTENT_MAX + 1)) return null
      return { source: MARK_BRIDGE_SOURCE, type: 'marked-shape', slide, shapeId, name, text }
    }
    case 'no-shape':
      return { source: MARK_BRIDGE_SOURCE, type: 'no-shape' }
    default:
      return null
  }
}

export function parseParentMarkMessage(data: unknown): ParentMarkMessage | null {
  if (!isRecord(data) || data.source !== MARK_BRIDGE_SOURCE) return null
  if (data.type === 'mark-start' || data.type === 'mark-stop') return { source: MARK_BRIDGE_SOURCE, type: data.type }
  return null
}
