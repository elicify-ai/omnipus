// markedContent.test.ts — the marked content's text join (epic #2054, stage 4,
// second pass). NEW: the behaviour itself is new — founder Q136 (3 Dec
// 10:54Z) removed the picture, and the Chief Architect's ruling (3 Dec
// 10:59Z, relayed in office-spec/dev/tc-logs/msg-content.txt) put the marked
// content itself into the ask message as text.
//
// Oracle (the ruling relay, verbatim numbers — no implementation exists):
//   "composeAskMessage gains a Content block … Excel: the marked cells'
//    displayed values, one line per row, cells separated by ' | '; they come
//    from the Excel wrapper with the selection (excelSelection.values).
//    PowerPoint: the shape's own text from the parsed deck (a table gives one
//    line per row)."
// So ONE join turns a grid of displayed values (string[][]) into the Content
// block's lines: one line per row, cells separated by " | ". The same join
// serves the PowerPoint table case (the ruling gives it the same line-per-row
// shape). Word needs no join (its place line already quotes the selection).
//
// Deliberately unpinned (unspecified by the ruling — see the report): a row
// of empty strings; cells containing newlines; the value→string coercion of
// non-string cell values (the wrapper delivers displayed values, i.e. strings).
//
// Assumed module: ./markedContent.ts (RED — does not exist yet; second-pass
// assumption, listed in the lane C report):
//   contentLinesFromCells(cells: string[][]) → string[]

import { describe, it, expect } from 'vitest'
import { contentLinesFromCells } from './markedContent'

describe('contentLinesFromCells — the ruling\'s grid→lines join', () => {
  it('one line per row, cells separated by " | " (the ruling\'s exact separator)', () => {
    expect(contentLinesFromCells([['Q1', 'Q2', 'Q3'], ['12', '47', '83']])).toEqual(['Q1 | Q2 | Q3', '12 | 47 | 83'])
  })

  it('a single-cell row is a bare line — no dangling separator', () => {
    expect(contentLinesFromCells([['North']])).toEqual(['North'])
  })

  it('PowerPoint: a table gives one line per row — the same join (the ruling\'s shape for shape text)', () => {
    expect(contentLinesFromCells([['Name', 'Score'], ['Ada', '10']])).toEqual(['Name | Score', 'Ada | 10'])
  })

  it('the row count is preserved — one output line per input row (invariant)', () => {
    const grid = Array.from({ length: 7 }, (_, r) => [`r${r}c1`, `r${r}c2`])
    expect(contentLinesFromCells(grid)).toHaveLength(7)
  })
})
