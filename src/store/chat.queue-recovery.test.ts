import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { submitText } from '@/lib/bound-send'
import { queryClient } from '@/lib/queryClient'
import type { ClientFrame, MessageFrame, ServerFrame } from '@/lib/api/generated/asyncapi-types'
import type { WsConnection } from '@/lib/ws'
import { useChatStore } from './chat'
import type { ChatStore } from './chat/types'
import { useConnectionStore } from './connection'
import { useSessionStore } from './session'
import { useUiStore } from './ui'
import { useWorkspacesStore } from './workspacesStore'
import { expectValidFrame } from '../../tests/chat-history-paging/fixtures'

const CHAT = 'queue-recovery-chat'
const OTHER_CHAT = 'other-queue-recovery-chat'
const INITIAL = 'Start the answer before the follow-ups'
const TEXTS = [
  'First waiting message', 'Second waiting message', 'Third waiting message',
  'Fourth waiting message', 'Fifth waiting message',
] as const
const LATER = 'Written after the connection dropped'

function resetStores() {
  queryClient.clear()
  useConnectionStore.setState(useConnectionStore.getInitialState(), true)
  useSessionStore.setState(useSessionStore.getInitialState(), true)
  useWorkspacesStore.setState(useWorkspacesStore.getInitialState(), true)
  useChatStore.setState(useChatStore.getInitialState(), true)
  useUiStore.setState(useUiStore.getInitialState(), true)
}

beforeEach(resetStores)
afterEach(resetStores)

function openChat(sid = CHAT) {
  useSessionStore.getState().setActiveSession(sid, 'mia', 'core')
}

function fakeSocket() {
  const attempts = vi.fn<(frame: ClientFrame) => boolean>()
  attempts.mockImplementation(() => useConnectionStore.getState().isConnected)
  useConnectionStore.getState().setConnection({ send: attempts } as unknown as WsConnection)
  useConnectionStore.getState().setConnected(true)
  return () => attempts.mock.calls.flatMap(([frame]): MessageFrame[] => frame.type === 'message' ? [frame] : [])
}

type Sent = ReturnType<typeof fakeSocket>

function onWire(sent: Sent) {
  return sent().map(({ content, session_id }) => [content, session_id])
}

function expectedWire(texts: readonly string[], sid = CHAT) {
  return texts.map((text) => [text, sid])
}

function waitingTexts(state: ChatStore = useChatStore.getState()) {
  return [...state.pendingDrainQueue, ...state.outboundQueue]
    .map((item) => typeof item === 'string' ? item : item.content)
}

function receive(frame: ServerFrame) {
  expectValidFrame(frame)
  useChatStore.getState().handleFrame(frame)
}

function token(sid: string, turn: string) {
  receive({ type: 'token', session_id: sid, message_id: `answer-${turn}`, turn_id: turn, agent_id: 'mia', content: 'The answer has started.' })
}

function done(sid: string, turn: string) {
  receive({ type: 'done', session_id: sid, message_id: `answer-${turn}`, turn_id: turn, stats: { tokens: 1, cost: 0 } })
}

function write(text: string) {
  expect(submitText('Composer Send', text), `the composer accepts ${text}`).toBe(true)
}

function startAnswer(sid = CHAT) {
  openChat(sid)
  const sent = fakeSocket()
  write(INITIAL)
  token(sid, 'initial-turn')
  expect(onWire(sent), 'the original message is sent into the saved chat').toStrictEqual(expectedWire([INITIAL], sid))
  expect(useChatStore.getState().sessionsById[sid]?.isStreaming, 'the original answer is running').toBe(true)
  return sent
}

function connectAndWakeQueue() {
  useConnectionStore.getState().setConnected(true)
  useChatStore.getState().drainOutboundQueue()
}

function lineUpWhileAnswerRuns(texts: readonly string[], sent: Sent, sid = CHAT) {
  // In a saved chat, online mid-turn text is steering; a stalled transport
  // lets actual composer submissions wait instead of entering the running answer.
  useConnectionStore.getState().setConnected(false)
  for (const text of texts) write(text)
  expect(waitingTexts(), 'every follow-up was accepted in the order written').toStrictEqual(texts)
  connectAndWakeQueue()
  expect(useChatStore.getState().sessionsById[sid]?.isStreaming, 'the original answer has not ended').toBe(true)
  expect(waitingTexts(), 'a connection alone cannot send during the running answer').toStrictEqual(texts)
  expect(onWire(sent)).toStrictEqual(expectedWire([INITIAL], sid))
}

function loseConnection() {
  // These are the public disconnect actions used by the socket lifecycle.
  useConnectionStore.getState().recordDisconnect(null)
  useChatStore.getState().clearStreamingState()
}

function retryWhileOffline(attempt: number) {
  useConnectionStore.getState().setReconnectState('reconnecting', attempt)
  // A queue wake can race with a failed handshake. The transport is still down.
  useChatStore.getState().drainOutboundQueue()
}

