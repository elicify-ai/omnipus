// FE1 tests for the Chosen list rules of the export picker, version B (#1094 step 4).
// Pure module: exportChosen.ts, built on the selection rules in exportSelection.ts.
//
// Oracle, never the code:
// - Wireframe v2.6, version B, approved by the founder 4 Dec 2026 09:49Z
//   (decisions/2026-12-04-founder-export-wireframe-b-final.md; Q1 A, Q2 A):
//   "Add to export" adds items to a Chosen list; each chosen item lists what
//   comes with it (its own parts, then what it uses; a workspace's agents with
//   their own parts one level deeper); every row has a remove button; a removed
//   part moves to "Left out" with "Add back"; the count line reads "N chosen,
//   and M that come with them: T items go into the file"; the search shows
//   "Already chosen" and "Comes with X"; an agent shows "in <workspace>".
// - Founder 06:30Z and Q2 A: the memory row is "Agent memory" under an agent
//   and "Shared memory" under a workspace, sentence case.
// - CA ruling 68 (1): one export takes at most 500 chosen items (roots
//   maxItems 500); adding stops there.
// - CA ruling 68 (3) and ruling 54: "comes with" comes from the catalog's
//   requires and owner fields; a workspace's members are its requires.
// - Contract PackageExportPlanRequest: roots and exclude are {type, id}.
import { describe, expect, it } from 'vitest'
import type { PackageCatalog } from '@/lib/api/packages'
import type { ExportSelection } from '../exportSelection'
import { toRequest } from '../exportSelection'
import {
  MAX_CHOSEN,
  addBack,
  addChosen,
  chosenParts,
  fileCount,
  leaveOut,
  partName,
  removeChosen,
  roomLeft,
  searchHits,
} from '../exportChosen'

type Item = PackageCatalog['items'][number]

function item(ref: string, name: string, extra: Partial<Item> = {}): Item {
  const at = ref.indexOf(':')
  return { ref, kind: ref.slice(0, at), id: ref.slice(at + 1), name, exportable: true, requires: [], ...extra }
}

// The kinds as the server registers them (pkg/omnpkg kind_*.go at 305def82d).
const CATALOG = {
  scopes: [
    { scope: 'pick', label: 'Pick items', available: true },
    { scope: 'everything', label: 'Everything', available: true, default_types: ['memory', 'knowledge', 'files'] },
  ],
  kinds: [
    { kind: 'agent', label_one: 'agent', label_many: 'Agents', available: true, root_eligible: true },
    { kind: 'skill', label_one: 'skill', label_many: 'Skills', available: true, root_eligible: true },
    { kind: 'connector', label_one: 'MCP server', label_many: 'MCP servers', available: true, root_eligible: true },
    { kind: 'workspace', label_one: 'workspace', label_many: 'Workspaces', available: true, root_eligible: true },
    { kind: 'agent_memory', label_one: 'memory', label_many: 'Memory', available: true, include_option: 'memory' },
    { kind: 'knowledge', label_one: 'knowledge base', label_many: 'Knowledge', available: true, include_option: 'knowledge' },
    { kind: 'work_files', label_one: 'work files', label_many: 'Work files', available: true, include_option: 'files' },
  ],
  options: [
    { type: 'memory', label: 'Memory', available: true, owner_kinds: ['agent', 'workspace'] },
    { type: 'knowledge', label: 'Knowledge', available: true, owner_kinds: ['workspace'] },
    { type: 'files', label: 'Work files', available: true, owner_kinds: ['workspace'] },
  ],
  items: [
    item('workspace:research', 'Research', { requires: ['agent:planner'] }),
    item('workspace:main', 'Main workspace', { requires: ['agent:researcher', 'agent:writer'] }),
    item('agent:researcher', 'Researcher', { agent_kind: 'main', requires: ['skill:pdf', 'connector:github'] }),
    item('agent:writer', 'Writer', { agent_kind: 'worker', requires: ['skill:pdf'] }),
    item('agent:planner', 'Planner', { agent_kind: 'main', requires: ['skill:scraper', 'connector:db'] }),
    // CA 194: built-ins are absent; retain the listed nonexportable class with an own agent.
    item('agent:unavailable', 'Unavailable writer', { agent_kind: 'main', exportable: false, reason: 'This agent has no prompt, so it cannot be exported.' }),
    item('skill:pdf', 'summarise-pdf'),
    item('skill:scraper', 'old-scraper'),
    item('connector:github', 'github-tools'),
    item('connector:db', 'db-bridge'),
    item('agent_memory:agent:researcher', 'memory', { owner: 'agent:researcher' }),
    item('agent_memory:agent:writer', 'memory', { owner: 'agent:writer' }),
    item('agent_memory:agent:planner', 'memory', { owner: 'agent:planner' }),
    item('agent_memory:workspace:research', 'memory', { owner: 'workspace:research' }),
    item('knowledge:research/kb', 'Knowledge', { owner: 'workspace:research' }),
    item('work_files:research/root', 'Work files', { owner: 'workspace:research' }),
  ],
} as unknown as PackageCatalog

