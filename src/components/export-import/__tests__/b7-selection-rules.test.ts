// The export selection rules and the pick list tree (B7-T08; FE1, epic #1094
// landing 1, one-screen export step 2). Pure module: exportSelection.ts.
//
// Oracles (r-fix5 plus the later rulings):
// - B7U-11 "Wizard selection state" and "Tick events": roots, derived rows
//   (recomputed from the catalog's requires closure of the roots) and
//   exclusions are kept apart; toRequest builds agent_ids (always sent), roots,
//   exclude and types; Everything sends no roots and agent_ids []; a derived-
//   only row unticked is excluded and a retick makes it a root; cleanup before
//   sending drops an exclusion outside the remaining closure; an owner unticked
//   unticks and disables its owned rows and drops their exclusions.
// - B7U-03 / Q130 A: Everything ticks every exportable row of a root_eligible
//   kind and the owned parts of scopes[everything].default_types; untouched,
//   types is absent (the scope's default).
// - B7U-06: Export is possible when the choice is not empty.
// - CA ruling 30: a screen sends scope pick; Back up everything sends everything.
// - Founder Q4 B and CA ruling 53: a place the export is opened from
//   preselects; the workspace page ticks its Memory, Knowledge and Work files;
//   picking a workspace by hand ticks nothing extra.
// - Founder v2.2 feedback (02:03Z) and CA ruling 54: the list is grouped by
//   workspace, then by agent (an agent row brings its skills, MCP servers and
//   memory together), skills and MCP servers are also listed on their own, and
//   there is a search box; Memory is a child row under each agent, ticked with
//   the agent and untickable on its own; Knowledge and Work files are child
//   rows under their workspace; the Include row leaves the screen.
// - B7U-02 / B7U-12: a group checkbox is mixed when partly ticked; a search
//   with no match leaves no row.
// - contract PackageExportPlanRequest: roots and exclude are PackageElementRef
//   {type, id}; agent_ids are the agent roots; types absent = scope default,
//   given = exactly those owned parts.
import { describe, expect, it } from 'vitest'
import * as Schemas from '@/lib/api/generated/schemas'
import type { PackageCatalog } from '@/lib/api/packages'
import {
  buildTree,
  canExport,
  countRows,
  filterTree,
  groupState,
  rowState,
  startSelection,
  tickGroup,
  tickRow,
  toRequest,
  untickGroup,
  untickRow,
  withMemoryRows,
  type ExportSelection,
  type TreeNode,
} from '../exportSelection'

type Item = PackageCatalog['items'][number]

function item(ref: string, name: string, extra: Partial<Item> = {}): Item {
  const at = ref.indexOf(':')
  return { ref, kind: ref.slice(0, at), id: ref.slice(at + 1), name, exportable: true, requires: [], ...extra }
}

