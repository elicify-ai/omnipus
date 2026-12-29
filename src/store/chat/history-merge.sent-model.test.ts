import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { queryClient } from '@/lib/queryClient'
import type { MessageFrame } from '@/lib/api/generated/asyncapi-types'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import { entry, page, session, SID } from '../../../tests/chat-history-paging/fixtures'
import { historyTransport } from '../../../tests/chat-history-paging/transport'
import { resetRealStores } from '../../../tests/l1-room-ui/harness'
import { abortHistoryReads } from './history'
import { useChatStore } from './store'

const CONTENT = 'Summarize the result.'
const HOSTED = { model_name: 'openai/gpt-5.4', provider: 'openrouter', reasoning_effort: 'high' }
const OTHER = { model_name: 'claude-sonnet-4-6', provider: 'anthropic', reasoning_effort: 'low' }
const LOCAL = { model_name: 'qwen3:8b', provider: 'ollama' }
const FILE_REF = 'media://workspace/sales/sent-model-report'
const FILE_NAME = 'report.pdf'
const FILE_TYPE = 'application/pdf'

beforeEach(() => {
  resetRealStores()
  useSessionStore.getState().setActiveSession(SID, 'mia')
  queryClient.setQueryData(['sessions'], [session()])
})

afterEach(() => {
  abortHistoryReads(SID)
  useConnectionStore.getState().connection?.disconnect()
  useConnectionStore.setState(useConnectionStore.getInitialState(), true)
  useChatStore.setState(useChatStore.getInitialState(), true)
  useSessionStore.setState(useSessionStore.getInitialState(), true)
  queryClient.clear()
  vi.unstubAllGlobals()
})

// Separate the model/file oracle from routing. Workspace metadata may be present
// on a default-model send, but none of the three choice fields should be present.
function selection(frame: MessageFrame) {
  const { model_name, provider, reasoning_effort } = frame.metadata ?? {}
  return {
    ...(model_name !== undefined ? { model_name } : {}),
    ...(provider !== undefined ? { provider } : {}),
    ...(reasoning_effort !== undefined ? { reasoning_effort } : {}),
  }
}

type SentCase = {
  clientId: string
  savedId: string
  model?: Pick<NonNullable<MessageFrame['metadata']>, 'model_name' | 'provider' | 'reasoning_effort'>
  file?: true
}

function sentCase(suffix: string, model?: SentCase['model'], file?: true): SentCase {
  return { clientId: `sent-${suffix}`, savedId: `saved-${suffix}`, model, file }
}

function expectWireMessages(frames: MessageFrame[], cases: SentCase[], stage: 'Original send' | 'Generate again') {
  expect(frames.map(frame => ({
    id: frame.client_message_id,
    content: frame.content,
    session: frame.session_id,
    agent: frame.agent_id,
    origin: frame.origin,
    model: selection(frame),
    files: frame.media,
  })), `${stage} wire: each message has its own model and exact upload refs`).toStrictEqual(cases.map(item => ({
    id: stage === 'Generate again' ? item.savedId : item.clientId,
    content: CONTENT,
    session: SID,
    agent: 'mia',
    origin: { kind: 'chat', session_id: SID },
    model: item.model ?? {},
    files: item.file ? [FILE_REF] : undefined,
  })))
}

async function checkSavedReplacement(cases: SentCase[], regenerateOrder = cases) {
  const { socket, deliver } = historyTransport()
  const messages = () => socket.sent.filter(frame => frame.type === 'message')
  for (const item of cases) {
    useChatStore.getState().sendMessage(CONTENT, {
      clientMessageId: item.clientId,
      ...item.model,
      ...(item.file ? {
        mediaRefs: [FILE_REF],
        attachments: [{ type: 'file', url: '/api/v1/media/sent-model-report', filename: FILE_NAME, contentType: FILE_TYPE }],
      } : {}),
    })
    deliver({ type: 'done', session_id: SID })
  }
  expectWireMessages(messages(), cases, 'Original send')

  const savedPage = page(cases.map((item, index) => entry(index + 1, {
    id: item.savedId, client_message_id: item.clientId, content: CONTENT,
    ...(item.file ? { attachments: [{ type: 'file', path: FILE_REF, size: 1024, mime_type: FILE_TYPE }] } : {}),
  })), { info: { limit: 20, min_rows: 1 } })
  const fetchHistory = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(input instanceof Request ? input.url : String(input), 'http://localhost')
    expect(url.pathname, 'instrument: load went through the saved-session history endpoint').toBe(`/api/v1/sessions/${SID}/messages`)
    expect(init?.method ?? 'GET').toBe('GET')
    return new Response(JSON.stringify(savedPage), { headers: { 'Content-Type': 'application/json' } })
  })
  vi.stubGlobal('fetch', fetchHistory)
  await useChatStore.getState().loadLatestHistory(SID, { limit: 20, min_rows: 1 })
  expect(fetchHistory, 'instrument: one history response was requested').toHaveBeenCalledTimes(1)
  const bucket = useChatStore.getState().sessionsById[SID]
  expect(bucket?.history.requests.latest.status, 'instrument: the history read settled without error').toBe('idle')
  expect(bucket?.messageOrder.filter(id => bucket.messagesById[id]?.role === 'user'), 'instrument: saved IDs replaced the optimistic user rows').toStrictEqual(cases.map(item => item.savedId))
  for (const item of cases) expect(bucket?.messagesById[item.clientId], 'instrument: the original row cannot serve the resend').toBeUndefined()

  // ConnectionStatus's Generate again dispatches this same store action by row ID.
  for (const item of regenerateOrder) useChatStore.getState().resendMessage(item.savedId)
  expectWireMessages(messages().slice(cases.length), regenerateOrder, 'Generate again')
}

