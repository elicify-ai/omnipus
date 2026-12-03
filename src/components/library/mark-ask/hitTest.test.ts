// hitTest.test.ts — the PowerPoint click-to-shape rule (epic #2054,
// part-stage4.md M-3 / M-B2, test-plan row M-T04).
//
// Oracle: part-stage4.md M-3 fixes the hit rule: "the smallest shape whose
// rectangle contains the click point wins (overlap = most specific), no hit =
// no mark with a plain 'click a shape' hint"; M-B2: two overlapping shapes →
// the smaller (more specific) shape's id is the place. The id returned is the
// SAME id the agent's PowerPoint tool (python-pptx) sees, carried verbatim —
// never coerced, re-keyed or stringified (M-3).
//
// Deliberately untested (unspecified by the spec — see the lane C report):
// click exactly on a rectangle edge; two overlapping shapes of EQUAL area.
//
// Assumed module: ./hitTest.ts (RED — does not exist yet; assumption listed
// in the lane C report).

import { describe, it, expect } from 'vitest'
import { pickShapeAtPoint, type MarkAskShapeRect } from './hitTest'

function rect(id: number, x: number, y: number, w: number, h: number): MarkAskShapeRect {
  return { id, x, y, w, h }
}

describe('pickShapeAtPoint — M-3 hit rule: smallest containing shape wins', () => {
  it('M-B2: a click inside two overlapping shapes picks the smaller (more specific) shape', () => {
    const shapes = [rect(1, 0, 0, 100, 100), rect(2, 10, 10, 20, 20)]
    expect(pickShapeAtPoint(shapes, { x: 15, y: 15 })?.id).toBe(2)
  })

  it('the winner does not depend on the input order (invariant over the shape list)', () => {
    const reversed = [rect(2, 10, 10, 20, 20), rect(1, 0, 0, 100, 100)]
    expect(pickShapeAtPoint(reversed, { x: 15, y: 15 })?.id).toBe(2)
  })

  it('a click that only the larger shape contains picks the larger one (no shadowing by a non-containing shape)', () => {
    const shapes = [rect(1, 0, 0, 100, 100), rect(2, 10, 10, 20, 20)]
    expect(pickShapeAtPoint(shapes, { x: 80, y: 80 })?.id).toBe(1)
  })

  it('three-level nesting picks the innermost shape', () => {
    const shapes = [rect(1, 0, 0, 100, 100), rect(2, 10, 10, 80, 80), rect(3, 20, 20, 60, 60)]
    expect(pickShapeAtPoint(shapes, { x: 50, y: 50 })?.id).toBe(3)
  })

  it('a click on empty slide area produces no mark (null) — M-B2 "click on no shape produces no mark"', () => {
    expect(pickShapeAtPoint([rect(1, 0, 0, 10, 10)], { x: 50, y: 50 })).toBeNull()
  })

  it('a slide with no shapes produces no mark (null)', () => {
    expect(pickShapeAtPoint([], { x: 1, y: 1 })).toBeNull()
  })

  it('the shape id is carried verbatim — a non-numeric id is returned exactly, never coerced', () => {
    // M-3: the id is "the same shape id the agent's PowerPoint tool sees".
    const shapes: MarkAskShapeRect[] = [{ id: 'shape-12', x: 0, y: 0, w: 5, h: 5 }]
    expect(pickShapeAtPoint(shapes, { x: 2, y: 2 })?.id).toBe('shape-12')
  })
})
