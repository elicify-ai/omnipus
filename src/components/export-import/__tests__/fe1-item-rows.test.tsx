// FE1 tests for ItemRows, the generic-row list of the Export & Import screens
// (epic #1094 landing 1, base spec r3 Part 3: "ItemRows", "Message placement
// (GB-12)", "Outcome unknown (GB-14)"; BASE-17; scenarios BASE-S-28, BASE-S-29;
// dataset DBASE-11 rows "a warning ref with no row", "an MCP exclusion",
// "a skill-only lost answer").
//
// Oracle: /workspace/logs/1094/spec-base.md r3 Part 3. Expected texts are the
// spec's (action words, BASE-S-28 exclude_effect text) or built with the
// builders whose own table tests are in fe1-item-rows-text.test.ts.
//
// Props are plain presentational data (FE1 brief: no wire types before the
// INTERFACE commit). The thin adapter from the generated PackageItemRow comes
// later and gets its own tests.
//
// Mock boundary: none. ItemRows is presentational; every callback is a vi.fn
// observed for its exact calls.
import { describe, it, expect, vi } from 'vitest'
import { render, screen, within, fireEvent } from '@testing-library/react'
import { ItemRows, ItemsOutcomeUnknown, placeItemMessages, type ItemRowData, type ItemMessage } from '../ItemRows'

const MCP_EFFECT = 'Agents that use it lose access to it on the other install.'
const SKILL_EFFECT = 'Agents that use it use a skill with the same name on the other install, if there is one.'

const agent: ItemRowData = {
  ref: 'agent:a1',
  kindLabel: 'Agents',
  name: 'Coder',
  action: 'add',
  agentKind: 'main',
  bytes: 2048,
  details: ['Uses 2 skills.'],
  secretNames: ['OPENAI_API_KEY', 'GITHUB_TOKEN'],
}
const memory: ItemRowData = {
  ref: 'agent_memory:a1/mem',
  kindLabel: 'Memory',
  owner: 'agent:a1',
  name: 'Memory of Coder',
  action: 'add',
  details: ['3 saved notes, 1 retrospective'],
}
const skillS: ItemRowData = { ref: 'skill:s', kindLabel: 'Skills', name: 'notes', action: 'add', renamedTo: 'notes-imported' }
const mcp: ItemRowData = { ref: 'connector:m', kindLabel: 'MCP servers', name: 'github', action: 'replace', targetName: 'github (old)' }
const skillT: ItemRowData = { ref: 'skill:t', kindLabel: 'Skills', name: 'tidy', action: 'merge', targetName: 'tidy' }
const orphan: ItemRowData = { ref: 'agent_memory:gone/mem', kindLabel: 'Memory', owner: 'agent:gone', name: 'Memory of Ghost', action: 'add' }