const empty: ExportSelection = { scope: 'pick', roots: [], exclude: [], owned: {} }
const pick = (roots: string[], extra: Partial<ExportSelection> = {}): ExportSelection => ({ ...empty, roots, ...extra })
const names = (parts: ReturnType<typeof chosenParts>) => parts.map((p) => `${'  '.repeat(p.depth)}${p.name}`)

describe('partName: the memory rows carry the founder names', () => {
  it('memory under an agent is "Agent memory"', () => {
    expect(partName(CATALOG, CATALOG.items.find((i) => i.ref === 'agent_memory:agent:researcher') as Item)).toBe('Agent memory')
  })
  it('memory under a workspace is "Shared memory" (sentence case)', () => {
    expect(partName(CATALOG, CATALOG.items.find((i) => i.ref === 'agent_memory:workspace:research') as Item)).toBe('Shared memory')
  })
  it('any other item keeps its own name', () => {
    expect(partName(CATALOG, CATALOG.items.find((i) => i.ref === 'skill:pdf') as Item)).toBe('summarise-pdf')
    expect(partName(CATALOG, CATALOG.items.find((i) => i.ref === 'work_files:research/root') as Item)).toBe('Work files')
  })
})

describe('chosenParts: what comes with a chosen item', () => {
  it('an agent: its Agent memory, then the skills and MCP servers it uses', () => {
    expect(names(chosenParts(CATALOG, pick(['agent:researcher']), 'agent:researcher'))).toEqual(['Agent memory', 'summarise-pdf', 'github-tools'])
  })

  it('a workspace: its own parts, then each agent with that agent\'s parts one level deeper', () => {
    expect(names(chosenParts(CATALOG, pick(['workspace:research']), 'workspace:research'))).toEqual([
      'Shared memory',
      'Knowledge',
      'Work files',
      'Planner',
      '  Agent memory',
      '  old-scraper',
      '  db-bridge',
    ])
  })

  it('every part carries its kind, its owner name and whether it goes into the file', () => {
    const parts = chosenParts(CATALOG, pick(['agent:researcher']), 'agent:researcher')
    expect(parts[1]).toEqual({ ref: 'skill:pdf', name: 'summarise-pdf', kind: 'skill', depth: 0, ownerName: 'Researcher', inFile: true })
  })

  it('a part left out stays listed, not in the file', () => {
    const sel = leaveOut(CATALOG, pick(['agent:researcher']), 'skill:pdf')
    const pdf = chosenParts(CATALOG, sel, 'agent:researcher').find((p) => p.ref === 'skill:pdf')
    expect(pdf?.inFile).toBe(false)
  })

  it('an agent left out of a workspace hides its own parts', () => {
    const sel = leaveOut(CATALOG, pick(['workspace:research']), 'agent:planner')
    expect(names(chosenParts(CATALOG, sel, 'workspace:research'))).toEqual(['Shared memory', 'Knowledge', 'Work files', 'Planner'])
  })

  it('an item that cannot be exported does not come with anything', () => {
    expect(chosenParts(CATALOG, pick(['agent:omnipus']), 'agent:omnipus')).toEqual([])
    expect(chosenParts(CATALOG, pick(['agent:unavailable']), 'agent:unavailable')).toEqual([])
  })
})

describe('leaveOut and addBack: a part, not the whole item', () => {
  it('leaving out a skill excludes it in the request and keeps the agent', () => {
    const req = toRequest(CATALOG, leaveOut(CATALOG, pick(['agent:researcher']), 'skill:pdf'))
    expect(req.agent_ids).toEqual(['researcher'])
    expect(req.exclude).toEqual([{ type: 'skill', id: 'pdf' }])
  })

  it('leaving out the workspace work files excludes that part only', () => {
    const req = toRequest(CATALOG, leaveOut(CATALOG, pick(['workspace:research'], { owned: { 'work_files:research/root': true, 'knowledge:research/kb': true, 'agent_memory:workspace:research': true } }), 'work_files:research/root'))
    // Its only work-files part left out: the files part is not sent at all; knowledge and memory still are.
    expect(req.roots).toEqual([{ type: 'workspace', id: 'research' }])
    expect(req.types).toEqual(['memory', 'knowledge'])
    expect(req.exclude).not.toContainEqual({ type: 'knowledge', id: 'research/kb' })
  })

  it('Add back undoes a leave-out exactly, without making the part a chosen item', () => {
    const start = pick(['agent:researcher'])
    const back = addBack(CATALOG, leaveOut(CATALOG, start, 'skill:pdf'), 'skill:pdf')
    expect(back.roots).toEqual(['agent:researcher'])
    expect(toRequest(CATALOG, back)).toEqual(toRequest(CATALOG, start))
  })

  it('Add back of an owned part ticks it again', () => {
    const start = pick(['agent:researcher'])
    const back = addBack(CATALOG, leaveOut(CATALOG, start, 'agent_memory:agent:researcher'), 'agent_memory:agent:researcher')
    expect(chosenParts(CATALOG, back, 'agent:researcher')[0].inFile).toBe(true)
  })
})

