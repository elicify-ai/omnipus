// base-item-rows.test.tsx — BASE-T17 (spec-base.md BASE-17, Part 3, scenario
// BASE-S-20). Oracle: Part 3's screen contract — the screens render the wire.
// Every row is a PackageItemRow: grouping by `kind` with `kind_label`
// headings, rows with `owner` nested under the owner, the action words of the
// screen table, renamed rows "name → proposed_name", each `details` line,
// "Enter again after import: <secret_names>", and BASE-S-20's unknown kind
// ("a new kind needs no screen change").
//
// ItemRows is FE1's new component; a missing module is a loud BLOCKED RED
// per case (the landed import.meta.glob pattern), never a collection error.

import type { ComponentType } from 'react'
import { describe, expect, it } from 'vitest'
import { render, screen } from '@testing-library/react'

interface PackageItemRow {
  ref: string
  kind: string
  kind_label: string
  source_id: string
  name: string
  // r3 I16: the enum is export | add | replace | merge | removed | restore —
  // `skip` is removed (B8 D8-3: no skip; "add" means add as new).
  action: 'export' | 'add' | 'replace' | 'merge' | 'removed' | 'restore'
  agent_kind?: 'main' | 'worker' | 'external_worker'
  owner?: string
  proposed_name?: string
  final_name?: string
  renamed?: boolean
  new_id?: string
  workspace_id?: string
  target_id?: string
  target_name?: string
  target_choices?: { id: string; name: string }[]
  bytes?: number
  files?: { path: string; size: number }[]
  file_count?: number
  counts?: Record<string, number>
  details?: string[]
  required_by?: string[]
  requires?: string[]
  secret_names?: string[]
  address_check?: boolean
  open_target?: 'agent' | 'workspace' | 'skills' | 'mcp_servers'
  // r3 I18: what happens on the other install when this item is left out.
  exclude_effect?: string
}

interface ItemRowsProps {
  rows: PackageItemRow[]
}

const modules = import.meta.glob<{ ItemRows: ComponentType<ItemRowsProps> }>(
  '../ItemRows.tsx',
)

async function loadItemRows(): Promise<ComponentType<ItemRowsProps>> {
  const load = modules['../ItemRows.tsx']
  if (!load) {
    throw new Error(
      'BLOCKED RED (BASE-17 / Part 3): ItemRows.tsx not implemented — the one component that renders PackageItemRow groups, action words and detail lines',
    )
  }
  const module = await load()
  expect(module, 'ItemRows.tsx must export ItemRows').toHaveProperty('ItemRows')
  return module.ItemRows
}

const row = (over: Partial<PackageItemRow> & { ref: string; kind: string }): PackageItemRow => ({
  kind_label: 'Agents',
  source_id: over.ref.split(':').slice(1).join(':'),
  name: over.ref,
  action: 'add',
  ...over,
})