describe('placeItemMessages (Part 3 grouping and message placement)', () => {
  const warnings: ItemMessage[] = [
    { ref: 'skill:s', text: 'A skill with this name exists here. It is not changed.' },
    { ref: 'skill:zzz', text: 'This one has no row.' },
    { text: 'Bundle-wide message.' },
  ]
  // Built inside each test so a missing builder fails per test, not the whole suite.
  const place = () => placeItemMessages([agent, memory, skillS, mcp, skillT, orphan], warnings)

  it('groups by kind label in arrival order; owned rows nest under their owner and form no group of their own', () => {
    const placed = place()
    expect(placed.groups.map((g) => g.label)).toEqual(['Agents', 'Skills', 'MCP servers'])
    expect(placed.groups[0].rows.map((r) => r.row.ref)).toEqual(['agent:a1'])
    expect(placed.groups[0].rows[0].children.map((c) => c.row.ref)).toEqual(['agent_memory:a1/mem'])
    expect(placed.groups[1].rows.map((r) => r.row.ref)).toEqual(['skill:s', 'skill:t'])
    expect(placed.groups[2].rows.map((r) => r.row.ref)).toEqual(['connector:m'])
  })

  it('a warning whose ref matches a row goes under that row only', () => {
    const placed = place()
    expect(placed.groups[1].rows[0].warnings).toEqual([warnings[0]])
    expect(placed.groups[1].rows[1].warnings).toEqual([])
    expect(placed.bundleWide).toEqual([warnings[2]])
  })

  it('a warning ref with no row and a row with a missing owner go to Notes, named by the ref ID', () => {
    const placed = place()
    expect(placed.notes).toEqual([
      { kind: 'row', id: 'gone', row: { row: orphan, warnings: [], children: [] } },
      { kind: 'message', id: 'zzz', message: warnings[1] },
    ])
  })

  it('a warning about an owned row is placed under that owned row', () => {
    const p = placeItemMessages([agent, memory], [{ ref: 'agent_memory:a1/mem', text: 'Memory note.' }])
    expect(p.groups[0].rows[0].warnings).toEqual([])
    expect(p.groups[0].rows[0].children[0].warnings).toEqual([{ ref: 'agent_memory:a1/mem', text: 'Memory note.' }])
    expect(p.notes).toEqual([])
  })
})

function rowItem(name: string): HTMLElement {
  const item = screen.getByText(name).closest('li')
  if (!item) throw new Error(`no list item for ${name}`)
  return item
}

