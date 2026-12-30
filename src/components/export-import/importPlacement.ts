import type { PackageImportResult } from '@/lib/api/packages'

export function addedWorkspaceCount(created: PackageImportResult['created']): number {
  // Without every placement, a count of the known IDs could understate the total.
  if (created.some((agent) => !agent.workspace_id)) return 0
  return new Set(created.map((agent) => agent.workspace_id)).size
}

export function addedAgentsText(name: string, count: number, workspaceCount: number, workspaceName: string): string {
  if (count === 0) return ''
  const added = count > 1 ? `${count} agents were added` : name ? `${name} was added` : '1 agent was added'
  if (workspaceCount > 1) return `${added} to ${workspaceCount} workspaces.`
  if (workspaceCount === 1 && workspaceName.trim()) return `${added} to ${workspaceName}.`
  return `${added}.`
}
