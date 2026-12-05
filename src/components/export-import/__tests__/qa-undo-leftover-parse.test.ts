/**
 * qa-undo-leftover-parse.test.ts — independent test author (qa-lead), row U6.
 * NEW FILE. Unit test of the leftovers entry parser.
 *
 * Oracle (row U6, /workspace/logs/1094/fe1/undo-screen-state.md):
 * - CA ruling 78 Q-a (rulings file line 255): the entry is
 *   `unverified_addition:<ref>/<path>`, path room-relative with '/' (ruling
 *   74), never a host path; "the person must be able to find the file".
 * - CA ruling 80 Q-G2b (line 263): "a ref never contains '/', so the entry
 *   splits at the first '/' after the code prefix by the documented format".
 * - Contract 2d500c2fb, PackageImportUndoneDetails.yaml lines 37–41:
 *   `unverified_addition:<ref>/<path>` and `unverified_item:<ref>`.
 *
 * RED on 9a915d3e8: parseLeftover is a stub returning {code:'other', entry:''}
 * for every input (undoLeftovers.ts). Expected to fail today; turns green when
 * FE1 implements the documented split.
 */

import { describe, it, expect } from 'vitest'
import { parseLeftover } from '../undoLeftovers'

describe('U6: parseLeftover splits at the first "/" after the code prefix', () => {
  it('splits an unverified_addition entry into the ref and the room-relative path', () => {
    // CA ruling 78 Q-a: <path> is relative to the item's room, "/" separators.
    expect(parseLeftover('unverified_addition:agent:w1/notes/a.md')).toEqual({
      code: 'unverified_addition',
      ref: 'agent:w1',
      path: 'notes/a.md',
    })
  })

  it('keeps every later "/" in the path — only the first one after the prefix splits', () => {
    // CA ruling 80 Q-G2b: the ref is the part before the FIRST "/" after the
    // code prefix; deeper slashes belong to the path.
    expect(parseLeftover('unverified_addition:work_files:studio/docs/deep/readme.md')).toEqual({
      code: 'unverified_addition',
      ref: 'work_files:studio',
      path: 'docs/deep/readme.md',
    })
  })

  it('parses an unverified_item entry into a ref only', () => {
    // Contract PackageImportUndoneDetails.yaml line 37: unverified_item:<ref>.
    expect(parseLeftover('unverified_item:agent:w1')).toEqual({ code: 'unverified_item', ref: 'agent:w1' })
  })

  it('keeps ":" inside the ref — a ref never contains "/" but may contain colons', () => {
    // CA ruling 80 Q-G2b: refs look like "skill:notes" (PackageItemRow.ref).
    expect(parseLeftover('unverified_item:skill:notes')).toEqual({ code: 'unverified_item', ref: 'skill:notes' })
  })
})
