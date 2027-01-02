// A refused chat never waits: every refused message keeps its own sentence
// (one sentence for one refused message, two for two, never more), a reread
// (in full, by missed messages, or over REST) keeps the earlier sentence once,
// and the chat is idle throughout — no running answer, no Stop control, and
// the next message goes straight onto the wire.
//
// Real chat store, real session/connection stores; only the wire and the HTTP
// history read are scripted at the process edge.
import { act } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { LLMError, ServerFrame } from '@/lib/api/generated/asyncapi-types'
import type { SessionHistoryPage } from '@/lib/api/history-types'
import { fetchSessionMessages } from '@/lib/api/sessions'
import type { WsConnection } from '@/lib/ws'
import { getMessages, useChatStore } from '@/store/chat'
import type { ChatMessage } from './types'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import { useUiStore } from '@/store/ui'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { queryClient } from '@/lib/queryClient'
import { entry, page, pos, replay, snapshot, STAMP } from '../../../tests/chat-history-paging/fixtures'

vi.mock('@/lib/api/sessions', async (original) => ({
  ...await original<typeof import('@/lib/api/sessions')>(),
  fetchSessionMessages: vi.fn(),
}))

const SID = 'save-refusal-reads-chat'
const BOOT = 'refusal-read-boot'
const REFUSAL =
  "Sorry, I couldn't save this chat. Repair the storage and restart Omnipus, then send your message again."
const savedSource = entry(1, { id: 'saved-earlier', role: 'user', content: 'a saved earlier message', timestamp: STAMP })
const savedHistory = page([savedSource], { sessionId: SID })
const sender = { send: vi.fn<WsConnection['send']>() }

function reset() {
  act(() => {
    useSessionStore.setState(useSessionStore.getInitialState(), true)
    useChatStore.setState(useChatStore.getInitialState(), true)
    useConnectionStore.setState(useConnectionStore.getInitialState(), true)
    useUiStore.setState(useUiStore.getInitialState(), true)
    useWorkspacesStore.setState(useWorkspacesStore.getInitialState(), true)
    useChatPreferencesStore.setState({ detailLevel: 'normal' })
    queryClient.clear()
  })
  sender.send.mockReset().mockReturnValue(true)
  act(() => {
    useConnectionStore.getState().setConnection(sender as unknown as WsConnection)
    useConnectionStore.getState().setConnected(true)
    useSessionStore.getState().setActiveSession(SID, 'mia')
  })
}

beforeEach(() => { reset() })
afterEach(() => { reset(); vi.clearAllTimers() })

function receive(...frames: ServerFrame[]) {
  act(() => {
    for (const frame of frames) useChatStore.getState().handleFrame(frame)
  })
}

function availableState(): ServerFrame {
  return {
    type: 'session_state', session_id: SID, user_id: 'refusal-reader', history_state: { status: 'available' },
    pending_approvals: [], emitted_at: STAMP,
  }
}

/** Open the chat with its confirmed history and cursor, as an attach does. */
function openChat() {
  receive(
    { ...snapshot(savedHistory), seq: 100, boot_id: BOOT },
    availableState(),
    replay(savedSource, SID),
    { type: 'done', session_id: SID },
    { type: 'catch_up_complete', session_id: SID, seq: 100, boot_id: BOOT, mode: 'snapshot' },
  )
  expect(useChatStore.getState().sessionsById[SID]?.cursor).toStrictEqual({ bootId: BOOT, seq: 100 })
}

const bucket = () => useChatStore.getState().sessionsById[SID]!
const messages = () => getMessages(bucket())
const refusalCount = () => messages().filter((m) => m.content === REFUSAL).length

function refusalFrames(cid: string): ServerFrame[] {
  const llm: LLMError = {
    code: 'transcript_save_failed', message: REFUSAL, retryable: false, message_assembled: true,
  }
  return [
    { type: 'error', session_id: SID, client_message_id: cid, message: REFUSAL, payload: { llm_error: llm } },
    { type: 'message_status', session_id: SID, client_message_id: cid, state: 'failed' },
  ]
}

