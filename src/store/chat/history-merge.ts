import type { HistoryActionKind } from './types'
import type { Attachment } from '@/lib/api/generated/openapi-types'
import type { SessionHistoryPage, SessionHistoryEntry } from '@/lib/api/history-types'
import type { ChatMessage, MediaAttachment, SessionChatState } from './types'
import { historyMetadata, historyRowsPatch, mergeHistoryEntry, retainedPending } from './history-state'
import { isClearContextMarker } from '@/lib/clearMarker'
import { mediaRefURL } from '@/lib/library-attachment'
import { mergeRecordedSessionTokens } from './session-usage'
import { applySpanFrame } from './slices/span-frames'
import { emptySessionState } from './session'
import type { HistorySpanFrame } from '@/lib/api/sessions'
import { fallbackNoteKey } from './slices/provider-frames'
import { compatibleSource, currentCallOffsets, joinParts, localHistoryKey, partTexts, recordPartAnchors, rowSourceIds, singlePart, stampPartAnchors } from './history-parts'
import { reportDuplicateMessageId } from './messages'
import { boundDisplaySlots, foldTurnSegments, rekeyBucketIndexes, rekeyToolOwners } from './history-fold'

/** Expected contradiction in a page's relation to the current reader. */
export class HistoryPageProtocolError extends Error {}

/** A valid page cannot currently replace a protected reader edge. */
export class HistoryPageDeferredError extends Error {
  constructor() {
    super('Loading this page is paused to protect your reading position. Scroll or move focus, then retry.')
    this.name = 'HistoryPageDeferredError'
  }
}

// DOM/measurement protection is ephemeral and never serialized into chat state.
const protection = new Map<string, ReadonlySet<string>>()
export function protectHistoryPositions(sessionId: string, positions: ReadonlySet<string>): void { protection.set(sessionId, positions) }
export function releaseHistoryProtection(sessionId: string): void { protection.delete(sessionId) }

// Persisted span facts per session and span. Paged history can hold a span's
// start and its later state/end on different pages (or only in a page's
// bounded context), so the facts outlive one page and are re-settled whenever
// the start row is on the reader. Never serialized.
//
// Chronology (final-gate I2): facts are remembered once per READ (a page, a
// refresh) or live frame, never by re-reading rows already on the reader. A
// read stamps its facts with one tick and ranks them in page order; its page
// context is the server's latest state at the read's cut, so it ranks above the
// read's own entries; a later read or live frame ranks above an earlier one.
// Settlement applies the latest state and message by that ranking, so an older
// page loaded later cannot overwrite the state a newer read established.
//
// Bound (final-gate I4/F4, spec D9): each span keeps only the facts settlement
// reads, the latest of each kind (SpanRecord), and the memory holds only spans
// a retained row still carries: a saved span source row within the 500-group
// reader, or a span drawn on a reader or 100-row live-tail row. Every other
// span's facts are released at each history commit and whenever a live frame
// opens a new span record.
type SpanFact = { frame: HistorySpanFrame; tick: number; rank: number } // not-wire-format: in-memory settlement bookkeeping
type HistoryContext = SessionHistoryPage['page_info']['context'] | undefined // not-wire-format: alias of a generated type
type SubagentMessage = Extract<HistorySpanFrame, { type: 'subagent_message' }> // not-wire-format: alias of a generated type
// One slot per fact kind settlement applies. `statusMessage` is the latest
// message that sets the span's status line (span-frames.ts::reduceSubagentMessage),
// `lastMessage` the latest message of any other kind, which only refreshes the
// update time; the line therefore shows exactly what in-order application of
// every message would show. `ran` holds the server's proof that the child left
// the queue (a page context's has_run, F4-arch) or a recorded ran-state.
type SpanRecord = { state?: SpanFact; statusMessage?: SpanFact; lastMessage?: SpanFact; notDelivered?: SpanFact; end?: SpanFact; ran: boolean } // not-wire-format: in-memory settlement bookkeeping
type FactSlot = Exclude<keyof SpanRecord, 'ran'>
const spanFacts = new Map<string, Map<string, SpanRecord>>()
let factTick = 0
export function releaseHistorySpanFacts(sessionId?: string): void {
  if (sessionId === undefined) spanFacts.clear()
  else spanFacts.delete(sessionId)
}

const laterFact = (a: SpanFact, b: SpanFact) => a.tick - b.tick || a.rank - b.rank
/** Lifecycle states that prove the child left the queue (span-frames.ts' sticky hasRun). */
const RAN_STATES: ReadonlySet<string> = new Set(['running', 'needs_input', 'paused', 'completed'])
const setsStatusLine = (frame: SubagentMessage) => frame.kind === 'steer' || frame.kind === 'respond' || !!frame.text

