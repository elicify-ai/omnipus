// Test data for CA ruling 177's Chosen-screen re-aim. No screen/selection logic.
// Types come from the generated package contract through its public API module.
import type { PackageCatalog } from '../../src/lib/api/packages'

export type ExportCatalogItem = PackageCatalog['items'][number]

export function exportItem(ref: string, name: string, extra: Partial<ExportCatalogItem> = {}): ExportCatalogItem {
  const colon = ref.indexOf(':')
  return { ref, kind: ref.slice(0, colon), id: ref.slice(colon + 1), name, exportable: true, requires: [], ...extra }
}

// The original B1 roster, in its specified alphabetical display order. Built-ins
// are present in the network answer, so filtering them is actually exercised.
export const ownAgentCatalogItems: ExportCatalogItem[] = [
  exportItem('agent:a-coder', 'Coder', { agent_kind: 'external_worker' }),
  exportItem('agent:a-helper', 'Helper', { agent_kind: 'worker' }),
  exportItem('agent:a-judge', 'Judge', { exportable: false, reason: 'Built-in agents are not exported.' }),
  exportItem('agent:mia', 'Mia', { exportable: false, reason: 'Built-in agents are not exported.' }),
  exportItem('agent:a-planner', 'Planner', { exportable: false, reason: 'Built-in agents are not exported.' }),
  exportItem('agent:a-writer', 'Writer', { agent_kind: 'main' }),
]

export function exportCatalog(items: ExportCatalogItem[] = ownAgentCatalogItems): PackageCatalog {
  return {
    scopes: [
      { scope: 'pick', label: 'Pick items', available: true },
      { scope: 'everything', label: 'Everything', available: true, default_types: ['memory', 'knowledge', 'files'] },
    ],
    kinds: [
      { kind: 'workspace', label_one: 'workspace', label_many: 'Workspaces', available: true, root_eligible: true },
      { kind: 'agent', label_one: 'agent', label_many: 'Agents', available: true, root_eligible: true },
      { kind: 'skill', label_one: 'skill', label_many: 'Skills', available: true, root_eligible: true },
      { kind: 'connector', label_one: 'MCP server', label_many: 'MCP servers', available: true, root_eligible: true },
    ],
    options: [],
    items,
  }
}