function completeQueuedAnswers(sent: Sent, texts: readonly string[]) {
  const expected = expectedWire([INITIAL, ...texts])
  connectAndWakeQueue()
  for (let index = 0; index < texts.length; index += 1) {
    expect.soft(onWire(sent), `only the next original text can send before answer ${index + 1} ends`)
      .toStrictEqual(expected.slice(0, index + 2))
    // Only the socket can tell us whether the server actually has a message to answer.
    if (sent().length !== index + 2) break
    const turn = `follow-up-turn-${index + 1}`
    token(CHAT, turn)
    done(CHAT, turn)
  }
  expect(onWire(sent), 'every original text is delivered exactly once in order, and no extra text is sent').toStrictEqual(expected)
  expect(waitingTexts(), 'no text is left behind').toStrictEqual([])
}

describe('waiting messages when the connection drops', () => {
  it('keeps every waiting message through repeated unsuccessful reconnects', () => {
    const sent = startAnswer()
    const texts = TEXTS.slice(0, 2)
    lineUpWhileAnswerRuns(texts, sent)
    const missing: string[][] = []
    const unsubscribe = useChatStore.subscribe((state) => {
      const remaining = waitingTexts(state)
      const absent = texts.filter((text) => !remaining.includes(text))
      if (absent.length) missing.push(absent)
    })
    try {
      loseConnection()
      for (const attempt of [1, 2, 3]) {
        expect(useConnectionStore.getState().isConnected, 'the reconnect attempt has not opened a socket').toBe(false)
        retryWhileOffline(attempt)
        expect.soft(waitingTexts(), `the waiting order after failed reconnect ${attempt}`).toStrictEqual(texts)
      }
      expect(onWire(sent), 'the down socket is never asked to send the waiting text').toStrictEqual(expectedWire([INITIAL]))
      expect(missing, 'no waiting message leaves the queue, even between store updates').toStrictEqual([])
    } finally {
      unsubscribe()
    }
  })

  it.each([
    { count: 'two', texts: TEXTS.slice(0, 2) },
    { count: 'five', texts: TEXTS },
  ])('sends $count waiting messages in their original order when the connection returns', ({ texts }) => {
    const sent = startAnswer()
    lineUpWhileAnswerRuns(texts, sent)
    loseConnection()
    expect.soft(waitingTexts(), 'the oldest text must keep its place when the connection drops').toStrictEqual(texts)
    retryWhileOffline(1)
    expect(onWire(sent), 'nothing new leaves over the unavailable connection').toStrictEqual(expectedWire([INITIAL]))
    completeQueuedAnswers(sent, texts)
  })

  it('sends a new offline message behind the messages already waiting', () => {
    const sent = startAnswer()
    const texts = TEXTS.slice(0, 2)
    lineUpWhileAnswerRuns(texts, sent)
    loseConnection()
    write(LATER)
    const expected = [...texts, LATER]
    expect.soft(waitingTexts(), 'new text written offline joins the end of the existing line').toStrictEqual(expected)
    expect(onWire(sent)).toStrictEqual(expectedWire([INITIAL]))
    completeQueuedAnswers(sent, expected)
  })

  it('sends waiting messages and the later offline message once each in the order written when their times tie', () => {
    // Freeze the wall clock only; the real queue and socket lifecycle still run.
    vi.useFakeTimers({ toFake: ['Date'] })
    const writtenAt = new Date('2026-12-28T12:00:00.000Z')
    vi.setSystemTime(writtenAt)
    try {
      const sent = startAnswer()
      const waiting = TEXTS.slice(0, 2)
      lineUpWhileAnswerRuns(waiting, sent)
      loseConnection()
      write(LATER)

      const { pendingDrainQueue, outboundQueue } = useChatStore.getState()
      const stored = [...pendingDrainQueue, ...outboundQueue]
        .map((item) => typeof item === 'string' ? [item, null] : [item.content, item.timestamp])
      const expected = [...waiting, LATER]
      expect(stored, 'all three accepted texts have the same written timestamp')
        .toStrictEqual(expected.map((text) => [text, writtenAt.toISOString()]))
      expect(onWire(sent), 'nothing new leaves over the unavailable connection').toStrictEqual(expectedWire([INITIAL]))
      completeQueuedAnswers(sent, expected)
    } finally {
      vi.useRealTimers()
    }
  })
})

function waitForAnswerInView(mode: 'historical' | 'latest') {
  const sent = startAnswer()
  if (mode === 'historical') useChatStore.getState().enterHistoryReading(CHAT)
  expect(useChatStore.getState().sessionsById[CHAT]?.history.viewMode, 'the requested history view is active').toBe(mode)
  lineUpWhileAnswerRuns([TEXTS[0]], sent)
  expect(useChatStore.getState().history.viewMode, 'the reader stayed in the requested view until the terminal frame').toBe(mode)
  return sent
}