it('R1 keeps the selected model, provider and reasoning when the saved row replaces the sent row', async () => {
  await checkSavedReplacement([sentCase('hosted', HOSTED)])
})

it('R2 keeps the uploaded file and selected model together when the saved row replaces the sent row', async () => {
  await checkSavedReplacement([sentCase('attachment', HOSTED, true)])
})

it('R3 leaves model, provider and reasoning absent after the unpicked message is replaced', async () => {
  await checkSavedReplacement([sentCase('default')])
})

it('R4 keeps two different choices with their own saved rows when regenerated in reverse order', async () => {
  const first = sentCase('first', HOSTED)
  const second = sentCase('second', OTHER)
  await checkSavedReplacement([first, second], [second, first])
})

it('R5 keeps the picked local model and provider when the saved row replaces it without reload', async () => {
  await checkSavedReplacement([sentCase('local', LOCAL)])
})

type RereadCase = Pick<SentCase, 'clientId' | 'savedId'> & {
  model: NonNullable<SentCase['model']>
  fileRef: string
  mediaId: string
}

async function checkSecondHistoryRead(cases: RereadCase[], regenerateOrder = cases) {
  const { socket, deliver } = historyTransport()
  const messages = () => socket.sent.filter(frame => frame.type === 'message')
  const readWire = (frames: MessageFrame[]) => frames.map(frame => ({
    id: frame.client_message_id, content: frame.content, session: frame.session_id, agent: frame.agent_id,
    origin: frame.origin, model: selection(frame), files: frame.media,
  }))
  const expectedWire = (items: RereadCase[], key: 'clientId' | 'savedId') => items.map(item => ({
    id: item[key], content: CONTENT, session: SID, agent: 'mia',
    origin: { kind: 'chat', session_id: SID }, model: item.model, files: [item.fileRef],
  }))
  for (const item of cases) {
    useChatStore.getState().sendMessage(CONTENT, {
      clientMessageId: item.clientId, ...item.model, mediaRefs: [item.fileRef],
      attachments: [{ type: 'file', url: `/api/v1/media/${item.mediaId}`, filename: FILE_NAME, contentType: FILE_TYPE }],
    })
    deliver({ type: 'done', session_id: SID })
  }
  expect(readWire(messages()), 'Original send before either read: each model and exact upload ref').toStrictEqual(expectedWire(cases, 'clientId'))

  const size = { limit: 20, min_rows: 1 }
  const saved = cases.map((item, index) => entry(index + 1, {
    id: item.savedId, client_message_id: item.clientId, content: CONTENT,
    attachments: [{ type: 'file', path: item.fileRef, size: 1024, mime_type: FILE_TYPE }],
  }))
  const responseBody = JSON.stringify(page(saved, { info: size }))
  const reads: { method: string; path: string; query: Record<string, string> }[] = []
  const fetchHistory = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(input instanceof Request ? input.url : String(input), 'http://localhost')
    const method = init?.method ?? (input instanceof Request ? input.method : 'GET')
    reads.push({ method, path: url.pathname, query: Object.fromEntries(url.searchParams) })
    return new Response(responseBody, { headers: { 'Content-Type': 'application/json' } })
  })
  vi.stubGlobal('fetch', fetchHistory)
  const wantRead = { method: 'GET', path: `/api/v1/sessions/${SID}/messages`, query: { limit: '20', min_rows: '1' } }
  for (const count of [1, 2]) {
    await useChatStore.getState().loadLatestHistory(SID, size)
    expect(fetchHistory, `history request count after read ${count}`).toHaveBeenCalledTimes(count)
    expect(reads, `read ${count} used the same saved-history endpoint and query`).toStrictEqual(Array.from({ length: count }, () => wantRead))
    const bucket = useChatStore.getState().sessionsById[SID]
    expect(bucket?.history.requests.latest.status, `read ${count} settled without error`).toBe('idle')
    expect(bucket?.history.readerPositions, `read ${count} selected the same saved occurrences`).toStrictEqual(saved.map(row => row.history_position))
    expect(bucket?.messageOrder.filter(id => bucket.messagesById[id]?.role === 'user'), `read ${count} shows only the saved user IDs`).toStrictEqual(cases.map(item => item.savedId))
    for (const item of cases) expect(bucket?.messagesById[item.clientId], 'the original row cannot serve the resend').toBeUndefined()
  }

  for (const item of regenerateOrder) useChatStore.getState().resendMessage(item.savedId)
  expect(readWire(messages().slice(cases.length)), 'Generate again after second history read: each saved message keeps its exact file ref and picked model').toStrictEqual(expectedWire(regenerateOrder, 'savedId'))
}

it('R6 keeps the exact upload and picked model after a second read of the same saved row', async () => {
  await checkSecondHistoryRead([{ ...sentCase('reread-one'), model: HOSTED, fileRef: FILE_REF, mediaId: 'sent-model-report' }])
})

it('R7 keeps two different uploads and picks with their own saved rows after a second read', async () => {
  const first = { ...sentCase('reread-first'), model: HOSTED, fileRef: FILE_REF, mediaId: 'sent-model-report' }
  const second = { ...sentCase('reread-second'), model: OTHER, fileRef: 'media://workspace/sales/sent-model-report-two', mediaId: 'sent-model-report-two' }
  await checkSecondHistoryRead([first, second], [second, first])
})