describe('addChosen, removeChosen and the 500 limit (ruling 68)', () => {
  it('adds in order, once each', () => {
    const sel = addChosen(CATALOG, pick(['agent:researcher']), ['workspace:research', 'agent:researcher'])
    expect(sel.roots).toEqual(['agent:researcher', 'workspace:research'])
  })

  it('never adds an item that cannot be exported or an owned part', () => {
    const sel = addChosen(CATALOG, empty, ['agent:omnipus', 'agent:unavailable', 'work_files:research/root', 'skill:none'])
    expect(sel.roots).toEqual([])
  })

  it('MAX_CHOSEN is 500', () => {
    expect(MAX_CHOSEN).toBe(500)
  })

  it('roomLeft counts down from 500', () => {
    expect(roomLeft(empty)).toBe(500)
    expect(roomLeft(pick(Array.from({ length: 498 }, (_, i) => `skill:s${i}`)))).toBe(2)
  })

  it('adding more than the room left adds nothing', () => {
    const full = pick(Array.from({ length: 499 }, (_, i) => `skill:s${i}`))
    expect(addChosen(CATALOG, full, ['skill:pdf', 'skill:scraper'])).toBe(full)
  })

  it('adding exactly the room left is allowed', () => {
    const almost = pick(Array.from({ length: 499 }, (_, i) => `skill:s${i}`))
    expect(addChosen(CATALOG, almost, ['skill:pdf']).roots).toHaveLength(500)
  })

  it('removing a chosen item drops it and the choices for its parts', () => {
    const sel = removeChosen(CATALOG, pick(['workspace:research', 'agent:researcher'], { owned: { 'work_files:research/root': false } }), 'workspace:research')
    expect(sel.roots).toEqual(['agent:researcher'])
    expect(sel.owned).toEqual({})
  })
})

describe('fileCount: the number on the count line and the Export button', () => {
  it('an agent with its memory, one skill and one MCP server is 4 items', () => {
    expect(fileCount(CATALOG, pick(['agent:researcher']))).toBe(4)
  })

  it('a part left out is not counted', () => {
    expect(fileCount(CATALOG, leaveOut(CATALOG, pick(['agent:researcher']), 'skill:pdf'))).toBe(3)
  })

  it('an item that comes with two chosen items counts once', () => {
    expect(fileCount(CATALOG, pick(['agent:researcher', 'agent:writer']))).toBe(6)
  })

  it('nothing chosen is 0', () => {
    expect(fileCount(CATALOG, empty)).toBe(0)
  })
})

describe('searchHits: the Add to export dialog', () => {
  it('finds exportable items of every kind by part of the name, any case', () => {
    expect(searchHits(CATALOG, empty, 'RES', 'all').map((h) => h.name)).toEqual(['Research', 'Researcher'])
  })

  it('the kind filter keeps one kind', () => {
    expect(searchHits(CATALOG, empty, '', 'connector').map((h) => h.name)).toEqual(['github-tools', 'db-bridge'])
  })

  it('never offers an owned part or an item that cannot be exported', () => {
    const all = searchHits(CATALOG, empty, '', 'all').map((h) => h.ref)
    expect(all).not.toContain('agent:omnipus')
    expect(all).not.toContain('agent:unavailable')
    expect(all.some((r) => r.startsWith('work_files:') || r.startsWith('agent_memory:') || r.startsWith('knowledge:'))).toBe(false)
  })

  it('an agent says which workspace it is in', () => {
    expect(searchHits(CATALOG, empty, 'planner', 'all')[0].where).toBe('Research')
  })

  it('a chosen item is "chosen", an item that comes with one names it, the rest are free', () => {
    const hits = searchHits(CATALOG, pick(['workspace:research']), '', 'all')
    const by = (ref: string) => hits.find((h) => h.ref === ref)?.status
    expect(by('workspace:research')).toEqual({ state: 'chosen' })
    expect(by('agent:planner')).toEqual({ state: 'comes_with', with: 'Research' })
    expect(by('skill:scraper')).toEqual({ state: 'comes_with', with: 'Research' })
    expect(by('skill:pdf')).toEqual({ state: 'free' })
  })

  it('no match is an empty list', () => {
    expect(searchHits(CATALOG, empty, 'zzz', 'all')).toEqual([])
  })
})
