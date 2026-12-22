// FE1 tests for the one icon map of the export and import rows (epic #1094 step 4).
//
// Oracle, never the code:
// - The kinds: the contract's element type text (contracts/openapi.yaml,
//   PackageManifest element `type`): top-level agent, skill, connector,
//   workspace; owned agent_memory, work_files, knowledge.
// - The icons: founder 4 Dec 2026 08:21Z ("icons per type ... reuse the icons
//   already used elsewhere"), recorded in decisions/2026-12-04-founder-export-
//   wireframe-b-final.md, and the table /workspace/logs/1094/fe1/icons-per-type.md,
//   where each icon is the one release/v0.1.1 already shows for that thing:
//   Buildings (Sidebar workspace rows), Robot (System agents, the default agent
//   figure), PuzzlePiece (Skills & Tools), HardDrives (the MCP Servers tab),
//   Brain (the agent Memory switch, Settings Memory & recap), Books (knowledge
//   bases in the Library), FolderOpen (the Library entry).
// - The kind is an open string (contract): a kind this build does not know
//   gets no icon, and the row still shows its words.
import { describe, it, expect } from 'vitest'
import { Books, Brain, Buildings, FolderOpen, HardDrives, PlugsConnected, PuzzlePiece, Robot } from '@phosphor-icons/react'
import { itemTypeIcon } from '../itemTypeIcon'

describe('itemTypeIcon: one icon per catalog kind, the icon the app already uses', () => {
  it.each([
    ['workspace', Buildings],
    ['agent', Robot],
    ['skill', PuzzlePiece],
    ['connector', HardDrives],
    ['agent_memory', Brain],
    ['knowledge', Books],
    ['work_files', FolderOpen],
  ] as const)('%s', (kind, icon) => {
    expect(itemTypeIcon(kind)).toBe(icon)
  })

  it('every kind the contract names has an icon', () => {
    const contractKinds = ['agent', 'skill', 'connector', 'workspace', 'agent_memory', 'work_files', 'knowledge']
    expect(contractKinds.filter((k) => itemTypeIcon(k) === undefined)).toEqual([])
  })

  it('an MCP server is not drawn with the Connectors (chat channels) icon', () => {
    expect(itemTypeIcon('connector')).not.toBe(PlugsConnected)
  })

  it('a kind this build does not know gets no icon (kind is an open string)', () => {
    expect(itemTypeIcon('future-widget')).toBeUndefined()
    expect(itemTypeIcon('')).toBeUndefined()
  })

  it('a key of the plain object prototype is not mistaken for a kind', () => {
    expect(itemTypeIcon('toString')).toBeUndefined()
    expect(itemTypeIcon('constructor')).toBeUndefined()
  })
})