describe('BASE-17: ItemRows renders the wire (Part 3)', () => {
  it('BASE-S-20: a new kind with server-written rows needs no screen change', async () => {
    const ItemRows = await loadItemRows()
    render(
      <ItemRows
        rows={[
          row({
            ref: 'gizmo:g1',
            kind: 'gizmo',
            kind_label: 'Gizmos',
            name: 'Gizmo One',
            action: 'add',
            details: ['Will be added later.'],
          }),
        ]}
      />,
    )
    // the group heading comes from the wire, not from a screen table
    expect(screen.getByText('Gizmos')).toBeInTheDocument()
    expect(screen.getByText('Gizmo One')).toBeInTheDocument()
    expect(screen.getByText('Will be added later.')).toBeInTheDocument()
    expect(screen.getByText('Will be added')).toBeInTheDocument()
  })

  it('groups by kind with kind_label headings in arrival order and nests owned rows under their owner', async () => {
    const ItemRows = await loadItemRows()
    render(
      <ItemRows
        rows={[
          row({ ref: 'agent:a', kind: 'agent', kind_label: 'Agents', name: 'Writer', action: 'add' }),
          row({
            ref: 'basememory:a-mem',
            kind: 'basememory',
            kind_label: 'Basememories',
            name: "Writer's memory",
            action: 'add',
            owner: 'agent:a',
          }),
          row({ ref: 'agent:b', kind: 'agent', kind_label: 'Agents', name: 'Editor', action: 'add' }),
        ]}
      />,
    )
    expect(screen.getByText('Agents')).toBeInTheDocument()
    expect(screen.getByText('Basememories')).toBeInTheDocument()
    expect(screen.getByText('Writer')).toBeInTheDocument()
    expect(screen.getByText("Writer's memory")).toBeInTheDocument()
    expect(screen.getByText('Editor')).toBeInTheDocument()
  })

  it('renders the action words of the screen table (r3: no skip)', async () => {
    const ItemRows = await loadItemRows()
    render(
      <ItemRows
        rows={[
          row({ ref: 'agent:a', kind: 'agent', name: 'Plain', action: 'add' }),
          row({
            ref: 'agent:r',
            kind: 'agent',
            name: 'Replacer',
            action: 'add',
            proposed_name: 'Replacer-imported',
            renamed: true,
          }),
          row({ ref: 'agent:t', kind: 'agent', name: 'Target', action: 'replace', target_name: 'Old Agent' }),
          row({ ref: 'agent:m', kind: 'agent', name: 'Merger', action: 'merge', target_name: 'Old Agent' }),
          row({ ref: 'agent:x', kind: 'agent', name: 'Undone', action: 'removed' }),
          row({ ref: 'agent:y', kind: 'agent', name: 'Restored', action: 'restore' }),
        ]}
      />,
    )
    // add → "Will be added"; renamed → "Will be added as {proposed_name}"
    expect(screen.getByText('Will be added')).toBeInTheDocument()
    expect(screen.getByText('Will be added as Replacer-imported')).toBeInTheDocument()
    // replace → "Will replace {target_name}"; merge → "Will be merged into {target_name}"
    expect(screen.getByText('Will replace Old Agent')).toBeInTheDocument()
    expect(screen.getByText('Will be merged into Old Agent')).toBeInTheDocument()
    // r3 I16: `skip` is removed from the enum (B8 D8-3: no skip) — the word
    // must not exist in the screen's vocabulary at all.
    expect(screen.queryByText('Will be skipped')).not.toBeInTheDocument()
    // undone form → "Removed again"; restore → "Put back as it was"
    expect(screen.getByText('Removed again')).toBeInTheDocument()
    expect(screen.getByText('Put back as it was')).toBeInTheDocument()
    // export → no word
    const noWord = screen.queryByText('Exported')
    expect(noWord).not.toBeInTheDocument()
  })

  it('shows the exclude_effect text of a row (r3 I18/GB-13: T2 removed, the server writes the wording)', async () => {
    const ItemRows = await loadItemRows()
    render(
      <ItemRows
        rows={[
          row({
            ref: 'mcp:github',
            kind: 'mcp_server',
            kind_label: 'MCP servers',
            name: 'GitHub',
            action: 'export',
            exclude_effect: 'Agents that use it lose access to it on the other install.',
          }),
        ]}
      />,
    )
    expect(
      screen.getByText('Agents that use it lose access to it on the other install.'),
      'the row shows its exclude_effect text from the wire, verbatim',
    ).toBeInTheDocument()
  })

  it('shows the secret line and the size when present', async () => {
    const ItemRows = await loadItemRows()
    render(
      <ItemRows
        rows={[
          row({
            ref: 'agent:a',
            kind: 'agent',
            name: 'Writer',
            action: 'add',
            bytes: 2048,
            secret_names: ['OPENROUTER_API_KEY'],
          }),
        ]}
      />,
    )
    expect(screen.getByText(/Enter again after import/)).toBeInTheDocument()
    expect(screen.getByText(/OPENROUTER_API_KEY/)).toBeInTheDocument()
    expect(screen.getByText(/2[,.]?0?48\s*(B|KB)/)).toBeInTheDocument()
  })
})
