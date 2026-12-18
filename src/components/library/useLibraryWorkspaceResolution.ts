// useLibraryWorkspaceResolution — the workspace list behind "which workspace
// does the Library show" (epic #2082, US-6/US-7).
//
// The Library shows exactly one workspace. When its caller names none, it
// shows the active workspace, else the default, else the first (FR-003); when
// a link names a workspace that is not in the list, it says so and switches
// nothing (FR-012). Both answers need the WORKSPACE list (not the Library's
// own list, which carries no `is_default`), so the docked panel, the
// standalone /library route and the explorer read it through this one hook.
//
// The list is fetched with `status=all`: an archived workspace is a known
// workspace for a link (spec C3, same set as the sidebar's workspace pick).
//
// `openLibraryAt` decides outside React whether a link's workspace exists,
// so the hook also records the latest list outcome for it
// (`lookupLinkWorkspace`). The app's shared query client is read too, so a
// link clicked before any Library mounted still sees the sidebar's lists.

import { useEffect, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { fetchWorkspaces, workspacesQueryKeys } from '@/lib/api'
import type { Workspace } from '@/lib/api'
import { queryClient as appQueryClient } from '@/lib/queryClient'
import { resolveLibraryWorkspace, type LibraryWorkspaceResolution } from './resolveLibraryWorkspace'

const LIBRARY_WORKSPACE_LIST_KEY = workspacesQueryKeys.list({ status: 'all' })

/** The latest outcome of the Library's workspace list, for code outside React. */
type ListOutcome = { status: 'loaded'; list: readonly Workspace[] } | { status: 'failed' }
let lastOutcome: ListOutcome | null = null
/** The workspace-list request now running, if any (see `workspaceListInFlight`). */
let inFlightList: Promise<Workspace[]> | null = null
/** One-shot watchers for the next workspace-list request (see `onNextWorkspaceListRequest`). */
const listRequestWatchers = new Set<() => void>()
/** How many Library explorers are on screen now (see `useLibrarySurfacePresence`). */
let mountedLibrarySurfaces = 0
/** How many times the person has left the Library (see `libraryLeaveCount`). */
let libraryLeaves = 0

export type LinkWorkspaceLookup =
  | { status: 'known'; name: string }
  | { status: 'missing' }
  | { status: 'failed' }
  | { status: 'unverified' }

/**
 * What this page knows about the workspace a link names, without fetching:
 * known (with its name), missing (a loaded complete list lacks it), failed
 * (the list could not load and nothing was loaded before), or unverified
 * (no complete list is loaded yet, so the link cannot be judged).
 */
export function lookupLinkWorkspace(workspaceId: string): LinkWorkspaceLookup {
  const complete = completeWorkspaceList()
  const hit = (list: readonly Workspace[] | undefined) => list?.find((w) => w.id === workspaceId)
  const found = hit(complete) ?? hit(appQueryClient.getQueryData<Workspace[]>(workspacesQueryKeys.list({ status: 'active' })))
  if (found) return { status: 'known', name: found.name }
  if (complete) return { status: 'missing' }
  if (lastOutcome?.status === 'failed') return { status: 'failed' }
  return { status: 'unverified' }
}

/** A list of every known workspace (active and archived), if one is loaded. */
function completeWorkspaceList(): readonly Workspace[] | undefined {
  if (lastOutcome?.status === 'loaded') return lastOutcome.list
  const all = appQueryClient.getQueryData<Workspace[]>(LIBRARY_WORKSPACE_LIST_KEY)
  if (all) return all
  // The sidebar loads the active and the archived lists separately; only
  // both together cover every known workspace.
  const active = appQueryClient.getQueryData<Workspace[]>(workspacesQueryKeys.list({ status: 'active' }))
  const archived = appQueryClient.getQueryData<Workspace[]>(workspacesQueryKeys.list({ status: 'archived' }))
  return active && archived ? [...active, ...archived] : undefined
}

/**
 * Fetches every workspace and records the outcome the moment it arrives, so
 * a link clicked right after the Library opened is judged on it. A failure
 * after an earlier success keeps the earlier list.
 */
async function fetchLibraryWorkspaceList({ signal }: { signal: AbortSignal }): Promise<Workspace[]> {
  const request = fetchWorkspaces({ status: 'all', signal }).then(
    (list) => {
      if (Array.isArray(list)) lastOutcome = { status: 'loaded', list }
      return list
    },
    (err: unknown) => {
      if (lastOutcome?.status !== 'loaded') lastOutcome = { status: 'failed' }
      throw err
    },
  )
  inFlightList = request
  // A link whose wait ended on a failed list waits again on this request
  // (Retry, or the query's own retry): see `onNextWorkspaceListRequest`.
  const watchers = [...listRequestWatchers]
  listRequestWatchers.clear()
  for (const watch of watchers) watch()
  try {
    return await request
  } finally {
    if (inFlightList === request) inFlightList = null
  }
}

/**
 * #2082 wait rule (CA, 16 Dec 13:06Z): a link clicked while the workspace
 * list is still loading waits for THAT request instead of being judged
 * blind. Returns a promise that settles when the running request settles,
 * whatever its outcome, or null when no request is running. The outcome is
 * not lost here: it is recorded in `lastOutcome` (read by
 * `lookupLinkWorkspace`) and a failure is the list query's own error state,
 * shown with Retry.
 */
export function onNextWorkspaceListRequest(watch: () => void): void {
  listRequestWatchers.add(watch)
}

/**
 * #2082 liveness (W-5): a Library explorer counts itself while it is on
 * screen. When the last one goes and none has replaced it by the end of the
 * same update (an explorer re-mounted on another workspace replaces itself in
 * one commit), the person has left the Library: `libraryLeaveCount` goes up,
 * and a link still waiting for the workspace list applies nothing.
 */
export function useLibrarySurfacePresence(): void {
  useEffect(() => {
    mountedLibrarySurfaces += 1
    return () => {
      mountedLibrarySurfaces -= 1
      if (mountedLibrarySurfaces === 0) {
        queueMicrotask(() => {
          if (mountedLibrarySurfaces === 0) libraryLeaves += 1
        })
      }
    }
  }, [])
}

/** Goes up each time the person leaves the Library (no explorer left on screen). */
export function libraryLeaveCount(): number {
  return libraryLeaves
}

/**
 * #2082 T-E-04: starts the Library's workspace-list request on the app's
 * shared query client (same key and fetcher as the hook below), for a link
 * whose workspace cannot be judged while no list request is running — the
 * usual case for a chat link clicked before any Library was opened, since
 * the sidebar caches only the active list. Settles like
 * `workspaceListInFlight`; the outcome is recorded in `lastOutcome` by
 * `fetchLibraryWorkspaceList` (a failure becomes `failed`, which the waiting
 * link turns into the list error with Retry).
 */
export function requestWorkspaceList(): Promise<void> {
  return appQueryClient
    .fetchQuery({ queryKey: LIBRARY_WORKSPACE_LIST_KEY, queryFn: fetchLibraryWorkspaceList, staleTime: 30_000 })
    .then(
      () => undefined,
      () => undefined,
    )
}

export function workspaceListInFlight(): Promise<void> | null {
  if (!inFlightList) return null
  return inFlightList.then(
    () => undefined,
    () => undefined,
  )
}

export type LibraryWorkspaceListState =
  | { status: 'idle' }
  | { status: 'loading' }
  | { status: 'error'; retry: () => void; retrying: boolean }
  | { status: 'ready'; list: readonly Workspace[]; resolution: LibraryWorkspaceResolution }

/**
 * Resolves `requestedWorkspaceId` (a named workspace, or the active one, or
 * null for "none") against the workspace list. `enabled: false` neither
 * fetches nor resolves (state `idle`).
 */
export function useLibraryWorkspaceResolution(
  requestedWorkspaceId: string | null | undefined,
  { enabled = true }: { enabled?: boolean } = {},
): LibraryWorkspaceListState {
  const query = useQuery({
    queryKey: LIBRARY_WORKSPACE_LIST_KEY,
    queryFn: fetchLibraryWorkspaceList,
    staleTime: 30_000,
    enabled,
  })

  useEffect(() => {
    if (Array.isArray(query.data)) lastOutcome = { status: 'loaded', list: query.data }
    else if (query.isError && lastOutcome?.status !== 'loaded') lastOutcome = { status: 'failed' }
  }, [query.data, query.isError])

  if (!enabled) return { status: 'idle' }
  if (query.data) {
    return { status: 'ready', list: query.data, resolution: resolveLibraryWorkspace(requestedWorkspaceId, query.data) }
  }
  if (query.isError) {
    return { status: 'error', retry: () => void query.refetch(), retrying: query.isFetching }
  }
  return { status: 'loading' }
}

/**
 * The same resolution for the docked panel shell and the standalone /library
 * route, fetched with a plain request instead of the query cache: both have
 * always rendered without a QueryClientProvider (their long-standing tests
 * mount them bare), so they must not start requiring one. The explorer they
 * mount uses the cached hook above for everything it renders; this one only
 * answers which workspace to mount it on. It fetches once per need, and
 * again on `retry`.
 */
export function usePlainLibraryWorkspaceResolution(
  requestedWorkspaceId: string | null | undefined,
  { enabled = true }: { enabled?: boolean } = {},
): LibraryWorkspaceListState {
  const [attempt, setAttempt] = useState(0)
  const [fetched, setFetched] = useState<
    { attempt: number; status: 'ready'; list: readonly Workspace[] } | { attempt: number; status: 'error' } | null
  >(null)

  useEffect(() => {
    if (!enabled) return undefined
    const controller = new AbortController()
    let live = true
    fetchLibraryWorkspaceList({ signal: controller.signal }).then(
      (list) => {
        if (live) setFetched({ attempt, status: 'ready', list: Array.isArray(list) ? list : [] })
      },
      () => {
        // Not swallowed: it becomes the returned `error` state; the explorer
        // mounted below shows the list error with Retry from its own query.
        if (live) setFetched({ attempt, status: 'error' })
      },
    )
    return () => {
      live = false
      controller.abort()
    }
  }, [enabled, attempt])

  if (!enabled) return { status: 'idle' }
  if (fetched?.status === 'ready') {
    return { status: 'ready', list: fetched.list, resolution: resolveLibraryWorkspace(requestedWorkspaceId, fetched.list) }
  }
  if (fetched?.status === 'error' && fetched.attempt === attempt) {
    return { status: 'error', retry: () => setAttempt((n) => n + 1), retrying: false }
  }
  return { status: 'loading' }
}
