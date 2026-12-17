// openLibraryAt.ts — the one way chat surfaces open the docked Library on a
// file: a chat link click, the sent-file card's "Open in Library", the
// "Open in Library" notice, and an auto-open from an `open_in_library` frame
// (chat-links spec FR-008, R6).
//
// Every path runs the outgoing panel's leave gate first (`leaveGateThen`), so
// unsaved Library or Mail edits are never discarded without the user's
// Discard choice. While a discard decision is already pending, a further open
// is DROPPED rather than stacked behind it: two dialogs, or a second target
// silently winning after the first Discard, are both worse than a click the
// user can repeat.
//
// The context is a workspace panel context WITHOUT `sessionId`: the Library
// panel ignores any context that carries one (`LibraryPanel.tsx::asWorkspaceContext`).
//
// #2082 — the Library shows only the active workspace, so a link to a file of
// ANOTHER workspace switches the active workspace and the chat to it, the
// way the sidebar's workspace pick does (setter, then the workspace's chat
// route, which opens the chat it remembers), and then shows the file
// (FR-006). Order, after the leave gate passed: the panel opens for the
// target first, so the route's SP-29 panel follow sees a panel that was not
// opened in the previous workspace and leaves its path alone (spec R-1);
// then the workspace and the route switch. The chat left behind keeps its
// draft untouched (FR-009); one notice says where it is kept (FR-010); its
// staged Attach-from-Library picks belong to the old workspace and are
// dropped (FR-011, the existing header rule). A link to a workspace the
// loaded workspace list does not contain switches nothing; the Library then
// names the id (FR-012). When the list could not load at all, the link is
// not judged: the Library opens on its own list error instead (US-7 AS-6).

import { leaveGateThen } from '@/components/panel-shell/leaveGate'
import { getPanelDefinition } from '@/components/panel-shell/registry'
import { getDiscardConfirmDialogOpen } from '@/components/library/preview/unsavedGuard'
import { getMailDiscardConfirmDialogOpen } from '@/components/workspaces/mail/mailUnsavedGuard'
import { useUiStore } from '@/store/ui'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { useSessionStore } from '@/store/session'
// The draft reader needs the chat store to have bound the draft state
// (drafts.ts::bindDraftHost, run when the store module loads). This module
// must NOT load the store itself: the store's open-in-library slice imports
// this module, so that import is a cycle (CA ruling 17 Dec 19:48Z). A surface
// that can open the Library before anything else loaded the store loads it
// in its own module (AssistantMediaItem.tsx).
import { getDraft, hasDraftInput, openDraftKey } from '@/store/chat/drafts'
import { clearLibraryAttachments } from '@/lib/library-attachment'
import { appNavigate } from '@/lib/appNavigate'
import {
  libraryLeaveCount,
  lookupLinkWorkspace,
  onNextWorkspaceListRequest,
  requestWorkspaceList,
  workspaceListInFlight,
} from './useLibraryWorkspaceResolution'

/** A Library location: workspace id plus a non-empty workspace-relative path. */
export interface LibraryOpenTarget { // not-wire-format: SPA-internal open request, built from generated frame/ref fields
  workspaceId: string
  path: string
}

/** True while a panel leave decision (a discard dialog) is still unanswered. */
export function isLeaveDecisionPending(): boolean {
  return useUiStore.getState().guardPending || getDiscardConfirmDialogOpen() || getMailDiscardConfirmDialogOpen()
}

/**
 * True when replacing the open panel would ask the user first — the same
 * condition under which `leaveGateThen` shows its dialog instead of moving.
 * Today that is a Library or Mail panel holding unsaved edits.
 */
export function outgoingPanelNeedsLeaveConfirmation(): boolean {
  const outgoing = useUiStore.getState().activePanel?.id ?? null
  if (outgoing === null) return false
  const definition = getPanelDefinition(outgoing)
  if (definition?.beforeLeave === undefined) return false
  return definition.beforeLeaveRequired?.() !== false
}