function factSlots(frame: HistorySpanFrame): FactSlot[] {
  switch (frame.type) {
    case 'subagent_state': return ['state']
    case 'subagent_end': return ['end']
    case 'subagent_message':
      if (frame.kind === 'not_delivered') return ['notDelivered']
      return setsStatusLine(frame) ? ['statusMessage', 'lastMessage'] : ['lastMessage']
    default: return [] // the start lives on its own row
  }
}

function rememberSpanFact(sessionId: string, fact: SpanFact): void {
  const slots = factSlots(fact.frame)
  if (!slots.length) return
  const record = spanRecord(sessionId, fact.frame.span_id)
  for (const slot of slots) {
    const prior = record[slot]
    if (!prior || laterFact(fact, prior) > 0) record[slot] = fact
  }
  if (fact.frame.type === 'subagent_state' && RAN_STATES.has(fact.frame.state)) record.ran = true
}

function spanRecord(sessionId: string, spanId: string): SpanRecord {
  const bySpan = spanFacts.get(sessionId) ?? new Map<string, SpanRecord>()
  spanFacts.set(sessionId, bySpan)
  let record = bySpan.get(spanId)
  if (!record) bySpan.set(spanId, record = { ran: false })
  return record
}

/** The spans a retained row still carries: a saved span source row (start, state, message or end), or a span drawn on a row. */
function retainedSpanIds(rows: Iterable<ChatMessage>): Set<string> {
  const ids = new Set<string>()
  for (const row of rows) {
    if (row.role === 'assistant' && row.historySpanFrame) ids.add(row.historySpanFrame.span_id)
    for (const span of row.spans ?? []) ids.add(span.spanId)
  }
  return ids
}

/**
 * Release every span no retained row carries. A span whose live update beat
 * its start (the bucket's parked pendingSpanUpdatesBySpanId, itself capped at
 * PENDING_SPAN_UPDATE_CAP) keeps its record until that start arrives.
 */
function releaseDetachedSpanFacts(sessionId: string, rows: Iterable<ChatMessage>, parked: SessionChatState['pendingSpanUpdatesBySpanId']): void {
  const bySpan = spanFacts.get(sessionId)
  if (!bySpan) return
  const keep = retainedSpanIds(rows)
  for (const spanId of Object.keys(parked ?? {})) keep.add(spanId)
  for (const spanId of [...bySpan.keys()]) if (!keep.has(spanId)) bySpan.delete(spanId)
}

/**
 * The chronology tick of a read that starts now (architect N2). A read ranks
 * its facts by when it STARTED, so a live frame recorded while its response
 * was pending outranks that older response at commit time.
 */
export function beginHistoryReadTick(): number {
  return ++factTick
}

/**
 * Remember one read's span facts: its entries in page order, then each page
 * context in fetch order, above the entries. `tick` is the read's start tick
 * (beginHistoryReadTick); a read without one ranks as starting now.
 */
export function rememberHistoryReadFacts(sessionId: string, entries: ChatMessage[], contexts: ReadonlyArray<HistoryContext>, tick = ++factTick): void {
  entries.forEach((row, rank) => {
    if (row.role === 'assistant' && row.historySpanFrame) rememberSpanFact(sessionId, { frame: row.historySpanFrame, tick, rank })
  })
  contexts.forEach((context, i) => {
    for (const span of context?.spans ?? []) {
      if (span.has_run === true) spanRecord(sessionId, span.span_id).ran = true
      for (const frame of [span.state, span.message, span.end]) if (frame) rememberSpanFact(sessionId, { frame, tick, rank: entries.length + i })
    }
  })
}

/**
 * A live subagent_* frame is also a recorded span fact (final-gate I1/F2): the
 * live reducer updates the span on its row at once, and recording the same
 * frame here means a later history settlement (an unrelated older page, a
 * refresh) rebuilds that row WITH the live end or state instead of restoring
 * the older cached running state. Opening a new span record first releases the
 * spans no row of `bucket` still carries (I4/F4).
 */
export function rememberLiveSpanFact(sessionId: string, frame: HistorySpanFrame, bucket: SessionChatState | undefined): void {
  if (bucket && !spanFacts.get(sessionId)?.has(frame.span_id)) releaseDetachedSpanFacts(sessionId, Object.values(bucket.messagesById), bucket.pendingSpanUpdatesBySpanId)
  rememberSpanFact(sessionId, { frame, tick: ++factTick, rank: 0 })
}

/** Counts of the span-fact memory for one session; see historySpanFactStats. */
export interface HistorySpanFactStats {
  /** Spans the session's fact memory currently retains. */
  spans: number
  /** Retained facts per span id. */
  factsBySpan: Record<string, number>
  /** Retained facts per span id that carry a free-text body. */
  payloadFactsBySpan: Record<string, number>
}

const recordFacts = (record: SpanRecord) => [...new Set([record.notDelivered, record.statusMessage, record.lastMessage, record.state])].filter((fact): fact is SpanFact => !!fact)

