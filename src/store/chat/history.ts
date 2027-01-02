import { fetchSessionMessages } from '@/lib/api/sessions'
import { advanceHistoryEntryGenerations, releaseHistoryEntryReads } from '@/lib/historyEntryReads'
import type { HistorySlice, HistorySliceContext, HistoryActionKind, HistoryPageSizing } from './types'
import type { SessionHistoryPage, SessionHistoryQuery } from '@/lib/api/history-types'
import type { ChatStore, ChatMessage, SessionHistoryState } from './types'
import { queryClient } from '@/lib/queryClient'
import { useConnectionStore } from '@/store/connection'
import { mergeRecordedSessionTokens } from './session-usage'
import { isPendingTailMessage } from './cursor'
import { emptyHistoryState, historyRowsPatch, retainedPending } from './history-state'
import { applySavedToolOwnership, savedToolCallOwners, savedToolOwnerPatch, applyHistoryPageToBucket, HistoryPageDeferredError, reachedClosedClear, releaseHistoryProtection, rememberHistoryReadFacts, settleHistorySpans, beginHistoryReadTick, bindHistoryEntries, lastBoundOccurrence } from './history-merge'
import { keepUnsavedNotices } from './unsaved-notices'
import { foldTurnSegments, rekeyBucketIndexes, rekeyToolOwners } from './history-fold'
export { emptyHistoryState } from './history-state'
export type { HistorySlice, HistorySliceContext, HistoryActionKind, HistoryPageSizing, SessionHistoryState, SessionHistoryRange, HistoryRequestState } from './types'

const missingHistory = emptyHistoryState()
export function selectSessionHistory(state: ChatStore, sessionId: string) { return state.sessionsById[sessionId]?.history ?? missingHistory }

type ReadOwner = { generation: number; controller: AbortController; promise: Promise<void>; query: SessionHistoryQuery; baseline: Record<string, ChatMessage>; staged: SessionHistoryPage['entries']; readTick: number } // not-wire-format
const owners = new Map<string, Map<HistoryActionKind, ReadOwner>>()
const failed = new Map<string, Map<HistoryActionKind, SessionHistoryQuery>>()
const releaseHooks = new Set<(sessionId: string | null) => void>()
export function registerHistoryRelease(hook: (sessionId: string | null) => void): void { releaseHooks.add(hook) }
export function discardHistoryStaging(): void { for (const hook of releaseHooks) hook(null) }
export function abortHistoryReads(sessionId: string): void {
  for (const hook of releaseHooks) hook(sessionId)
  for (const owner of owners.get(sessionId)?.values() ?? []) { owner.baseline = {}; owner.staged.length = 0; owner.controller.abort() }
  owners.delete(sessionId)
  failed.delete(sessionId)
}
const copy: Record<HistoryActionKind, string> = {
  older: 'Could not load earlier messages.', newer: 'Could not load newer messages.', latest: 'Could not load latest messages.', refresh: 'Could not refresh loaded messages.',
}

/**
 * A page belongs to the edge it was asked from. Once another read has moved
 * that edge (#1772: "latest" replaced the window while "newer" was on its way)
 * there is an unknown gap in between, so the page must not be joined.
 */
function stillConnects(history: SessionHistoryState, kind: HistoryActionKind, query: SessionHistoryQuery): boolean {
  if (kind === 'newer') return query.after === history.newerBoundary
  if (kind === 'older') return query.before === history.olderBoundary
  if (kind === 'refresh') return query.window_start === history.readerRange?.window_start && query.window_end === history.readerRange?.window_end
  return true // latest replaces the whole window
}