const CATALOG: PackageCatalog = {
  scopes: [
    { scope: 'pick', label: 'Pick items', available: true },
    { scope: 'everything', label: 'Everything', available: true, default_types: ['memory', 'knowledge', 'files'] },
  ],
  kinds: [
    { kind: 'agent', label_one: 'Agent', label_many: 'Agents', available: true, root_eligible: true },
    { kind: 'skill', label_one: 'Skill', label_many: 'Skills', available: true, root_eligible: true },
    { kind: 'mcp_server', label_one: 'MCP server', label_many: 'MCP servers', available: true, root_eligible: true },
    { kind: 'workspace', label_one: 'Workspace', label_many: 'Workspaces', available: true, root_eligible: true },
    { kind: 'agent_memory', label_one: 'Memory', label_many: 'Memory', available: true, include_option: 'memory' },
    { kind: 'workspace_memory', label_one: 'Shared notes', label_many: 'Shared notes', available: true, include_option: 'memory' },
    { kind: 'knowledge', label_one: 'Knowledge', label_many: 'Knowledge', available: true, include_option: 'knowledge' },
    { kind: 'work_files', label_one: 'Work files', label_many: 'Work files', available: true, include_option: 'files' },
  ],
  items: [
    item('agent:writer', 'Writer', { agent_kind: 'main', requires: ['skill:pdf', 'mcp_server:files'] }),
    item('agent:helper', 'Helper', { agent_kind: 'worker', requires: ['skill:pdf'] }),
    // CA 194: built-ins are absent; a listed own agent can carry its own refusal reason.
    item('agent:unavailable', 'Unavailable writer', { agent_kind: 'main', exportable: false, reason: 'This agent has no prompt, so it cannot be exported.' }),
    item('skill:pdf', 'pdf'),
    item('skill:csv', 'csv'),
    item('mcp_server:files', 'files'),
    item('workspace:ws1', 'Marketing', { requires: ['agent:writer'] }),
    item('agent_memory:agent:writer', 'Memory', { owner: 'agent:writer' }),
    item('agent_memory:agent:helper', 'Memory', { owner: 'agent:helper' }),
    item('workspace_memory:workspace:ws1', 'Shared notes', { owner: 'workspace:ws1' }),
    item('knowledge:workspace:ws1', 'Knowledge', { owner: 'workspace:ws1' }),
    item('work_files:workspace:ws1', 'Work files', { owner: 'workspace:ws1' }),
  ],
  options: [
    { type: 'memory', label: 'Memory', description: 'Notes agents and workspaces keep.', available: true, owner_kinds: ['agent', 'workspace'] },
    { type: 'knowledge', label: 'Knowledge', description: 'Workspace knowledge.', available: true, owner_kinds: ['workspace'] },
    { type: 'files', label: 'Work files', description: 'Files in the workspace.', available: true, owner_kinds: ['workspace'] },
  ],
}

const ROOT_ELIGIBLE = ['agent:writer', 'agent:helper', 'skill:pdf', 'skill:csv', 'mcp_server:files', 'workspace:ws1']
const OWNED = [
  'agent_memory:agent:writer',
  'agent_memory:agent:helper',
  'workspace_memory:workspace:ws1',
  'knowledge:workspace:ws1',
  'work_files:workspace:ws1',
]

function start(address: { scope?: string; preselect?: string } = {}): ExportSelection {
  return startSelection(CATALOG, address).selection
}
const ticked = (sel: ExportSelection, ref: string) => rowState(CATALOG, sel, ref).ticked
const tickedSet = (sel: ExportSelection) => CATALOG.items.filter((i) => ticked(sel, i.ref)).map((i) => i.ref)

// PackageExportPlanRequest gives exclusions no order; compare every entry.
function requestWithSortedExclusions(sel: ExportSelection) {
  const request = toRequest(CATALOG, sel)
  if (!request.exclude) return request
  return { ...request, exclude: [...request.exclude].sort((a, b) => a.type.localeCompare(b.type) || a.id.localeCompare(b.id)) }
}

describe('the fixture is a real catalog', () => {
  it('parses with the generated PackageCatalog schema', () => {
    expect(Schemas.PackageCatalog.safeParse(CATALOG).success).toBe(true)
  })
})

