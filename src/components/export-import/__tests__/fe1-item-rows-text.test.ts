// FE1 tests for the generic-row text builders (epic #1094 landing 1, base
// spec r3 Part 3 "Action words", "Templates", "Outcome unknown"; BASE-17).
//
// Oracle: /workspace/logs/1094/spec-base.md r3 Part 3 and the slice specs'
// screen-text tables (spec-b3-skills.md, spec-b4-connectors.md,
// spec-b7-everything-backup.md). Every expected string is quoted from those
// rows or built from the spec's own template; it is never read off the code.
//
// Rows marked "spec gap" pin a wording the spec leaves open (T1's plural
// tail, the T3 count line, a replace/merge row without a target name, an
// outcome with no place). They are listed as questions for the Chief
// Architect in /workspace/logs/1094/fe1/report.md and must be re-pointed if
// the answer differs; they do not prove the spec.
//
// Voice deviation (omnipus-voice rule 1, "no we" outside a chat): the spec's
// lead sentence "We could not tell whether the import finished." is built as
// "It is not known whether the import finished." The rest of the sentence is
// the spec's text. Raised as a question in the report.
import { describe, it, expect } from 'vitest'
import {
  actionWord,
  agentKindLabel,
  countLine,
  includedBecause,
  leftOutCountLine,
  outcomeUnknownPlaces,
  outcomeUnknownText,
  refId,
  secretsToEnterAgain,
  ITEM_ROWS_TEXT,
} from '../itemRowsText'

describe('actionWord (Part 3 "Action words")', () => {
  // [action, tense, options, expected, source]
  const rows: Array<[Parameters<typeof actionWord>[0], 'planned' | 'done', Parameters<typeof actionWord>[2], string | null]> = [
    ['add', 'planned', {}, 'Will be added'],
    ['add', 'done', {}, 'Added'],
    ['add', 'planned', { renamedTo: 'notes-imported' }, 'Will be added as notes-imported'],
    ['add', 'done', { renamedTo: 'notes-imported' }, 'Added as notes-imported'],
    ['replace', 'planned', { targetName: 'Writer' }, 'Will replace Writer'],
    ['replace', 'done', { targetName: 'Writer' }, 'Replaced Writer'],
    ['merge', 'planned', { targetName: 'Writer' }, 'Will be merged into Writer'],
    ['merge', 'done', { targetName: 'Writer' }, 'Merged into Writer'],
    ['removed', 'planned', {}, 'Removed again'],
    ['removed', 'done', {}, 'Removed again'],
    ['restore', 'planned', {}, 'Put back as it was'],
    ['restore', 'done', {}, 'Put back as it was'],
    ['export', 'planned', {}, null],
    ['export', 'done', {}, null],
  ]
  it.each(rows)('%s (%s) %o → %s', (action, tense, opts, expected) => {
    expect(actionWord(action, tense, opts)).toBe(expected)
  })

  it('a rename on a replace or merge row does not change the replace/merge word', () => {
    // The "as {name}" form is the add action's only (Part 3).
    expect(actionWord('replace', 'planned', { targetName: 'Writer', renamedTo: 'X' })).toBe('Will replace Writer')
    expect(actionWord('merge', 'done', { targetName: 'Writer', renamedTo: 'X' })).toBe('Merged into Writer')
  })

  it('an empty rename name is not a rename (no empty slot, voice rule 12)', () => {
    expect(actionWord('add', 'planned', { renamedTo: '' })).toBe('Will be added')
  })

  // spec gap: the wire makes target_name optional; voice rule 12 forbids an empty slot.
  it.each([
    ['replace', 'planned', 'Will replace the existing item'],
    ['replace', 'done', 'Replaced the existing item'],
    ['merge', 'planned', 'Will be merged into the existing item'],
    ['merge', 'done', 'Merged into the existing item'],
  ] as const)('spec gap: %s (%s) without a target name → %s', (action, tense, expected) => {
    expect(actionWord(action, tense, {})).toBe(expected)
    expect(actionWord(action, tense, { targetName: '' })).toBe(expected)
  })
})

describe('includedBecause (template T1)', () => {
  it('no puller gives no line', () => {
    expect(includedBecause([])).toBeNull()
  })
  it('one puller: the spec text exactly (spec-b7 scenario "Included because Coder uses it.")', () => {
    expect(includedBecause(['Coder'])).toBe('Included because Coder uses it.')
  })
  // spec gap: T1's second form is written "… and {n} other …" with the noun left open.
  it('spec gap: two pullers name the first and count one other item (singular)', () => {
    expect(includedBecause(['Coder', 'Writer'])).toBe('Included because Coder and 1 other item use it.')
  })
  it('spec gap: three pullers name the first and count two other items (plural)', () => {
    expect(includedBecause(['Coder', 'Writer', 'Mia'])).toBe('Included because Coder and 2 other items use it.')
  })
})

describe('countLine (template T3) and the left-out count (spec-b7 screen text)', () => {
  // spec gap: T3 is named "count line" only; singular/plural follows B7's "1 item left out." rule.
  it.each([
    [0, undefined, '0 items'],
    [1, undefined, '1 item'],
    [2, undefined, '2 items'],
    [2, 1536, '2 items, about 1.5 KB'],
    [1, 500, '1 item, about 500 B'],
  ] as const)('spec gap: %d items, %s bytes → %s', (n, bytes, expected) => {
    expect(countLine(n, bytes)).toBe(expected)
  })

  it.each([
    [1, '1 item left out.'],
    [2, '2 items left out.'],
    [12, '12 items left out.'],
  ] as const)('%d → %s (spec-b7 "After unticking")', (n, expected) => {
    expect(leftOutCountLine(n)).toBe(expected)
  })
})

