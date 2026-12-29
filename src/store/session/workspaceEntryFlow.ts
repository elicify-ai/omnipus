/**
 * enterWorkspaceChat body (FR-004).
 *
 * Validates the remembered pointer, then resolveWorkspaceEntry. Exact visible
 * pointer, else the first conversation agent's validated main in team order
 * (omnipus-system-agent FR-107), else the empty "Set up a team" state; a
 * first agent without a resolved main is unavailable / Retry with send off.
 * A transport failure keeps the committed chat and does not fall back. Entry attaches without acknowledgement. A newer navigation intent
 * wins; a late resolution must not split the tuple.
 */
import { CancelledError, onlineManager, type QueryClient, type QueryKey } from '@tanstack/react-query'
import { fetchAgents, fetchSessionDetail, fetchWorkspace, workspacesQueryKeys } from '@/lib/api'
import { sessionsQueryOptions } from '@/lib/sessionQueries'
import { logDiagnostic } from '@/lib/telemetry'
import type { Session } from '@/lib/api'
import { ApiError } from '@/lib/api-error'
import { resolveWorkspaceEntry, workspaceEntryBlocksSend, type EmptyTeamEntry, type EntryResult, type EntryTeam, type FailedAttempt, type PointerVerdict, type WelcomeEntry } from '@/lib/nav/workspaceEntry'
import { useConnectionStore } from '@/store/connection'
import { useUiStore } from '@/store/ui'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { clearPendingAutoApproveOnSessionChange, knownSessionDescriptor, readPersistedSessionByWorkspace, useSessionStore } from '@/store/session'
import { enterBlockedNoChat } from '@/store/session/newChatKey'
import { useDraftStore } from '@/store/chat/drafts'

export type WorkspaceEntryView = (
  | { status: 'exact'; acknowledged: false }
  | WelcomeEntry
  | EmptyTeamEntry
  | Extract<EntryResult, { status: 'unavailable' }>
  | FailedAttempt
) & { linkedSessionId?: string } // not-wire-format: preserves an explicit browser-link target for Retry

let navigationIntent = 0
const inFlight = new Map<string, { linkedSessionId: string | undefined; token: number; job: Promise<void> }>()
const resolvingIntent = new Map<string, number>()
const visibilityWaiters = new Set<() => void>()
const socketWaiters = new Set<() => void>()
let resumeQueuedSends: (() => void) | null = null

/**
 * Longest an entry waits for a socket that is still opening before it attaches
 * anyway and, if that still cannot send, reports the ordinary failed attempt with
 * Retry (see waitForSocketOpen). A handshake takes a round trip or two; this is a
 * safety bound against a hang, not an expected delay.
 */
const SOCKET_OPEN_WAIT_MS = 15_000

/** The chat store registers without introducing a session/chat import cycle. */
export function registerWorkspaceEntryQueueResume(resume: () => void): void {
  resumeQueuedSends = resume
}

/** Called only after the destination tuple and its entry gates are committed. */
export function resumeWorkspaceEntryQueue(): void {
  const workspaceId = useWorkspacesStore.getState().activeWorkspaceId
  if (workspaceEntryBlocksSend(useSessionStore.getState(), workspaceId)) return
  resumeQueuedSends?.()
}

export function supersedeNavigationIntent(): number {
  navigationIntent += 1
  // Release superseded hidden entries so their listeners/in-flight jobs end.
  for (const finish of visibilityWaiters) finish()
  // Likewise an entry waiting for its socket: a lingering job would also make a
  // return to the same workspace re-use it (runWorkspaceEntry's in-flight map).
  for (const finish of socketWaiters) finish()
  return navigationIntent
}

