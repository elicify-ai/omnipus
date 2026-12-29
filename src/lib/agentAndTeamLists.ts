import type { QueryClient } from '@tanstack/react-query'
import { workspacesQueryKeys } from '@/lib/api/workspaces'

/**
 * Reads the agents list and the team lists again, together. A screen shows an
 * agent only when both name it, so whatever can change them calls this, and
 * the screens that show them never read one because the other arrived.
 *
 * Without options it reads the active workspaces, which carry the teams: for a
 * moment when something may have changed elsewhere (returning to the tab, a
 * reconnect, opening the list of agents). `changedHere` reads every open
 * workspace record as well (details, archived list): for an agent or a team
 * that was just changed or removed from this tab.
 */
export function refreshAgentsAndTeams(client: QueryClient, { changedHere = false } = {}): void {
  void client.invalidateQueries({ queryKey: ['agents'] })
  void client.invalidateQueries({
    queryKey: changedHere ? ['workspaces'] : workspacesQueryKeys.list({ status: 'active' }),
  })
}
