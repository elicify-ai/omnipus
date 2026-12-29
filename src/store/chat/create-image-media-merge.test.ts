/**
 * #2310 T-41 — created pictures through the real chat store, history frames
 * and page reads.
 *
 * Oracles: docs/internal/specs/create-and-change-images-spec.md T-41, S-07,
 * S-14, S-15, FR-26, FR-27, FR-29 and the "History media" dataset row 5.
 * Frames use the shapes the gateway sends: history snapshots carry
 * tool_call_start -> tool_call_result -> media with a history_origin, REST
 * pages carry ToolCall.media, and a full-entry response carries no media.
 *
 * Every expected call id, link and media part is constructed from the
 * fixture; no store output supplies an expected value. The real frame
 * reducers, history owner, REST adapter and created-image projection run.
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Message as WireMessage } from '@/lib/api/generated/openapi-types'
import type {
  CatchUpCompleteFrame, ClientFrame, DoneFrame, MediaFrame, MediaPart, ServerFrame,
  SessionStateFrame, ToolCallResultFrame, ToolCallStartFrame,
} from '@/lib/api/generated/asyncapi-types'
import { fetchSessionHistoryEntry } from '@/lib/api/sessions'
import { releaseHistoryEntryReads } from '@/lib/historyEntryReads'
import { queryClient } from '@/lib/queryClient'
import { WsConnection } from '@/lib/ws'
import { useChatStore } from '@/store/chat'
import type { ChatMessage } from '@/store/chat/types'
import { projectCreatedImages } from '@/components/chat/createdImageProjection'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import { resetRealStores } from '../../../tests/l1-room-ui/harness'
import {
  SID, STAMP, entry, expectValidPage, page, pos, replay, snapshot,
} from '../../../tests/chat-history-paging/fixtures'
import { abortHistoryReads } from './history'
import { mergeHistoryEntry } from './history-state'
import { __resetFinishedTurnIdsForTests } from './frames'
import {
  gapReattachRetryAttempts, gapReattachRetryTimers,
  inFlightReattachSids, replayErrorRetryAttempts, replayErrorRetryTimers,
} from './runtime-state'

const BOOT = 'ci-merge-boot'
const WS = 'ws-1'
const PAGE_LIMIT = 20 // SessionHistoryPageInfo: minimum effective page limit.
const SESSION_STATE: SessionStateFrame = {
  type: 'session_state', session_id: SID, user_id: 'history-reader',
  pending_approvals: [], emitted_at: STAMP, history_state: { status: 'available' },
}

function lib(path: string): { workspace_id: string; path: string } {
  return { workspace_id: WS, path }
}

function mediaUrl(callId: string): string {
  return `/api/v1/media/workspace/${WS}/${callId}`
}

function successText(path: string): string {
  return `${JSON.stringify({ path, shown: true, library_ref: lib(path) })}\nSaved as ${path}.`
}

function imagePart(callId: string, filename: string, path: string): MediaPart {
  return {
    type: 'image', url: mediaUrl(callId), filename,
    content_type: 'image/png', library_ref: lib(path),
  }
}

type PictureSource = {
  source: WireMessage
  callId: string
  path: string
  filename: string
}

type Picture = Pick<PictureSource, 'callId' | 'path' | 'filename'>

function pictureSource(
  rank: number,
  id: string,
  callId: string,
  options: { turnId?: string; path?: string; filename?: string } = {},
): PictureSource {
  const filename = options.filename ?? `${callId}.png`
  const path = options.path ?? `images/${filename}`
  const source = entry(rank, {
    id,
    role: 'assistant',
    agent_id: 'mia',
    content: '',
    type: 'tool_call',
    ...(options.turnId ? { turn_id: options.turnId } : {}),
    tool_calls: [{
      id: callId,
      tool: 'create_image',
      status: 'success',
      content_state: 'full',
      parameters: { prompt: `prompt for ${callId}` },
      result: { text: successText(path) },
      media: [imagePart(callId, filename, path)],
    }],
  })
  return { source, callId, path, filename }
}

function paddingUser(rank: number, id: string, content = `Earlier line ${rank}`): WireMessage {
  return entry(rank, { id, role: 'user', agent_id: 'mia', content })
}

function rowsOf(sources: WireMessage[]): number {
  // Same wire row weight the history contract defines: narration counts one,
  // each tool call counts one, a contentless tool-only source counts calls only.
  return sources.reduce((sum, source) => {
    if (source.type === 'turn_canceled') return sum
    const tools = new Set((source.tool_calls ?? []).map(call => call.id)).size
    const narration = !!(source.content || source.summary) || tools === 0
    return sum + Number(narration) + tools
  }, 0)
}

function originOf(source: WireMessage) {
  if (!source.history_position) throw new Error('Fixture source needs a history position.')
  return {
    position: source.history_position,
    entry_id: source.id,
    ...(source.turn_id ? { turn_id: source.turn_id } : {}),
  }
}

function framesForSource(source: WireMessage): ServerFrame[] {
  if (source.type === 'tool_call' && !source.content) {
    const origin = originOf(source)
    return (source.tool_calls ?? []).flatMap(call => {
      const start: ToolCallStartFrame = {
        type: 'tool_call_start', session_id: SID, call_id: call.id, tool: call.tool,
        params: call.parameters ?? {}, agent_id: source.agent_id, history_origin: origin,
      }
      const result: ToolCallResultFrame = {
        type: 'tool_call_result', session_id: SID, call_id: call.id, tool: call.tool,
        status: call.status === 'cancelled' ? 'cancelled' : call.status === 'error' ? 'error' : 'success',
        result: call.result ?? null, agent_id: source.agent_id, history_origin: origin,
      }
      const media: MediaFrame[] = (call.media ?? []).map(part => ({
        type: 'media', session_id: SID, parts: [part], tool_call_id: call.id,
        history_origin: origin,
      }))
      return [start, result, ...media]
    })
  }
  return [replay(source, SID)]
}

function deliver(...frames: ServerFrame[]): void {
  for (const frame of frames) useChatStore.getState().handleFrame(frame)
}

function bucket() {
  const found = useChatStore.getState().sessionsById[SID]
  if (!found) throw new Error('No session bucket for the fixture session.')
  return found
}

function allRows(): ChatMessage[] {
  const current = bucket()
  const ids = [...new Set([...current.messageOrder, ...(current.historyLiveOrder ?? [])])]
  return ids.flatMap(id => current.messagesById[id] ? [current.messagesById[id]] : [])
}

function expectedImage(picture: Picture) {
  return {
    type: 'image' as const,
    url: mediaUrl(picture.callId),
    filename: picture.filename,
    contentType: 'image/png',
    toolCallId: picture.callId,
    libraryRef: lib(picture.path),
  }
}

function expectPicturesOnce(rows: ChatMessage[], expected: Picture[], phase: 'live' | 'baked' = 'baked'): void {
  const current = bucket()
  const calls = phase === 'live'
    ? current.toolCallOrder.map(id => current.toolCalls[id]).filter(call => call?.tool === 'create_image')
    : rows.flatMap(row => (row.tool_calls ?? []).filter(call => call.tool === 'create_image'))
  expect(calls.map(call => call.id).sort(), 'each create_image call appears exactly once').toEqual(
    expected.map(picture => picture.callId).sort(),
  )
  for (const call of calls) {
    expect(call.status, `call ${call.id} keeps its success outcome`).toBe('success')
    expect(calls.filter(other => other.id === call.id), `call ${call.id} is not doubled`).toHaveLength(1)
  }

  const media = rows.flatMap(row => row.media ?? [])
  expect(media.length, 'no picture or link is stored twice').toBe(expected.length)
  for (const picture of expected) {
    const matches = media.filter(item => item.toolCallId === picture.callId)
    expect(matches, `picture ${picture.callId} has one media item`).toHaveLength(1)
    expect(matches[0], `picture ${picture.callId} keeps its exact link and call id`).toEqual(expectedImage(picture))
    expect(media.filter(item => item.url === mediaUrl(picture.callId)), `link for ${picture.callId} appears once`).toHaveLength(1)
  }

  const projection = projectCreatedImages(rows, current.toolCalls, current.toolCallOwnerMessageId)
  const slots = rows.flatMap(row => [...(projection.byMessage.get(row.id)?.values() ?? [])])
  expect(slots.map(slot => slot.call.id).sort(), 'each call joins one created-image slot').toEqual(
    expected.map(picture => picture.callId).sort(),
  )
  for (const picture of expected) {
    const matching = slots.filter(slot => slot.call.id === picture.callId)
    expect(matching, `slot for ${picture.callId} appears once`).toHaveLength(1)
    expect(matching[0].media, `slot for ${picture.callId} joins its exact media`).toEqual(expectedImage(picture))
  }
}

function latestPage(sources: WireMessage[], earlier = false) {
  const rows = rowsOf(sources)
  const selected = page(sources, {
    sessionId: SID, earlier, rows,
    info: { limit: PAGE_LIMIT, min_rows: 1 },
  })
  expectValidPage(selected, sources.map(source => originOf(source).position), rows)
  return selected
}

function olderPage(sources: WireMessage[]) {
  const rows = rowsOf(sources)
  const selected = page(sources, {
    sessionId: SID, later: true, rows,
    info: { mode: 'older', limit: PAGE_LIMIT, min_rows: 1 },
  })
  expectValidPage(selected, sources.map(source => originOf(source).position), rows)
  return selected
}

function response(value: unknown): Response {
  return new Response(JSON.stringify(value), { status: 200, headers: { 'Content-Type': 'application/json' } })
}

function installFetch(options: { latest: unknown; older?: unknown; full?: Record<string, unknown> }) {
  const requests: string[] = []
  const mock = vi.fn(async (input: RequestInfo | URL) => {
    const url = new URL(input instanceof Request ? input.url : String(input), 'http://localhost')
    requests.push(`${url.pathname}${url.search}`)
    const base = `/api/v1/sessions/${SID}/messages`
    if (url.pathname === base) {
      if (url.searchParams.get('before')) {
        return options.older ? response(options.older) : new Response('{}', { status: 404 })
      }
      return response(options.latest)
    }
    const prefix = `${base}/`
    if (url.pathname.startsWith(prefix)) {
      const position = decodeURIComponent(url.pathname.slice(prefix.length))
      const full = options.full?.[position]
      return full ? response(full) : new Response('{}', { status: 404 })
    }
    return new Response('{}', { status: 404 })
  })
  vi.stubGlobal('fetch', mock)
  return { mock, requests }
}

function openSnapshot(sources: WireMessage[], options: { earlier?: boolean } = {}): void {
  const rows = rowsOf(sources)
  const selected = page(sources, {
    sessionId: SID, earlier: options.earlier ?? false, rows,
    info: { limit: PAGE_LIMIT, min_rows: 1 },
  })
  expectValidPage(selected, sources.map(source => originOf(source).position), rows)
  const done: DoneFrame = { type: 'done', session_id: SID, stats: { frames_emitted: 0 } }
  const complete: CatchUpCompleteFrame = {
    type: 'catch_up_complete', session_id: SID, seq: 100, boot_id: BOOT, mode: 'snapshot',
  }
  deliver(
    { ...snapshot(selected), seq: 100, boot_id: BOOT },
    SESSION_STATE,
    ...sources.flatMap(framesForSource),
    done,
    complete,
  )
  expect(bucket().history.historyLoaded, 'instrument: snapshot page committed').toBe(true)
  expect(bucket().history.requests.latest.status, 'instrument: snapshot committed without error').toBe('idle')
}

function clearRuntimeState(): void {
  inFlightReattachSids.clear()
  for (const sid of Object.keys(replayErrorRetryAttempts)) delete replayErrorRetryAttempts[sid]
  for (const sid of Object.keys(replayErrorRetryTimers)) {
    clearTimeout(replayErrorRetryTimers[sid])
    delete replayErrorRetryTimers[sid]
  }
  for (const sid of Object.keys(gapReattachRetryAttempts)) delete gapReattachRetryAttempts[sid]
  for (const sid of Object.keys(gapReattachRetryTimers)) {
    clearTimeout(gapReattachRetryTimers[sid])
    delete gapReattachRetryTimers[sid]
  }
}

function resetSessionForTest(): void {
  resetRealStores()
  abortHistoryReads(SID)
  releaseHistoryEntryReads(SID)
  useSessionStore.getState().setActiveSession(SID, 'mia')
  useConnectionStore.setState({ connection: null, isConnected: true })
  __resetFinishedTurnIdsForTests()
  clearRuntimeState()
}

function captureSocketSends(): ClientFrame[] {
  const sent: ClientFrame[] = []
  const connection = new WsConnection({ onConnected() {}, onDisconnected() {}, onError() {} })
  vi.spyOn(connection, 'sendCapability', 'get').mockReturnValue('supported')
  vi.spyOn(connection, 'send').mockImplementation(frame => {
    sent.push(frame)
    return true
  })
  useConnectionStore.setState({ connection, isConnected: true })
  return sent
}

beforeEach(() => {
  resetSessionForTest()
})

afterEach(() => {
  abortHistoryReads(SID)
  releaseHistoryEntryReads(SID)
  clearRuntimeState()
  queryClient.clear()
  useChatStore.setState(useChatStore.getInitialState(), true)
  useConnectionStore.setState(useConnectionStore.getInitialState(), true)
  useSessionStore.setState(useSessionStore.getInitialState(), true)
  vi.unstubAllGlobals()
})

describe('#2310 T-41 created pictures through catch-up, reopen and page merge', () => {
  it('catch-up replay snapshot commits one picture with its call id and Library link once', () => {
    const picture = pictureSource(11, 'entry-catchup', 'call-catchup', {
      turnId: 'turn-catchup', filename: 'catchup.png', path: 'images/catchup.png',
    })
    openSnapshot([picture.source])
    expect(bucket().cursor, 'instrument: catch_up_complete advanced the cursor').toEqual({ bootId: BOOT, seq: 100 })
    expectPicturesOnce(allRows(), [picture])
  })

  it('reopening from the REST history page shows the same picture once with its link and call id', async () => {
    const picture = pictureSource(12, 'entry-reopen', 'call-reopen', {
      turnId: 'turn-reopen', filename: 'reopen.png', path: 'images/reopen.png',
    })
    const selected = latestPage([picture.source])
    const { mock } = installFetch({ latest: selected })
    await useChatStore.getState().loadLatestHistory(SID, { limit: PAGE_LIMIT, min_rows: 1 })
    expect(mock, 'instrument: one real REST history read').toHaveBeenCalledTimes(1)
    expect(bucket().history.historyLoaded).toBe(true)
    expectPicturesOnce(allRows(), [picture])
  })

  it('replay frames overlapping a loaded page keep one picture, its call id and its link', async () => {
    const picture = pictureSource(13, 'entry-replay-overlap', 'call-replay-overlap', {
      turnId: 'turn-replay-overlap', filename: 'overlap.png', path: 'images/overlap.png',
    })
    const selected = latestPage([picture.source])
    installFetch({ latest: selected })
    await useChatStore.getState().loadLatestHistory(SID, { limit: PAGE_LIMIT, min_rows: 1 })
    expectPicturesOnce(allRows(), [picture])

    // Reconnect replay carries the same saved source again, with the history
    // origin the server stamping sends. The loaded page and the replay must join.
    deliver(...framesForSource(picture.source))
    expectPicturesOnce(allRows(), [picture])
  })

  it('older page merged with replay and live keeps all three pictures, each call and link once', async () => {
    const oldPicture = pictureSource(9, 'entry-old', 'call-old', {
      turnId: 'turn-old', filename: 'old.png', path: 'images/old.png',
    })
    const replayPicture = pictureSource(11, 'entry-replay', 'call-replay', {
      turnId: 'turn-replay', filename: 'replay.png', path: 'images/replay.png',
    })
    const liveCallId = 'call-live'
    const livePath = 'images/live.png'
    const liveFilename = 'live.png'
    const livePicture: Picture = { callId: liveCallId, path: livePath, filename: liveFilename }
    // A row_target page needs 20 actual rows before it can advertise earlier history.
    const padding = Array.from({ length: PAGE_LIMIT - 2 }, (_, index) => paddingUser(12 + index, `later-pad-${index}`))
    const latestSources = [paddingUser(10, 'latest-pad'), replayPicture.source, ...padding]
    const latest = latestPage(latestSources, true)
    const older = olderPage([oldPicture.source])
    const { mock, requests } = installFetch({ latest, older })

    openSnapshot(latestSources, { earlier: true })
    useChatStore.getState().enterHistoryReading(SID)
    expect(bucket().history.viewMode, 'instrument: reader is in the historical view').toBe('historical')

    const liveToken = {
      type: 'token' as const, session_id: SID, agent_id: 'mia', turn_id: 'turn-live',
      message_id: 'live-bubble', content: 'Making another picture.',
    }
    const liveStart: ToolCallStartFrame = {
      type: 'tool_call_start', session_id: SID, call_id: liveCallId, tool: 'create_image',
      params: { prompt: 'a live picture' }, agent_id: 'mia',
    }
    const liveResult: ToolCallResultFrame = {
      type: 'tool_call_result', session_id: SID, call_id: liveCallId, tool: 'create_image',
      status: 'success', result: { text: successText(livePath) }, agent_id: 'mia',
    }
    const liveMedia: MediaFrame = {
      type: 'media', session_id: SID, parts: [imagePart(liveCallId, liveFilename, livePath)],
      tool_call_id: liveCallId,
    }
    const liveDone: DoneFrame = { type: 'done', session_id: SID, turn_id: 'turn-live' }
    deliver(liveToken, liveStart, liveResult, liveMedia, liveDone)

    await useChatStore.getState().loadOlderHistory(SID, { limit: PAGE_LIMIT, min_rows: 1 })
    expect(mock, 'instrument: latest snapshot plus one older REST page read').toHaveBeenCalledTimes(1)
    expect(requests, 'instrument: older page asked from the held older edge').toHaveLength(1)
    expect(requests[0]).toContain('before=')
    expect(bucket().history.requests.older.status, 'instrument: older page committed').toBe('idle')

    expectPicturesOnce(allRows(), [oldPicture, replayPicture, livePicture])
    expect(bucket().messageOrder, 'older page stands before the latest page rows in their original order').toEqual([
      'entry-old', 'latest-pad', 'entry-replay', ...padding.map(row => row.id),
    ])
    expect(bucket().historyLiveOrder, 'only the live picture is kept in the hidden live tail').toEqual(['live-bubble'])
    const liveRow = bucket().messagesById['live-bubble']
    expect(liveRow?.tool_calls?.map(call => call.id), 'live picture keeps its own bubble').toEqual([liveCallId])
    expect(liveRow?.media?.map(item => item.toolCallId), 'live picture media stays on the live bubble').toEqual([liveCallId])
  })

  it('a full-entry read with no media does not erase the page media or duplicate the picture', async () => {
    const picture = pictureSource(14, 'entry-full', 'call-full', {
      turnId: 'turn-full', filename: 'full.png', path: 'images/full.png',
    })
    const selected = latestPage([picture.source])
    const { tool_calls: calls, ...rest } = picture.source
    const fullEntry = {
      ...rest,
      tool_calls: calls?.map(call => {
        const fullCall = { ...call }
        delete fullCall.media
        return fullCall
      }),
    }
    installFetch({ latest: selected, full: { [pos(14)]: fullEntry } })
    await useChatStore.getState().loadLatestHistory(SID, { limit: PAGE_LIMIT, min_rows: 1 })
    const pageRow = bucket().messagesById['entry-full']
    expect(pageRow?.media, 'instrument: the page carried the picture media').toEqual([expectedImage(picture)])
    const before = structuredClone(pageRow)

    const full = await fetchSessionHistoryEntry(SID, pos(14))
    if (full.role !== 'assistant') throw new Error('The full picture entry must be an assistant message.')
    expect(full.media, 'the full-entry response carries no media').toBeUndefined()
    const [fullCall] = full.tool_calls ?? []
    if (!fullCall || fullCall.id !== picture.callId) throw new Error('The full picture entry must carry its saved call.')
    expect(fullCall.media, 'the full-entry tool call carries no media').toBeUndefined()
    const merged = mergeHistoryEntry(full, pageRow, pageRow)
    expect(merged.media, 'loading the full entry keeps the page media').toEqual([expectedImage(picture)])
    expect(merged.tool_calls?.map(call => call.id), 'the merged entry keeps the exact call id').toEqual([picture.callId])
    expectPicturesOnce([merged], [picture])
    expect(bucket().messagesById['entry-full'], 'the full-entry read leaves the stored row unchanged').toEqual(before)
  })
})

describe('#2310 T-41 created pictures and steering', () => {
  it('a message typed before the picture keeps the picture on an assistant bubble once', () => {
    const sent = captureSocketSends()
    const callId = 'call-typed'
    const path = 'images/typed.png'
    const filename = 'typed.png'
    const picture: Picture = { callId, path, filename }
    deliver({
      type: 'token', session_id: SID, agent_id: 'mia', turn_id: 'turn-typed',
      message_id: 'assistant-typed', content: 'Making the picture.',
    } satisfies ServerFrame)

    // The person types while the reply is streaming, before any picture
    // frame arrives. The steer row must already exist when start/result/media
    // land so none of them can attach to that user row.
    useChatStore.getState().sendMessage('also make it blue')
    expect(sent, 'instrument: the mid-turn message was sent as one steer').toHaveLength(1)
    const [sentFrame] = sent
    if (sentFrame?.type !== 'message') throw new Error('The steer must send a message frame.')
    const userId = sentFrame.client_message_id
    expect(userId, 'instrument: the steer carries its own row id').toBeTruthy()
    if (!userId) throw new Error('The steer must carry its own row id.')
    const beforePicture = allRows()
    const typedBefore = beforePicture.find(row => row.id === userId)
    expect(typedBefore?.role, 'the typed message row exists before any picture frame arrives').toBe('user')
    expect(typedBefore?.content, 'the typed row keeps the typed text').toBe('also make it blue')
    expect(typedBefore?.tool_calls, 'the typed row carries no tool call before the picture').toBeUndefined()
    expect(typedBefore?.media, 'the typed row carries no picture before the picture').toBeUndefined()
    expect(beforePicture.some(row => row.media?.length), 'instrument: no picture frame has arrived yet').toBe(false)

    deliver(
      {
        type: 'tool_call_start', session_id: SID, call_id: callId, tool: 'create_image',
        params: { prompt: 'a picture after a steer' }, agent_id: 'mia',
      } satisfies ToolCallStartFrame,
      {
        type: 'tool_call_result', session_id: SID, call_id: callId, tool: 'create_image',
        status: 'success', result: { text: successText(path) }, agent_id: 'mia',
      } satisfies ToolCallResultFrame,
      {
        type: 'media', session_id: SID, parts: [imagePart(callId, filename, path)],
        tool_call_id: callId,
      } satisfies MediaFrame,
    )

    const afterFrames = allRows()
    const mediaRow = afterFrames.find(row => row.media?.some(item => item.toolCallId === callId))
    expect(mediaRow?.role, 'the picture lands on an assistant bubble, never the typed user row').toBe('assistant')
    expect(mediaRow?.id, 'the picture is not attached to the typed user row').not.toBe(userId)
    expect(afterFrames.filter(row => row.id === userId), 'picture frames do not duplicate the typed row').toHaveLength(1)

    deliver({ type: 'done', session_id: SID, turn_id: 'turn-typed' } satisfies DoneFrame)
    const afterDone = allRows()
    const userRow = afterDone.find(row => row.id === userId)
    expect(userRow?.content, 'the typed message stays one user row after the picture finishes').toBe('also make it blue')
    expect(userRow?.tool_calls, 'the typed message carries no tool call').toBeUndefined()
    expect(userRow?.media, 'the typed message carries no picture').toBeUndefined()
    expectPicturesOnce(afterDone, [picture])
    const pictureRow = afterDone.find(row => row.tool_calls?.some(call => call.id === callId))
    expect(pictureRow?.role, 'the picture stays on its assistant bubble').toBe('assistant')
    expect(pictureRow?.id, 'the picture is not attached to the typed user row after done').not.toBe(userId)
  })

  it('a message typed after the picture keeps the picture and link on the assistant bubble before the turn ends', () => {
    const sent = captureSocketSends()
    const callId = 'call-before-typing'
    const path = 'images/before-typing.png'
    const filename = 'before-typing.png'
    const picture: Picture = { callId, path, filename }
    const turnId = 'turn-before-typing'
    const assistantId = 'assistant-before-typing'
    deliver(
      {
        type: 'token', session_id: SID, agent_id: 'mia', turn_id: turnId,
        message_id: assistantId, content: 'Making the picture.',
      },
      {
        type: 'tool_call_start', session_id: SID, call_id: callId, tool: 'create_image',
        params: { prompt: 'a picture before a steer' }, agent_id: 'mia',
      },
      {
        type: 'tool_call_result', session_id: SID, call_id: callId, tool: 'create_image',
        status: 'success', result: { text: successText(path) }, agent_id: 'mia',
      },
      {
        type: 'media', session_id: SID, parts: [imagePart(callId, filename, path)], tool_call_id: callId,
      },
    )
    // Before steering, the still-open reply owns the call via the live map.
    expect(bucket().toolCallOwnerMessageId?.[callId]).toBe(assistantId)
    expect(bucket().messagesById[assistantId].media).toEqual([expectedImage(picture)])
    expectPicturesOnce(allRows(), [picture], 'live')

    const text = 'also make it blue'
    useChatStore.getState().sendMessage(text)
    expect(sent, 'the mid-turn message is sent as one steer').toHaveLength(1)
    const afterSteer = allRows()
    const typedRows = afterSteer.filter(row => row.role === 'user' && row.content === text)
    expect(typedRows, 'the typed message has one user row before the turn ends').toHaveLength(1)
    expect(typedRows[0]?.tool_calls, 'the typed message carries no tool call').toBeUndefined()
    expect(typedRows[0]?.media, 'the typed message carries no picture').toBeUndefined()
    expectPicturesOnce(afterSteer, [picture])
    const pictureRow = afterSteer.find(row => row.tool_calls?.some(call => call.id === callId))
    expect(pictureRow?.role, 'the picture stays on an assistant bubble').toBe('assistant')
    expect(pictureRow?.id, 'the picture stays on the original assistant bubble').toBe(assistantId)

    deliver({ type: 'done', session_id: SID, turn_id: turnId } satisfies DoneFrame)
    expectPicturesOnce(allRows(), [picture])
  })
})

describe('#2310 T-41 created-picture identity across saved rows', () => {
  it('reopening after a separate send_file of the same file with another reference keeps one created picture', async () => {
    const callId = 'call-shared-created'
    const sentCallId = 'call-shared-sent'
    const path = 'images/shared.png'
    const filename = 'shared.png'
    const createdPicture: Picture = { callId, path, filename }
    const sentRef = 'sent-file-other-reference'
    const sentUrl = mediaUrl(sentRef)
    expect(sentUrl, 'instrument: the send_file reference differs from the created picture URL').not.toBe(mediaUrl(callId))
    const sentPart = imagePart(sentRef, filename, path)

    // Live turn: create_image makes the file, and a separate send_file call
    // sends the same Library file through a different media reference. The
    // accepted live double stays until reopening (ADR-20261227).
    deliver(
      {
        type: 'token', session_id: SID, agent_id: 'mia', turn_id: 'turn-shared',
        message_id: 'shared-bubble', content: 'Here is the picture.',
      } satisfies ServerFrame,
      {
        type: 'tool_call_start', session_id: SID, call_id: callId, tool: 'create_image',
        params: { prompt: 'shared picture' }, agent_id: 'mia',
      } satisfies ToolCallStartFrame,
      {
        type: 'tool_call_result', session_id: SID, call_id: callId, tool: 'create_image',
        status: 'success', result: { text: successText(path) }, agent_id: 'mia',
      } satisfies ToolCallResultFrame,
      {
        type: 'media', session_id: SID, parts: [imagePart(callId, filename, path)],
        tool_call_id: callId,
      } satisfies MediaFrame,
      {
        type: 'tool_call_start', session_id: SID, call_id: sentCallId, tool: 'send_file',
        params: { path }, agent_id: 'mia',
      } satisfies ToolCallStartFrame,
      {
        type: 'tool_call_result', session_id: SID, call_id: sentCallId, tool: 'send_file',
        status: 'success', result: { text: `Sent ${filename}.` }, agent_id: 'mia',
      } satisfies ToolCallResultFrame,
      {
        type: 'media', session_id: SID, parts: [sentPart],
      } satisfies MediaFrame,
      { type: 'done', session_id: SID, turn_id: 'turn-shared' } satisfies DoneFrame,
    )

    const liveRows = allRows()
    const liveRow = liveRows.find(row => row.tool_calls?.some(call => call.id === callId))
    expect(liveRow?.tool_calls?.map(call => call.id), 'instrument: live row holds both separate calls').toEqual([
      callId, sentCallId,
    ])
    expect(liveRow?.tool_calls?.map(call => call.tool), 'instrument: the second call is send_file').toEqual([
      'create_image', 'send_file',
    ])
    expect(liveRow?.media, 'instrument: the two different references are both present live').toEqual([
      expectedImage(createdPicture),
      { type: 'image', url: sentUrl, filename, contentType: 'image/png', libraryRef: lib(path) },
    ])
    const liveBucket = bucket()
    const liveProjection = projectCreatedImages(liveRows, liveBucket.toolCalls, liveBucket.toolCallOwnerMessageId)
    const liveSlots = liveRows.flatMap(row => [...(liveProjection.byMessage.get(row.id)?.values() ?? [])])
    expect(liveSlots.map(slot => slot.call.id), 'instrument: only create_image is a created slot live').toEqual([callId])
    expect(liveSlots[0].media, 'instrument: the created slot uses the create_image media reference').toEqual(
      expectedImage(createdPicture),
    )

    // Reopen: a fresh store reads the saved REST history page. The gateway's
    // page ownership keeps the file media on the earliest call (create_image)
    // and omits the duplicate reference from the later send_file call.
    resetSessionForTest()
    const savedSource = entry(15, {
      id: 'entry-shared',
      role: 'assistant',
      agent_id: 'mia',
      content: 'Here is the picture.',
      type: 'tool_call',
      turn_id: 'turn-shared',
      tool_calls: [
        {
          id: callId,
          tool: 'create_image',
          status: 'success',
          content_state: 'full',
          parameters: { prompt: 'shared picture' },
          result: { text: successText(path) },
          media: [imagePart(callId, filename, path)],
        },
        {
          id: sentCallId,
          tool: 'send_file',
          status: 'success',
          content_state: 'full',
          parameters: { path },
          result: { text: `Sent ${filename}.` },
        },
      ],
    })
    expect(savedSource.tool_calls?.[1]?.media, 'instrument: the saved send_file call has no duplicate media').toBeUndefined()
    const selected = latestPage([savedSource])
    const { mock } = installFetch({ latest: selected })
    await useChatStore.getState().loadLatestHistory(SID, { limit: PAGE_LIMIT, min_rows: 1 })
    expect(mock, 'instrument: one real REST history read after reopening').toHaveBeenCalledTimes(1)

    const reopenedRows = allRows()
    expectPicturesOnce(reopenedRows, [createdPicture])
    const savedRow = reopenedRows.find(row => row.tool_calls?.some(call => call.id === callId))
    expect(savedRow?.tool_calls?.map(call => call.id), 'both saved calls remain on the reopened row').toEqual([
      callId, sentCallId,
    ])
    expect(savedRow?.tool_calls?.[1]?.media, 'the later send_file call still carries no duplicate media').toBeUndefined()
    const reopenedBucket = bucket()
    const projection = projectCreatedImages(reopenedRows, reopenedBucket.toolCalls, reopenedBucket.toolCallOwnerMessageId)
    const slots = reopenedRows.flatMap(row => [...(projection.byMessage.get(row.id)?.values() ?? [])])
    expect(slots, 'the reopened file is one created picture slot').toHaveLength(1)
    expect(slots[0].media?.libraryRef, 'the created picture keeps its Library link for Change this picture').toEqual(lib(path))
    expect(slots[0].media, 'the created picture keeps the create_image media reference after reopening').toEqual(
      expectedImage(createdPicture),
    )
  })

  it('a turn crossing the older-page border folds into one row with both pictures and the next turn separate', async () => {
    const olderPicture = pictureSource(21, 'entry-border-a', 'call-border-a', {
      turnId: 'turn-border', filename: 'a.png', path: 'images/a.png',
    })
    const newerPicture = pictureSource(22, 'entry-border-b', 'call-border-b', {
      turnId: 'turn-border', filename: 'b.png', path: 'images/b.png',
    })
    const nextPicture = pictureSource(24, 'entry-border-next', 'call-border-next', {
      turnId: 'turn-border-next', filename: 'next.png', path: 'images/next.png',
    })
    const padding = Array.from({ length: PAGE_LIMIT - 2 }, (_, index) => paddingUser(25 + index, `border-pad-${index}`))
    const latest = latestPage([newerPicture.source, nextPicture.source, ...padding], true)
    const older = olderPage([olderPicture.source])
    installFetch({ latest, older })

    await useChatStore.getState().loadLatestHistory(SID, { limit: PAGE_LIMIT, min_rows: 1 })
    expect(bucket().history.hasEarlier, 'instrument: latest page offers the earlier page').toBe(true)
    await useChatStore.getState().loadOlderHistory(SID, { limit: PAGE_LIMIT, min_rows: 1 })
    expect(bucket().history.requests.older.status, 'instrument: older page committed').toBe('idle')

    expectPicturesOnce(allRows(), [olderPicture, newerPicture, nextPicture])
    const turnRow = allRows().filter(row => row.turnId === 'turn-border')
    expect(turnRow, 'the crossing turn folds into one assistant row').toHaveLength(1)
    expect(turnRow[0].tool_calls?.map(call => call.id), 'the crossing row keeps both calls in chat order').toEqual([
      olderPicture.callId, newerPicture.callId,
    ])
    expect(turnRow[0].media?.map(item => item.toolCallId), 'the crossing row keeps both pictures in order').toEqual([
      olderPicture.callId, newerPicture.callId,
    ])
    const nextRow = allRows().find(row => row.tool_calls?.some(call => call.id === nextPicture.callId))
    expect(nextRow, 'the next turn has its own row').toBeDefined()
    expect(nextRow?.id).not.toBe(turnRow[0].id)
    expect(nextRow?.turnId).toBe('turn-border-next')
    const current = bucket()
    const projection = projectCreatedImages(allRows(), current.toolCalls, current.toolCallOwnerMessageId)
    const turnSlot = projection.byMessage.get(turnRow[0].id)?.get(olderPicture.callId)
    expect(turnSlot?.inRow, 'the two crossing pictures form a row').toBe(true)
    expect(turnSlot?.row?.pictures.map(item => item.callId), 'the row holds both crossing pictures exactly once').toEqual([
      olderPicture.callId, newerPicture.callId,
    ])
    expect(turnSlot?.row?.pictures.map(item => item.media.url)).toEqual([
      mediaUrl(olderPicture.callId), mediaUrl(newerPicture.callId),
    ])
    if (!nextRow) throw new Error('The next turn must have its own picture row.')
    const nextSlot = projection.byMessage.get(nextRow.id)?.get(nextPicture.callId)
    expect(nextSlot?.inRow, 'the next turn picture is not in the crossed row').toBeUndefined()
    expect(nextSlot?.row, 'the next turn is a lone large picture').toBeUndefined()
  })
})
