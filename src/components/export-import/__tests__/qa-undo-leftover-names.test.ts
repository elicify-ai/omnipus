/**
 * qa-undo-leftover-names.test.ts — independent test author (qa-lead), rows U7 and U8.
 * NEW FILE. Unit test of the kept-leftover sentences.
 *
 * Oracles (rows U7, U8, /workspace/logs/1094/fe1/undo-screen-state.md):
 * - CA ruling 80 Q-G2b (rulings file line 263): "the person sees the file path
 *   and the item's name, never the raw ref"; "The screen looks the name up by
 *   ref in the same answer's item rows and falls back to the ref only if
 *   absent." (also ruling 78 Q-a; CA 15 L-O: shown by name, B8R-12 line 235.)
 * - CA ruling 80 Q-G2a (line 263): "cap 50, plus leftover_count (full number),
 *   the same pattern as overwrites/overwrite_count". Contract 2d500c2fb
 *   PackageImportUndoResult.yaml lines 66–75: at most 50 entries;
 *   leftover_count gives the full number; the screen shows "and N more".
 *
 * Wording: the sentence texts are FE1 DRAFT awaiting the voice check (ruling
 * 82 W2–W4). These assertions bind MEANING: the path and the name appear, the
 * raw ref does not; the "more" line carries the difference. Exact DRAFT words
 * are never asserted.
 *
 * RED on 9a915d3e8: leftoverSentences is a stub returning [] for every input
 * (undoLeftovers.ts). Expected to fail today; turns green when FE1 implements
 * the name lookup, the ref fallback and the count difference.
 */

import { describe, it, expect } from 'vitest'
import { leftoverSentences, type NamedRow } from '../undoLeftovers'

const rows: NamedRow[] = [
  { ref: 'agent:w1', name: 'Writer' },
  { ref: 'skill:notes', name: 'Notes' },
]

describe('U7: the person sees the path and the item name, never the raw ref', () => {
  it('names the file by its path and the item by its looked-up name', () => {
    const sentences = leftoverSentences(
      ['unverified_addition:agent:w1/notes/a.md', 'unverified_item:skill:notes'],
      2,
      rows,
    )
    const joined = sentences.join(' ')
    // The path (ruling 78 Q-a) and the names (ruling 80 Q-G2b) appear.
    expect(joined).toContain('notes/a.md')
    expect(joined).toContain('Writer')
    expect(joined).toContain('Notes')
    // Never the raw ref (ruling 80 Q-G2b: "never the raw ref").
    expect(joined).not.toContain('agent:w1')
    expect(joined).not.toContain('skill:notes')
    // Never the raw entry with its code prefix.
    expect(joined).not.toContain('unverified_')
  })

  it('falls back to the ref only when no row names it', () => {
    // CA ruling 80 Q-G2b: "falls back to the ref only if absent".
    const sentences = leftoverSentences(['unverified_addition:agent:ghost/tmp/x.md'], 1, [])
    const joined = sentences.join(' ')
    expect(joined).toContain('tmp/x.md')
    expect(joined).toContain('agent:ghost')
  })
})

describe('U8: cap 50 plus leftover_count — the difference is shown as an N-more line', () => {
  const fifty = Array.from({ length: 50 }, (_, i) => `unverified_item:agent:a${i}`)

  it('shows a more-line with the difference when leftover_count exceeds the list', () => {
    // CA ruling 80 Q-G2a: leftover_count is the full number; 50 listed of 53.
    const sentences = leftoverSentences(fifty, 53, [])
    const more = sentences.filter((s) => /3\s*more/.test(s))
    expect(more).toHaveLength(1)
  })

  it('shows no more-line when the list already holds every leftover', () => {
    const sentences = leftoverSentences(fifty, 50, [])
    expect(sentences.some((s) => /more/.test(s))).toBe(false)
  })

  it('shows no more-line when leftover_count is absent', () => {
    // Contract: leftover_count is optional in the wire shape.
    const sentences = leftoverSentences(fifty, undefined, [])
    expect(sentences.some((s) => /more/.test(s))).toBe(false)
  })
})