describe('start states (B7U-03, CA rulings 30, 53 and 54, Q4 B)', () => {
  it('a normal export: scope pick, nothing ticked, Export off', () => {
    const sel = start({ scope: 'pick' })
    expect(tickedSet(sel)).toEqual([])
    expect(canExport(CATALOG, sel)).toBe(false)
    expect(toRequest(CATALOG, sel)).toEqual({ scope: 'pick', agent_ids: [], roots: [], exclude: [], types: [] })
  })

  it('the landed agents and workspace addresses open the same pick screen', () => {
    expect(start({ scope: 'agents' })).toEqual(start({ scope: 'pick' }))
    expect(start({ scope: 'workspace' })).toEqual(start({ scope: 'pick' }))
  })

  it('preselect=agent:<id>: the agent, what it uses (derived) and its Memory, ticked together', () => {
    const r = startSelection(CATALOG, { scope: 'agents', preselect: 'agent:writer' })
    expect(r.preselectMissing).toBe(false)
    expect(tickedSet(r.selection)).toEqual(['agent:writer', 'skill:pdf', 'mcp_server:files', 'agent_memory:agent:writer'])
    expect(rowState(CATALOG, r.selection, 'skill:pdf').derived).toBe(true)
    expect(toRequest(CATALOG, r.selection)).toEqual({ scope: 'pick', agent_ids: ['writer'], roots: [], exclude: [], types: ['memory'] })
  })

  it('preselect=skill:<slug>: only the skill', () => {
    const sel = start({ scope: 'pick', preselect: 'skill:pdf' })
    expect(tickedSet(sel)).toEqual(['skill:pdf'])
    expect(toRequest(CATALOG, sel)).toEqual({ scope: 'pick', agent_ids: [], roots: [{ type: 'skill', id: 'pdf' }], exclude: [], types: [] })
  })

  it('preselect=workspace:<id> (the workspace page): its Memory, Knowledge and Work files ticked (R2)', () => {
    const sel = start({ scope: 'pick', preselect: 'workspace:ws1' })
    expect(tickedSet(sel)).toEqual([
      'agent:writer',
      'skill:pdf',
      'mcp_server:files',
      'workspace:ws1',
      'agent_memory:agent:writer',
      'workspace_memory:workspace:ws1',
      'knowledge:workspace:ws1',
      'work_files:workspace:ws1',
    ])
    expect(toRequest(CATALOG, sel)).toEqual({
      scope: 'pick',
      agent_ids: [],
      roots: [{ type: 'workspace', id: 'ws1' }],
      exclude: [],
      types: ['memory', 'knowledge', 'files'],
    })
  })

  it('scope=everything (Back up everything): every exportable row and the default owned parts; types absent', () => {
    const sel = start({ scope: 'everything' })
    expect(tickedSet(sel)).toEqual([...ROOT_ELIGIBLE, ...OWNED])
    expect(ticked(sel, 'agent:omnipus')).toBe(false)
    expect(ticked(sel, 'agent:unavailable')).toBe(false)
    expect(canExport(CATALOG, sel)).toBe(true)
    // Name the unavailable own agent in exclude.
    expect(toRequest(CATALOG, sel)).toEqual({ scope: 'everything', agent_ids: [], exclude: [{ type: 'agent', id: 'unavailable' }] })
  })

  it('a preselect the catalog does not hold, or cannot export, is reported and ticks nothing', () => {
    for (const preselect of ['agent:gone', 'agent:omnipus', 'agent:unavailable', 'agent_memory:agent:writer', 'nonsense']) {
      const r = startSelection(CATALOG, { scope: 'pick', preselect })
      expect(r.preselectMissing, preselect).toBe(true)
      expect(tickedSet(r.selection), preselect).toEqual([])
    }
  })
})