describe('a waiting message when an answer ends', () => {
  it.each([
    { mode: 'historical' as const, view: 'while the reader views older messages' },
    { mode: 'latest' as const, view: 'while the reader views the latest messages' },
  ])('sends the follow-up once when the open chat finishes $view', async ({ mode }) => {
    const sent = waitForAnswerInView(mode)
    done(CHAT, 'initial-turn')
    await Promise.resolve()
    expect.soft(onWire(sent), 'the terminal frame alone sends the waiting text exactly once').toStrictEqual(expectedWire([INITIAL, TEXTS[0]]))
    expect(waitingTexts(), 'the sent follow-up is no longer waiting').toStrictEqual([])
  })

  it('keeps the follow-up waiting while the visible chat is still answering', async () => {
    const sent = startAnswer(OTHER_CHAT)
    const visiblePrompt = 'Start the answer in the visible chat'
    openChat()
    write(visiblePrompt)
    token(CHAT, 'visible-turn')
    const originalWire = [...expectedWire([INITIAL], OTHER_CHAT), ...expectedWire([visiblePrompt])]

    useConnectionStore.getState().setConnected(false)
    write(TEXTS[0])
    connectAndWakeQueue()
    expect(useConnectionStore.getState().isConnected).toBe(true)
    expect(useSessionStore.getState().activeSessionId).toBe(CHAT)
    expect(useChatStore.getState().isStreaming, 'the visible answer is still running').toBe(true)
    expect(useChatStore.getState().sessionsById[OTHER_CHAT]?.isStreaming, 'the other answer is still running').toBe(true)
    expect(useChatStore.getState().pendingDrainQueue).toHaveLength(1)
    expect(waitingTexts()).toStrictEqual([TEXTS[0]])
    expect(onWire(sent)).toStrictEqual(originalWire)

    done(OTHER_CHAT, 'initial-turn')
    await Promise.resolve()
    expect(useChatStore.getState().sessionsById[OTHER_CHAT]?.isStreaming, 'the other answer ended').toBe(false)
    expect(useChatStore.getState().isStreaming, 'the visible answer did not end').toBe(true)
    expect(onWire(sent), 'nothing sends when the other answer ends').toStrictEqual(originalWire)
    expect(waitingTexts(), 'the follow-up still waits for its own answer').toStrictEqual([TEXTS[0]])

    done(CHAT, 'visible-turn')
    await Promise.resolve()
    expect(onWire(sent), 'the visible answer releases the follow-up to its own chat exactly once')
      .toStrictEqual([...originalWire, ...expectedWire([TEXTS[0]])])
    expect(waitingTexts(), 'the follow-up is no longer waiting').toStrictEqual([])
  })

  it('keeps the idle chat’s follow-up in its own chat without loss or duplication', async () => {
    const sent = startAnswer(OTHER_CHAT)
    useChatStore.getState().enterHistoryReading(OTHER_CHAT)
    expect(useChatStore.getState().sessionsById[OTHER_CHAT]?.history.viewMode).toBe('historical')
    openChat()
    useConnectionStore.getState().setConnected(false)
    write(TEXTS[0])
    openChat(OTHER_CHAT)
    // Move the real pending batch into its ready-to-drain state while the
    // background chat still has an answer running. Opening the other chat
    // does not simulate its own terminal frame.
    connectAndWakeQueue()
    expect(onWire(sent), 'waking the queue in the other chat does not send the visible chat’s text').toStrictEqual(expectedWire([INITIAL], OTHER_CHAT))
    // Opening a connected chat deliberately wakes its queue. Open it while
    // offline, then deliver the frame after the socket comes back but before
    // the separate reconnect wake, so the frame is the only possible trigger.
    useConnectionStore.getState().setConnected(false)
    openChat()
    useConnectionStore.getState().setConnected(true)
    expect(useConnectionStore.getState().isConnected).toBe(true)
    expect(useChatStore.getState().pendingDrainQueue).toHaveLength(1)
    expect(useSessionStore.getState().activeSessionId).toBe(CHAT)
    expect(useChatStore.getState().isStreaming, 'the visible chat is idle and eligible to send').toBe(false)
    expect(useChatStore.getState().sessionsById[OTHER_CHAT]?.isStreaming).toBe(true)
    expect(waitingTexts()).toStrictEqual([TEXTS[0]])
    expect(onWire(sent)).toStrictEqual(expectedWire([INITIAL], OTHER_CHAT))

    done(OTHER_CHAT, 'initial-turn')
    await Promise.resolve()
    expect(useChatStore.getState().sessionsById[OTHER_CHAT]?.isStreaming, 'the frame did end the other answer').toBe(false)
    const wire = onWire(sent)
    expect(wire.slice(0, 1), 'the original message is unchanged').toStrictEqual(expectedWire([INITIAL], OTHER_CHAT))
    const followUps = wire.slice(1)
    expect(followUps, 'any follow-up is sent exactly once and only to its own chat')
      .toStrictEqual(followUps.length === 0 ? [] : expectedWire([TEXTS[0]]))
    expect(waitingTexts(), 'the follow-up is either sent or still waiting, never both or neither')
      .toStrictEqual(followUps.length === 0 ? [TEXTS[0]] : [])
  })
})
