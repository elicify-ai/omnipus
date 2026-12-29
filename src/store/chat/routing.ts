// routing.ts: Plan/library invalidation, finished-turn tracking, and frame-routing helpers

import { queryClient } from '@/lib/queryClient'
import { reloadAfterRunningRead } from '@/lib/reloadAfterRunningRead'
import { sessionsQueryOptions } from '@/lib/sessionQueries'
import { libraryQueryKeys, type Session } from '@/lib/api'
import { sessionAttention } from '@/lib/nav/sessionCoreSeam'
import { queryKeyMentionsPlanId } from './frames'
import { finishedTurnIdsBySession } from './types'

// ── plan_status invalidation: scoped + coalesced (refetch-storm fix) ────────
//
// `plan_status` is a GLOBAL frame (no session_id — see SESSION_SCOPED_FRAME_TYPES
// below) broadcast to EVERY client on every plan MUTATION; a busy plan run
// (dispatch -> judge -> synthesize, repeated per task) can emit dozens of
// these in a few seconds. The naive handler used to fire two prefix-wide
// `invalidateQueries` calls PER FRAME (`['plans']`, `['tasks']`), which (a)
// forces every currently-mounted query under those roots to refetch
// IMMEDIATELY — react-query's default `refetchType: 'active'` ignores each
// query's own `staleTime` — hammering scan-heavy endpoints at 15-40 req/sec
// during a busy run, and (b) did this with zero coalescing, so a burst of N
// frames meant N full refetch waves back-to-back.
//
// Fix, two parts:
//   1. Coalesce: buffer plan_ids seen during a trailing-edge debounce window
//      and run exactly ONE invalidation pass per window, however many
//      plan_status frames (for the same or different plans) arrived inside
//      it. Module-level (not per-session — plan_status is GLOBAL), mirroring
//      the orphanTimers pattern just above.
//   2. Scope: the frame carries `plan_id`, so a precise, immediate-refetch
//      invalidation targets exactly the queries whose cache key mentions
//      that specific plan (`queryKeyMentionsPlanId`) — forward-compatible
//      with any plan-id-keyed cache added later, even though none of
//      today's live `plansQueryKeys`/`tasksQueryKeys` call sites key by
//      plan_id alone (they key by workspace_id, which this frame doesn't
//      carry). The broad `['plans']`/`['tasks']` prefixes are still
//      invalidated too (existing views that don't key by plan_id at all,
//      e.g. the workspace-wide task list, still need to know SOMETHING
//      changed) but with `refetchType: 'none'` — marks them stale WITHOUT
//      forcing a network round trip, so the existing 15s `refetchInterval`
//      polls (PlansFilterBand/WorkspaceTasksTab) pick up the fresh state on
//      their own cadence instead of every open tab hammering the backend in
//      lockstep on every broadcast.
const PLAN_STATUS_INVALIDATE_DEBOUNCE_MS = 1000

let planStatusInvalidateTimer: ReturnType<typeof setTimeout> | undefined

const pendingPlanStatusIds = new Set<string>()

function flushPlanStatusInvalidation(): void {
  const planIds = Array.from(pendingPlanStatusIds)
  pendingPlanStatusIds.clear()
  planStatusInvalidateTimer = undefined
  for (const planId of planIds) {
    queryClient.invalidateQueries({
      predicate: (query) =>
        (query.queryKey[0] === 'plans' || query.queryKey[0] === 'tasks') &&
        queryKeyMentionsPlanId(query.queryKey, planId),
    })
  }
  // Broad, unscoped fallback — stale-mark only, no forced refetch (see doc
  // comment above). Fires exactly once per debounce window regardless of how
  // many plan_status frames (or distinct plan ids) triggered it.
  queryClient.invalidateQueries({ queryKey: ['plans'], refetchType: 'none' })
  queryClient.invalidateQueries({ queryKey: ['tasks'], refetchType: 'none' })
}

export function schedulePlanStatusInvalidate(planId: string): void {
  pendingPlanStatusIds.add(planId)
  if (planStatusInvalidateTimer) return
  planStatusInvalidateTimer = setTimeout(flushPlanStatusInvalidation, PLAN_STATUS_INVALIDATE_DEBOUNCE_MS)
}

// F3 (SILENT-FAILURES-rate-limits-dd25339bf.md): `library_changed` fires on
// EVERY Library write — a bulk operation (e.g. trashing 54 files) or several
// tabs writing at once broadcasts a burst of these in quick succession. Each
// one used to trigger its OWN full invalidation pass (the listing prefix for
// its workspace, plus the shared workspaces list), so a burst of N frames
// cost N full reload passes — competing with the very same shared
// per-workspace knowledge rate limiter this fix round exists to stop
// tripping. Mirrors `schedulePlanStatusInvalidate` above exactly: same
// trailing-edge debounce shape, same "collect ids, flush once" pattern.
const LIBRARY_CHANGED_INVALIDATE_DEBOUNCE_MS = 1000

let libraryChangedInvalidateTimer: ReturnType<typeof setTimeout> | undefined