/**
 * Read-only diagnostic of the private span-fact memory, for tests only (#1266
 * I4/F4 bound): COUNTS, never a fact body, never logged, no wire or UI surface.
 * A payload-bearing fact carries a free-text body: a message's `text`, or an
 * end's `final_result` or `message`. An unknown session reports zero spans.
 */
export function historySpanFactStats(sessionId: string): HistorySpanFactStats {
  const stats: HistorySpanFactStats = { spans: 0, factsBySpan: {}, payloadFactsBySpan: {} }
  for (const [spanId, record] of spanFacts.get(sessionId) ?? []) {
    const facts = [...recordFacts(record), ...(record.end ? [record.end] : [])]
    stats.spans += 1
    stats.factsBySpan[spanId] = facts.length
    stats.payloadFactsBySpan[spanId] = facts.filter(fact => carriesPayload(fact.frame)).length
  }
  return stats
}

function carriesPayload(frame: HistorySpanFrame): boolean {
  if (frame.type === 'subagent_message') return frame.text !== undefined
  if (frame.type === 'subagent_end') return frame.final_result !== undefined || frame.message !== undefined
  return false
}

/**
 * Settle persisted span facts onto their start rows (ADR-091 D7/I-4, #1266):
 * the span lives on its start entry's own row, as replay has always placed it.
 * It is rebuilt with the live path's own rules (applySpanFrame): the start,
 * then the latest not-delivered note, messages and state by recorded
 * chronology, then the end, which is authoritative. hasRun stays sticky across
 * every recorded state and the server's has_run proof. Rows carrying only
 * state/message/end stay silent; a span whose start is not on the reader
 * draws nothing until that page loads.
 * A span a live row already holds is left to the live row. Every commit of
 * saved rows runs it, after remembering its read (rememberHistoryReadFacts):
 * page loads and the loaded-window refresh (history.ts::refresh, I3). It then
 * releases the facts of every span neither `rows` nor `retained` (the live
 * tail kept beside the reader) still carries, except spans `parked` before
 * their start (I4/F4, D9).
 */
export function settleHistorySpans(sessionId: string, rows: ChatMessage[], retained: ChatMessage[] = [], parked?: SessionChatState['pendingSpanUpdatesBySpanId']): { rows: ChatMessage[]; index: SessionChatState['spanBySpanId'] } {
  // No recorded facts yet is not "no spans": a saved start alone still draws
  // its helper (architect N1), so settlement never short-circuits here.
  const bySpan = spanFacts.get(sessionId)
  const index: NonNullable<SessionChatState['spanBySpanId']> = {}
  const live = new Set(rows.filter(row => !row.historyPosition).flatMap(row => row.spans?.map(span => span.spanId) ?? []))
  const settled = rows.map(row => {
    const start = row.role === 'assistant' ? row.historySpanFrame : undefined
    if (start?.type !== 'subagent_start' || live.has(start.span_id)) return row
    const record = bySpan?.get(start.span_id)
    const updates = record ? recordFacts(record).sort(laterFact) : []
    let mini: SessionChatState = { ...emptySessionState(), messagesById: { [row.id]: { ...row, spans: undefined } }, messageOrder: [row.id] }
    mini = { ...mini, ...applySpanFrame(mini, start, sessionId) }
    for (const fact of [...updates, ...(record?.end ? [record.end] : [])]) {
      if (!mini.spanBySpanId?.[start.span_id]) break // ended: nothing applies after an end
      mini = { ...mini, ...applySpanFrame(mini, fact.frame, sessionId) }
    }
    const entry = mini.spanBySpanId?.[start.span_id]
    if (entry) index[start.span_id] = entry
    // The span reducers only touch the row's spans; status stays the saved one.
    const result = mini.messagesById[row.id]
    return record?.ran ? { ...result, spans: result.spans?.map(span => span.spanId === start.span_id ? { ...span, hasRun: true } : span) } : result
  })
  releaseDetachedSpanFacts(sessionId, [...settled, ...retained], parked)
  return { rows: settled, index }
}

/**
 * Saved ownership of tool calls wins (UAT RR-V-LIVE-READ). A live tool call
 * carries no message ID, so it attaches to the open text bubble, while saved
 * history may record it on its own tool-only entry. mergeHistoryEntry keeps a
 * finished live call its saved row lacks; when another saved entry owns that
 * call ID, drop it from every other row and point its live owner at the saved
 * row, so the call is drawn exactly once.
 */
export function savedToolCallOwners(entries: readonly ChatMessage[], rows: readonly ChatMessage[]): Map<string, string> {
  const owners = new Map<string, string>()
  entries.forEach((entry, i) => { for (const call of entry.tool_calls ?? []) owners.set(call.id, rows[i].id) })
  return owners
}