/** Hidden prefetch is deferred, not an attach failure (FR-013). */
function waitForEntryVisibility(token: number): Promise<void> {
  if (typeof document === 'undefined' || !document.hidden || !navigationIntentCurrent(token)) {
    return Promise.resolve()
  }
  return new Promise((resolve) => {
    const finish = () => {
      document.removeEventListener('visibilitychange', onVisibilityChange)
      visibilityWaiters.delete(finish)
      resolve()
    }
    const onVisibilityChange = () => { if (!document.hidden) finish() }
    visibilityWaiters.add(finish)
    document.addEventListener('visibilitychange', onVisibilityChange)
  })
}

export function navigationIntentCurrent(token: number): boolean {
  return token === navigationIntent
}

/**
 * True while the chat socket exists and its handshake has not finished. Strictly
 * `true`: no connection at all (attachToSession records the chat offline), a socket
 * that is down or waiting out a reconnect backoff, and a connection object that does
 * not report readiness all keep the immediate attach and its ordinary failure path.
 */
function socketIsOpening(): boolean {
  return useConnectionStore.getState().connection?.isConnecting === true
}

/**
 * A freshly loaded page publishes its WsConnection BEFORE the socket has opened
 * (OmnipusRuntimeProvider.tsx::WsLifecycle), and the entry's REST loads can finish
 * first. WsConnection.send() returns false on a socket that is not OPEN, so an
 * attach made now reports "connected but cannot send": the entry would latch
 * "Could not restore your last conversation" and nothing would retry it when the
 * socket opens a moment later (#1449). An entry that is about to attach therefore
 * waits for its socket, the way sessions.$sessionId.tsx gates its attach on `wsOpen`.
 *
 * The caller resumes after WsLifecycle.onConnected has run to the end (this promise
 * settles from the connection store update inside it, and the continuation is a
 * microtask), so its connect-time reattachActiveSession has already run. With no
 * active session it re-binds nothing; with an older chat still active it only re-binds
 * that chat's transport and never re-commits it
 * (OmnipusRuntimeProvider.tsx::reattachActiveSession), so this workspace's remembered
 * pointer is unchanged and the attach that follows sets the chat's type and agent itself.
 *
 * Bounded by SOCKET_OPEN_WAIT_MS; a newer navigation intent releases the wait early.
 * Either way the caller attaches next and any failure is reported as before.
 */
function waitForSocketOpen(token: number, workspaceId: string): Promise<void> {
  if (!socketIsOpening() || !navigationIntentCurrent(token)) return Promise.resolve()
  return new Promise((resolve) => {
    const finish = () => {
      clearTimeout(timer)
      unsubscribe()
      socketWaiters.delete(finish)
      resolve()
    }
    const unsubscribe = useConnectionStore.subscribe(() => {
      if (!socketIsOpening()) finish()
    })
    const timer = setTimeout(() => {
      logDiagnostic('sessionWorkspaceEntrySocketWaitTimedOut', { workspaceId })
      finish()
    }, SOCKET_OPEN_WAIT_MS)
    socketWaiters.add(finish)
  })
}

function rememberedId(workspaceId: string): string | null | undefined {
  const memory = useSessionStore.getState().sessionByWorkspace
  if (Object.prototype.hasOwnProperty.call(memory, workspaceId)) {
    const descriptor = memory[workspaceId]
    return descriptor == null ? null : descriptor.id
  }
  const persisted = readPersistedSessionByWorkspace()
  if (!Object.prototype.hasOwnProperty.call(persisted, workspaceId)) return undefined
  const descriptor = persisted[workspaceId]
  return descriptor == null ? null : descriptor.id
}

/** Observe every discovery read immediately, even if another input fails first. */
async function loadEntryInput<T>(
  workspaceId: string,
  resource: 'sessions' | 'workspace' | 'agents',
  input: Promise<T>,
): Promise<PromiseSettledResult<T>> {
  try {
    return { status: 'fulfilled', value: await input }
  } catch (reason) {
    const fields = {
      workspaceId, resource,
      errorName: reason instanceof Error ? reason.name : 'UnknownError',
    }
    console.warn('[session] workspace entry input failed', fields)
    logDiagnostic('sessionWorkspaceEntryLoadFailed', fields)
    return { status: 'rejected', reason }
  }
}