const pendingLibraryChangedWorkspaceIds = new Set<string>()

function flushLibraryChangedInvalidation(): void {
  const workspaceIds = Array.from(pendingLibraryChangedWorkspaceIds)
  pendingLibraryChangedWorkspaceIds.clear()
  libraryChangedInvalidateTimer = undefined
  for (const workspaceId of workspaceIds) {
    queryClient.invalidateQueries({ queryKey: ['library', workspaceId] })
  }
  // The workspaces list carries entry_count for every workspace — one shared
  // invalidation covers all of them, fired once per flush regardless of how
  // many distinct workspaces' frames arrived in this window.
  queryClient.invalidateQueries({ queryKey: libraryQueryKeys.workspaces() })
}

export function scheduleLibraryChangedInvalidate(workspaceId: string): void {
  pendingLibraryChangedWorkspaceIds.add(workspaceId)
  if (libraryChangedInvalidateTimer) return
  libraryChangedInvalidateTimer = setTimeout(flushLibraryChangedInvalidation, LIBRARY_CHANGED_INVALIDATE_DEBOUNCE_MS)
}

// Chat events that change the session list (a turn ends, a helper changes
// state, an approval opens or closes) come in bursts, and one reload of the
// list reads every page of it. The first event reloads the list at once;
// everything that follows within a second shares one more reload. An approval
// that opens or closes does not wait for that shared reload: the sidebar's
// attention mark comes from this list and belongs to the card on the screen.
//
// A reload that is still running is never cancelled: with an event every
// second a long one would restart forever and never finish. It is not enough
// either, because it may have read the list before the event, and it clears
// the stale mark when it ends. So the list is loaded once more after it.
//
// Search, usage and the open helper lists are kept under the same first key
// part. They are reloaded with this list, each for itself: a slow one never
// holds up the list with the attention marks.
const SESSION_LIST_REFRESH_WINDOW_MS = 1000

/** From the first event of a burst until a second after the last reload brought no other. */
let sessionListBurstRunning = false
/** An event came after the last reload started, so that reload may have missed it. */
let sessionListChanged = false
let sessionListWindowTimer: ReturnType<typeof setTimeout> | undefined
/** One more reload is due as soon as the running one ends. */
let sessionListReloadIsWaiting = false

function markSessionListStale(): void {
  void queryClient.invalidateQueries({ queryKey: sessionsQueryOptions.queryKey, refetchType: 'none' })
}

function sessionListIsLoading(): boolean {
  return queryClient.isFetching({ queryKey: sessionsQueryOptions.queryKey, exact: true }) > 0
}

function reloadSessionList(): void {
  sessionListChanged = false
  void queryClient.invalidateQueries({ queryKey: sessionsQueryOptions.queryKey, exact: true }, { cancelRefetch: false })
  reloadAfterRunningRead(queryClient, {
    predicate: ({ queryKey }) => queryKey[0] === sessionsQueryOptions.queryKey[0] && queryKey.length > 1,
  })
  clearTimeout(sessionListWindowTimer)
  sessionListWindowTimer = setTimeout(() => {
    if (sessionListChanged) reloadSessionListWhenIdle()
    else sessionListBurstRunning = false
  }, SESSION_LIST_REFRESH_WINDOW_MS)
}

function reloadSessionListWhenIdle(): void {
  if (!sessionListIsLoading()) {
    reloadSessionList()
    return
  }
  if (sessionListReloadIsWaiting) return
  sessionListReloadIsWaiting = true
  whenSessionListHasSettled(() => {
    sessionListReloadIsWaiting = false
    if (sessionListChanged) reloadSessionListWhenIdle()
  })
}

/** `atOnce`: do not wait for the rest of the second, only for a reload that is still running. */
export function scheduleSessionListRefresh({ atOnce = false } = {}): void {
  if ((atOnce || !sessionListBurstRunning) && !sessionListIsLoading()) {
    sessionListBurstRunning = true
    reloadSessionList()
    return
  }
  // A screen that opens before the shared reload reads fresh data.
  markSessionListStale()
  sessionListChanged = true
  if (sessionListBurstRunning && !atOnce) return
  sessionListBurstRunning = true
  reloadSessionListWhenIdle()
}

/** Runs when no read of the list is running: now, or once the running one has settled. */
function whenSessionListHasSettled(run: () => void): void {
  if (!sessionListIsLoading()) {
    run()
    return
  }
  const stopWaiting = queryClient.getQueryCache().subscribe(() => {
    if (sessionListIsLoading()) return
    stopWaiting()
    // After the query has finished settling, not from inside its own update.
    queueMicrotask(run)
  })
}

/**
 * Where the one read for the opened connection stands: it waits for the answer
 * to the chat that is restored, it started before the answer to the first chat,
 * or it started with that answer. `none` once that answer has ended.
 */
let openingRead: 'none' | 'waits-for-answer' | 'before-answer' | 'with-answer' = 'none'
/** The list does not depend on the chat, so it waits for the chat's answer only this long. */
const OPENING_READ_WAIT_MS = 2000
let openingReadTimer: ReturnType<typeof setTimeout> | undefined
/** Chats whose running answer tells of a change that was missed. */
const answersWithMissedChange = new Set<string>()

