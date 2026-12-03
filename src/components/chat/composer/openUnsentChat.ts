// #1428 step 2 (spec C r9 4.9, DEFECT 2): "Open" on an Unsent item of a saved
// chat lands on that chat's OWN workspace and session. Opening only the
// session left the workspace (address, header, Team panel) on whatever
// workspace was showing, and the route's `open` sync then wrote the other
// workspace's chat id into this workspace's address. Same tuple as a sidebar
// or search selection (useSelectSession.ts): workspace, session, then the
// workspace chat route naming the chat in `open` (#1437).
//
// #1930: "Open" on an item of an unsaved new chat lands on that new chat's own
// workspace too (openNewChatItem below).

import { useSessionStore } from '@/store/session'
import { useWorkspacesStore } from '@/store/workspacesStore'
import type { Session } from '@/lib/api'
import { holdNewChatOnEntry, supersedeNavigationIntent } from '@/store/session/workspaceEntryFlow'
import { enterNewChat } from '@/store/session/newChatKey'
import { appNavigate, appNavigateToWorkspace } from '@/lib/appNavigate'

/** The saved chat to open: its id, workspace and, when the list knows it, its type and title. */
export interface SavedChatTarget {
  sessionId: string
  workspaceId: string | null
  type?: Session['type']
  title?: string
}

/**
 * Attaches first, then navigates (useSelectSession's order): the chat route's
 * entry skips a session that is already active, so only this attach loads the
 * transcript. A failed attach switches nothing and returns false; the caller
 * reports it where the person acted (spec 4.9: the Unsent item keeps an
 * inline error, #1936), so this function shows nothing itself.
 */
export function openSavedChat(target: SavedChatTarget, agentId: string | undefined): boolean {
  const { sessionId, workspaceId } = target
  const workspaces = useWorkspacesStore.getState()
  const previousWorkspaceId = workspaces.activeWorkspaceId
  if (workspaceId && workspaceId !== previousWorkspaceId) workspaces.setActiveWorkspaceId(workspaceId)
  if (!useSessionStore.getState().attachToSession(sessionId, target.type ?? 'chat', target.title, agentId)) {
    if (workspaceId && workspaceId !== previousWorkspaceId) workspaces.setActiveWorkspaceId(previousWorkspaceId)
    return false
  }
  if (!workspaceId) return true
  supersedeNavigationIntent()
  // Unregistered (no workspace chat route mounted): the stores above already switched.
  appNavigate({ workspaceId, open: sessionId })
  return true
}

/** An unsaved new chat to re-enter: its key K and the workspace and agent it was started with. */
export interface NewChatTarget {
  key: string
  workspaceId: string | null
  agentId: string | null
}

/**
 * #1930: re-enters new chat K (spec 4.9/4.11: without minting a new key) in
 * K's own workspace. When K belongs to another workspace than the one showing,
 * the workspace, the new-chat state and the workspace chat route (no `open`
 * key: a new chat has no saved id) switch together. The route's workspace
 * entry would otherwise attach that workspace's remembered chat over K, so the
 * entry is told once to keep K (holdNewChatOnEntry), and any entry already
 * running for another target is superseded first.
 */
export function openNewChatItem(target: NewChatTarget): void {
  const { key, workspaceId, agentId } = target
  const workspaces = useWorkspacesStore.getState()
  if (!workspaceId || workspaceId === workspaces.activeWorkspaceId) {
    enterNewChat(workspaceId, agentId, undefined, key)
    return
  }
  supersedeNavigationIntent()
  workspaces.setActiveWorkspaceId(workspaceId)
  // The previous workspace's entry state (a failed or still-resolving entry)
  // must not gate sending in K's workspace (newChatFlow.ts does the same).
  useSessionStore.setState({ workspaceEntry: null, resolvingSessionForWorkspace: {} })
  enterNewChat(workspaceId, agentId, undefined, key)
  holdNewChatOnEntry(workspaceId, key)
  appNavigateToWorkspace(workspaceId)
}