describe('owned child rows (CA ruling 54)', () => {
  it('a workspace picked by hand: its agents and their Memory, but not its Shared notes, Knowledge or Work files', () => {
    const sel = tickRow(CATALOG, start({ scope: 'pick' }), 'workspace:ws1')
    expect(tickedSet(sel)).toEqual(['agent:writer', 'skill:pdf', 'mcp_server:files', 'workspace:ws1', 'agent_memory:agent:writer'])
    for (const ref of ['workspace_memory:workspace:ws1', 'knowledge:workspace:ws1', 'work_files:workspace:ws1']) {
      expect(rowState(CATALOG, sel, ref), ref).toEqual({ ticked: false, disabled: false, derived: false })
    }
    expect(toRequest(CATALOG, sel)).toEqual({
      scope: 'pick',
      agent_ids: [],
      roots: [{ type: 'workspace', id: 'ws1' }],
      exclude: [{ type: 'workspace_memory', id: 'workspace:ws1' }],
      types: ['memory'],
    })
  })

  it('Memory can be unticked on its own and ticked again', () => {
    let sel = tickRow(CATALOG, start({ scope: 'pick' }), 'agent:writer')
    sel = untickRow(CATALOG, sel, 'agent_memory:agent:writer')
    expect(ticked(sel, 'agent:writer')).toBe(true)
    expect(ticked(sel, 'agent_memory:agent:writer')).toBe(false)
    expect(toRequest(CATALOG, sel)).toEqual({
      scope: 'pick', agent_ids: ['writer'], roots: [],
      exclude: [{ type: 'agent_memory', id: 'agent:writer' }], types: [],
    })
    sel = tickRow(CATALOG, sel, 'agent_memory:agent:writer')
    expect(toRequest(CATALOG, sel)).toEqual({ scope: 'pick', agent_ids: ['writer'], roots: [], exclude: [], types: ['memory'] })
  })

  it('a Knowledge row ticked by hand sends knowledge', () => {
    let sel = tickRow(CATALOG, start({ scope: 'pick' }), 'workspace:ws1')
    sel = tickRow(CATALOG, sel, 'knowledge:workspace:ws1')
    expect(ticked(sel, 'knowledge:workspace:ws1')).toBe(true)
    expect(toRequest(CATALOG, sel).types).toEqual(['memory', 'knowledge'])
  })

  it('an owner unticked: its owned rows are unticked and disabled; ticked again, the agent brings its Memory back', () => {
    let sel = tickRow(CATALOG, start({ scope: 'pick' }), 'agent:helper')
    sel = untickRow(CATALOG, sel, 'agent_memory:agent:helper')
    sel = untickRow(CATALOG, sel, 'agent:helper')
    expect(rowState(CATALOG, sel, 'agent_memory:agent:helper')).toEqual({ ticked: false, disabled: true, derived: false })
    sel = tickRow(CATALOG, sel, 'agent:helper')
    expect(ticked(sel, 'agent_memory:agent:helper')).toBe(true)
  })

  it('an owned kind whose option is unavailable is never ticked, even for Everything', () => {
    const catalog: PackageCatalog = {
      ...CATALOG,
      options: CATALOG.options.map((o) => (o.type === 'files' ? { ...o, available: false, unavailable_reason: 'Not on this install.' } : o)),
    }
    const sel = startSelection(catalog, { scope: 'everything' }).selection
    expect(rowState(catalog, sel, 'work_files:workspace:ws1')).toEqual({ ticked: false, disabled: true, derived: false })
    expect(tickRow(catalog, sel, 'work_files:workspace:ws1')).toEqual(sel)
  })
})

