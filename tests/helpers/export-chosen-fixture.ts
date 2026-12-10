// Test data for CA ruling 177's Chosen-screen re-aim. No screen/selection logic.
// Types come from the generated package contract through its public API module.
import type { PackageCatalog } from '../../src/lib/api/packages'

export type ExportCatalogItem = PackageCatalog['items'][number]

export function exportItem(ref: string, name: string, extra: Partial<ExportCatalogItem> = {}): ExportCatalogItem {
  const colon = ref.indexOf(':')
  return { ref, kind: ref.slice(0, colon), id: ref.slice(colon + 1), name, exportable: true, requires: [], ...extra }
}

// CA rulings 193/194: built-ins never appear in the catalog. An ordinary
// own agent may be listed as nonexportable, with its own plain reason.
export const ownAgentCatalogItems: ExportCatalogItem[] = [
  exportItem('agent:a-coder', 'Coder', { agent_kind: 'external_worker' }),
  exportItem('agent:a-helper', 'Helper', { agent_kind: 'worker' }),
  exportItem('agent:a-unavailable', 'Unavailable writer', { agent_kind: 'main', exportable: false, reason: 'This agent has no prompt, so it cannot be exported.' }),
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