/** Keep offline entry independent of a screen read paused by the browser signal. */
async function readEntryQuery<T>(
  client: QueryClient,
  queryKey: QueryKey,
  read: (context: { signal: AbortSignal }) => Promise<T>,
  staleTime: number,
  isCurrent: () => boolean,
): Promise<T> {
  const options = {
    queryKey, queryFn: read, staleTime,
    networkMode: 'always' as const, retry: false as const,
  }
  const cache = client.getQueryCache()
  for (let attempt = 1; onlineManager.isOnline(); attempt++) {
    // A joined read can pause until the browser is online again; an own one never does.
    const joined = client.isFetching({ queryKey, exact: true }) > 0
    const pending = client.fetchQuery(options)
    const query = cache.find({ queryKey, exact: true })
    let stopListening = () => {}
    const wentOffline = new Promise<'offline'>((resolve) => {
      if (joined) stopListening = onlineManager.subscribe((online) => { if (!online) resolve('offline') })
    })
    try {
      const outcome = await Promise.race([pending.then((answer) => ({ answer })), wentOffline])
      if (outcome !== 'offline') return outcome.answer
      if (!isCurrent()) throw new CancelledError()
    } catch (error) {
      // Pick up a screen's replacement read or start one if its last observer left.
      // Do not restart a departed entry or rebuild a query removed at sign-out.
      if (!(error instanceof CancelledError) || attempt >= 5 || !isCurrent()
          || cache.find({ queryKey, exact: true }) !== query) throw error
    } finally {
      stopListening()
    }
  }

  // If the browser is offline now, make the usual direct read once.
  const query = cache.build<T>(client, options)
  const answer = await read({ signal: new AbortController().signal })
  // A cleared or removed query must not be recreated by an older response.
  // Manual publication also leaves any screen-owned paused read intact.
  if (cache.get<T>(query.queryHash) === query) {
    query.setData(answer, { manual: true })
  }
  return answer
}