export function applySavedToolOwnership(rows: ChatMessage[], owners: ReadonlyMap<string, string>): ChatMessage[] {
  if (!owners.size) return rows
  return rows.map((row): ChatMessage => {
    if (row.role !== 'assistant' || !row.tool_calls) return row
    const calls = row.tool_calls.filter(call => (owners.get(call.id) ?? row.id) === row.id)
    return calls.length !== row.tool_calls.length ? { ...row, tool_calls: calls } : row
  })
}

/**
 * Point live owners at the saved owning row, and record the saved owner of
 * every saved call whose row the reader retains (#1452 D1 B83: a saved
 * tool-only record keeps its ownership however its page arrived).
 */
export function savedToolOwnerPatch(ownerMap: Record<string, string> | undefined, owners: ReadonlyMap<string, string>, retained: Record<string, ChatMessage> = {}): Record<string, string> | undefined {
  if (!owners.size) return ownerMap
  const saved = [...owners].filter(([, owner]) => retained[owner])
  return { ...Object.fromEntries(Object.entries(ownerMap ?? {}).map(([call, owner]) => [call, owners.get(call) ?? owner])), ...Object.fromEntries(saved) }
}

export function currentHistoryEntries(bucket: SessionChatState): SessionHistoryEntry[] {
  const byPosition = new Map(Object.values(bucket.messagesById).filter(row => row.historyPosition).map(row => [row.historyPosition!, row as SessionHistoryEntry]))
  return bucket.history.readerPositions.flatMap(position => {
    const alias = bucket.historySourceAliases?.[position]
    const row = byPosition.get(position) ?? (alias ? bucket.messagesById[alias] : undefined)
    return row ? [{ ...row, historyPosition: position } as SessionHistoryEntry] : []
  })
}

/** The source a part of the row displayed at `position` recorded as bound there, if any. */
function boundSourceAt(bucket: SessionChatState, position: string): string | undefined {
  const id = bucket.historySourceAliases?.[position]
  return id ? bucket.messagesById[id]?.historyParts?.find(part => part.position === position)?.sourceId : undefined
}

/**
 * Bind one saved record onto the one compatible row that displays its source
 * (S1/S2). A row with a part list changes only that part: live text stays
 * exactly when today's whole-row rule (mergeHistoryEntry's liveWins) would
 * keep it, otherwise that part alone takes its saved text, and the row's text
 * is its parts joined with their recorded joiners. A part already bound to
 * another occurrence keeps its binding and text; the record's position only
 * names the same row (no text dropped or doubled). Returns undefined when the
 * record must not bind (a legacy alias row already holding another position).
 */
function bindToRow(row: ChatMessage, entry: SessionHistoryEntry, original: ChatMessage | undefined, captured: ChatMessage | undefined, live: LiveAnchors): ChatMessage | undefined {
  const parts = row.historyParts
  if (!parts) {
    // A row without a part list merges whole, as before part tracking. A
    // legacy alias claim binds only the one saved source the row represents.
    if (row.id !== entry.id && (row !== original || (row.historyPosition && row.historyPosition !== entry.historyPosition))) return undefined
    return original ? mergeHistoryEntry({ ...entry, id: row.id }, original, captured) : { ...entry, id: row.id }
  }
  const index = parts.findIndex(part => part.sourceId === entry.id)
  if (parts[index].position && parts[index].position !== entry.historyPosition) return { ...row, historyPosition: entry.historyPosition }
  const texts = partTexts(row)
  if (!texts) return { ...(original ? mergeHistoryEntry({ ...entry, id: row.id }, original, captured) : { ...entry, id: row.id }), historyParts: undefined }
  const liveWins = !!original && (original !== captured || original.isStreaming === true || original.status === 'streaming')
  const shown = texts.map((text, i) => i === index && !liveWins ? entry.content ?? '' : text)
  // S10: anchors become part-relative before any part's text changes.
  const anchored = recordPartAnchors(parts, texts, currentCallOffsets(row, live.owned(row.id), live.starts))
  const joined = joinParts(anchored.map((part, i) => i !== index ? part : {
    ...part, position: entry.historyPosition, callIds: (entry.tool_calls ?? []).map(call => call.id),
    // S9: a part whose saved text wins carries that text's preview size; live text has none.
    ...(liveWins ? {} : { text: 'saved' as const, originalSizeBytes: entry.contentOriginalSizeBytes }),
  }), shown)
  // Undefined baseline: the current row wins; the row itself as baseline: the saved record wins.
  // Thumbnail groups still compare with the captured row (SFH-R2-01): a
  // streaming row must not make an unchanged group newer than its save.
  const merged = inPartOrder(mergeHistoryEntry({ ...entry, id: row.id }, row, liveWins ? undefined : row, liveWins ? captured : row), row, entry)
  return stampPartAnchors({ ...merged, content: joined.content, historyParts: joined.historyParts, mergedReplayIds: row.mergedReplayIds,
    historyPosition: entry.historyPosition, contentOriginalSizeBytes: undefined,
    ...(row.historyRenderKey ? { historyRenderKey: row.historyRenderKey } : {}) }, joined.historyParts, shown)
}

