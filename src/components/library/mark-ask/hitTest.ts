// hitTest — the PowerPoint click-to-shape rule of mark-and-ask (#2054
// stage 4, part-stage4.md M-3 / M-B2): the smallest shape whose rectangle
// contains the click point wins (overlap = most specific); no hit = no mark.
// The id is carried verbatim — it is the shape id the agent's PowerPoint tool
// sees, so it is never coerced or re-keyed.

/** A shape's rectangle in slide coordinates. not-wire-format: in-browser only. */
export interface MarkAskShapeRect {
  id: number | string
  x: number
  y: number
  w: number
  h: number
}

function contains(shape: MarkAskShapeRect, point: { x: number; y: number }): boolean {
  return point.x >= shape.x && point.x <= shape.x + shape.w && point.y >= shape.y && point.y <= shape.y + shape.h
}

/** The smallest containing shape, or null when the point hits no shape.
 *  Independent of the order of `shapes`, except that on equal areas the
 *  first one listed wins (the spec leaves equal areas open). */
export function pickShapeAtPoint<T extends MarkAskShapeRect>(
  shapes: readonly T[],
  point: { x: number; y: number },
): T | null {
  let best: T | null = null
  let bestArea = Number.POSITIVE_INFINITY
  for (const shape of shapes) {
    if (!contains(shape, point)) continue
    const area = shape.w * shape.h
    if (area < bestArea) {
      best = shape
      bestArea = area
    }
  }
  return best
}
