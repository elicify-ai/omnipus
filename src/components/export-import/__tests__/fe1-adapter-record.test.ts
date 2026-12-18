// The adapter from the generated wire rows to ItemRows' view data, and the
// per-tab import record's stored places (FE1, epic #1094 landing 1).
//
// Oracles (final snapshots r-fix5):
// - base 2.2 PackageItemRow fields (ref, kind_label, action, owner,
//   agent_kind, proposed_name / final_name with renamed, target_name, bytes,
//   details, secret_names, required_by, requires, open_target).
// - base Part 3 message placement (GB-12): a warning with a ref goes under
//   its row, one without a ref is bundle-wide; skipped_elements are Skipped.
// - base Part 3 lines 715–717, GBR2-08, BASE-S-33: when Import is pressed the
//   apply_sent record stores a short list of places (no item names, ids or
//   secrets); a record without places, or with unreadable places, gives the
//   generic text.
// Fixtures parse against the real generated schemas.
import { afterEach, describe, expect, it } from 'vitest'
import * as Schemas from '@/lib/api/generated/schemas'
import type { components } from '@/lib/api/generated/openapi-types'
import {
  toItemMessages,
  toItemRowData,
  toItemRows,
  toPlaceRows,
  toSkippedData,
} from '../itemRowsAdapter'
import { IMPORT_RECORD_KEY, readImportRecord, updateImportRecord, writeImportRecord } from '../importRecord'
import { outcomeUnknownPlaces, outcomeUnknownText } from '../itemRowsText'

type PackageItemRow = components['schemas']['PackageItemRow']

function row(over: Partial<PackageItemRow> & Pick<PackageItemRow, 'ref' | 'action'>): PackageItemRow {
  const r: PackageItemRow = {
    kind: over.ref.slice(0, over.ref.indexOf(':')),
    kind_label: 'Agents',
    source_id: over.ref.slice(over.ref.indexOf(':') + 1),
    name: 'Writer',
    ...over,
  }
  Schemas.PackageItemRow.parse(r)
  return r
}

afterEach(() => {
  window.sessionStorage.clear()
})

describe('toItemRowData — one generated row to the view row', () => {
  it('maps every shown field', () => {
    const r = row({
      ref: 'agent:a1',
      action: 'replace',
      kind_label: 'Agents',
      name: 'Writer',
      owner: 'workspace:w1',
      agent_kind: 'worker',
      target_name: 'Writer (old)',
      bytes: 2048,
      details: ['Instructions are replaced.'],
      secret_names: ['OPENAI_API_KEY'],
      required_by: ['agent:a2'],
    })
    expect(toItemRowData(r, 'planned')).toEqual({
      ref: 'agent:a1',
      kindLabel: 'Agents',
      name: 'Writer',
      action: 'replace',
      owner: 'workspace:w1',
      agentKind: 'worker',
      targetName: 'Writer (old)',
      bytes: 2048,
      details: ['Instructions are replaced.'],
      secretNames: ['OPENAI_API_KEY'],
      requiredBy: ['agent:a2'],
    })
  })

  it('leaves absent fields absent (no empty strings or empty lists invented)', () => {
    const out = toItemRowData(row({ ref: 'skill:pdf', action: 'add', kind_label: 'Skills', name: 'pdf' }), 'planned')
    expect(out).toEqual({ ref: 'skill:pdf', kindLabel: 'Skills', name: 'pdf', action: 'add' })
  })

  it.each([
    // [renamed, proposed_name, final_name, tense, expected renamedTo]
    [true, 'Writer (imported)', undefined, 'planned', 'Writer (imported)'],
    [true, 'Writer (imported)', 'Writer (imported 2)', 'done', 'Writer (imported 2)'],
    [true, 'Writer (imported)', undefined, 'done', 'Writer (imported)'],
    [true, undefined, 'Writer (imported 2)', 'planned', undefined],
    [false, 'Writer', 'Writer', 'done', undefined],
    [undefined, 'Writer (imported)', undefined, 'planned', undefined],
  ] as const)('renamed=%s proposed=%s final=%s %s → renamedTo %s', (renamed, proposed, final, tense, expected) => {
    const r = row({
      ref: 'agent:a1',
      action: 'add',
      ...(renamed !== undefined ? { renamed } : {}),
      ...(proposed !== undefined ? { proposed_name: proposed } : {}),
      ...(final !== undefined ? { final_name: final } : {}),
    })
    expect(toItemRowData(r, tense).renamedTo).toBe(expected)
  })

  it('keeps the undo actions removed and restore', () => {
    expect(toItemRowData(row({ ref: 'agent:a1', action: 'removed' }), 'done').action).toBe('removed')
    expect(toItemRowData(row({ ref: 'agent:a1', action: 'restore' }), 'done').action).toBe('restore')
  })
})

describe('toItemRows — a list, in arrival order; absent list is empty', () => {
  it('keeps the order and maps each row', () => {
    const rows = [row({ ref: 'agent:b', action: 'add', name: 'B' }), row({ ref: 'agent:a', action: 'add', name: 'A' })]
    expect(toItemRows(rows, 'planned').map((r) => r.ref)).toEqual(['agent:b', 'agent:a'])
  })
  it('undefined gives []', () => {
    expect(toItemRows(undefined, 'done')).toEqual([])
  })
})