describe('secretsToEnterAgain (Part 3 row line "Enter again after import: …")', () => {
  it('no names gives no line', () => {
    expect(secretsToEnterAgain([])).toBeNull()
  })
  it('one name', () => {
    expect(secretsToEnterAgain(['OPENAI_API_KEY'])).toBe('Enter again after import: OPENAI_API_KEY')
  })
  it('two names in the order given', () => {
    expect(secretsToEnterAgain(['B_KEY', 'A_KEY'])).toBe('Enter again after import: B_KEY, A_KEY')
  })
})

describe('refId (wire: ref is "<kind>:<id>", split at the first colon)', () => {
  it.each([
    ['skill:notes', 'notes'],
    ['agent_memory:ws1/a:b', 'ws1/a:b'],
    ['nocolon', 'nocolon'],
  ])('%s → %s', (ref, expected) => {
    expect(refId(ref)).toBe(expected)
  })
})

describe('agentKindLabel (B1 kind labels)', () => {
  it.each([
    ['main', 'Main'],
    ['worker', 'Worker'],
    ['external_worker', 'External worker'],
  ] as const)('%s → %s', (kind, expected) => {
    expect(agentKindLabel(kind)).toBe(expected)
  })
})

describe('outcome unknown (Part 3 "Outcome unknown", GB-14, BASE-S-29)', () => {
  // Rows as the preview holds them: ref, open_target, requires.
  const r = (ref: string, openTarget?: 'agent' | 'workspace' | 'skills' | 'mcp_servers', requires?: string[]) => ({
    ref,
    openTarget,
    requires,
  })
  it('places come from open_target: agent with a workspace name', () => {
    expect(outcomeUnknownPlaces([r('agent:a', 'agent')], 'Research')).toEqual(['the Team of Research'])
  })
  it('agent without a workspace name: "your default workspace"', () => {
    expect(outcomeUnknownPlaces([r('agent:a', 'agent')])).toEqual(['the Team of your default workspace'])
  })
  it('skills, MCP servers and workspace map to their spec places', () => {
    expect(outcomeUnknownPlaces([r('skill:s', 'skills')])).toEqual(['Skills'])
    expect(outcomeUnknownPlaces([r('connector:m', 'mcp_servers')])).toEqual(['Skills, MCP servers'])
    expect(outcomeUnknownPlaces([r('workspace:w', 'workspace')])).toEqual(['Workspaces'])
  })
  it('each place once, in first-appearance order; rows without a target add nothing', () => {
    expect(
      outcomeUnknownPlaces(
        [
          r('skill:s', 'skills'),
          r('agent_memory:a/m'),
          r('agent:a', 'agent'),
          r('skill:t', 'skills'),
          r('workspace:w', 'workspace'),
          r('agent:b', 'agent'),
        ],
        'Research',
      ),
    ).toEqual(['Skills', 'the Team of Research', 'Workspaces'])
  })
  // spec-b6 RQ5 / F10: an agent that a bundled workspace row requires joins that
  // workspace's team, so it is named under "Workspaces", never under the chosen workspace.
  it('RQ5: agents of a bundled workspace team are named under Workspaces, not the chosen workspace', () => {
    expect(
      outcomeUnknownPlaces(
        [r('workspace:w', 'workspace', ['agent:a', 'agent:b']), r('agent:a', 'agent'), r('agent:b', 'agent')],
        'Research',
      ),
    ).toEqual(['Workspaces'])
  })
  it('RQ5: an agent outside the bundled team still names the chosen workspace', () => {
    expect(
      outcomeUnknownPlaces(
        [r('agent:x', 'agent'), r('workspace:w', 'workspace', ['agent:a']), r('agent:a', 'agent')],
        'Research',
      ),
    ).toEqual(['the Team of Research', 'Workspaces'])
  })
  it('RQ5: requires of a non-workspace row does not move an agent', () => {
    expect(outcomeUnknownPlaces([r('skill:s', 'skills', ['agent:a']), r('agent:a', 'agent')], 'Research')).toEqual([
      'Skills',
      'the Team of Research',
    ])
  })

  const lead = "It is not known whether the import finished. Don't import the file again yet."
  it('BASE-S-29: a skill-only lost answer names Skills', () => {
    const text = outcomeUnknownText(['Skills'])
    expect(text).toBe(`${lead} Check Skills to see whether the items arrived.`)
    expect(text).toContain('Check Skills to see whether the items arrived.')
  })
  it('two places are joined with "and"', () => {
    expect(outcomeUnknownText(['the Team of Research', 'Skills'])).toBe(
      `${lead} Check the Team of Research and Skills to see whether the items arrived.`,
    )
  })
  it('three places: commas, then "and"', () => {
    expect(outcomeUnknownText(['the Team of Research', 'Skills', 'Workspaces'])).toBe(
      `${lead} Check the Team of Research, Skills and Workspaces to see whether the items arrived.`,
    )
  })
  it('spec gap: no place gives the lead alone, never an empty "Check  to see"', () => {
    expect(outcomeUnknownText([])).toBe(lead)
  })
})

describe('fixed texts (Part 3 message placement, B1 groups, spec-b7 catalog states)', () => {
  it('group headings and state texts', () => {
    expect(ITEM_ROWS_TEXT).toEqual({
      leftOut: 'Left out',
      skipped: 'Skipped',
      notes: 'Notes',
      bundleWide: 'Warnings',
      loading: 'Loading your items…',
      loadFailed: 'Your items could not be loaded.',
      nothingToExport: 'Nothing to export yet.',
      startOver: 'Start over',
    })
  })
})