/** Counts link clicks, so a link waiting for the workspace list knows when a newer click replaced it. */
let latestLinkClick = 0

/**
 * Open the docked Library at `target`, through the leave gate. No-op while a
 * leave decision is pending. A target in another known workspace switches
 * the active workspace and chat to it first (see the header).
 */
export function openLibraryAt(target: LibraryOpenTarget): void {
  if (isLeaveDecisionPending()) return
  const click = ++latestLinkClick
  // #2082 wait rule (CA, 16 Dec 13:06Z, "wait, don't refuse"): a link to
  // another workspace that cannot be judged yet because the workspace list
  // is still loading waits for that request; nothing switches meanwhile.
  // When it settles the link is judged as usual (known: switch; missing:
  // the Library names it; failed: the list error). A newer link click
  // supersedes a waiting one. With no request running, the link starts one
  // and waits on it (T-E-04: a chat link clicked before any Library opened
  // has only the sidebar's active list to go on, so judging it "now" trusted
  // a workspace that does not exist and switched to it, against FR-012).
  const activeWorkspaceId = useWorkspacesStore.getState().activeWorkspaceId
  if (target.workspaceId !== activeWorkspaceId && lookupLinkWorkspace(target.workspaceId).status === 'unverified') {
    const pendingList = workspaceListInFlight() ?? requestWorkspaceList()
    waitForListThenOpen(target, { click, visit: libraryLeaveCount() }, pendingList)
    return
  }
  openLibraryAtNow(target)
}

/**
 * The wait itself. When the request settles, the link applies nothing if a
 * newer click replaced it or the person has left the Library meanwhile
 * (W-5); if the list failed, the Library shows the list error for this link
 * (CA ruling A, 16 Dec, msg 1582820042809024646); otherwise the link is
 * judged as usual.
 */
function waitForListThenOpen(target: LibraryOpenTarget, waiting: WaitingLink, pendingList: Promise<void>): void {
  void pendingList.then(() => {
    if (!stillWanted(waiting)) return
    if (lookupLinkWorkspace(target.workspaceId).status === 'failed') {
      showListFailureFor(target, waiting)
      return
    }
    openLibraryAtNow(target)
  })
}

/**
 * The list failed while the link waited, or had failed before the click
 * (US-7 AS-6, CA ruling A and the 20:08Z ruling): the Library
 * opens on the link's own address, where no workspace can be resolved, so it
 * shows only the list error with Retry: no switch, no "does not exist", and
 * never the content of another workspace. The next list request (Retry, or
 * the query's own retry) runs the same wait again, then the usual rule.
 */
function showListFailureFor(target: LibraryOpenTarget, waiting: WaitingLink): void {
  if (isLeaveDecisionPending()) return
  const activePanel = useUiStore.getState().activePanel
  const alreadyShown =
    activePanel?.id === 'library' &&
    activePanel.context?.workspaceId === target.workspaceId &&
    activePanel.context?.path === target.path
  if (!alreadyShown) {
    leaveGateThen(activePanel?.id ?? null, () => {
      useUiStore.getState().openPanel('library', { workspaceId: target.workspaceId, path: target.path })
    })
  }
  holdForNextListRequest(target, waiting)
}

/** The next workspace-list request (Retry, or the query's own retry) runs the wait for this link again. */
function holdForNextListRequest(target: LibraryOpenTarget, waiting: WaitingLink): void {
  onNextWorkspaceListRequest(() => {
    if (!stillWanted(waiting)) return
    const pendingList = workspaceListInFlight()
    if (pendingList) waitForListThenOpen(target, waiting, pendingList)
  })
}

/** A link click that waits for the workspace list: its click number and the Library visit it was made in. */
interface WaitingLink {
  click: number
  visit: number
}

/** False once a newer link click replaced this one or the person left the Library since the click (W-5). */
function stillWanted(waiting: WaitingLink): boolean {
  return waiting.click === latestLinkClick && waiting.visit === libraryLeaveCount()
}