/** A combined row keeps its earlier parts' tool calls first; a later part's calls follow (source order). */
function inPartOrder(merged: ChatMessage, row: ChatMessage, entry: SessionHistoryEntry): ChatMessage {
  if (merged.role !== 'assistant' || !merged.tool_calls?.length) return merged
  const order = [...(row.tool_calls ?? []), ...(entry.tool_calls ?? [])].map(call => call.id)
  const rank = (id: string) => { const i = order.indexOf(id); return i === -1 ? order.length : i }
  return { ...merged, tool_calls: [...merged.tool_calls].sort((a, b) => rank(a.id) - rank(b.id)) }
}

/** The bucket's live (unbaked) tool calls per owning row, and their witnessed start snapshots. */
interface LiveAnchors { owned: (rowId: string) => string[]; starts: Readonly<Record<string, string>> } // not-wire-format: in-memory binding input

function liveAnchors(bucket: SessionChatState): LiveAnchors {
  return { owned: rowId => bucket.toolCallOrder.filter(id => bucket.toolCallOwnerMessageId?.[id] === rowId), starts: bucket.textAtToolCallStart }
}

/**
 * #1452 D1 S1/S1a/S3/S4/S6: the one binding function every saved-record entry
 * point uses (REST pages and their callers, the WS snapshot commit and the
 * loaded-window refresh). Returns one positioned row per entry, in order.
 *
 * Ownership is looked up by recorded source first: a record binds only when
 * EXACTLY ONE compatible row (same role; same turn and producer when both are
 * known) displays its id. Otherwise it is its own row, keyed by its own id
 * unless an incompatible row already occupies that display key; only then it
 * gets a position-derived client-local key, its part list keeps the source id
 * and the existing duplicate-ID diagnostic is recorded. A position whose
 * recorded part names a different source is a protocol contradiction and is
 * never silently rebound.
 */
export function bindHistoryEntries(bucket: SessionChatState, entries: readonly SessionHistoryEntry[], baseline: Record<string, ChatMessage>): ChatMessage[] {
  const work = new Map<string, ChatMessage>()
  const value = (id: string) => work.get(id) ?? bucket.messagesById[id]
  const bySource = new Map<string, string[]>()
  const index = (row: ChatMessage) => {
    for (const source of new Set(rowSourceIds(row))) {
      const owners = bySource.get(source) ?? []
      if (!owners.includes(row.id)) bySource.set(source, [...owners, row.id])
    }
  }
  Object.values(bucket.messagesById).forEach(index)
  const live = liveAnchors(bucket)
  const rows = entries.map(entry => {
    const bound = boundSourceAt(bucket, entry.historyPosition)
    if (bound !== undefined && bound !== entry.id) throw new HistoryPageProtocolError('History position changed its source.')
    // S1a: a position already displayed by a row showing this same source
    // stays on that row (the same occurrence re-read), whatever else claims it.
    const prior = bucket.historySourceAliases?.[entry.historyPosition]
    const priorRow = prior ? value(prior) : undefined
    // B1 (fix round 1): a saved completion-error record (system entry, status
    // 'error') binds to the live error row it was already delivered as — that
    // row carries the record's id as `errorEntryId`, the same identity the WS
    // replay path stamps for live→replay dedup. Without this, a reload after
    // the live notice minted a second, presentation-less row beside it: the
    // delivered form (role, refusal notice, error stamp) is the live row, so
    // the record contributes only its saved position and never relabels or
    // replaces it. Identity is exact (the entry id is unique), so only the
    // same event ever matches; with no live row the normal path below applies.
    //
    // The role is not part of that identity. A history page carries a failed
    // reply's record without a role and without its failure code, so the page
    // reader files it as an assistant row; the row already drawn for it (from
    // the live frame or the reopened chat) is the only holder of the code and
    // with it of the line's action. Binding by role alone let a later page
    // read put a code-less copy in its place.
    const errorOwner = entry.status === 'error' && entry.role !== 'user'
      ? [...work.values(), ...Object.values(bucket.messagesById)].find(row => row.errorEntryId === entry.id)
      : undefined
    if (errorOwner) {
      const merged = { ...errorOwner, historyPosition: entry.historyPosition }
      work.set(merged.id, merged)
      return merged
    }
    const owners = priorRow && rowSourceIds(priorRow).includes(entry.id) && compatibleSource(priorRow, entry) ? [priorRow]
      : (bySource.get(entry.id) ?? []).flatMap(id => value(id) ? [value(id)] : []).filter(row => compatibleSource(row, entry))
    const merged = owners.length === 1 ? bindToRow(owners[0], entry, bucket.messagesById[owners[0].id], baseline[owners[0].id], live) : undefined
    if (merged) { work.set(merged.id, merged); return merged }
    const saved = withSentFiles(entry, bucket)
    let row = saved
    // S3: two claimants of one occurrence both stay, diagnosed, nothing dropped.
    const occupied = !!value(entry.id)
    if (occupied || owners.length > 1) reportDuplicateMessageId(entry.id)
    if (occupied) {
      row = { ...saved, id: localHistoryKey(entry.historyPosition), historyParts: singlePart(entry.id, entry.historyPosition) }
    }
    work.set(row.id, row)
    index(row)
    return row
  })
  // A combined row bound at several positions shows its final value at each.
  const final = rows.map(row => row.historyParts ? { ...work.get(row.id)!, historyPosition: row.historyPosition } : row)
  return keepLiveSettlements(final, bucket)
}