describe('toItemMessages — warnings to messages (GB-12)', () => {
  it('a warning with a ref keeps it; one without a ref is bundle-wide', () => {
    expect(
      toItemMessages([
        { code: 'skill_renamed', ref: 'skill:pdf', message: 'pdf is renamed.' },
        { code: 'x', message: 'Bundle note.' },
        { code: 'y', ref: '', message: 'Empty ref is bundle-wide.' },
      ]),
    ).toEqual([
      { ref: 'skill:pdf', text: 'pdf is renamed.' },
      { text: 'Bundle note.' },
      { text: 'Empty ref is bundle-wide.' },
    ])
  })
  it('undefined gives []', () => {
    expect(toItemMessages(undefined)).toEqual([])
  })
  it('a warning with its own items names every one of them in its one line (lead, 3 Dec)', () => {
    expect(
      toItemMessages([
        { code: 'skill_dropped', ref: 'agent:w', message: 'Some skills are left out.', items: ['pdf', 'web-search'] },
        { code: 'field_not_carried', message: 'These settings do not travel', items: ['model'] },
        { code: 'z', message: 'No items here.', items: [] },
      ]),
    ).toEqual([
      { ref: 'agent:w', text: 'Some skills are left out: pdf, web-search.' },
      { text: 'These settings do not travel: model.' },
      { text: 'No items here.' },
    ])
  })
})

describe('toSkippedData — skipped_elements to Skipped rows', () => {
  it('uses the ref (else type:source_id) as key and the name (else the source id)', () => {
    expect(
      toSkippedData([
        { type: 'skill', source_id: 'pdf', name: 'PDF tools', ref: 'skill:pdf', reason: 'built_in' },
        { type: 'connector', source_id: 'gh' },
      ]),
    ).toEqual([
      { key: 'skill:pdf', name: 'PDF tools' },
      { key: 'connector:gh', name: 'gh' },
    ])
  })
})

describe('toPlaceRows — the rows the outcome places are built from (Part 3 line 715)', () => {
  it('keeps ref, open_target and requires only', () => {
    const rows = [
      row({ ref: 'workspace:w1', action: 'add', open_target: 'workspace', requires: ['agent:a1'] }),
      row({ ref: 'agent:a1', action: 'add', open_target: 'agent' }),
      row({ ref: 'skill:pdf', action: 'add' }),
    ]
    expect(toPlaceRows(rows)).toEqual([
      { ref: 'workspace:w1', openTarget: 'workspace', requires: ['agent:a1'] },
      { ref: 'agent:a1', openTarget: 'agent' },
      { ref: 'skill:pdf' },
    ])
    // End to end with the text builder: B6 RQ5, the agent required by the
    // workspace row is named under Workspaces.
    expect(outcomeUnknownPlaces(toPlaceRows(rows))).toEqual([{ place: 'workspaces' }])
  })
})

describe('importRecord — stored places (GBR2-08, BASE-S-33)', () => {
  it('writes and reads back the places with the record', () => {
    writeImportRecord({
      staging_id: 'S1',
      phase: 'apply_sent',
      places: [{ place: 'team', workspace: 'Studio' }, { place: 'skills' }],
    })
    expect(readImportRecord()?.places).toEqual([{ place: 'team', workspace: 'Studio' }, { place: 'skills' }])
  })

  it('updateImportRecord can add places to the current record', () => {
    writeImportRecord({ staging_id: 'S1', phase: 'previewed' })
    updateImportRecord('S1', { phase: 'apply_sent', places: [{ place: 'mcp' }] })
    const rec = readImportRecord()
    expect(rec?.phase).toBe('apply_sent')
    expect(rec?.places).toEqual([{ place: 'mcp' }])
  })

  it('a record without places reads with places undefined, so the generic text is used', () => {
    writeImportRecord({ staging_id: 'S1', phase: 'apply_sent' })
    const rec = readImportRecord()
    expect(rec?.places).toBeUndefined()
    expect(outcomeUnknownText(rec?.places)).toBe(
      'The result is not known. Do not import the file again yet. Check Agents, Skills and Workspaces to see whether the items arrived.',
    )
  })

  it.each([
    ['not a list', 'skills'],
    ['unknown place code', [{ place: 'everything' }]],
    ['a team with a non-text workspace', [{ place: 'team', workspace: 7 }]],
    ['an entry that is not an object', ['skills']],
    ['an extra name field (no item names are kept)', [{ place: 'skills', name: 'pdf' }]],
  ])('unreadable places (%s) are dropped as a whole; the record itself is kept', (_label, places) => {
    window.sessionStorage.setItem(
      IMPORT_RECORD_KEY,
      JSON.stringify({ staging_id: 'S1', phase: 'apply_sent', written_at: new Date().toISOString(), places }),
    )
    const rec = readImportRecord()
    expect(rec?.staging_id).toBe('S1')
    expect(rec?.phase).toBe('apply_sent')
    expect(rec?.places).toBeUndefined()
  })

  it('an empty stored list reads as undefined (generic text, never "Check ." )', () => {
    window.sessionStorage.setItem(
      IMPORT_RECORD_KEY,
      JSON.stringify({ staging_id: 'S1', phase: 'apply_sent', written_at: new Date().toISOString(), places: [] }),
    )
    expect(readImportRecord()?.places).toBeUndefined()
  })

  it('a team place without a workspace is kept', () => {
    window.sessionStorage.setItem(
      IMPORT_RECORD_KEY,
      JSON.stringify({ staging_id: 'S1', phase: 'apply_sent', written_at: new Date().toISOString(), places: [{ place: 'team' }] }),
    )
    expect(readImportRecord()?.places).toEqual([{ place: 'team' }])
  })
})