/** The judgement and open of one link, once its workspace can be judged (or never will be). */
function openLibraryAtNow(target: LibraryOpenTarget): void {
  if (isLeaveDecisionPending()) return
  const outgoing = useUiStore.getState().activePanel?.id ?? null
  const activeWorkspaceId = useWorkspacesStore.getState().activeWorkspaceId
  const lookup = target.workspaceId === activeWorkspaceId ? null : lookupLinkWorkspace(target.workspaceId)
  // One rule for every link when the workspace list has failed (CA 16 Dec
  // 21:53Z): never switch. There is no exception for the workspace the open
  // Library panel "shows" any more: its address can be stale, or be the
  // unresolved address of a link whose list failed, so it proves nothing.
  // A link to another address opens the list error with Retry
  // (`showListFailureFor`); a link to the address already shown is opened
  // again (its refresh) without switching, and the next list request judges
  // it (below).
  const activePanel = useUiStore.getState().activePanel
  const shownWorkspaceId = activePanel?.id === 'library' ? activePanel.context?.workspaceId : undefined
  if (lookup?.status === 'failed' && target.workspaceId !== shownWorkspaceId) {
    // The workspace list could not load before the click: never call the
    // link's workspace missing and never switch blind. As when it fails
    // during a wait, the Library opens with no workspace resolved and shows
    // only its list error with Retry, never the active workspace (US-7 AS-6;
    // CA 16 Dec 20:08Z, msg 1582851491767779439, same as ruling A). Retry
    // runs the wait for this link.
    showListFailureFor(target, { click: latestLinkClick, visit: libraryLeaveCount() })
    return
  }
  // An unverified workspace (no complete list loaded yet) is trusted, like a
  // sidebar pick; a missing one switches nothing and the Library names it.
  // A failed list never switches: a link into the shown workspace is only
  // opened again (that address may itself be a link whose list failed, so a
  // switch here would be blind), and the next list request judges it.
  const switchTo =
    lookup === null || lookup.status === 'missing' || lookup.status === 'failed'
      ? null
      : { id: target.workspaceId, name: lookup.status === 'known' ? lookup.name : target.workspaceId }
  leaveGateThen(outgoing, () => {
    useUiStore.getState().openPanel('library', { workspaceId: target.workspaceId, path: target.path })
    if (switchTo) switchWorkspaceForLink(switchTo)
  })
  if (lookup?.status === 'failed') holdForNextListRequest(target, { click: latestLinkClick, visit: libraryLeaveCount() })
}

/**
 * The sidebar's workspace pick, run for a cross-workspace link: tells the
 * person once where their unsent message is, drops the left chat's staged
 * library picks, then sets the workspace and opens its chat route.
 */
function switchWorkspaceForLink(target: { id: string; name: string }): void {
  const leftKey = openDraftKey()
  const left = getDraft(leftKey)
  const keptMessage = left.text.trim().length > 0 || left.files.length > 0
  const droppedPicks = left.libraryPicks.length > 0
  if (droppedPicks) clearLibraryAttachments()
  if (hasDraftInput(left)) {
    const chatTitle = useSessionStore.getState().attachedTaskTitle?.trim() || 'Untitled chat'
    const parts = [`Switched to ${target.name}.`]
    if (keptMessage) parts.push(`Your unsent message in ${chatTitle} is kept there.`)
    if (droppedPicks) parts.push(`The files you attached from the Library in ${chatTitle} were removed, because they belong to the other workspace.`)
    useUiStore.getState().addToast({ message: parts.join(' '), variant: 'default' })
  }
  useWorkspacesStore.getState().setActiveWorkspaceId(target.id)
  // With no workspace chat route mounted the stores above have switched and
  // the next workspace chat visit lands in the new workspace (the same
  // fallback as openUnsentChat.ts::openSavedChat).
  appNavigate({ workspaceId: target.id, open: '' })
}