describe('tick events, Everything (B7U-11 table)', () => {
  it('root-eligible: untick adds it to exclude, retick removes it, never a root', () => {
    let sel = untickRow(CATALOG, start({ scope: 'everything' }), 'skill:pdf')
    expect(ticked(sel, 'skill:pdf')).toBe(false)
    // The unavailable agent is excluded alongside the skill.
    expect(requestWithSortedExclusions(sel)).toEqual({
      scope: 'everything', agent_ids: [], exclude: [{ type: 'agent', id: 'unavailable' }, { type: 'skill', id: 'pdf' }],
    })
    sel = tickRow(CATALOG, sel, 'skill:pdf')
    // Adding the skill back does not restore the unavailable agent.
    expect(toRequest(CATALOG, sel)).toEqual({ scope: 'everything', agent_ids: [], exclude: [{ type: 'agent', id: 'unavailable' }] })
  })

  it('a row another row requires is still excluded when unticked', () => {
    const sel = untickRow(CATALOG, start({ scope: 'everything' }), 'mcp_server:files')
    expect(ticked(sel, 'mcp_server:files')).toBe(false)
    // Keep the unavailable agent and the explicitly excluded dependency.
    expect(requestWithSortedExclusions(sel).exclude).toEqual([{ type: 'agent', id: 'unavailable' }, { type: 'mcp_server', id: 'files' }])
  })

  it('an owned row unticked is excluded, with the owned parts given explicitly', () => {
    const sel = untickRow(CATALOG, start({ scope: 'everything' }), 'agent_memory:agent:writer')
    expect(ticked(sel, 'agent_memory:agent:writer')).toBe(false)
    expect(requestWithSortedExclusions(sel)).toEqual({
      scope: 'everything',
      agent_ids: [],
      // Exclude the unavailable agent as well as this memory.
      exclude: [{ type: 'agent', id: 'unavailable' }, { type: 'agent_memory', id: 'agent:writer' }],
      types: ['memory', 'knowledge', 'files'],
    })
  })

  it('every Knowledge row unticked: knowledge is not sent at all', () => {
    const sel = untickRow(CATALOG, start({ scope: 'everything' }), 'knowledge:workspace:ws1')
    // Removing a kind does not restore the unavailable agent.
    expect(toRequest(CATALOG, sel)).toEqual({ scope: 'everything', agent_ids: [], exclude: [{ type: 'agent', id: 'unavailable' }], types: ['memory', 'files'] })
  })

  it('owner excluded: its owned rows are unticked and disabled, their choices dropped', () => {
    let sel = untickRow(CATALOG, start({ scope: 'everything' }), 'agent_memory:agent:writer')
    sel = untickRow(CATALOG, sel, 'agent:writer')
    expect(rowState(CATALOG, sel, 'agent_memory:agent:writer')).toEqual({ ticked: false, disabled: true, derived: false })
    // Both agents are excluded, but no redundant child exclusion remains.
    expect(requestWithSortedExclusions(sel)).toEqual({
      scope: 'everything', agent_ids: [], exclude: [{ type: 'agent', id: 'unavailable' }, { type: 'agent', id: 'writer' }],
    })
  })

  it('everything unticked: Export is off', () => {
    let sel = start({ scope: 'everything' })
    for (const ref of ROOT_ELIGIBLE) sel = untickRow(CATALOG, sel, ref)
    expect(canExport(CATALOG, sel)).toBe(false)
  })
})

describe('tick events, Pick (B7U-11 table)', () => {
  it('ticking a root-eligible row makes it a root; its exportable requires become derived', () => {
    const sel = tickRow(CATALOG, start({ scope: 'pick' }), 'agent:helper')
    expect(rowState(CATALOG, sel, 'agent:helper')).toEqual({ ticked: true, disabled: false, derived: false })
    expect(rowState(CATALOG, sel, 'skill:pdf')).toEqual({ ticked: true, disabled: false, derived: true })
    expect(canExport(CATALOG, sel)).toBe(true)
    expect(toRequest(CATALOG, sel)).toEqual({ scope: 'pick', agent_ids: ['helper'], roots: [], exclude: [], types: ['memory'] })
  })

  it('unticking an explicit root that is still derived keeps it ticked with its reason, not excluded', () => {
    let sel = tickRow(CATALOG, start({ scope: 'pick' }), 'skill:pdf')
    sel = tickRow(CATALOG, sel, 'agent:helper')
    sel = untickRow(CATALOG, sel, 'skill:pdf')
    expect(rowState(CATALOG, sel, 'skill:pdf')).toEqual({ ticked: true, disabled: false, derived: true })
    expect(toRequest(CATALOG, sel)).toEqual({ scope: 'pick', agent_ids: ['helper'], roots: [], exclude: [], types: ['memory'] })
  })

  it('unticking a root that is not derived removes it and the derived rows no other root requires', () => {
    let sel = tickRow(CATALOG, start({ scope: 'pick' }), 'agent:writer')
    sel = tickRow(CATALOG, sel, 'agent:helper')
    sel = untickRow(CATALOG, sel, 'agent:writer')
    expect(ticked(sel, 'agent:writer')).toBe(false)
    expect(ticked(sel, 'mcp_server:files')).toBe(false)
    expect(ticked(sel, 'skill:pdf')).toBe(true)
  })

  it('unticking a derived-only row excludes it; a retick makes it a root that survives its origin', () => {
    let sel = tickRow(CATALOG, start({ scope: 'pick' }), 'agent:writer')
    sel = untickRow(CATALOG, sel, 'mcp_server:files')
    expect(ticked(sel, 'mcp_server:files')).toBe(false)
    expect(toRequest(CATALOG, sel).exclude).toEqual([{ type: 'mcp_server', id: 'files' }])
    sel = tickRow(CATALOG, sel, 'mcp_server:files')
    expect(toRequest(CATALOG, sel)).toEqual({
      scope: 'pick',
      agent_ids: ['writer'],
      roots: [{ type: 'mcp_server', id: 'files' }],
      exclude: [],
      types: ['memory'],
    })
    sel = untickRow(CATALOG, sel, 'agent:writer')
    expect(ticked(sel, 'mcp_server:files')).toBe(true)
  })

  it('cleanup before sending: an exclusion outside the remaining closure is dropped', () => {
    let sel = tickRow(CATALOG, start({ scope: 'pick' }), 'agent:writer')
    sel = untickRow(CATALOG, sel, 'mcp_server:files')
    sel = untickRow(CATALOG, sel, 'agent:writer')
    sel = tickRow(CATALOG, sel, 'skill:csv')
    expect(toRequest(CATALOG, sel)).toEqual({ scope: 'pick', agent_ids: [], roots: [{ type: 'skill', id: 'csv' }], exclude: [], types: [] })
  })

  it('a row that cannot be exported never ticks', () => {
    const sel = tickRow(CATALOG, start({ scope: 'pick' }), 'agent:unavailable')
    expect(rowState(CATALOG, sel, 'agent:unavailable')).toEqual({ ticked: false, disabled: true, derived: false })
    expect(canExport(CATALOG, sel)).toBe(false)
  })
})