/**
 * Starts the read for the opened connection. A read that is still running
 * belongs to the time before and may never end, so it is replaced, also when
 * nothing is listed yet. Whoever waits for that read gets the new one.
 */
function readSessionListForOpening(): void {
  const { queryKey } = sessionsQueryOptions
  const list = queryClient.getQueryCache().find({ queryKey, exact: true })
  if (sessionListIsLoading() && !list?.isActive()) {
    // No screen shows the list: a read replaced now would not start again.
    scheduleSessionListRefresh({ atOnce: true })
    return
  }
  sessionListChanged = false
  void queryClient.cancelQueries({ queryKey, exact: true }, { silent: true })
  void queryClient.invalidateQueries({ queryKey })
}

/**
 * One read of the list per opened connection. When a chat is restored, the read
 * starts with the first part of its answer: the server has decided by then what
 * that answer tells, so the list is never older than a change named in it. If
 * the answer is late, the list is read without it.
 */
export function refreshSessionListForOpenedConnection({ chatIsRestored }: { chatIsRestored: boolean }): void {
  answersWithMissedChange.clear()
  clearTimeout(openingReadTimer)
  if (!chatIsRestored) {
    openingRead = 'before-answer'
    readSessionListForOpening()
    return
  }
  openingRead = 'waits-for-answer'
  openingReadTimer = setTimeout(() => {
    if (openingRead !== 'waits-for-answer') return
    openingRead = 'before-answer'
    readSessionListForOpening()
  }, OPENING_READ_WAIT_MS)
}

/** The answer to a chat has started to arrive, or was refused. */
export function readSessionListWithChatAnswer(): void {
  if (openingRead !== 'waits-for-answer') return
  openingRead = 'with-answer'
  readSessionListForOpening()
}

export function noteMissedChangeInChatAnswer(sessionId: string): void {
  answersWithMissedChange.add(sessionId)
}

/** Whether the read for the opened connection stands for the chat answer that arrives now. */
export function openingReadCoversChatAnswer(): boolean {
  return openingRead === 'before-answer' || openingRead === 'with-answer'
}

/** The answer to a chat has ended. Returns whether it told of a change the list may not have yet. */
export function endChatAnswer(sessionId: string | null, { isFollowedByAnother }: { isFollowedByAnother: boolean }): boolean {
  const missedChange = sessionId !== null && answersWithMissedChange.delete(sessionId)
  const listIsNewer = openingRead === 'with-answer'
  if (!isFollowedByAnother) openingRead = 'none'
  return missedChange && !listIsNewer
}

/**
 * The server knows that this chat was seen. That changes the list only while
 * it still marks the chat, and the mark is written just after the answer, so
 * the list is looked at a moment later. A read that is still running then may
 * bring the mark from before, so its result is what counts.
 */
export function refreshSessionListIfStillMarked(sessionId: string): void {
  setTimeout(() => whenSessionListHasSettled(() => {
    const listed = queryClient.getQueryData<Session[]>(sessionsQueryOptions.queryKey)?.find(({ id }) => id === sessionId)
    if (sessionAttention(listed) === 'on') scheduleSessionListRefresh()
  }), SESSION_LIST_REFRESH_WINDOW_MS)
}

// ADR-082 review S2: turn ids whose OWN (non-replay-terminator) `done` has
// already been processed, keyed by session id. A `session_state.active_turn`
// announcement racing a reconnect can name a turn that this client already
// finalized on an earlier connection cycle (the announcement was snapshotted
// server-side before the done landed, or simply arrives late) — without this
// guard, re-applying that stale announcement would set isStreaming:true /
// activeTurnId again with no `done` ever coming to clear it a second time,
// wedging the Stop button and composer lock permanently. Bounded per-session
// FIFO: a session only ever has one turn "in flight" at a time from this
// client's perspective, so a handful of recently-finished ids per session is
// more than enough to catch any plausible race window; unbounded growth
// across a long-lived session is the failure mode this cap exists to avoid.
const FINISHED_TURN_IDS_CAP = 8

export function markTurnFinished(sessionId: string, turnId: string | null | undefined): void {
  if (!turnId) return
  const ids = finishedTurnIdsBySession[sessionId] ?? (finishedTurnIdsBySession[sessionId] = [])
  if (ids.includes(turnId)) return
  ids.push(turnId)
  if (ids.length > FINISHED_TURN_IDS_CAP) ids.shift()
}

export function isTurnFinished(sessionId: string, turnId: string): boolean {
  return finishedTurnIdsBySession[sessionId]?.includes(turnId) ?? false
}

// ADR-091 D10: `hasOpenSpanFast` and `bufferForSpan` (the O(1)
// spanByParentCallId check and the out-of-order tool_call_start/result
// buffer keyed by parent_call_id) are deleted along with the child-step-
// nesting mechanism they served — a child's own tool calls now always carry
// the child's own session_id (I-4) and never arrive in the parent's bucket,
// so there is nothing left to buffer or fast-check against.
