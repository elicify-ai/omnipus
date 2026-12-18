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
// Outcome unknown follows base r7 (FINAL) Part 3: the places are a short list
// of codes stored when Import is pressed (team with its workspace, skills,
// mcp, workspaces, agents), built from the preview rows' open_target; the
// text has a generic fallback when no place is stored. B6 r8 RQ5: an agent a
// bundled workspace row requires is named under Workspaces.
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

describe('outcome-unknown places (base r7 Part 3, B6 RQ5)', () => {
  // Rows as the preview holds them: ref, open_target, requires.
  const r = (ref: string, openTarget?: 'agent' | 'workspace' | 'skills' | 'mcp_servers', requires?: string[]) => ({
    ref,
    openTarget,
    requires,
  })
  it('an agent row gives the team place with the chosen workspace name', () => {
    expect(outcomeUnknownPlaces([r('agent:a', 'agent')], 'Research')).toEqual([{ place: 'team', workspace: 'Research' }])
  })
  it('an agent row without a chosen workspace gives the team place without a name', () => {
    expect(outcomeUnknownPlaces([r('agent:a', 'agent')])).toEqual([{ place: 'team' }])
  })
  it('skills, MCP servers and workspace rows give their place codes', () => {
    expect(outcomeUnknownPlaces([r('skill:s', 'skills')])).toEqual([{ place: 'skills' }])
    expect(outcomeUnknownPlaces([r('connector:m', 'mcp_servers')])).toEqual([{ place: 'mcp' }])
    expect(outcomeUnknownPlaces([r('workspace:w', 'workspace')])).toEqual([{ place: 'workspaces' }])
  })
  it('each place once, in first-appearance order; rows without open_target add nothing', () => {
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
    ).toEqual([{ place: 'skills' }, { place: 'team', workspace: 'Research' }, { place: 'workspaces' }])
  })
  it('RQ5: agents of a bundled workspace team are named under Workspaces, not the chosen workspace', () => {
    expect(
      outcomeUnknownPlaces(
        [r('workspace:w', 'workspace', ['agent:a', 'agent:b']), r('agent:a', 'agent'), r('agent:b', 'agent')],
        'Research',
      ),
    ).toEqual([{ place: 'workspaces' }])
  })
  it('RQ5: the team member listed before its workspace row is still named under Workspaces', () => {
    expect(
      outcomeUnknownPlaces([r('agent:a', 'agent'), r('workspace:w', 'workspace', ['agent:a'])], 'Research'),
    ).toEqual([{ place: 'workspaces' }])
  })
  it('RQ5: an agent outside the bundled team still names the chosen workspace', () => {
    expect(
      outcomeUnknownPlaces(
        [r('agent:x', 'agent'), r('workspace:w', 'workspace', ['agent:a']), r('agent:a', 'agent')],
        'Research',
      ),
    ).toEqual([{ place: 'team', workspace: 'Research' }, { place: 'workspaces' }])
  })
  it('RQ5: requires of a non-workspace row does not move an agent', () => {
    expect(outcomeUnknownPlaces([r('skill:s', 'skills', ['agent:a']), r('agent:a', 'agent')], 'Research')).toEqual([
      { place: 'skills' },
      { place: 'team', workspace: 'Research' },
    ])
  })
})

describe('outcome-unknown text (base r7 Part 3, BASE-S-29)', () => {
  const lead = 'The result is not known. Do not import the file again yet.'
  it('BASE-S-29: a skill-only lost answer names Skills', () => {
    expect(outcomeUnknownText([{ place: 'skills' }])).toBe(`${lead} Check Skills to see whether the items arrived.`)
  })
  it.each([
    [{ place: 'team', workspace: 'Research' } as const, 'the Team of Research'],
    [{ place: 'team' } as const, 'the Team of your default workspace'],
    [{ place: 'skills' } as const, 'Skills'],
    [{ place: 'mcp' } as const, 'Skills, MCP servers'],
    [{ place: 'workspaces' } as const, 'Workspaces'],
    [{ place: 'agents' } as const, 'Agents'],
  ])('place %o reads "%s"', (place, label) => {
    expect(outcomeUnknownText([place])).toBe(`${lead} Check ${label} to see whether the items arrived.`)
  })
  it('two places are joined with "and"', () => {
    expect(outcomeUnknownText([{ place: 'team', workspace: 'Research' }, { place: 'skills' }])).toBe(
      `${lead} Check the Team of Research and Skills to see whether the items arrived.`,
    )
  })
  it('three places: commas, then "and"', () => {
    expect(outcomeUnknownText([{ place: 'team', workspace: 'Research' }, { place: 'skills' }, { place: 'workspaces' }])).toBe(
      `${lead} Check the Team of Research, Skills and Workspaces to see whether the items arrived.`,
    )
  })
  it('no stored places (none, or an empty list) gives the generic safe places', () => {
    const generic = `${lead} Check Agents, Skills and Workspaces to see whether the items arrived.`
    expect(outcomeUnknownText(undefined)).toBe(generic)
    expect(outcomeUnknownText([])).toBe(generic)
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
      // Wireframe v2.3 screen 8 and CA ruling 55: the one Undo confirm (added with ea3d66597).
      undoConfirmTitle: 'Undo this import?',
    })
  })
})