// The tree as label lines, two spaces per level, for readable expectations.
function outline(nodes: TreeNode[], depth = 0): string[] {
  return nodes.flatMap((n) => [`${'  '.repeat(depth)}${n.label}${n.ref ? ` [${n.ref}]` : ''}`, ...outline(n.children, depth + 1)])
}

describe('the pick list tree (founder v2.2 feedback, CA ruling 54)', () => {
  it('workspaces first with their agents (each with what it uses and its Memory) and their own parts; then agents in no workspace; then each other kind on its own', () => {
    expect(outline(buildTree(CATALOG))).toEqual([
      'Marketing [workspace:ws1]',
      '  Writer [agent:writer]',
      '    pdf [skill:pdf]',
      '    files [mcp_server:files]',
      '    Memory [agent_memory:agent:writer]',
      '  Shared notes [workspace_memory:workspace:ws1]',
      '  Knowledge [knowledge:workspace:ws1]',
      '  Work files [work_files:workspace:ws1]',
      'Not in a workspace',
      '  Helper [agent:helper]',
      '    pdf [skill:pdf]',
      '    Memory [agent_memory:agent:helper]',
      '  Unavailable writer [agent:unavailable]',
      'Skills',
      '  pdf [skill:pdf]',
      '  csv [skill:csv]',
      'MCP servers',
      '  files [mcp_server:files]',
    ])
  })

  it('a row that cannot be exported carries its reason', () => {
    const unavailable = buildTree(CATALOG)[1].children.find((n) => n.ref === 'agent:unavailable')
    expect(unavailable?.reason).toBe('This agent has no prompt, so it cannot be exported.')
  })

  it('a heading group is unchecked, mixed or checked from its rows; ticking it ticks every row, unticking unticks them', () => {
    const skills = buildTree(CATALOG).find((n) => n.label === 'Skills') as TreeNode
    let sel = start({ scope: 'pick' })
    expect(groupState(CATALOG, sel, skills)).toBe('unchecked')
    sel = tickRow(CATALOG, sel, 'skill:pdf')
    expect(groupState(CATALOG, sel, skills)).toBe('mixed')
    sel = tickGroup(CATALOG, sel, skills)
    expect(groupState(CATALOG, sel, skills)).toBe('checked')
    expect(toRequest(CATALOG, sel).roots).toEqual([{ type: 'skill', id: 'pdf' }, { type: 'skill', id: 'csv' }])
    sel = untickGroup(CATALOG, sel, skills)
    expect(tickedSet(sel)).toEqual([])
  })

  it('a heading group ignores rows that cannot be exported', () => {
    const noWorkspace = buildTree(CATALOG).find((n) => n.label === 'Not in a workspace') as TreeNode
    const sel = tickGroup(CATALOG, start({ scope: 'pick' }), noWorkspace)
    expect(groupState(CATALOG, sel, noWorkspace)).toBe('checked')
    expect(ticked(sel, 'agent:omnipus')).toBe(false)
    expect(ticked(sel, 'agent:unavailable')).toBe(false)
  })

  it('search keeps the matching rows with the groups above them, ignoring letter case', () => {
    expect(outline(filterTree(buildTree(CATALOG), 'PDF'))).toEqual([
      'Marketing [workspace:ws1]',
      '  Writer [agent:writer]',
      '    pdf [skill:pdf]',
      'Not in a workspace',
      '  Helper [agent:helper]',
      '    pdf [skill:pdf]',
      'Skills',
      '  pdf [skill:pdf]',
    ])
  })

  it('a matching row keeps everything under it', () => {
    expect(outline(filterTree(buildTree(CATALOG), 'helper'))).toEqual([
      'Not in a workspace',
      '  Helper [agent:helper]',
      '    pdf [skill:pdf]',
      '    Memory [agent_memory:agent:helper]',
    ])
  })

  it('no match leaves no row; an empty search leaves the tree as it is', () => {
    const tree = buildTree(CATALOG)
    expect(filterTree(tree, 'zzz')).toEqual([])
    expect(filterTree(tree, '  ')).toEqual(tree)
  })
})