async function loadInputs(
  workspaceId: string,
  remembered: string | null | undefined,
  explicitLink: boolean,
  token: number,
): Promise<{
  sessions: Session[]
  transportFailed: boolean
  team: EntryTeam
  pointerVerdict: PointerVerdict
}> {
  // Lazy import keeps the query client's auth teardown out of this store's
  // initialization graph (authLogout uses the same pattern).
  const { queryClient } = await import('@/lib/queryClient')
  const isCurrent = () => navigationIntentCurrent(token) && useWorkspacesStore.getState().activeWorkspaceId === workspaceId
  const emptyTeam: EntryTeam = { coreTeam: [], memberConfigs: {}, agents: [] }
  let pointerVerdict: PointerVerdict = 'absent'
  const pointer = linkedPointer(remembered)
  if (typeof pointer === 'string') {
    try {
      // Recheck completed ownership on each entry. Online, join pending work.
      // Keep full normalized detail for later Retry, attention and reconnect.
      // fetchQuery awaits invalidated ownership; ensureQueryData would not.
      const detail = await readEntryQuery(
        queryClient, ['session-detail', pointer], () => fetchSessionDetail(pointer), 0, isCurrent,
      )
      if (detail.session.workspace_id === workspaceId) {
        // This entry-local array must never append a child to cached roots.
        return { sessions: [detail.session], transportFailed: false, team: emptyTeam, pointerVerdict: 'visible' }
      }
      pointerVerdict = 'hidden'
    } catch (error) {
      if (error instanceof ApiError && error.status === 404) {
        pointerVerdict = 'deleted'
      } else {
        const fields = {
          workspaceId,
          sessionId: pointer,
          errorName: error instanceof Error ? error.name : 'UnknownError',
        }
        console.warn('[session] workspace entry pointer check failed', fields)
        logDiagnostic('sessionWorkspaceEntryPointerCheckFailed', fields)
        return { sessions: [], transportFailed: true, team: emptyTeam, pointerVerdict: 'timeout' }
      }
    }
    // An explicit unavailable link never needs a fallback team lookup.
    if (explicitLink) return { sessions: [], transportFailed: false, team: emptyTeam, pointerVerdict }
  }

  // Online discovery shares the screens' keys and in-flight work. Recheck the
  // current team; roots and agents can reuse their ordinary fresh answers.
  // Observe every read before awaiting any of them, including offline reads.
  const sessionsInput = loadEntryInput(workspaceId, 'sessions', readEntryQuery(
    queryClient, sessionsQueryOptions.queryKey, sessionsQueryOptions.queryFn, sessionsQueryOptions.staleTime, isCurrent,
  ))
  const workspaceInput = loadEntryInput(workspaceId, 'workspace', readEntryQuery(
    queryClient, workspacesQueryKeys.detail(workspaceId), () => fetchWorkspace(workspaceId), 0, isCurrent,
  ))
  const agentsInput = loadEntryInput(workspaceId, 'agents', readEntryQuery(
    queryClient, ['agents'], fetchAgents, 30_000, isCurrent,
  ))
  const sessionsResult = await sessionsInput
  const sessions = sessionsResult.status === 'fulfilled' && Array.isArray(sessionsResult.value)
    ? sessionsResult.value
    : []
  const sessionsFailed = sessionsResult.status !== 'fulfilled' || !Array.isArray(sessionsResult.value)
  // A failed required read cannot be repaired by team retries; report at once.
  if (sessionsFailed) {
    return { sessions, transportFailed: true, team: emptyTeam, pointerVerdict: 'timeout' }
  }
  const [workspaceResult, agentsResult] = await Promise.all([workspaceInput, agentsInput])
  const transportFailed = workspaceResult.status === 'rejected' || agentsResult.status === 'rejected'
  if (transportFailed) pointerVerdict = 'timeout'
  const workspace = workspaceResult.status === 'fulfilled' ? workspaceResult.value : null
  const team: EntryTeam = {
    coreTeam: workspace?.core_team ?? [],
    memberConfigs: workspace?.member_configs ?? {},
    agents: agentsResult.status === 'fulfilled' ? agentsResult.value : [],
  }
  return { sessions, transportFailed, team, pointerVerdict }
}

function committedNow(): { sessionId: string; agentId: string } | null {
  const { activeSessionId, activeAgentId } = useSessionStore.getState()
  if (!activeSessionId || activeSessionId === '__pending') return null
  return { sessionId: activeSessionId, agentId: activeAgentId ?? '' }
}

function clearResolving(workspaceId: string): void {
  useSessionStore.setState((state) => {
    const next = { ...state.resolvingSessionForWorkspace }
    delete next[workspaceId]
    return { resolvingSessionForWorkspace: next }
  })
}

/**
 * UAT-16 run B (Option A): the open chat is a new, unsaved chat that belongs
 * to another workspace. Every entry that ends blocked (failed, refused
 * attach, unavailable, empty team, or an entry that threw) closes it: its
 * queued first message would otherwise go out while this workspace is on
 * screen. Closing it lists that message in Unsent instead (4.11). A saved
 * chat is never affected (FR-004 keeps it open).
 */
function closeForeignNewChat(workspaceId: string, reason: 'unavailable' | 'empty-team' | 'failed-attempt'): void {
  const { activeSessionId, newChatKey } = useSessionStore.getState()
  if (activeSessionId !== null || !newChatKey) return
  const info = useDraftStore.getState().newChats[newChatKey]
  if (info !== undefined && info.workspaceId !== workspaceId) enterBlockedNoChat(reason)
}

