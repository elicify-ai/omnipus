// useSkillsTabNotices — the warning callout of the Skills tab: the Full-size
// warning (C-14 "Page warning", S-130, D18), from the figures GET /agents
// serves. The unfinished-upgrade notice (S-131) is retired with the upgrade
// path (founder rule 2026-11-28, Q39 A).
// GET /agents is read on mount, once more after each saved skill permission
// or level, and on window focus (C-14 Freshness). When it fails the tab shows
// no warning and no error: the rest of the tab is unaffected (D18 row 13).

import { useEffect, useRef, type ReactNode } from 'react'
import { useQuery } from '@tanstack/react-query'
import { fetchAgents } from '@/lib/api'
import type { PermissionSaveQueue } from '@/lib/permissionSaveQueue'
import { Callout, CalloutDescription } from '@/components/ui/callout'
import { PROSE_MEASURE, agentsOverHalf, fullSizeWarning, type AgentContextFigures } from './skillsToolsModel'

export function useSkillsTabNotices(queue: PermissionSaveQueue): ReactNode {
  const agentsQuery = useQuery({ queryKey: ['agents'], queryFn: fetchAgents, refetchOnWindowFocus: true })

  // One more read after each saved skill change (not on the first render).
  const seenSaves = useRef(queue.skillSaves)
  const { refetch } = agentsQuery
  useEffect(() => {
    if (queue.skillSaves === seenSaves.current) return
    seenSaves.current = queue.skillSaves
    void refetch()
  }, [queue.skillSaves, refetch])

  const agents = (agentsQuery.isSuccess ? agentsQuery.data : []) as readonly AgentContextFigures[]
  const overHalf = agentsOverHalf(agents)
  if (overHalf.length === 0) return null
  return (
    <Callout variant="warning">
      <CalloutDescription className={PROSE_MEASURE}>{fullSizeWarning(overHalf)}</CalloutDescription>
    </Callout>
  )
}
