import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { useEffect, useRef } from 'react'
import { WorkspaceChatTab } from '@/components/workspaces/WorkspaceChatTab'
import { getPanelDefinition } from '@/components/panel-shell/registry'
import { usePanelDeepLink } from '@/components/panel-shell/usePanelDeepLink'
import type { PanelId } from '@/components/panel-shell/types'
import { useSessionStore } from '@/store/session'
import { workspaceEntryBlocksSend } from '@/lib/nav/workspaceEntry'
import { logDiagnostic } from '@/lib/telemetry'
import { registerAppNavigate, registerAppNavigateToWorkspace } from '@/lib/appNavigate'

// Chat tab — the workspace's default front view (chat-first). Agent picker is
// scoped to the workspace team; sessions are filtered by this workspace_id.
//
// §8.2 — this is the ONLY route whose search schema declares `panel` (plus
// `agent`, meaningful only with panel=mail, SP-23, and `open`, the linked
// chat's session id, #1437). The hand-rolled validateSearch (no zod needed
// for these optional strings) keeps a `panel` value ONLY when it names a
// REGISTERED panel id (the registry is the single source per the shell
// slice). An unknown or unregistered id is dropped, and `agent`/`open` are
// kept as declared keys regardless. The router MERGES this return onto the
// raw search (`{...raw, ...validated}`), so a dropped key survives unless it
// is returned as `undefined`. That still does not rewrite the address bar —
// the visible replace is usePanelDeepLink's job.
function validateSearch(search: Record<string, unknown>): { panel?: string; agent?: string; open?: string } {
  const result: Record<string, string | undefined> = {}
  for (const key of Object.keys(search)) result[key] = undefined
  if (
    typeof search.panel === 'string' &&
    getPanelDefinition(search.panel as PanelId) !== undefined
  ) {
    result.panel = search.panel
  }
  if (typeof search.agent === 'string') {
    result.agent = search.agent
  }
  // #1437: the linked chat's session id — see WorkspaceTabContainer's entry
  // effect (it drives workspace entry) and the sync effect below (it keeps
  // the address naming the chat actually open).
  if (typeof search.open === 'string') {
    result.open = search.open
  }
  return result
}

function WorkspaceChatRoute() {
  const { workspaceId } = Route.useParams()
  const { panel, open } = Route.useSearch()
  usePanelDeepLink(workspaceId, panel)
  useSyncOpenSearchKey(workspaceId, open)
  // #1428 step 2: Unsent Open (openUnsentChat.ts) navigates through this route's navigate.
  const navigate = useNavigate()
  useEffect(() => registerAppNavigate(({ workspaceId: target, open: sessionId }) => {
    void navigate({ to: '/workspaces/$workspaceId/chat', params: { workspaceId: target }, search: { open: sessionId } })
  }), [navigate])
  // #1930: Unsent Open on an unsaved new chat goes to its workspace with no chat named.
  useEffect(() => registerAppNavigateToWorkspace((target) => {
    void navigate({ to: '/workspaces/$workspaceId/chat', params: { workspaceId: target }, search: {} })
  }), [navigate])
  return <WorkspaceChatTab workspaceId={workspaceId} />
}

// #1437 — keep the `open` key truthful while it is present. The key enters
// the address through the /sessions/{id} deep-link redirect and then follows
// the chat actually open: a session switch in the sidebar rewrites it, and
// New chat (no active session) drops it, so a reload always restores the
// chat the user is looking at. Strictly bounded to addresses that already
// carry the key: ordinary chat addresses never gain it, so every flow that
// does not start from a session link keeps its exact current address
// behaviour. A link must first be adopted before later session changes may
// project into it. Failed/unavailable entry never erases the requested target.
function useSyncOpenSearchKey(workspaceId: string, open: string | undefined): void {
  const navigate = useNavigate()
  const activeSessionId = useSessionStore((s) => s.activeSessionId)
  const blocked = useSessionStore((s) => workspaceEntryBlocksSend(s, workspaceId))
  const linkRef = useRef({ workspaceId, open, adopted: false })
  useEffect(() => {
    if (linkRef.current.workspaceId !== workspaceId || linkRef.current.open !== open) {
      linkRef.current = { workspaceId, open, adopted: false }
    }
    if (open === undefined || blocked) return
    const live =
      activeSessionId && activeSessionId !== '__pending' ? activeSessionId : undefined
    if (live === open) {
      linkRef.current.adopted = true
      return
    }
    if (!linkRef.current.adopted) return
    void Promise.resolve(navigate({
      search: ((prev: Record<string, unknown>) => ({ ...prev, open: live })) as never,
      replace: true,
    })).catch((error: unknown) => {
      // A dropped navigation promise must not vanish: the address would keep
      // naming a chat the user is no longer in.
      logDiagnostic('workspaceChatOpenSearchSyncFailed', { workspaceId, open: live ?? null, error: error instanceof Error ? error.name : 'unknown' })
    })
  }, [workspaceId, activeSessionId, open, blocked, navigate])
}

export const Route = createFileRoute('/_app/workspaces/$workspaceId/chat')({
  component: WorkspaceChatRoute,
  validateSearch,
})