describe('ItemRows rendering (ready)', () => {
  it('shows group headings in arrival order and each row with name, kind label, action word, size, details and secrets', () => {
    render(<ItemRows status="ready" tense="planned" rows={[agent, memory, skillS, mcp, skillT]} />)
    expect(screen.getAllByRole('heading', { level: 3 }).map((h) => h.textContent)).toEqual(['Agents', 'Skills', 'MCP servers'])

    const coder = rowItem('Coder')
    expect(within(coder).getByText('Main')).toBeInTheDocument()
    expect(within(coder).getAllByText('Will be added').length).toBeGreaterThanOrEqual(1)
    expect(within(coder).getByText('2.0 KB')).toBeInTheDocument()
    expect(within(coder).getByText('Uses 2 skills.')).toBeInTheDocument()
    expect(within(coder).getByText('Enter again after import: OPENAI_API_KEY, GITHUB_TOKEN')).toBeInTheDocument()

    expect(within(rowItem('notes')).getByText('Will be added as notes-imported')).toBeInTheDocument()
    expect(within(rowItem('github')).getByText('Will replace github (old)')).toBeInTheDocument()
    expect(within(rowItem('tidy')).getByText('Will be merged into tidy')).toBeInTheDocument()
  })

  it('nests the owned row inside its owner row', () => {
    render(<ItemRows status="ready" tense="planned" rows={[agent, memory]} />)
    const memItem = rowItem('Memory of Coder')
    const coderItem = memItem.parentElement?.closest('li')
    expect(coderItem).not.toBeNull()
    expect(within(coderItem as HTMLElement).getByText('Coder')).toBeInTheDocument()
    expect(within(memItem).getByText('3 saved notes, 1 retrospective')).toBeInTheDocument()
  })

  it('result tense uses the done words', () => {
    render(<ItemRows status="ready" tense="done" rows={[skillS, mcp, skillT]} />)
    expect(screen.getByText('Added as notes-imported')).toBeInTheDocument()
    expect(screen.getByText('Replaced github (old)')).toBeInTheDocument()
    expect(screen.getByText('Merged into tidy')).toBeInTheDocument()
  })

  it('founder Q128 (3 Dec, one Undo for the whole import): result rows carry no per-item button', () => {
    render(<ItemRows status="ready" tense="done" rows={[agent, memory, skillS, mcp, skillT]} />)
    expect(screen.queryAllByRole('button')).toEqual([])
  })

  it('export rows show no action word, and a pulled-in row shows T1 with the pullers resolved to their names', () => {
    const exportAgent: ItemRowData = { ...agent, action: 'export', secretNames: [], details: [] }
    const pulled: ItemRowData = { ref: 'skill:s', kindLabel: 'Skills', name: 'notes', action: 'export', requiredBy: ['agent:a1'] }
    const pulledTwice: ItemRowData = {
      ref: 'connector:m',
      kindLabel: 'MCP servers',
      name: 'github',
      action: 'export',
      requiredBy: ['agent:a1', 'agent:unknown-id'],
    }
    render(<ItemRows status="ready" tense="planned" rows={[exportAgent, pulled, pulledTwice]} />)
    expect(screen.queryByText(/^Will /)).toBeNull()
    expect(screen.queryByText(/^Added/)).toBeNull()
    expect(within(rowItem('notes')).getByText('Included because Coder uses it.')).toBeInTheDocument()
    expect(within(rowItem('github')).getByText('Included because Coder and 1 other item use it.')).toBeInTheDocument()
  })

  it('a warning with a matching ref is shown under its row, not in Notes or the bundle-wide section', () => {
    render(
      <ItemRows
        status="ready"
        tense="planned"
        rows={[skillS]}
        warnings={[{ ref: 'skill:s', text: 'A skill with this name exists here. It is not changed.' }]}
      />,
    )
    expect(within(rowItem('notes')).getByText('A skill with this name exists here. It is not changed.')).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Notes' })).toBeNull()
    expect(screen.queryByRole('heading', { name: 'Warnings' })).toBeNull()
  })

  it('DBASE-11: a warning ref with no row is in Notes, named by its ID; a message without ref is in the bundle-wide section', () => {
    render(
      <ItemRows
        status="ready"
        tense="planned"
        rows={[skillS]}
        warnings={[{ ref: 'connector:lost', text: 'Not carried over.' }, { text: 'Applies to the whole bundle.' }]}
      />,
    )
    const notes = screen.getByRole('heading', { name: 'Notes' }).parentElement as HTMLElement
    expect(within(notes).getByText('lost')).toBeInTheDocument()
    expect(within(notes).getByText('Not carried over.')).toBeInTheDocument()
    const bundle = screen.getByRole('heading', { name: 'Warnings' }).parentElement as HTMLElement
    expect(within(bundle).getByText('Applies to the whole bundle.')).toBeInTheDocument()
    expect(within(bundle).queryByText('Not carried over.')).toBeNull()
  })

  it('a row whose owner is missing is in Notes under the owner ID, never dropped', () => {
    render(<ItemRows status="ready" tense="planned" rows={[skillS, orphan]} />)
    const notes = screen.getByRole('heading', { name: 'Notes' }).parentElement as HTMLElement
    expect(within(notes).getByText('gone')).toBeInTheDocument()
    expect(within(notes).getByText('Memory of Ghost')).toBeInTheDocument()
  })

  it('BASE-S-28 / DBASE-11 MCP exclusion: Left out rows show message, items and exclude_effect, even with no other row', () => {
    render(
      <ItemRows
        status="ready"
        tense="planned"
        rows={[]}
        leftOut={[
          { key: 'skill:s', text: 'notes is not included because you unticked it.', excludeEffect: SKILL_EFFECT },
          { key: 'connector:m', text: 'github is not included because you unticked it.', excludeEffect: MCP_EFFECT },
          { key: 'builtin', text: 'Built-in skills are on every install and are not included:', items: ['web', 'files'] },
        ]}
      />,
    )
    const group = screen.getByRole('heading', { name: 'Left out' }).parentElement as HTMLElement
    expect(within(group).getByText(SKILL_EFFECT)).toBeInTheDocument()
    expect(within(group).getByText(MCP_EFFECT)).toBeInTheDocument()
    expect(within(group).getByText('web')).toBeInTheDocument()
    expect(within(group).getByText('files')).toBeInTheDocument()
    expect(screen.queryByText('Nothing to export yet.')).toBeNull()
  })

  it('Skipped elements are in the Skipped group', () => {
    render(<ItemRows status="ready" tense="planned" rows={[skillS]} skipped={[{ key: 'calendar:c1', name: 'Team calendar' }]} />)
    const group = screen.getByRole('heading', { name: 'Skipped' }).parentElement as HTMLElement
    expect(within(group).getByText('Team calendar')).toBeInTheDocument()
  })
})