function applyEntry(
  workspaceId: string,
  result: EntryResult,
  sessions: Session[],
  token: number,
  linkedSessionId?: string,
): void {
  if (!navigationIntentCurrent(token)) return
  const stillViewing = useWorkspacesStore.getState().activeWorkspaceId === workspaceId
  const linkedTarget = linkedSessionId ? { linkedSessionId } : {}

  if (result.status === 'failed-attempt') {
    if (stillViewing) {
      closeForeignNewChat(workspaceId, 'failed-attempt')
      useSessionStore.setState({ workspaceEntry: { ...result, ...linkedTarget } })
      useUiStore.getState().addToast({
        message: 'Could not restore your last conversation. Retry to try again.',
        variant: 'warning',
        action: {
          label: 'Retry',
          onClick: () => {
            void (linkedSessionId ? runWorkspaceEntry(workspaceId, linkedSessionId) : runWorkspaceEntry(workspaceId))
          },
        },
      })
    }
    return
  }

  if (result.status === 'unavailable' || result.status === 'empty-team') {
    if (!stillViewing) return
    useSessionStore.setState({ workspaceEntry: { ...result, ...linkedTarget } })
    if (useSessionStore.getState().activeSessionId !== null) enterBlockedNoChat(result.status)
    closeForeignNewChat(workspaceId, result.status)
    return
  }

  const match = sessions.find((session) => session.id === result.sessionId)
  // The list may not carry this session: GET /sessions pages over ROOT
  // sessions, so a team's main can sit on another page. The store may still
  // KNOW what this session is, and a fallback must never overwrite a known,
  // more specific descriptor for the SAME session with the generic 'chat' —
  // a downgraded MAIN reads "Extra chat" in the header line and its honest
  // "agent names unavailable" warning can never render (#1449 round 6).
  const known = knownSessionDescriptor(workspaceId, result.sessionId)
  const descriptor = {
    id: result.sessionId,
    type: match?.type ?? known?.type ?? 'chat' as const,
    title: match?.title ?? known?.title ?? null,
    agentId: result.agentId,
  }
  if (!stillViewing) {
    useSessionStore.getState().setWorkspaceSessionDescriptor(workspaceId, descriptor)
    return
  }
  const attached = useSessionStore.getState().attachToSession(
    descriptor.id,
    descriptor.type,
    descriptor.title ?? undefined,
    descriptor.agentId,
  )
  if (!navigationIntentCurrent(token)) return
  if (!attached) {
    const failed: FailedAttempt = {
      status: 'failed-attempt',
      committed: committedNow(),
      attempted: { sessionId: result.sessionId, sendEnabled: false },
      acknowledged: false,
      retry: true,
      fellBack: false,
    }
    closeForeignNewChat(workspaceId, 'failed-attempt')
    useSessionStore.setState({ workspaceEntry: { ...failed, ...linkedTarget } })
    return
  }
  const view: WorkspaceEntryView = result.status === 'exact'
    ? { status: 'exact', acknowledged: false }
    : result
  useSessionStore.setState({ workspaceEntry: view })
}

/** A session id carried by the address (a /sessions/{id} deep link's
 *  resulting chat address, #1437). While present it IS this entry's chat
 *  pointer: the linked chat wins over whatever chat another tab last
 *  remembered for the workspace. */
function linkedPointer(linkedSessionId: string | null | undefined): string | null | undefined {
  if (typeof linkedSessionId !== 'string' || linkedSessionId.trim() === '' || linkedSessionId === '__pending') {
    return undefined
  }
  return linkedSessionId
}