/** One refused message: the optimistic send goes on the wire, then storage refuses it. */
function refuseMessage(content: string, cid: string) {
  const before = sender.send.mock.calls.length
  act(() => { useChatStore.getState().sendMessage(content, { clientMessageId: cid, queuedAt: STAMP }) })
  expect(sender.send.mock.calls.length, `${cid}: the input is free and the message reaches the wire`)
    .toBe(before + 1)
  expect(sender.send.mock.calls.at(-1)?.[0], `${cid}: the frame names the message`).toMatchObject({
    type: 'message', session_id: SID, client_message_id: cid, content,
  })
  receive(...refusalFrames(cid))
}

const sentenceTimes = (n: number) => (n === 1 ? 'once' : n === 2 ? 'twice' : `${n} times`)

function expectIdleWithSentences(where: string, want: number) {
  const state = useChatStore.getState()
  const b = bucket()
  const rows = getMessages(b)
  expect(refusalCount(), `${where}: the agreed sentence is shown exactly ${sentenceTimes(want)}`).toBe(want)
  expect(b.isStreaming, `${where}: nothing waits for an answer`).toBe(false)
  expect(b.isReplaying, `${where}: the chat is not replay-locked`).toBe(false)
  expect(b.awaitingCatchUp, `${where}: catch-up is settled`).toBe(false)
  expect(b.activeTurnId ?? null, `${where}: no active turn`).toBeNull()
  expect(rows.filter((m) => m.isStreaming || m.status === 'streaming').map((m) => m.id),
    `${where}: no running bubble`).toStrictEqual([])
  expect(Object.values(b.toolCalls).filter((call) => call.status === 'running'),
    `${where}: no running tool`).toStrictEqual([])
  expect(state.pendingFirstSend ?? null, `${where}: no pending first send blocks the input`).toBeNull()
  expect(state.outboundQueue, `${where}: nothing waits in the outbound queue`).toStrictEqual([])
}

describe('a refused chat never waits across a reread', () => {
  it('in full: a snapshot reread keeps the sentence once and the next refused message waits for nothing', () => {
    openChat()
    refuseMessage('first refused message', 'cid-refused-1')
    expectIdleWithSentences('after the first refused message', 1)

    receive(
      { ...snapshot(savedHistory), seq: 100, boot_id: BOOT },
      availableState(),
      replay(savedSource, SID),
      { type: 'done', session_id: SID },
      { type: 'error', session_id: SID, message: REFUSAL },
      { type: 'catch_up_complete', session_id: SID, seq: 100, boot_id: BOOT, mode: 'snapshot' },
    )
    expectIdleWithSentences('after the full reread', 1)

    refuseMessage('second refused message', 'cid-refused-2')
    expectIdleWithSentences('after the second refused message', 2)
  })

  it('fetching only the missed messages: the refused chat stays idle with one sentence', () => {
    openChat()
    refuseMessage('first refused message', 'cid-incremental-1')
    expectIdleWithSentences('after the first refused message', 1)

    receive(
      availableState(),
      { type: 'catch_up_complete', session_id: SID, seq: 100, boot_id: BOOT, mode: 'incremental' },
    )
    expectIdleWithSentences('after the incremental reread', 1)

    refuseMessage('second refused message', 'cid-incremental-2')
    expectIdleWithSentences('after the second refused message', 2)
  })

  it('page over REST: the refused chat stays idle with one sentence', async () => {
    openChat()
    refuseMessage('first refused message', 'cid-rest-1')
    expectIdleWithSentences('after the first refused message', 1)

    const saved = messages().find((m) => m.content === 'a saved earlier message') as ChatMessage
    // The real server's REST history page carries only the confirmed saved
    // entries and no refusal notice, so a reread over REST must keep the
    // sentence the chat already showed.
    const restPage: SessionHistoryPage = {
      ...savedHistory,
      entries: [{ ...saved, historyPosition: pos(1) }],
    }
    vi.mocked(fetchSessionMessages).mockResolvedValue(restPage)
    await act(async () => { await useChatStore.getState().loadLatestHistory(SID) })
    expect(useChatStore.getState().sessionsById[SID]?.history.historyLoaded,
      'fixture: the REST page committed').toBe(true)
    expectIdleWithSentences('after the REST reread', 1)

    refuseMessage('second refused message', 'cid-rest-2')
    expectIdleWithSentences('after the second refused message', 2)
  })
})