/**
 * The saved copy of a message this tab sent has a new id, and an answer without
 * its files is not a removal (see mergeHistoryEntry). It takes them from the
 * tab's own row of the same client message, which it replaces. A saved list
 * stays the list that counts, but a media reference in it has no file name.
 */
function withSentFiles(entry: SessionHistoryEntry, bucket: SessionChatState): ChatMessage {
  const saved: ChatMessage = entry
  if (saved.role !== 'user' || !saved.clientMessageId || saved.media?.length) return saved
  const sent = Object.values(bucket.messagesById).find(row => row.role === 'user' && (row.clientMessageId ?? row.id) === saved.clientMessageId)
  if (sent?.role !== 'user' || !(sent.attachments?.length || sent.media?.length)) return saved
  if (saved.attachments?.length) return { ...saved, media: namedMedia(saved.attachments, sent.media ?? []) }
  return { ...saved, attachments: sent.attachments, media: sent.media }
}

/**
 * The sent items for a saved list, in the saved order, so the names survive.
 * Undefined when a file of the list was not sent from here (the row then draws
 * the saved list), or when every path in it already ends in the file's name.
 */
function namedMedia(saved: readonly Attachment[], sent: readonly MediaAttachment[]): MediaAttachment[] | undefined {
  if (!saved.some(file => file.path.startsWith('media://'))) return undefined
  const left = [...sent]
  const named = saved.flatMap(({ path }) => {
    const at = left.findIndex(item => path.startsWith('media://') ? item.url === mediaRefURL(path) : item.filename === path.slice(path.lastIndexOf('/') + 1))
    return at < 0 ? [] : left.splice(at, 1)
  })
  return named.length === saved.length ? named : undefined
}

type SavedToolCall = NonNullable<ChatMessage['tool_calls']>[number] // not-wire-format: alias of the SPA tool-call shape

/** Every tool call the rows hold, by call id (a later row's copy wins). */
function callsById(rows: Iterable<ChatMessage>): Map<string, SavedToolCall> {
  return new Map([...rows].flatMap(row => (row.tool_calls ?? []).map(call => [call.id, call] as [string, SavedToolCall])))
}

/**
 * #2084 F-1: a call's status only moves forward (pending, running, settled;
 * the SPA shows a saved pending call as running). Once the tab holds a settled
 * copy of a call, live or saved, a read's running copy of it is a stale
 * snapshot, whatever the read's age and wherever the call now sits: the read's
 * record may be its own source row, not the row that holds the settlement. Keep
 * the held outcome (and so its result's workspace link); every other field
 * stays the saved record's. A settled read copy is left alone, so the newer
 * settlement wins. Ruling: omnipus-coordination
 * decisions/2026-12-04-ca-2084-settled-wins.md.
 */
function keepLiveSettlements(rows: ChatMessage[], bucket: SessionChatState): ChatMessage[] {
  const live = callsById(Object.values(bucket.messagesById))
  for (const [id, call] of Object.entries(bucket.toolCalls)) live.set(id, call)
  const heldSettlement = (call: SavedToolCall): SavedToolCall | undefined => {
    const current = live.get(call.id)
    return call.status === 'running' && current && current.status !== 'running' ? current : undefined
  }
  return rows.map(row => {
    if (!row.tool_calls?.some(call => heldSettlement(call))) return row
    return { ...row, tool_calls: row.tool_calls.map(call => {
      const current = heldSettlement(call)
      return current ? { ...call, status: current.status, result: current.result, error: current.error, duration_ms: current.duration_ms } : call
    }) }
  })
}

/** S8 as changed by S11: a row with parts takes its slot at its first bound position (history-fold.ts). */
export const lastBoundOccurrence = boundDisplaySlots