export function createHistorySlice(context: HistorySliceContext): HistorySlice {
  const { get, withBucket } = context
  const state = (sid: string) => get().sessionsById[sid]
  /** Record a failed read: its visible error copy and the query Retry re-runs. */
  function failRead(sid: string, kind: HistoryActionKind, query: SessionHistoryQuery, error: string): void {
    if (!failed.has(sid)) failed.set(sid, new Map())
    failed.get(sid)!.set(kind, { ...query })
    withBucket(sid, b => ({ history: { ...b.history, requests: { ...b.history.requests, [kind]: { ...b.history.requests[kind], status: 'error', error } } } }))
  }
  /**
   * End a read without an error; its next failure counts as the first again.
   * A joined "latest" replaced the window, so failures of the old one go too.
   */
  function settleRead(sid: string, kind: HistoryActionKind): void {
    const settled = (Object.keys(copy) as HistoryActionKind[]).filter(name => name === kind || (kind === 'latest' && state(sid)?.history.requests[name].status === 'error'))
    for (const name of settled) failed.get(sid)?.delete(name)
    withBucket(sid, b => ({ history: { ...b.history, requests: { ...b.history.requests, ...Object.fromEntries(settled.map(name => [name, { status: 'idle', error: null, attempt: 0 }])) } } }))
  }
  /**
   * Drop a read whose edge moved meanwhile. Scrolling asks for older and newer
   * pages again from the current edge, but nothing repeats a refresh: a reader
   * still in history would keep outdated rows, so it runs for the current range.
   */
  function dropOvertaken(sid: string, kind: HistoryActionKind): Promise<void> {
    settleRead(sid, kind)
    return kind === 'refresh' && state(sid)?.history.viewMode === 'historical' ? refreshLoaded(sid) : Promise.resolve()
  }
  function request(sid: string, kind: HistoryActionKind, query: SessionHistoryQuery): Promise<void> {
    const bucket = state(sid)
    if (bucket?.history.requests[kind].status === 'loading') return owners.get(sid)?.get(kind)?.promise ?? Promise.resolve()
    const controller = new AbortController()
    const generation = bucket?.history.viewGeneration ?? 0
    const previous = bucket?.history.requests[kind]
    withBucket(sid, b => ({ history: { ...b.history, requests: { ...b.history.requests, [kind]: { status: 'loading', error: previous?.error ?? null, attempt: (previous?.attempt ?? 0) + 1 } } } }))
    const owner: ReadOwner = { generation, controller, query: { ...query }, promise: Promise.resolve(), baseline: { ...bucket?.messagesById }, staged: [], readTick: beginHistoryReadTick() }
    if (!owners.has(sid)) owners.set(sid, new Map())
    owners.get(sid)!.set(kind, owner)
    const valid = () => !controller.signal.aborted && state(sid)?.history.viewGeneration === generation && owners.get(sid)?.get(kind) === owner
    owner.promise = (async () => {
      let joining = false
      try {
        const join = kind === 'refresh' ? await readRefresh(sid, query, owner, valid) : await readPage(sid, kind, query, owner, valid)
        if (!join || !valid()) return
        if (!stillConnects(state(sid)!.history, kind, query)) { await dropOvertaken(sid, kind); return }
        joining = true
        join()
        if (!valid()) return
        settleRead(sid, kind)
      } catch (error) {
        if (!valid()) return
        // Nobody waits for an overtaken page any more, so its failure is not
        // shown. An internal bug (TypeError) still rejects loudly below.
        const overtaken = !joining && !stillConnects(state(sid)!.history, kind, query)
        // Protocol/transport errors have an action-owned, persistent recovery
        // surface. Do not print content, positions or unredacted causes.
        if (overtaken) await dropOvertaken(sid, kind)
        else failRead(sid, kind, query, error instanceof HistoryPageDeferredError ? error.message : copy[kind])
        // A raw TypeError is an internal bug: it still rejects loudly, but only
        // after the read shows its error and Retry, never a stuck 'loading'
        // (final gate fg2-scsfh F1).
        if (error instanceof TypeError && !(error.name === 'ApiError')) throw error
      } finally {
        owner.baseline = {}; owner.staged.length = 0
        // Safety net: the still-valid current owner never leaves its direction
        // 'loading' with no owner; a superseded read leaves it to its successor.
        if (valid() && state(sid)?.history.requests[kind].status === 'loading') failRead(sid, kind, query, copy[kind])
        if (owners.get(sid)?.get(kind) === owner) {
          owners.get(sid)!.delete(kind)
          if (!owners.get(sid)!.size) owners.delete(sid)
        }
      }
    })()
    return owner.promise
  }

  /** Read one page; the returned function joins it. Undefined: superseded. */
  async function readPage(sid: string, kind: HistoryActionKind, query: SessionHistoryQuery, owner: ReadOwner, valid: () => boolean): Promise<(() => void) | undefined> {
    const page = await fetchSessionMessages(sid, { ...query, signal: owner.controller.signal })
    if (!valid()) return
    validateReadDomain(page, query, kind)
    return () => {
      withBucket(sid, b => keepUnsavedNotices(b, applyHistoryPageToBucket(b, page, kind, owner.baseline, owner.readTick)))
      // #1452 D2 A2.4: an authoritative commit voids older full-content reads.
      advanceHistoryEntryGenerations(sid, page.entries.map(entry => entry.historyPosition))
    }
  }
  /** Read the whole saved interval; the returned function replaces it. */
  async function readRefresh(sid: string, query: SessionHistoryQuery, owner: ReadOwner, valid: () => boolean): Promise<(() => void) | undefined> {
    const old = state(sid)!.history.readerPositions.slice()
    const staged = owner.staged
    const seen = new Set<string>()
    let before: string | undefined
    let retention: string | undefined
    let recordedTokens: number | undefined
    const contexts: SessionHistoryPage['page_info']['context'][] = []
    for (;;) {
      const page = await fetchSessionMessages(sid, { ...query, ...(before ? { before } : {}), signal: owner.controller.signal })
      if (!valid()) return
      validateReadDomain(page, query, 'refresh')
      if (retention !== undefined && retention !== page.page_info.retention_generation) throw new Error('History retention changed during refresh.')
      retention = page.page_info.retention_generation
      recordedTokens = mergeRecordedSessionTokens(recordedTokens, page.session_tokens_total)
      contexts.push(page.page_info.context)
      for (const entry of page.entries) {
        if (seen.has(entry.historyPosition) || !old.includes(entry.historyPosition)) throw new Error('Contradictory refresh interval.')
        seen.add(entry.historyPosition)
      }
      staged.unshift(...page.entries)
      if (staged.length > old.length || staged.length > 500) throw new Error('History refresh exceeds its saved interval.')
      if (!page.has_earlier) break
      if (!page.next_before || page.next_before === before || page.entries.length === 0) throw new Error('History refresh boundary did not advance.')
      before = page.next_before
    }
    if (!valid()) return
    const ordered = old.filter(position => seen.has(position))
    if (ordered.join() !== staged.map(entry => entry.historyPosition).join()) throw new Error('Contradictory refresh order.')
    return () => {
      commitRefresh(sid, ordered, staged, contexts, recordedTokens, owner, old.length)
      advanceHistoryEntryGenerations(sid, ordered)
    }
  }
  function commitRefresh(sid: string, ordered: string[], staged: SessionHistoryPage['entries'], contexts: SessionHistoryPage['page_info']['context'][], recordedTokens: number | undefined, owner: ReadOwner, oldLength: number): void {
    withBucket(sid, original => {
      // #1452 D1 S6: the same part-aware binding as a page commit, so a
      // combined live row is neither split nor doubled by the refresh; S11
      // folds each turn segment and releases an expired part on its own.
      const bound = bindHistoryEntries(original, staged, owner.baseline)
      const fold = foldTurnSegments(bound, original)
      const positioned = fold.rows
      const b = rekeyBucketIndexes(original, fold, positioned)
      const rows = lastBoundOccurrence(positioned)
      const rowIds = new Set(rows.map(row => row.id))
      const confirmed = new Set(rows.flatMap(row => row.clientMessageId ? [row.clientMessageId] : []))
      const needed = retainedPending(b).filter(row => !rowIds.has(row.id) && !confirmed.has(row.clientMessageId ?? row.id))
      const pending = needed.filter(isPendingTailMessage)
      const liveOrder = [...new Set([...(b.historyLiveOrder ?? []), ...needed.map(row => row.id)])].filter(id => !rowIds.has(id) && !confirmed.has(b.messagesById[id]?.clientMessageId ?? id)).slice(-100)
      const toolOwners = rekeyToolOwners(savedToolCallOwners(staged, bound), fold)
      const live = applySavedToolOwnership(liveOrder.flatMap(id => b.messagesById[id] ? [b.messagesById[id]] : []), toolOwners)
      // Refreshed saved rows re-settle their spans exactly as a page commit
      // does, or a reconstructed helper row would lose its span (I3).
      rememberHistoryReadFacts(sid, rows, contexts, owner.readTick)
      const spans = settleHistorySpans(sid, applySavedToolOwnership([...rows, ...pending], toolOwners), live, b.pendingSpanUpdatesBySpanId)
      const patch = historyRowsPatch(b, [...spans.rows, ...live], ordered)
      patch.toolCallOwnerMessageId = savedToolOwnerPatch(patch.toolCallOwnerMessageId, toolOwners, patch.messagesById)
      patch.historySourceAliases = Object.fromEntries(positioned.flatMap(row => patch.messagesById?.[row.id] ? [[row.historyPosition!, row.id]] : []))
      return keepUnsavedNotices(original, { ...patch, messageOrder: [...new Set(spans.rows.map(row => row.id))], historyLiveOrder: liveOrder,
        spanBySpanId: { ...patch.spanBySpanId, ...spans.index },
        sessionTokens: mergeRecordedSessionTokens(b.sessionTokens, recordedTokens),
        historyNotice: ordered.length < oldLength ? (ordered.length ? 'Some loaded messages have expired.' : 'These loaded messages have expired.') : undefined,
        history: { ...patch.history!, serverState: { status: 'available' }, historyLoaded: true,
          olderBoundary: ordered[0] ?? null, newerBoundary: ordered.at(-1) ?? null,
          ...(ordered.length ? {} : { hasEarlier: null, hasLater: null }) } })
    })
  }
  const sizing = (value?: HistoryPageSizing) => value ?? { limit: 20, min_rows: 20 }
  function older(sid: string, size?: HistoryPageSizing, cross = false): Promise<void> {
    const bucket = state(sid)
    if (!bucket || !bucket.history.hasEarlier || !bucket.history.olderBoundary || bucket.history.requests.refresh.status !== 'idle' || (!cross && reachedClosedClear(bucket))) return Promise.resolve()
    return request(sid, 'older', { before: bucket.history.olderBoundary, ...sizing(size) })
  }
  function refreshLoaded(sid: string): Promise<void> {
    const range = state(sid)?.history.readerRange
    return range ? request(sid, 'refresh', { ...range, limit: 100, min_rows: 20 }) : Promise.resolve()
  }
  /** Repeat a failed read from the current edge: the saved one may have moved. */
  function retryFailed(sid: string, kind: HistoryActionKind, saved: SessionHistoryQuery): Promise<void> {
    const history = state(sid)?.history
    const size = { limit: saved.limit, min_rows: saved.min_rows }
    if (kind === 'latest') return request(sid, kind, saved)
    if (kind === 'refresh' && history?.readerRange) return refreshLoaded(sid)
    if (kind === 'newer' && history?.newerBoundary) return request(sid, kind, { after: history.newerBoundary, ...size })
    if (kind === 'older' && history?.olderBoundary) return request(sid, kind, { before: history.olderBoundary, ...size })
    settleRead(sid, kind) // nothing is loaded any more, so there is no edge to ask from
    return Promise.resolve()
  }
  return {
    loadLatestHistory: (sid, size) => request(sid, 'latest', size ?? { limit: 40, min_rows: 20 }),
    loadOlderHistory: older,
    loadNewerHistory: (sid, size) => {
      const bucket = state(sid)
      return bucket?.history.hasLater && bucket.history.newerBoundary && bucket.history.requests.refresh.status === 'idle'
        ? request(sid, 'newer', { after: bucket.history.newerBoundary, ...sizing(size) }) : Promise.resolve()
    },
    showEarlierHistory: (sid, position, size) => {
      const bucket = state(sid)
      const clear = bucket && reachedClosedClear(bucket)
      if (!clear || clear.historyPosition !== position) return Promise.resolve()
      withBucket(sid, b => ({ history: { ...b.history, viewMode: 'historical', openedClearPositions: [...new Set([...b.history.openedClearPositions, position])] } }))
      return older(sid, size, true)
    },
    returnToLatestHistory: (sid, size) => request(sid, 'latest', size ?? { limit: 40, min_rows: 20 }),
    refreshLoadedHistory: refreshLoaded,
    retryHistory: (sid, kind) => {
      if (kind === 'latest' && state(sid)?.history.serverState?.status === 'unavailable') {
        const active = state(sid)!
        if (active.history.requests.latest.status === 'loading') return Promise.resolve()
        const sent = useConnectionStore.getState().connection?.send({ type: 'attach_session', session_id: sid })
        withBucket(sid, b => ({ history: { ...b.history, requests: { ...b.history.requests, latest: { status: sent ? 'loading' : 'error', error: sent ? b.history.requests.latest.error : copy.latest, attempt: b.history.requests.latest.attempt + 1 } } } }))
        return Promise.resolve()
      }
      const query = failed.get(sid)?.get(kind)
      return query ? retryFailed(sid, kind, query) : kind === 'latest' ? request(sid, 'latest', { limit: 40, min_rows: 20 }) : Promise.resolve()
    },
    expandHistoryText: (sid, position) => withBucket(sid, b => ({ historyExpandedText: { ...b.historyExpandedText, [position]: true } })),
    enterHistoryReading: sid => withBucket(sid, b => b.history.viewMode === 'historical' || !b.messageOrder.length ? {} : { history: { ...b.history, viewMode: 'historical' } }),
    releaseSessionHistory: sid => {
      abortHistoryReads(sid)
      releaseHistoryEntryReads(sid)
      releaseHistoryProtection(sid)
      queryClient.removeQueries({ queryKey: ['messages', sid] })
      queryClient.removeQueries({ queryKey: ['session-detail', sid] })
      withBucket(sid, b => {
        const pending = retainedPending(b)
        const clean = historyRowsPatch(b, pending, [])
        return { ...clean, historyNotice: undefined, historyNeedsSnapshot: true, historyExpandedText: undefined, history: { ...emptyHistoryState(), viewGeneration: b.history.viewGeneration + 1 } }
      })
    },
  }
}

function validateReadDomain(page: SessionHistoryPage, query: SessionHistoryQuery, action: HistoryActionKind): void {
  const expected = action === 'refresh' ? 'window_refresh' : action
  if (page.page_info.mode !== expected || (query.before && page.entries.some(entry => entry.historyPosition === query.before)) || (query.after && page.entries.some(entry => entry.historyPosition === query.after))) throw new Error('Inconsistent history read domain.')
}
