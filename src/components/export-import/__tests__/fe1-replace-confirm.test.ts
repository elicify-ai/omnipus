// The Replace confirmation sentence and button (FE1, epic #1094 landing 1).
//
// Oracles (expected values come from these, never from the code):
// - Wireframe v2.6 "Confirmation", approved by the founder 4 Dec 09:49Z: "one sentence
//   and one button that name the mode and the items together: 'Replace changes 3 items
//   you have to match the file, adds 1, and overwrites 14 work files.' Button: 'Replace 3,
//   add 1 and overwrite 14 files'. No password."
// - Security review condition 3 (lead, 4 Dec): the confirmation names mode, items and
//   overwrites.
// - CA ruling 66: overwrite_count is the full number per row (overwrites lists at most 50).
// The shorter forms (no adds, no overwrites, one item, one file) and "Import" when
// nothing is replaced are FE1's reading of the same sentence for those counts; they are
// pinned so a change is a visible decision.
import { describe, expect, it } from 'vitest'
import type { components } from '@/lib/api/generated/openapi-types'
import { replaceButtonLabel, replaceConfirmSentence, replaceTotals } from '../replaceConfirmText'

type PackageItemRow = components['schemas']['PackageItemRow']

function row(ref: string, action: PackageItemRow['action'], extra: Partial<PackageItemRow> = {}): PackageItemRow {
  const [kind, id] = ref.split(':')
  return { ref, kind: kind as string, kind_label: 'Items', source_id: id as string, name: id as string, action, ...extra }
}

describe('replaceTotals: what the Replace plan does', () => {
  it('counts replaced and added rows and adds up every replaced row\'s full overwrite number', () => {
    const rows = [
      row('workspace:research', 'replace', { overwrites: ['a.md'], overwrite_count: 12 }),
      row('agent:w', 'replace'),
      row('skill:pdf', 'replace', { overwrites: ['x', 'y'], overwrite_count: 2 }),
      row('skill:new', 'add'),
    ]
    expect(replaceTotals(rows)).toEqual({ replaced: 3, added: 1, overwritten: 14 })
  })

  it('a missing overwrite_count counts the names listed; merge and add rows never count as overwrites', () => {
    const rows = [
      row('workspace:r', 'replace', { overwrites: ['a', 'b', 'c'] }),
      row('workspace:m', 'merge', { overwrites: ['a'], overwrite_count: 5 }),
      row('skill:n', 'add', { overwrites: ['a'], overwrite_count: 5 }),
    ]
    expect(replaceTotals(rows)).toEqual({ replaced: 1, added: 1, overwritten: 3 })
  })

  it('no rows: all zero', () => {
    expect(replaceTotals([])).toEqual({ replaced: 0, added: 0, overwritten: 0 })
  })
})

describe('the sentence and the button (wireframe v2.6)', () => {
  it.each([
    [
      { replaced: 3, added: 1, overwritten: 14 },
      'Replace changes 3 items you have to match the file, adds 1, and overwrites 14 work files.',
      'Replace 3, add 1 and overwrite 14 files',
    ],
    [
      { replaced: 3, added: 0, overwritten: 14 },
      'Replace changes 3 items you have to match the file and overwrites 14 work files.',
      'Replace 3 and overwrite 14 files',
    ],
    [
      { replaced: 3, added: 1, overwritten: 0 },
      'Replace changes 3 items you have to match the file and adds 1.',
      'Replace 3 and add 1',
    ],
    [{ replaced: 2, added: 0, overwritten: 0 }, 'Replace changes 2 items you have to match the file.', 'Replace 2'],
    [
      { replaced: 1, added: 2, overwritten: 1 },
      'Replace changes 1 item you have to match the file, adds 2, and overwrites 1 work file.',
      'Replace 1, add 2 and overwrite 1 file',
    ],
  ])('%j', (totals, sentence, button) => {
    expect(replaceConfirmSentence(totals)).toBe(sentence)
    expect(replaceButtonLabel(totals)).toBe(button)
  })

  it('nothing replaced: no sentence, and the button stays "Import"', () => {
    expect(replaceConfirmSentence({ replaced: 0, added: 2, overwritten: 0 })).toBe('')
    expect(replaceButtonLabel({ replaced: 0, added: 2, overwritten: 0 })).toBe('Import')
  })
})