/**
 * S11c J2 (6c UAT U-D1-4): a tool_call_start that arrived before the snapshot
 * committed minted a placeholder bubble of the active turn holding only the
 * live card. The saved open segment of that turn now trails the reader, so the
 * card moves onto it exactly as a start arriving after the commit attaches to
 * the trailing assistant row: owner, text-at-start snapshot and paragraph seam.
 */
function adoptLiveToolBubbles(bucket: SessionChatState, positioned: ChatMessage[], liveTurn: string): { bucket: SessionChatState; positioned: ChatMessage[] } | undefined {
  const tailIndex = positioned.length - 1
  const tail = positioned[tailIndex]
  if (tail?.role !== 'assistant' || tail.turnId !== liveTurn) return undefined
  const owners = bucket.toolCallOwnerMessageId ?? {}
  const liveCalls = bucket.toolCallOrder.filter(id => bucket.toolCalls[id] && owners[id])
  const placeholders = new Set(retainedPending(bucket).filter(row => row.role === 'assistant' && !row.historyPosition &&
    row.turnId === liveTurn && !row.content && !row.tool_calls?.length && !row.spans?.length && liveCalls.some(id => owners[id] === row.id)).map(row => row.id))
  if (!placeholders.size) return undefined
  const moved = liveCalls.filter(id => placeholders.has(owners[id]))
  const textAtToolCallStart = { ...bucket.textAtToolCallStart }
  for (const id of moved) if (!textAtToolCallStart[id]) textAtToolCallStart[id] = tail.content ?? ''
  const messagesById = { ...bucket.messagesById }
  for (const id of placeholders) delete messagesById[id]
  return {
    bucket: {
      ...bucket, messagesById, textAtToolCallStart,
      messageOrder: bucket.messageOrder.filter(id => !placeholders.has(id)),
      historyLiveOrder: bucket.historyLiveOrder?.filter(id => !placeholders.has(id)),
      toolCallOwnerMessageId: { ...owners, ...Object.fromEntries(moved.map(id => [id, tail.id])) },
    },
    positioned: positioned.map((row, index) => index === tailIndex ? { ...row, pendingTextBoundary: true } : row),
  }
}