// ---- Step 3 additions: memory rows, kind tags and counts (CA ruling 56,
// BE1's catalog review /workspace/logs/1094/be1/catalog-for-tree.md) ----
//
// - The catalog has no memory rows yet (B5 Catalog is none). The page gives
//   every exportable owner of a kind in options[memory].owner_kinds one
//   Memory row: ref {type: the kinds[] row with include_option memory, id:
//   the owner row's ref}.
// - When the person unticks an owner, an exclusion of that owner's memory is
//   dropped (the resolver refuses exclude_not_in_selection otherwise).
// - Rows are labelled by kind where the name alone is unclear (a work-root
//   knowledge base vs Work files; a skill or MCP server under an agent).
// - Every group shows "N of M": ticked rows of M exportable rows, each once.

const NO_MEMORY_ROWS: PackageCatalog = {
  ...CATALOG,
  items: CATALOG.items.filter((i) => i.owner === undefined || !i.kind.endsWith('memory')),
}

describe('memory rows the catalog does not list (CA ruling 56, BE1 review)', () => {
  it('every exportable agent and workspace gets one Memory row: {type: agent_memory, id: <owner ref>}', () => {
    const cat = withMemoryRows(NO_MEMORY_ROWS)
    const memory = cat.items.filter((i) => i.kind === 'agent_memory')
    expect(memory.map((i) => [i.ref, i.id, i.owner, i.name, i.exportable])).toEqual([
      ['agent_memory:agent:writer', 'agent:writer', 'agent:writer', 'Memory', true],
      ['agent_memory:agent:helper', 'agent:helper', 'agent:helper', 'Memory', true],
      ['agent_memory:workspace:ws1', 'workspace:ws1', 'workspace:ws1', 'Memory', true],
    ])
  })

  it('a catalog that already lists the owners memory rows is left as it is', () => {
    expect(withMemoryRows(CATALOG)).toEqual(CATALOG)
  })

  it('one agents Memory unticked: the request excludes {type: agent_memory, id: agent:<id>}', () => {
    const cat = withMemoryRows(NO_MEMORY_ROWS)
    let sel = startSelection(cat, { preselect: 'agent:writer' }).selection
    sel = tickRow(cat, sel, 'agent:helper')
    sel = untickRow(cat, sel, 'agent_memory:agent:writer')
    expect(toRequest(cat, sel)).toEqual({
      scope: 'pick',
      agent_ids: ['writer', 'helper'],
      roots: [],
      exclude: [{ type: 'agent_memory', id: 'agent:writer' }],
      types: ['memory'],
    })
  })

  it('Pick: unticking the owner drops its memory exclusion (no exclude_not_in_selection)', () => {
    const cat = withMemoryRows(NO_MEMORY_ROWS)
    let sel = startSelection(cat, { preselect: 'agent:writer' }).selection
    sel = tickRow(cat, sel, 'agent:helper')
    sel = untickRow(cat, sel, 'agent_memory:agent:writer')
    sel = untickRow(cat, sel, 'agent:writer')
    expect(toRequest(cat, sel)).toEqual({ scope: 'pick', agent_ids: ['helper'], roots: [], exclude: [], types: ['memory'] })
    sel = tickRow(cat, sel, 'agent:writer')
    expect(rowState(cat, sel, 'agent_memory:agent:writer').ticked).toBe(true)
  })

  it('Everything: unticking the owner drops its memory exclusion', () => {
    const cat = withMemoryRows(NO_MEMORY_ROWS)
    let sel = startSelection(cat, { scope: 'everything' }).selection
    sel = untickRow(cat, sel, 'agent_memory:agent:helper')
    sel = untickRow(cat, sel, 'agent:helper')
    expect(toRequest(cat, sel).exclude).toEqual([{ type: 'agent', id: 'helper' }, { type: 'agent', id: 'unavailable' }])
  })
})