async function execute(workspaceId: string, linkedSessionId: string | undefined, token: number): Promise<void> {
  clearPendingAutoApproveOnSessionChange()
  const state = useSessionStore.getState()
  const memoryDescriptor = state.sessionByWorkspace[workspaceId]
  // An explicit address wins BEFORE the already-attached shortcut. An older
  // committed chat is not proof that a different linked target was adopted.
  const linked = linkedPointer(linkedSessionId)
  const remembered = linked ?? rememberedId(workspaceId)
  if (
    memoryDescriptor
    && memoryDescriptor.id !== '__pending'
    && memoryDescriptor.id === state.activeSessionId
    && remembered === state.activeSessionId
    && !workspaceEntryBlocksSend(state, workspaceId)
  ) {
    return
  }
  const descriptorAtStart = memoryDescriptor
  const committed = committedNow()
  resolvingIntent.set(workspaceId, token)
  useSessionStore.setState((current) => ({
    resolvingSessionForWorkspace: { ...current.resolvingSessionForWorkspace, [workspaceId]: true },
  }))
  try {
    while (typeof document !== 'undefined' && document.hidden && navigationIntentCurrent(token)) {
      await waitForEntryVisibility(token)
    }
    if (!navigationIntentCurrent(token)) return
    const loaded = await loadInputs(workspaceId, remembered, typeof linked === 'string', token)
    // A missing explicit link is an error, not permission to open the team's
    // main chat. Ordinary remembered-pointer entry keeps its existing fallback.
    const linkedUnavailable = linked && ['deleted', 'hidden', 'forbidden'].includes(loaded.pointerVerdict)
    const result: EntryResult = linkedUnavailable
      ? { status: 'unavailable', sessionId: null, sendEnabled: false, acknowledged: false, retry: true }
      : resolveWorkspaceEntry({
        workspaceId,
        entryKind: 'cold-reload',
        rememberedSessionId: remembered,
        pointerVerdict: loaded.pointerVerdict,
        sessions: loaded.sessions,
        team: loaded.team,
        committed,
      })
    // Only an entry that attaches a chat (applyEntry) needs the socket; a failure,
    // unavailable or empty-team entry must still report at once.
    if (result.status === 'exact' || result.status === 'welcome') await waitForSocketOpen(token, workspaceId)
    // The tab may have become hidden while the network requests were in flight or
    // the socket was opening.
    while (typeof document !== 'undefined' && document.hidden && navigationIntentCurrent(token)) {
      await waitForEntryVisibility(token)
    }
    if (!navigationIntentCurrent(token)) return
    if (useSessionStore.getState().sessionByWorkspace[workspaceId] !== descriptorAtStart) return
    applyEntry(workspaceId, result, loaded.sessions, token, linked ?? undefined)
  } catch (error) {
    // Not a network failure (loadInputs absorbs those): something threw. Never
    // leave the entry silently unresolved — show the same unavailable state with Retry.
    logDiagnostic('sessionWorkspaceEntryThrew', {
      workspaceId,
      errorName: error instanceof Error ? error.name : 'UnknownError',
    })
    if (navigationIntentCurrent(token) && useWorkspacesStore.getState().activeWorkspaceId === workspaceId) {
      closeForeignNewChat(workspaceId, 'unavailable')
      useSessionStore.setState({
        workspaceEntry: { status: 'unavailable', sessionId: null, sendEnabled: false, acknowledged: false, retry: true, ...(linked ? { linkedSessionId: linked } : {}) },
      })
    }
  } finally {
    // A superseded request for the same workspace must not clear its newer
    // linked target's loading/send gate.
    if (resolvingIntent.get(workspaceId) === token) {
      resolvingIntent.delete(workspaceId)
      clearResolving(workspaceId)
    }
    if (navigationIntentCurrent(token) && useWorkspacesStore.getState().activeWorkspaceId === workspaceId) {
      resumeWorkspaceEntryQueue()
    }
  }
}

export function runWorkspaceEntry(workspaceId: string, linkedSessionId?: string): Promise<void> {
  const linked = linkedPointer(linkedSessionId) ?? undefined
  const existing = inFlight.get(workspaceId)
  // An attempt that another navigation has overtaken ends without opening anything.
  if (existing && existing.linkedSessionId === linked && navigationIntentCurrent(existing.token)) return existing.job
  const token = supersedeNavigationIntent()
  const job = execute(workspaceId, linked, token)
  inFlight.set(workspaceId, { linkedSessionId: linked, token, job })
  return job.finally(() => {
    if (inFlight.get(workspaceId)?.job === job) inFlight.delete(workspaceId)
  })
}