export function applyHistoryPageToBucket(bucket: SessionChatState, page: SessionHistoryPage, action: HistoryActionKind, baseline: Record<string, ChatMessage> = bucket.messagesById, readTick?: number): Partial<SessionChatState> {
  const history = bucket.history
  const old = currentHistoryEntries(bucket)
  const pagePositions = page.entries.map(entry => entry.historyPosition)
  const existingPositions = new Set(history.readerPositions)
  const oldOverlap = history.readerPositions.filter(position => pagePositions.includes(position))
  const newOverlap = pagePositions.filter(position => existingPositions.has(position))
  if (oldOverlap.join() !== newOverlap.join()) throw new HistoryPageProtocolError('Contradictory history overlap.')
  if ((action === 'older' || action === 'newer') && page.entries.length && page.entries.every(entry => existingPositions.has(entry.historyPosition))) throw new HistoryPageProtocolError('History boundary did not advance.')
  // #1452 D1: every saved record binds through the shared part-aware
  // binding (S6); a combined row already on the reader takes its new value at
  // each of its positions.
  const incoming = bindHistoryEntries(bucket, page.entries, baseline)
  const combined = new Map(incoming.filter(row => row.historyParts).map(row => [row.id, row]))
  const current = old.map(row => combined.has(row.id) ? { ...combined.get(row.id)!, historyPosition: row.historyPosition } : row)
  const union = action === 'older' ? [...incoming, ...current] : action === 'newer' ? [...current, ...incoming] : incoming
  const byPosition = new Map<string, ChatMessage>()
  for (const row of union) {
    if (!row.historyPosition) continue
    if (!byPosition.has(row.historyPosition)) byPosition.set(row.historyPosition, row)
  }
  // Incoming values already passed the captured-baseline/live-wins merge. Do
  // not overwrite fresh unchanged history merely because its cached row exists.
  for (const row of incoming) if (row.historyPosition) byPosition.set(row.historyPosition, row)
  let positions = [...byPosition.keys()]
  const trimmed = positions.length > 500
  if (trimmed) {
    const removed = action === 'older' ? positions.slice(500) : positions.slice(0, positions.length - 500)
    const protectedSet = protection.get(page.session_id)
    if (removed.some(position => protectedSet?.has(position))) throw new HistoryPageDeferredError()
    positions = action === 'older' ? positions.slice(0, 500) : positions.slice(-500)
  }
  // #1452 S11: every turn segment of the retained interval is one row; a
  // released position leaves only its own part (S11c).
  let positioned = positions.map(position => byPosition.get(position)!)
  // S11c J2: on a latest read during an active turn, that turn's live row
  // joins its saved open segment (it trails the interval, unbound).
  const liveTurn = action === 'latest' ? bucket.activeTurnId : undefined
  const adopted = liveTurn ? adoptLiveToolBubbles(bucket, positioned, liveTurn) : undefined
  if (adopted) ({ bucket, positioned } = adopted)
  const liveRows = liveTurn ? retainedPending(bucket).filter(row => row.role === 'assistant' && !row.historyPosition && row.turnId === liveTurn && !positioned.some(item => item.id === row.id)) : []
  const fold = foldTurnSegments([...positioned, ...liveRows], bucket)
  const rows = fold.rows.filter(row => row.historyPosition)
  const folded = rekeyBucketIndexes(bucket, fold, rows)
  const rowIds = new Set(rows.map(row => row.id))
  // Canonical duplicate IDs select their last occurrence while source positions
  // remain distinct (S8: a row with parts takes its first); no lexicographic
  // cursor order is inferred.
  const finalRows = boundDisplaySlots(rows)
  const hiddenIds = action === 'latest' ? [] : (folded.historyLiveOrder ?? [])
  const confirmedClients = new Set(finalRows.flatMap(row => row.clientMessageId ? [row.clientMessageId] : []))
  for (const pending of retainedPending(bucket)) {
    if (!hiddenIds.includes(pending.id) && !rowIds.has(pending.id) && !fold.rekeys.has(pending.id) && !confirmedClients.has(pending.clientMessageId ?? pending.id)) finalRows.push(pending)
  }
  if (action === 'latest') {
    for (const current of Object.values(bucket.messagesById)) {
      if (!current.historyPosition && !baseline[current.id] && !fold.rekeys.has(current.id) && !finalRows.some(row => row.id === current.id)) finalRows.push(current)
    }
  }
  const toolOwners = rekeyToolOwners(savedToolCallOwners(page.entries, incoming), fold)
  const hidden = applySavedToolOwnership(hiddenIds.flatMap(id => bucket.messagesById[id] ? [bucket.messagesById[id]] : []), toolOwners)
  rememberHistoryReadFacts(page.session_id, incoming, [page.page_info.context], readTick)
  const spans = settleHistorySpans(page.session_id, applySavedToolOwnership(finalRows, toolOwners), hidden, bucket.pendingSpanUpdatesBySpanId)
  const patch = { ...historyRowsPatch(folded, [...spans.rows, ...hidden], positions), messageOrder: [...new Set(spans.rows.map(row => row.id))], historyLiveOrder: hiddenIds }
  patch.toolCallOwnerMessageId = savedToolOwnerPatch(patch.toolCallOwnerMessageId, toolOwners, patch.messagesById)
  patch.spanBySpanId = { ...patch.spanBySpanId, ...spans.index }
  patch.historySourceAliases = Object.fromEntries(rows.flatMap(row => row.historyPosition && patch.messagesById?.[row.id] ? [[row.historyPosition, row.id]] : []))
  const hasEarlier = action === 'older' || action === 'latest' ? page.has_earlier : (trimmed || history.hasEarlier === true)
  const hasLater = action === 'newer' || action === 'latest' ? page.has_later : (trimmed || history.hasLater === true)
  // PF=A / seams Q4: a REST-loaded fallback note seeds the once-per-turn-and-
  // pair guard (§11.4 item 5, S-107), exactly as its replay carrier does, but
  // only when its turn and BOTH recorded models are known. Never inferred
  // from the note text; a note without a turn seeds nothing.
  const knownPairs = incoming.flatMap(row => row.turnId && row.providerFallbackNote?.answeredModel && row.providerFallbackNote.unavailableModel
    ? [fallbackNoteKey(row.turnId, row.providerFallbackNote.unavailableModel, row.providerFallbackNote.answeredModel)] : [])
  return {
    ...patch, historyNotice: undefined, historyNeedsSnapshot: false, hasEarlierMessages: hasEarlier,
    ...(knownPairs.length ? { providerFallbackPairsSeen: new Set([...(bucket.providerFallbackPairsSeen ?? []), ...knownPairs]) } : {}),
    sessionTokens: mergeRecordedSessionTokens(bucket.sessionTokens, page.session_tokens_total),
    history: {
      ...patch.history!, historyLoaded: true, serverState: { status: 'available' }, pageMetadata: historyMetadata(page),
      viewMode: action === 'latest' ? 'latest' : history.viewMode, hasEarlier, hasLater,
      olderBoundary: positions[0] ?? null, newerBoundary: positions.at(-1) ?? null,
      tailEntries: action === 'latest' ? page.entries.slice(-100) : history.tailEntries,
    },
  }
}

export function reachedClosedClear(bucket: SessionChatState): SessionHistoryEntry | undefined {
  const first = currentHistoryEntries(bucket)[0]
  return first && isClearContextMarker(first) && !bucket.history.openedClearPositions.includes(first.historyPosition) ? first : undefined
}