describe('kind tags and group counts (wireframe v2.3 screen 2, BE1 review)', () => {
  it('under an agent, a skill and an MCP server carry their kind; Memory does not', () => {
    const writer = buildTree(CATALOG)[0].children[0]
    expect(writer.children.map((n) => [n.label, n.tag])).toEqual([
      ['pdf', 'Skill'],
      ['files', 'MCP server'],
      ['Memory', undefined],
    ])
  })

  it('a workspace part whose name is not its kind carries the kind (work-root knowledge vs Work files)', () => {
    const cat: PackageCatalog = {
      ...CATALOG,
      items: CATALOG.items.map((i) =>
        i.ref === 'knowledge:workspace:ws1'
          ? { ...i, name: 'Work folder of Marketing' }
          : i.ref === 'work_files:workspace:ws1'
            ? { ...i, name: 'Work files of Marketing' }
            : i,
      ),
    }
    const parts = buildTree(cat)[0].children.slice(1)
    expect(parts.map((n) => [n.label, n.tag])).toEqual([
      ['Shared notes', undefined],
      ['Work folder of Marketing', 'Knowledge'],
      ['Work files of Marketing', 'Work files'],
    ])
  })

  it('rows in the Skills and MCP servers groups carry no kind tag', () => {
    const tree = buildTree(CATALOG)
    expect(tree[2].children.map((n) => n.tag)).toEqual([undefined, undefined])
  })

  it('counts: ticked of exportable rows, each row once even when it shows twice', () => {
    const sel = start({ preselect: 'agent:writer' })
    const tree = buildTree(CATALOG)
    expect(countRows(CATALOG, sel, tree)).toEqual({ on: 4, of: 11 })
    expect(countRows(CATALOG, sel, [tree[2]])).toEqual({ on: 1, of: 2 })
    expect(countRows(CATALOG, sel, [tree[1]])).toEqual({ on: 1, of: 3 })
    expect(countRows(CATALOG, start(), tree)).toEqual({ on: 0, of: 11 })
  })
})