describe('ItemRows states (Part 3 "Catalog loading / empty / error")', () => {
  it('loading shows the loading text and no row', () => {
    render(<ItemRows status="loading" tense="planned" rows={[skillS]} />)
    expect(screen.getByText('Loading your items…')).toBeInTheDocument()
    expect(screen.queryByText('notes')).toBeNull()
  })

  it('error shows the load-failed text as an alert, and Retry calls onRetry once', () => {
    const onRetry = vi.fn()
    render(<ItemRows status="error" tense="planned" rows={[]} onRetry={onRetry} />)
    const alert = screen.getByRole('alert')
    expect(within(alert).getByText('Your items could not be loaded.')).toBeInTheDocument()
    fireEvent.click(within(alert).getByRole('button', { name: 'Retry' }))
    expect(onRetry).toHaveBeenCalledTimes(1)
  })

  it('error with a caller text shows that text instead', () => {
    render(<ItemRows status="error" tense="planned" rows={[]} errorText="The review could not be read." />)
    expect(screen.getByText('The review could not be read.')).toBeInTheDocument()
    expect(screen.queryByText('Your items could not be loaded.')).toBeNull()
  })

  it('empty (no row, no left-out, no skipped, no message) shows the empty text and the caller action', () => {
    render(<ItemRows status="ready" tense="planned" rows={[]} emptyAction={<a href="/agents">Agents</a>} />)
    expect(screen.getByText('Nothing to export yet.')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Agents' })).toBeInTheDocument()
  })

  it('empty with a caller text shows that text', () => {
    render(<ItemRows status="ready" tense="done" rows={[]} emptyText="Nothing was added." />)
    expect(screen.getByText('Nothing was added.')).toBeInTheDocument()
    expect(screen.queryByText('Nothing to export yet.')).toBeNull()
  })
})

describe('ItemsOutcomeUnknown (Part 3 "Outcome unknown", BASE-S-29)', () => {
  it('a skill-only lost answer names Skills, offers Start over and no Import', () => {
    const onStartOver = vi.fn()
    render(<ItemsOutcomeUnknown rows={[{ ref: 'skill:s', openTarget: 'skills' }]} onStartOver={onStartOver} />)
    expect(screen.getByText(/Check Skills to see whether the items arrived\./)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /import/i })).toBeNull()
    expect(screen.queryByRole('button', { name: /cancel/i })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Start over' }))
    expect(onStartOver).toHaveBeenCalledTimes(1)
  })

  it('an agent row names the Team of the chosen workspace', () => {
    render(<ItemsOutcomeUnknown
        rows={[
          { ref: 'agent:a', openTarget: 'agent' },
          { ref: 'skill:s', openTarget: 'skills' },
        ]}
        teamWorkspaceName="Research"
        onStartOver={() => {}}
      />)
    expect(screen.getByText(/Check the Team of Research and Skills to see whether the items arrived\./)).toBeInTheDocument()
  })

  it('RQ5: a bundled workspace team is named under Workspaces, never the chosen workspace', () => {
    render(
      <ItemsOutcomeUnknown
        rows={[
          { ref: 'workspace:w', openTarget: 'workspace', requires: ['agent:a'] },
          { ref: 'agent:a', openTarget: 'agent' },
        ]}
        teamWorkspaceName="Research"
        onStartOver={() => {}}
      />,
    )
    expect(screen.getByText(/Check Workspaces to see whether the items arrived\./)).toBeInTheDocument()
    expect(screen.queryByText(/Research/)).toBeNull()
  })
})
