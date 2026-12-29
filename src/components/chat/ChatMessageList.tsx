import React, { useCallback, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { defaultRangeExtractor, elementScroll, useVirtualizer, type Range, type Virtualizer } from '@tanstack/react-virtual'
import { ThreadPrimitive } from '@assistant-ui/react'
import type { ChatMessage } from '@/store/chat'
import type { DelegationEvent } from '@/lib/delegationEvents.types'
import { useChatStore } from '@/store/chat'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { showsDetailRow } from '@/lib/detail-level'
import { shouldRenderJudgeVerdictInThread } from '@/lib/toolVisibility'
import { ROOMS_ENABLED } from '@/lib/featureSwitches'
import { collectPairedReplyToIds } from './participantLabel'
import { useChatDelegationEvents } from './useChatDelegationEvents'
import { delegationEventsAtEnd, splitAnchoredDelegationEvents } from '@/lib/delegationEventPlacement'
import { DelegationEventLineColumn } from './DelegationEventLine'
import { RoomTrafficMessage } from './RoomTrafficEntry'
import { JudgeVerdictThreadCard } from './JudgeVerdictThreadCard'
import { SystemMessage, VirtualSystemMessageRow } from './SystemMessageRows'
import { placementOf, useSkillChipData, VirtualUserMessageRow, VirtualAssistantMessageRow, StreamingDelegation, VirtualizerAutoFollow, UserMessage, AssistantMessage } from './ChatScreen'
import { FloatingReturnToLatest, HistoryBoundary, HistoryReaderStatus } from './HistoryBoundary'
import { drawnHistoryRows, historyLayoutHeight, useHistoryViewport } from './useHistoryViewport'
import { getMessageStatusSuffix, indexTurnEndingNotices } from '@/lib/truncation'
import { cn } from '@/lib/utils'
import { Skeleton } from '@/components/ui/skeleton'
import { ThreadRevealContext, useOpenReveal, useRevealCover } from './useOpenReveal'
import { useConversationSource, type ConversationSource } from './conversationSource'
import { CreatedImageProjectionContext, useCreatedImageProjection } from './createdImageProjection'
import { CreatedImageLifecycle } from './CreatedImageLifecycle'

function delegationEventsOutsideRow(events: readonly DelegationEvent[], message: ChatMessage): DelegationEvent[] {
  // The assistant row owns both inline and trailing events using its live-call
  // projection. Splitting again from the unbaked message would draw them twice.
  if (message.role === 'assistant' && message.type !== 'judge_verdict' && !(ROOMS_ENABLED && message.roomRef)) return []
  return splitAnchoredDelegationEvents(events, message.id, placementOf(message)).trailing
}

/**
 * A saved assistant record with nothing of its own to draw -- the content-less
 * turn-start bookkeeping row every agent turn writes -- is still a counted
 * history source group, but it draws no bubble (not even a name header).
 * Only a POSITIVELY silent record qualifies: a plain successful outcome with
 * no body, tools, media, attachments, summary, stop/cutoff status, error,
 * unfinished-turn recovery surface or fallback note. Every
 * other empty row keeps its explanation.
 */
const SILENT_STATUSES: ReadonlySet<string | undefined> = new Set([undefined, 'ok', 'done'])
/**
 * `ownerIds` is the set of message ids that OWN a tool call (the values of the
 * store's toolCallOwnerMessageId record). A set, not the record: the virtual
 * estimate asks this question for EVERY row on EVERY measurement, so the
 * lookup has to stay O(1) per row.
 */
function isSilentHistoryRecord(msg: ChatMessage, ownerIds: ReadonlySet<string> | undefined): boolean {
  // Not every Message variant declares these optional fields; absent is "none".
  const extra = msg as { summary?: string; attachments?: unknown[]; truncationReason?: string; truncation_reason?: string }
  return msg.role === 'assistant' && msg.type !== 'judge_verdict' && !!msg.historyPosition && !msg.isStreaming
    // This classifies the record itself, independently of any separate notice.
    && SILENT_STATUSES.has(msg.status) && !msg.confirmedUnfinished && getMessageStatusSuffix(msg) === null
    && !msg.content && !extra.summary && !msg.tool_calls?.length && !extra.attachments?.length && !msg.media?.length && !msg.spans?.length
    && !msg.truncated && !extra.truncationReason && !extra.truncation_reason && !msg.providerFallbackNote && !ownerIds?.has(msg.id)
}

/**
 * A row's React and virtualizer identity. A row a turn segment folded into
 * keeps the identity it was drawn under (#1452 S11 reading position), so its
 * focused content stays the same connected element.
 */
function historyRowKey(msg: ChatMessage): string {
  return msg.historyRenderKey ?? msg.historyPosition ?? msg.id
}

/** Rows the focused row may lie outside the drawn range and still be kept mounted. */
const FOCUS_KEEP_DISTANCE = 50

/**
 * The drawn range, extended (contiguously, as the single translated list
 * requires) to the row holding focus while a page commit moves rows around
 * it, so the focused element stays the same connected node (S11/B98, D8).
 */
function keepFocusedRow(range: Range, scroller: HTMLElement | null, keys: readonly string[]): number[] {
  const drawn = defaultRangeExtractor(range)
  const active = document.activeElement
  const key = active && scroller?.contains(active) ? active.closest<HTMLElement>('[data-history-row-key]')?.dataset.historyRowKey : undefined
  const index = key === undefined ? -1 : keys.indexOf(key)
  if (index === -1 || drawn.includes(index) || !drawn.length) return drawn
  const from = Math.min(drawn[0], index), to = Math.max(drawn[drawn.length - 1], index)
  if (to - from >= drawn.length + FOCUS_KEEP_DISTANCE) return drawn
  return Array.from({ length: to - from + 1 }, (_, i) => from + i)
}

/**
 * Make the virtualizer read every estimate again and keep the drawn rows drawn.
 * Rows above the reader can all change by a few pixels at once, which moves the
 * drawn rows by thousands of pixels in a long list. The scroll position follows
 * one layout pass later, once the list has its new height; before that the
 * browser would cut it off at the old end. Drawing in between would throw the
 * rows out and mount them again. So the virtualizer's own offset goes ahead by
 * exactly the distance the scroll position is going to move: that of the place
 * the viewport holds. With no place held the scroll position stays, and the rows
 * are drawn where it is (#1772).
 */
function reestimateRows(virtualizer: Virtualizer<HTMLDivElement, Element>, heldOffset: () => number | 'end' | undefined): void {
  const place = () => {
    const total = virtualizer.getTotalSize() // Also rebuilds measurementsCache after measure().
    const offset = heldOffset()
    return offset === 'end' ? total : offset
  }
  const top = virtualizer.scrollOffset ?? 0
  const before = place()
  virtualizer.measure()
  const after = place()
  if (before !== undefined && after !== undefined) virtualizer.scrollOffset = top + after - before
}

/**
 * The browser writes a computed height with six digits (90.0938), the resize
 * observer reports it in full (90.09375). A difference within that rounding is
 * the same height, not a change.
 */
const READ_ROUNDING = 1e-5

/**
 * A row's height, or undefined while it has no box: the chat is hidden, or the
 * row has left the page. The 0 read there is not a height and must not be
 * remembered. A silent saved row that draws nothing does have a box; its 0 is
 * real (#1772).
 */
function drawnRowHeight(element: HTMLElement, reported?: number): number | undefined {
  const height = reported ?? historyLayoutHeight(element)
  return height === 0 && element.getClientRects().length === 0 ? undefined : height
}

/** The message ids that own a tool call — the owner half of the store record. */
function toolCallOwnerIds(owners: Record<string, string> | undefined): Set<string> {
  return new Set(Object.values(owners ?? {}))
}

/**
 * The opening cover and the chat's one "Loading messages…" status. While an
 * opened chat is not ready the conversation is hidden (still laid out, so rows
 * measure) and this cover shows instead; without a cover it still announces a
 * chat that has no loaded page and nothing to show yet.
 */
function useOpenCover(openFailed: boolean, source: ConversationSource, room: RoomListOpening | undefined) {
  // #1449 FE-1: a normal chat reveals by its session's state (unchanged); a
  // group reveals once this opening's first live view arrived (room source).
  const sid = source.kind === 'session' ? source.sessionId : null
  const sessionHidden = useOpenReveal(sid, openFailed)
  const roomHidden = useRevealCover(room ? (openFailed ? 'failed' : room.openState) : 'ready', room !== undefined)
  const unloaded = useChatStore((s) => !!sid && !s.history.historyLoaded && s.messages.length === 0
    && s.history.serverState?.status !== 'unavailable' && !s.history.requests.latest.error)
  const hidden = room ? roomHidden : sessionHidden
  return { covered: hidden, status: hidden || ((room ? room.unloaded : unloaded) && !openFailed) }
}

/**
 * #1449: what a group page adds to the shared list — its opening state for
 * the cover, and the tail block (the "… is working" lines, ADR A3.3) that
 * sits where a normal chat's streaming reply sits.
 */
export interface RoomListOpening { // not-wire-format: React props for the shared list on a group page
  openState: 'pending' | 'ready' | 'failed'
  /** No entry and no live view yet. */
  unloaded: boolean
  tail?: React.ReactNode
}

function OpenCover() {
  return (
    <div data-testid="chat-open-cover" className="absolute inset-0 pointer-events-none">
      <div className="max-w-4xl mx-auto w-full p-[var(--space-3)]">
        <Skeleton className="h-8 w-full" />
        <p role="status" className="text-[length:var(--type-caption-size)] text-[var(--color-muted)]">Loading messages…</p>
      </div>
    </div>
  )
}

/** Plain (non-virtualized) message list — fallback when ResizeObserver is unavailable. */
function PlainMessageList({ messages, endingNotices, liteMode, agentName, openFailed, room }: { messages: ChatMessage[]; endingNotices: ReadonlyMap<string, string | null>; liteMode: boolean; agentName: string; openFailed: boolean; room?: RoomListOpening }) {
  const source = useConversationSource()
  const { covered, status: openStatus } = useOpenCover(openFailed, source, room)
  const scrollContainerRef = useRef<HTMLDivElement>(null)
  const viewport = useHistoryViewport(scrollContainerRef, messages)
  const { skills, commandLabels } = useSkillChipData()
  // ADR-049 SD-C10: judge-verdict thread visibility (panel-only by default,
  // verbose-only inline) — same store read as every other verbose-gated row.
  const verboseChatEnabled = useChatPreferencesStore((s) => showsDetailRow(s.detailLevel, 'L2.verdict'))
  // A group has no session: no delegation events and no tool-call owners (FR-005).
  const sessionId = source.sessionId
  const delegationEvents = useChatDelegationEvents(sessionId)
  const toolCallOwners = useChatStore((s) => (sessionId ? s.sessionsById[sessionId]?.toolCallOwnerMessageId : undefined))
  const ownerIds = useMemo(() => toolCallOwnerIds(toolCallOwners), [toolCallOwners])
  const messageIds = useMemo(() => new Set(messages.map((message) => message.id)), [messages])
  const latestUserMessageId = [...messages].reverse().find((message) => message.role === 'user')?.id
  // F17 (1): the reply_to ids that have a reply bubble in the thread —
  // memoized on a pairing key so the Set's identity (and therefore the rows'
  // React.memo) only changes when a pairing actually appears or disappears.
  const replyPairKey = messages.map((m) => (m.replyToMessageId ? '1' : '0')).join('')
  const pairedReplyToIds = useMemo(() => collectPairedReplyToIds(messages), [replyPairKey])
  return (
    <ThreadRevealContext.Provider value={!covered}>
    <div className="relative flex flex-col flex-1 min-h-0">
    <div
      ref={scrollContainerRef}
      onScroll={viewport.onScroll}
      role="region" aria-label="Conversation history" tabIndex={-1} aria-busy={viewport.busy || undefined}
      data-testid="virtualized-message-list"
      className={cn('flex-1 overflow-y-auto overscroll-contain [overflow-anchor:none] pt-[var(--space-3)] pb-[var(--space-2)]', covered ? 'invisible' : '')}
    >
      <div className="max-w-4xl mx-auto w-full">
        <HistoryReaderStatus />
        <HistoryBoundary action="older" average={viewport.average} />
        <div data-history-content>
        {messages.map((msg) => {
          // ADR-049 D2/SD-C10: a persisted `Message.type: judge_verdict`
          // entry never renders via the normal role-based rows — it is
          // panel-only by default (ActivityPanel's judge row, fed live by
          // the judge_verdict WS frame — see chat.ts), inline in the thread
          // ONLY under verbose chat.
          let row: React.ReactNode
          if (msg.type === 'judge_verdict') {
            row = shouldRenderJudgeVerdictInThread(verboseChatEnabled) && msg.verdict
              ? <JudgeVerdictThreadCard verdict={msg.verdict} />
              : null
          } else if (ROOMS_ENABLED && msg.roomRef) {
            // FR-202: collapsed group-chat traffic — hidden until WU-15 (stage 3), #1314.
            row = <RoomTrafficMessage message={msg} />
          } else if (msg.role === 'user') {
            row = (
              <VirtualUserMessageRow
                message={msg}
                skills={skills}
                commandLabels={commandLabels}
                agentName={agentName}
                latest={msg.id === latestUserMessageId}
              />
            )
          } else if (msg.role === 'system') {
            row = <VirtualSystemMessageRow message={msg} />
          } else if (!isSilentHistoryRecord(msg, ownerIds)) {
            row = <VirtualAssistantMessageRow message={msg} liteMode={liteMode} delegationEvents={delegationEvents} pairedReplyToIds={pairedReplyToIds} endingNoticeOwner={msg.turnId ? endingNotices.get(msg.turnId) : undefined} />
          }
          const trailing = delegationEventsOutsideRow(delegationEvents, msg)
          return (
            <div key={historyRowKey(msg)} data-history-position={msg.historyPosition} data-history-anchor={msg.historyPosition ?? `live:${msg.id}`}>
              {row}
              <DelegationEventLineColumn events={trailing} />
            </div>
          )
        })}
        </div>
        {room?.tail}
        <HistoryBoundary action="newer" average={viewport.average} />
        {!viewport.historical && <DelegationEventLineColumn events={delegationEventsAtEnd(delegationEvents, messageIds)} />}
        <FloatingReturnToLatest />
      </div>
    </div>
    {openStatus && <OpenCover />}
    </div>
    </ThreadRevealContext.Provider>
  )
}

let _resizeObserverWarnEmitted = false

/**
 * Virtualized historical message list (AssistantUI constraint: the live
 * streaming message stays in ThreadPrimitive.Messages below for full context).
 */
export function VirtualizedMessageList({
  messages,
  storedMessages = messages,
  liteMode,
  agentName,
  openFailed = false,
  room,
}: {
  messages: ChatMessage[]
  liteMode: boolean
  agentName: string
  storedMessages?: readonly ChatMessage[]
  /** The opening read failed outside the store (REST fallback): reveal, never cover forever. */
  openFailed?: boolean
  /** #1449: set on a group page (with its ConversationSource provided). */
  room?: RoomListOpening
}) {
  const { key, kind, sessionId, capabilities, catchingUp } = useConversationSource()
  const pictures = useCreatedImageProjection(messages, sessionId, kind === 'session', capabilities.liveToolCalls)
  const endingNotices = useMemo(() => indexTurnEndingNotices(storedMessages), [storedMessages])
  // Feature-detect ResizeObserver at render time (not module load) so test
  // environments that stub it in beforeEach are detected correctly.
  // iOS < 13.4 and some enterprise Android WebViews lack it — use the plain
  // fallback to avoid a white-screen crash.
  if (typeof ResizeObserver === 'undefined') {
    if (!_resizeObserverWarnEmitted) {
      _resizeObserverWarnEmitted = true
      console.warn('[chat] ResizeObserver unavailable — rendering full message list without virtualization')
    }
  }
  const List = typeof ResizeObserver === 'undefined' ? PlainMessageList : VirtualizedMessageListInner
  const content = <List messages={messages} endingNotices={endingNotices} liteMode={liteMode} agentName={agentName} openFailed={openFailed} room={room} />
  return (
    <CreatedImageProjectionContext.Provider value={pictures}>
      {kind === 'session' ? <CreatedImageLifecycle key={key} catchingUp={catchingUp}>{content}</CreatedImageLifecycle> : content}
    </CreatedImageProjectionContext.Provider>
  )
}

function VirtualizedMessageListInner({
  messages,
  endingNotices,
  liteMode,
  agentName,
  openFailed,
  room,
}: {
  messages: ChatMessage[]
  liteMode: boolean
  agentName: string
  openFailed: boolean
  endingNotices: ReadonlyMap<string, string | null>
  room?: RoomListOpening
}) {
  const source = useConversationSource()
  const { covered, status: openStatus } = useOpenCover(openFailed, source, room)
  // A group never streams: the last visited chat's stream must not split a group row out (FR-005).
  const isStreaming = useChatStore((s) => s.isStreaming) && source.capabilities.liveToolCalls
  const scrollContainerRef = useRef<HTMLDivElement>(null)
  const contentRef = useRef<HTMLDivElement>(null)
  const viewport = useHistoryViewport(scrollContainerRef, messages, virtualAnchorOffset)
  const { skills, commandLabels } = useSkillChipData()
  // ADR-049 SD-C10: judge-verdict thread visibility (panel-only by default, verbose-only inline).
  const verboseChatEnabled = useChatPreferencesStore((s) => showsDetailRow(s.detailLevel, 'L6.result'))
  const sessionId = source.sessionId
  const delegationEvents = useChatDelegationEvents(sessionId)
  const textAtToolCallStart = useChatStore((s) => s.textAtToolCallStart)
  const toolCallOwners = useChatStore((s) => (sessionId ? s.sessionsById[sessionId]?.toolCallOwnerMessageId : undefined))
  const ownerIds = useMemo(() => toolCallOwnerIds(toolCallOwners), [toolCallOwners])
  const messageIds = useMemo(() => new Set(messages.map((message) => message.id)), [messages])
  const latestUserMessageId = [...messages].reverse().find((message) => message.role === 'user')?.id
  // F17 (1): the reply_to ids that have a reply bubble in the thread —
  // memoized on a pairing key so the Set's identity (and therefore the rows'
  // React.memo) only changes when a pairing actually appears or disappears.
  const replyPairKey = messages.map((m) => (m.replyToMessageId ? '1' : '0')).join('')
  const pairedReplyToIds = useMemo(() => collectPairedReplyToIds(messages), [replyPairKey])

  // Separate the live streaming message from completed history.
  const hasStreamingMessage = isStreaming && messages.length > 0 && messages[messages.length - 1]?.isStreaming
  const historicalMessages = useMemo(() => hasStreamingMessage ? messages.slice(0, messages.length - 1) : messages, [hasStreamingMessage, messages])
  const rowKeys = useMemo(() => historicalMessages.map(historyRowKey), [historicalMessages])
  const getItemKey = useCallback((index: number) => rowKeys[index] ?? index, [rowKeys])

  // The last real height of every row measured at this width and verbosity. The
  // virtualizer's own cache cannot serve: it leaves out a row whose height equals
  // its estimate, and measure() empties it (#1772).
  const [measuredHeights] = useState(() => new Map<React.Key, number>())
  // The row elements on the page whose height has been read. A row without a box
  // is left out, so it is read as soon as it has one.
  const readElements = useRef<ReadonlySet<HTMLElement>>(new Set())
  // The average the estimates of unmeasured rows are made with. It changes only
  // together with reestimateRows, which keeps the reader's rows drawn.
  const estimatedWith = useRef(80)
  // A list that starts in the middle of a conversation has only a guess for the
  // rows above and below: there the first real average counts at once.
  const awaitsAverage = useRef(viewport.historical)

  const virtualizer = useVirtualizer({
    count: historicalMessages.length,
    getScrollElement: () => scrollContainerRef.current,
    // A positively silent saved record draws nothing (rowForMessage returns
    // null), so before it is ever measured it reserves no canvas either:
    // a full-row guess would be blank space the reader can land on (D8).
    // A row that was measured keeps that height; only the others use the average.
    estimateSize: index => measuredHeights.get(getItemKey(index)) ?? (isSilentHistoryRecord(historicalMessages[index], ownerIds)
      ? 0
      : Math.max(1, drawnHistoryRows(historicalMessages[index], verboseChatEnabled)) * estimatedWith.current),
    getItemKey,
    rangeExtractor: range => keepFocusedRow(range, scrollContainerRef.current, rowKeys),
    scrollMargin: viewport.prefix,
    overscan: 5,
    // A virtualizer size adjustment is an application-owned placement: it must
    // not read as the reader scrolling away from the live end.
    scrollToFn: (offset, options, instance) => { elementScroll(offset, options, instance); viewport.claimScroll() },
    // The default measureElement rounds every row to whole pixels, so D5
    // prefixes drifted by the sum of that rounding. Measure the same unrounded,
    // transform-independent layout size useHistoryViewport samples; like the
    // default, a call without an observer entry keeps an existing measurement.
    measureElement: (element, entry, instance) => {
      const key = instance.options.getItemKey(instance.indexFromElement(element))
      const reported = entry?.borderBoxSize?.[0]?.blockSize
      const height = reported === undefined && measuredHeights.has(key) ? measuredHeights.get(key) : drawnRowHeight(element as HTMLElement, reported)
      if (height === undefined) return instance.options.estimateSize(instance.indexFromElement(element))
      measuredHeights.set(key, height)
      return height
    },
  })

  const { average: averageRow, heldOffset } = viewport
  const rowsDrawn = virtualizer.getVirtualItems().length > 0
  virtualizer.shouldAdjustScrollPositionOnItemSizeChange = () => !viewport.historical
  useLayoutEffect(() => {
    // A new width or the verbose switch can change the height of every row:
    // forget them all and read the drawn rows again, because a row that keeps
    // its height gives no resize event.
    measuredHeights.clear()
    for (const element of scrollContainerRef.current?.querySelectorAll<HTMLElement>('[data-index]') ?? []) {
      const height = drawnRowHeight(element)
      if (height !== undefined) measuredHeights.set(virtualizer.options.getItemKey(Number(element.dataset.index)), height)
    }
    estimatedWith.current = averageRow()
    reestimateRows(virtualizer, heldOffset)
  }, [virtualizer, measuredHeights, averageRow, heldOffset, viewport.widthGeneration, verboseChatEnabled])
  useLayoutEffect(() => {
    const kept = new Set<React.Key>(rowKeys)
    for (const key of measuredHeights.keys()) if (!kept.has(key)) measuredHeights.delete(key)
    for (const key of virtualizer.itemSizeCache.keys()) if (!kept.has(key as React.Key)) virtualizer.itemSizeCache.delete(key)
    // Other rows were loaded, or the first ones are drawn: estimate the
    // unmeasured ones with the average as it is now. Never on a new average
    // alone: that comes from drawing rows, so it would let one measurement
    // cause the next (#1772). While a person reads older messages it waits:
    // the list would change its height under a scroll bar they hold.
    const average = averageRow()
    if (average === estimatedWith.current || (viewport.historical && !awaitsAverage.current)) return
    awaitsAverage.current = false
    estimatedWith.current = average
    reestimateRows(virtualizer, heldOffset)
  }, [virtualizer, measuredHeights, averageRow, heldOffset, viewport.historical, rowKeys, rowsDrawn])
  useLayoutEffect(() => {
    // Know the height of every drawn row before the browser paints. While the
    // list scrolls, the virtualizer leaves a newly drawn row to its resize
    // observer, and the row can be gone again before that reports. The list then
    // works with no height or an outdated one: it goes back and forth between
    // two ranges in every frame and part of the view stays empty. So read every
    // row that was not on the page after the last drawing, all together, also
    // one with a remembered height: it can have changed while the row was away
    // (an opened card comes back closed). A row that stays on the page is not
    // read again, and an unchanged height changes nothing, so this ends as soon
    // as the heights are right. Later growth comes from the observer, and the
    // average is not touched (#1772).
    const read = new Set<HTMLElement>()
    const changed: { index: number; height: number }[] = []
    for (const element of scrollContainerRef.current?.querySelectorAll<HTMLElement>('[data-index]') ?? []) {
      const index = Number(element.dataset.index)
      const key = getItemKey(index)
      if (readElements.current.has(element) && measuredHeights.has(key)) {
        read.add(element)
        continue
      }
      const height = drawnRowHeight(element)
      if (height === undefined) continue
      read.add(element)
      const known = measuredHeights.get(key)
      if (known !== undefined && Math.abs(height - known) <= known * READ_ROUNDING) continue
      measuredHeights.set(key, height)
      changed.push({ index, height })
    }
    readElements.current = read
    for (const { index, height } of changed) virtualizer.resizeItem(index, height)
  })
  const virtualItems = virtualizer.getVirtualItems()

  function virtualAnchorOffset(position: string): number | undefined {
    const index = historicalMessages.findIndex(message => (message.historyPosition ?? `live:${message.id}`) === position)
    const item = index >= 0 ? virtualizer.measurementsCache[index] : undefined
    const scroller = scrollContainerRef.current
    const content = scroller?.querySelector<HTMLElement>('[data-history-content]')
    if (!item || !scroller || !content) return undefined
    const physicalPrefix = content.getBoundingClientRect().top - scroller.getBoundingClientRect().top + scroller.scrollTop
    return physicalPrefix + item.start - virtualizer.options.scrollMargin
  }

  const rowForMessage = (msg: ChatMessage) => {
    // ADR-049 D2/SD-C10: see PlainMessageList's identical branch above.
    if (msg.type === 'judge_verdict') {
      if (!shouldRenderJudgeVerdictInThread(verboseChatEnabled) || !msg.verdict) return null
      return <JudgeVerdictThreadCard verdict={msg.verdict} />
    }
    // FR-202: collapsed group-chat traffic — hidden until WU-15 (stage 3), #1314.
    if (ROOMS_ENABLED && msg.roomRef) return <RoomTrafficMessage message={msg} />
    if (msg.role === 'user')
      return <VirtualUserMessageRow message={msg} skills={skills} commandLabels={commandLabels} agentName={agentName} latest={msg.id === latestUserMessageId} />
    if (msg.role === 'system') return <VirtualSystemMessageRow message={msg} />
    if (isSilentHistoryRecord(msg, ownerIds)) return null
    return <VirtualAssistantMessageRow message={msg} liteMode={liteMode} delegationEvents={delegationEvents} pairedReplyToIds={pairedReplyToIds} endingNoticeOwner={msg.turnId ? endingNotices.get(msg.turnId) : undefined} />
  }

  // Stick-to-bottom is delegated to assistant-ui's Viewport engine
  // (useThreadViewportAutoScroll + useOnResizeContent, via ThreadPrimitive
  // .Viewport). It attaches a ResizeObserver + a subtree MutationObserver to THIS
  // scroll container, so it follows ALL content growth — streamed tokens,
  // tool-call blocks, inline images/mermaid that render late, our virtualizer's
  // row add/remove, AND the live→virtualized finalize hand-off — and scrolls to
  // the bottom only while the user is already at the bottom. isAtBottom is keyed
  // off real scrollTop movement (not a touch-gesture heuristic), so a user
  // scroll-up correctly suspends auto-follow on touch/momentum — the failure mode
  // of the previous hand-rolled engine. We keep our custom virtualizer for row
  // rendering and only let Viewport own the scroll element + autoscroll. The
  // Viewport self-provides its viewport context; it runs within the chat's
  // AssistantRuntimeProvider + ThreadPrimitive.Root (the live ThreadPrimitive
  // .Messages below needs the runtime). The parent feature-detects ResizeObserver
  // and falls back to PlainMessageList where it is unavailable.
  //
  // useHistoryViewport owns initial, thread-switch and run-start placement. Do
  // not also queue those placements in AssistantUI: disabling its autoScroll
  // after entering history does not clear a pending bottom-scroll intent. A
  // later loading-row resize can otherwise pull the reader back to the end
  // (#1751/#1564). Keep only its at-bottom content-following behaviour enabled.
  //
  // VirtualizerAutoFollow (rendered inside the Viewport) covers the one growth the
  // engine can't see: the virtualizer grows the transcript by setting the spacer's
  // inline `style` height (row measurement, the live→virtualized finalize, and
  // late mermaid/image render), and the engine's MutationObserver deliberately
  // ignores style-only mutations (to avoid a translateY feedback loop). Without
  // this, the tail of a finalized/diagram message sits below the fold on slower
  // devices (iPad). It re-pins only when the engine still reports isAtBottom.
  return (
    <ThreadRevealContext.Provider value={!covered}>
    <div className="relative flex flex-col flex-1 min-h-0">
    <ThreadPrimitive.Viewport
      ref={scrollContainerRef}
      autoScroll={!viewport.historical}
      scrollToBottomOnRunStart={false}
      scrollToBottomOnInitialize={false}
      scrollToBottomOnThreadSwitch={false}
      onScroll={viewport.onScroll}
      role="region" aria-label="Conversation history" tabIndex={-1} aria-busy={viewport.busy || undefined}
      data-testid="virtualized-message-list"
      className={cn('flex-1 overflow-y-auto overscroll-contain [overflow-anchor:none] pt-[var(--space-3)] pb-[var(--space-2)]', covered ? 'invisible' : '')}
      style={{ position: 'relative' }}
    >
      <VirtualizerAutoFollow scrollRef={scrollContainerRef} contentRef={contentRef} />
      <div ref={contentRef} className="max-w-4xl mx-auto w-full">
        <HistoryReaderStatus />
        <HistoryBoundary action="older" average={viewport.average} />
        <div
          data-history-content
          style={{
            height: `${virtualizer.getTotalSize()}px`,
            position: 'relative',
          }}
        >
          <div
            style={{
              position: 'absolute',
              top: 0,
              left: 0,
              width: '100%',
              transform: `translateY(${(virtualItems[0]?.start ?? viewport.prefix) - viewport.prefix}px)`,
            }}
          >
            {virtualItems.map((virtualRow) => {
              const msg = historicalMessages[virtualRow.index]
              if (!msg) return null
              return (
                <div
                  key={virtualRow.key}
                  data-index={virtualRow.index} data-history-row-key={String(virtualRow.key)}
                  data-history-position={msg.historyPosition} data-history-anchor={msg.historyPosition ?? `live:${msg.id}`}
                  ref={virtualizer.measureElement}
                >
                  {rowForMessage(msg)}
                  <DelegationEventLineColumn
                    events={delegationEventsOutsideRow(delegationEvents, msg)}
                  />
                </div>
              )
            })}
          </div>
        </div>

        {/* Live streaming message — kept in ThreadPrimitive.Messages for full
            AssistantUI context (streaming primitives, registered tool UIs). */}
        {hasStreamingMessage && messages[messages.length - 1] && (
          <StreamingDelegation
            message={messages[messages.length - 1]}
            events={delegationEvents}
            snapshots={textAtToolCallStart}
            owners={toolCallOwners}
          >
            <div data-testid="streaming-message-anchor" data-history-position={messages[messages.length - 1].historyPosition} data-history-anchor={messages[messages.length - 1].historyPosition ?? `live:${messages[messages.length - 1].id}`}>
              <ThreadPrimitive.Messages>
                {({ message }) => {
                  const isLast = message.id === messages[messages.length - 1]?.id
                  if (!isLast) return null
                  const last = messages[messages.length - 1]
                  // FR-202 group-chat traffic — hidden until WU-15 (stage 3), #1314.
                  if (ROOMS_ENABLED && last?.roomRef) return <RoomTrafficMessage message={last} />
                  if (message.role === 'user') return <UserMessage />
                  if (message.role === 'system') return <SystemMessage />
                  return <AssistantMessage endingNoticeOwner={last?.turnId ? endingNotices.get(last.turnId) : undefined} />
                }}
              </ThreadPrimitive.Messages>
            </div>
          </StreamingDelegation>
        )}
        {room?.tail}
        <HistoryBoundary action="newer" average={viewport.average} />
        {!viewport.historical && <DelegationEventLineColumn events={delegationEventsAtEnd(delegationEvents, messageIds)} />}
        <FloatingReturnToLatest />
      </div>
    </ThreadPrimitive.Viewport>
    {openStatus && <OpenCover />}
    </div>
    </ThreadRevealContext.Provider>
  )
}
