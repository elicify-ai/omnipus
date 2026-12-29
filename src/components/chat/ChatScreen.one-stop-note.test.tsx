import type { ComponentPropsWithoutRef, ReactNode } from 'react'
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { SlashCommand } from '@/lib/api'
import { fetchSessionMessages } from '@/lib/api/sessions'
import type { DoneFrame, ServerFrame } from '@/lib/api/generated/asyncapi-types'
import { codeToDisplay } from '@/lib/llm-error'
import { queryClient } from '@/lib/queryClient'
import type { WsConnection } from '@/lib/ws'
import { useChatStore } from '@/store/chat'
import { pendingRedirectSids } from '@/store/chat/runtime-state'
import type { ChatMessage } from '@/store/chat/types'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import { LIVE_REGIONS, compactText } from '@/test/errorLine'
import { drainVirtualScrollTimer, entry, page, pos, replay, snapshot, STAMP } from '../../../tests/chat-history-paging/fixtures'
import { emptyHistoryPage, type HistoryPageView, type HistoryReadPort } from '../../../tests/chat-history-paging/legacy-fixtures'
import { installHistoryLayout } from '../../../tests/chat-history-paging/measurement-layout'
import { ChatScreen } from './ChatScreen'

vi.mock('@assistant-ui/react', async () => {
  const { forwardRef } = await import('react')
  const { createAssistantUiMock } = await import('@/test/assistantUiMock')
  // The shared stub drops the viewport's role, label and scroll handler. Pass
  // those browser props through; row rendering and range computation stay real.
  const Viewport = forwardRef<HTMLDivElement, ComponentPropsWithoutRef<'div'> & {
    autoScroll?: boolean; scrollToBottomOnRunStart?: boolean; scrollToBottomOnInitialize?: boolean; scrollToBottomOnThreadSwitch?: boolean
  }>(function Viewport({ autoScroll, scrollToBottomOnRunStart, scrollToBottomOnInitialize, scrollToBottomOnThreadSwitch, ...props }, ref) {
    void autoScroll; void scrollToBottomOnRunStart; void scrollToBottomOnInitialize; void scrollToBottomOnThreadSwitch
    return <div ref={ref} {...props} />
  })
  return createAssistantUiMock({ ThreadPrimitive: { Viewport } })
})
vi.mock('@tanstack/react-router', () => ({
  useRouter: () => ({ navigate: vi.fn() }), useNavigate: () => vi.fn(),
  useSearch: () => ({}), Link: ({ children }: { children: ReactNode }) => children,
}))
vi.mock('@/lib/api', async (original) => ({
  ...await original<typeof import('@/lib/api')>(),
  fetchAgents: vi.fn().mockResolvedValue([]),
  fetchAboutInfo: vi.fn().mockResolvedValue({ preview_port: 5001 }), fetchProviders: vi.fn().mockResolvedValue([]),
  fetchCommands: vi.fn().mockResolvedValue([
    { name: 'stop-redirect', label: '/stop-redirect', description: 'Replace this turn', delivery: 'client', available_while_streaming: true, argument_hint: '<instruction>' },
  ] satisfies SlashCommand[]),
  fetchSkills: vi.fn().mockResolvedValue([]),
}))
vi.mock('@/lib/api/sessions', async (original) => ({
  ...await original<typeof import('@/lib/api/sessions')>(), fetchSessionMessages: vi.fn<HistoryReadPort>(),
}))
vi.mock('./composer/ModelPicker', () => ({ ModelPicker: () => null }))
vi.mock('./composer/TokenCounter', () => ({ TokenCounter: () => null }))
vi.mock('@/lib/memory-observer', () => ({
  startMemoryObserver: () => ({ dispose: vi.fn(), getCurrentSnapshot: vi.fn() }),
  addMemoryObserver: () => () => {}, getCurrentSnapshot: () => ({ usedJSHeapSizeBytes: null, level: 'ok', supported: false }),
}))

const SID = 'one-stop-note-chat'
const STOPPED = codeToDisplay.turn_canceled
const LEGACY = '(interrupted)'
const CLEAR = 'Conversation context cleared'
const RESTART = 'The server restarted before this reply finished.'
const sender = { send: vi.fn<WsConnection['send']>().mockReturnValue(true) }
const store = useChatStore.getState
const readPage = vi.mocked(fetchSessionMessages)
const defaultQueries = queryClient.getDefaultOptions()
let layout: ReturnType<typeof installHistoryLayout> | undefined

function resetChat() {
  act(() => {
    useSessionStore.setState(useSessionStore.getInitialState(), true)
    useChatStore.setState(useChatStore.getInitialState(), true)
    useConnectionStore.setState(useConnectionStore.getInitialState(), true)
    useConnectionStore.getState().setConnection(sender as unknown as WsConnection)
    useConnectionStore.getState().setConnected(true)
    useSessionStore.getState().setActiveSession(SID, 'jim')
  })
}

beforeEach(() => {
  vi.stubGlobal('ResizeObserver', undefined)
  queryClient.clear()
  queryClient.setDefaultOptions({ queries: { ...defaultQueries.queries, gcTime: Infinity, retry: false } })
  sender.send.mockClear()
  pendingRedirectSids.clear()
  readPage.mockReset().mockImplementation(async (sessionId) => emptyHistoryPage(sessionId))
  useChatPreferencesStore.getState().setDetailLevel('normal')
  resetChat()
})
afterEach(async () => {
  cleanup()
  queryClient.clear()
  queryClient.setDefaultOptions(defaultQueries)
  pendingRedirectSids.clear()
  useChatPreferencesStore.getState().setDetailLevel('normal')
  if (layout) await drainVirtualScrollTimer()
  layout?.restore()
  layout = undefined
  vi.unstubAllGlobals()
})

async function mount() {
  await act(async () => { render(<QueryClientProvider client={queryClient}><ChatScreen /></QueryClientProvider>) })
  await resize()
}

async function resize() {
  await act(async () => { layout?.flushResize() })
}

function deliver(...frames: ServerFrame[]) {
  act(() => { for (const frame of frames) store().handleFrame(frame) })
}

function seed(rows: ChatMessage[]) {
  act(() => store().setMessages(rows))
}

function question(id: string, content = `Question ${id}`): ChatMessage {
  return { id, role: 'user', status: 'done', content, timestamp: STAMP }
}

function partial(turnId: string, content: string): ChatMessage {
  return { id: `${turnId}-reply`, turnId, role: 'assistant', status: 'interrupted', content, timestamp: STAMP }
}

function stopLine(turnId: string): ChatMessage {
  const id = `${turnId}-reason`
  return {
    id, turnId, role: 'system', status: 'done', content: STOPPED, timestamp: STAMP,
    errorCode: 'turn_canceled', historyBoundary: 'terminal_outcome',
    systemLine: { line_id: id, line_type: 'info', text: STOPPED, min_level: 'normal', created_at: STAMP },
  }
}

function begin(turn: string, content: string) {
  deliver({ type: 'token', session_id: SID, turn_id: turn, message_id: `${turn}-reply`, content })
}

function sendQuestion(content: string, turnId: string) {
  act(() => store().sendMessage(content, { clientMessageId: `${turnId}-send` }))
}

function announceTurn(turnId: string) {
  deliver({
    type: 'session_state', session_id: SID, user_id: 'u1', pending_approvals: [], emitted_at: STAMP,
    history_state: { status: 'available' }, active_turn: { turn_id: turnId, agent_id: 'jim', started_at: STAMP },
  })
}

function assistantFor(turnId: string) {
  return Object.values(stored()).find(row => row.role === 'assistant' && row.turnId === turnId)
}

function cancelledDone(turnId: string, tokens = 1): DoneFrame {
  return { type: 'done', session_id: SID, turn_id: turnId, stats: { tokens, cost: 0, truncated: true, truncation_reason: 'cancelled' } }
}

const stopError: ServerFrame = {
  type: 'error', session_id: SID, message: STOPPED,
  payload: { llm_error: { code: 'turn_canceled', message: STOPPED, retryable: false, message_assembled: true } },
}

const thread = () => screen.getByRole('region', { name: 'Conversation history' })
const stored = () => store().sessionsById[SID].messagesById

/** Count rendered sentences, not their screen-reader announcement or wrapper text. */
function notes(root: HTMLElement, sentence: string = STOPPED) {
  const wanted = compactText(sentence)
  return Array.from(root.querySelectorAll<HTMLElement>('*')).flatMap(node => {
    if (node.closest(`${LIVE_REGIONS}, [hidden], .sr-only`)) return []
    const text = Array.from(node.childNodes).filter(child => child.nodeType === Node.TEXT_NODE)
      .map(child => child.textContent ?? '').join('')
    return Array.from({ length: compactText(text).split(wanted).length - 1 }, () => node)
  })
}

function stopNotesAfter(startText: string, beforeText?: string) {
  const start = screen.getByText(startText, { exact: true })
  const end = beforeText === undefined ? undefined : screen.getByText(beforeText, { exact: true })
  const precedes = (a: Node, b: Node) => (a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0
  return notes(thread()).filter(note => precedes(start, note) && (end === undefined || precedes(note, end)))
}

function replyWithText(content: string): HTMLElement {
  const row = screen.getByText(content, { exact: true }).closest<HTMLElement>('[data-testid="assistant-message"]')
  if (!row) throw new Error(`Fixture: the text ${JSON.stringify(content)} must belong to a real assistant row`)
  return row
}

function expectStopCount(count: number, scope = thread()) {
  expect(notes(scope), 'visible Stop sentences, excluding live announcements').toHaveLength(count)
  expect(document.body, 'the retired interruption wording must never be shown').not.toHaveTextContent(LEGACY)
}

function expectInfoFor(turnId: string) {
  const reason = stored()[`${turnId}-reason`]
  expect(reason, 'the reason is loaded and belongs to this turn').toMatchObject({ turnId, content: STOPPED })
  const line = thread().querySelector<HTMLElement>(`[data-message-id="${reason.id}"]`)
  if (!line) throw new Error(`Fixture: loaded ending line ${reason.id} is not mounted`)
  expect(notes(line), 'the stored reason is shown exactly once in its own row').toHaveLength(1)
}

function expectFallback(content: string) {
  const row = replyWithText(content)
  const ending = notes(row)
  expect(ending, 'exactly one fallback under the stopped reply').toHaveLength(1)
  const sentence = ending[0]!
  const text = screen.getByText(content, { exact: true })
  expect(text.compareDocumentPosition(sentence!) & Node.DOCUMENT_POSITION_FOLLOWING, 'the fallback comes after the partial text').toBe(Node.DOCUMENT_POSITION_FOLLOWING)
}

function submit(text: string) {
  const input = screen.getByTestId('composer-input')
  fireEvent.change(input, { target: { value: text } })
  fireEvent.keyDown(input, { key: 'Enter' })
}

// The mock returns the same normalized envelope as the real HTTP adapter. The
// real store still owns the older cursor, merge and authoritative loaded range.
function normalizedPage(rows: ChatMessage[], ranks: number[], options: Parameters<typeof page>[1] = {}): HistoryPageView {
  return {
    ...page(ranks.map(rank => entry(rank)), { ...options, sessionId: SID }),
    entries: rows.map((row, index) => ({ ...row, historyPosition: pos(ranks[index]) })),
  }
}

async function scrollTo(where: 'top' | 'bottom') {
  const region = thread()
  await act(async () => {
    fireEvent.wheel(region, { deltaY: where === 'top' ? -region.scrollHeight : region.scrollHeight })
    region.scrollTop = where === 'top' ? 0 : region.scrollHeight
    fireEvent.scroll(region)
  })
  await resize()
}

async function openStopNoteChat(sessionId: string) {
  act(() => useSessionStore.getState().setActiveSession(sessionId, 'jim'))
  await mount()
  const bucket = () => store().sessionsById[sessionId]
  return {
    bucket,
    announce: (turnId: string) => deliver({
      type: 'turn_started', session_id: sessionId,
      active_turn: { turn_id: turnId, agent_id: 'jim', started_at: STAMP },
    }),
    token: (turnId: string, content: string) => deliver({
      type: 'token', session_id: sessionId, turn_id: turnId, message_id: `${turnId}-reply`, content,
    }),
    reply: (turnId: string) => Object.values(bucket().messagesById).find(row => row.role === 'assistant' && row.turnId === turnId),
  }
}

describe('one truthful ending note per stopped turn, while the chat stays open', () => {
  it('late Stop without a known turn number leaves the third ordinary reply active and visible', async () => {
    const sid = 'one-stop-note-anonymous-settlement'
    const secondTurn = 'anonymous-stop-second'
    const thirdTurn = 'anonymous-stop-third'
    const stoppedQuestion = 'Write a long introduction.'
    const secondQuestion = 'Summarize the notes instead.'
    const secondAnswer = 'The notes are summarized.'
    const thirdAnswer = 'Here is the draft agenda.'
    const chat = await openStopNoteChat(sid)
    sendQuestion(stoppedQuestion, 'anonymous-stop-first')
    expect(chat.bucket().activeTurnId, 'no announcement or text identified the turn before Stop').toBeNull()
    fireEvent.click(await screen.findByTestId('stop-btn'))
    expect(sender.send.mock.calls.map(([frame]) => frame).filter(frame => frame.type === 'cancel'), 'the cancel names no turn and reports zero text').toEqual([
      expect.objectContaining({ type: 'cancel', session_id: sid, shown: { code_points: 0 } }),
    ])

    sendQuestion(secondQuestion, secondTurn)
    chat.announce(secondTurn)
    expect(chat.bucket().activeTurnId, 'the second turn is announced before the old Stop error').toBe(secondTurn)
    deliver({ ...stopError, session_id: sid })
    expect(chat.bucket().activeTurnId, 'the late Stop leaves the second turn active').toBe(secondTurn)
    chat.token(secondTurn, secondAnswer)
    deliver({ type: 'done', session_id: sid, turn_id: secondTurn, stats: { tokens: 1, cost: 0 } })
    expect(replyWithText(secondAnswer), 'the second question finishes before the third is sent').toHaveAttribute('data-status', 'complete')

    sendQuestion('Draft the agenda now.', thirdTurn)
    chat.announce(thirdTurn)
    chat.token(thirdTurn, thirdAnswer)
    expect.soft(screen.queryByText(thirdAnswer, { exact: true }), 'the third turn’s first words are shown after the old Stop settles').toBeInTheDocument()
    expect.soft(chat.reply(thirdTurn), 'the third turn is writing its own answer').toMatchObject({ content: thirdAnswer, isStreaming: true })
    expect.soft(chat.bucket().activeTurnId, 'the third turn stays active').toBe(thirdTurn)
    expect.soft(stopNotesAfter(stoppedQuestion, secondQuestion), 'one Stop note belongs to the first, empty answer').toHaveLength(1)
    expectStopCount(1)
  })

  it('two matching late done frames leave the newer reply writing with one note on the stopped answer', async () => {
    const sid = 'one-stop-note-duplicate-completion'
    const stoppedTurn = 'duplicate-done-stopped'
    const nextTurn = 'duplicate-done-next'
    const stoppedText = 'Only the proposed title is ready.'
    const nextQuestion = 'Write a separate outline.'
    const nextText = 'The outline starts with scope.'
    const continuation = ' Then it covers timing.'
    const chat = await openStopNoteChat(sid)
    sendQuestion('Start writing the proposal.', stoppedTurn)
    chat.announce(stoppedTurn)
    chat.token(stoppedTurn, stoppedText)
    fireEvent.click(await screen.findByTestId('stop-btn'))
    expect(sender.send.mock.calls.map(([frame]) => frame).filter(frame => frame.type === 'cancel'), 'Stop targets the first reply').toEqual([
      expect.objectContaining({ type: 'cancel', session_id: sid, shown: expect.objectContaining({ turn_id: stoppedTurn }) }),
    ])

    sendQuestion(nextQuestion, nextTurn)
    chat.announce(nextTurn)
    chat.token(nextTurn, nextText)
    expect(replyWithText(nextText)).toBeInTheDocument()
    deliver({ ...stopError, session_id: sid })
    expect(chat.reply(nextTurn), 'the next reply is streaming after the old Stop error').toMatchObject({ content: nextText, isStreaming: true })
    expect(chat.bucket().activeTurnId, 'the next turn is active after the old Stop error').toBe(nextTurn)

    const oldDone = { ...cancelledDone(stoppedTurn), session_id: sid }
    for (const delivery of ['first', 'second']) {
      deliver(oldDone)
      expect.soft(chat.reply(nextTurn), `the ${delivery} old done does not close the next reply`).toMatchObject({ content: nextText, isStreaming: true })
      expect.soft(chat.bucket().activeTurnId, `the ${delivery} old done does not clear the next turn`).toBe(nextTurn)
    }
    chat.token(nextTurn, continuation)
    expect.soft(screen.queryByText(nextText + continuation, { exact: true }), 'the next words extend the same visible reply').toBeInTheDocument()
    expect.soft(chat.reply(nextTurn), 'the continued answer is still streaming').toMatchObject({ content: nextText + continuation, isStreaming: true })
    expect.soft(chat.bucket().activeTurnId, 'the continued answer remains the active turn').toBe(nextTurn)
    expect.soft(stopNotesAfter(stoppedText, nextQuestion), 'one Stop note belongs to the original partial').toHaveLength(1)
    expectStopCount(1)
  })

  it('own-tab Stop: the partial reply stays and the real Stop flow displays exactly one note', async () => {
    const turn = 'own-turn'
    const content = 'The first paragraph is ready.'
    seed([question('own-question')])
    await mount()
    act(() => store().sendMessage('Draft the report', { clientMessageId: 'own-send' }))
    begin(turn, content)
    fireEvent.click(await screen.findByTestId('stop-btn'))
    expect(sender.send.mock.calls.map(([frame]) => frame).filter(frame => frame.type === 'cancel'), 'only the tab that pressed Stop sent one cancel')
      .toEqual([expect.objectContaining({ type: 'cancel', session_id: SID })])
    deliver(stopError, cancelledDone(turn))
    const ended = store().messages.find(row => row.role === 'assistant' && row.content === content)
    expect(ended, 'the real Stop retained the partial and its turn identity').toMatchObject({ turnId: turn, status: 'interrupted' })
    expect(replyWithText(content)).toBeInTheDocument()
    expectStopCount(1)
  })

  it('a delayed own-tab Stop error leaves the newer turn running without its own Stop note', async () => {
    const oldTurn = 'delayed-stopped-turn'
    const newTurn = 'delayed-new-turn'
    const oldText = 'The report stopped at the first paragraph.'
    const newQuestion = 'Now start a separate summary.'
    const newText = 'The new summary is still being written.'
    seed([question('delayed-history')])
    await mount()
    act(() => store().sendMessage('Draft a report', { clientMessageId: 'delayed-first-send' }))
    begin(oldTurn, oldText)
    fireEvent.click(await screen.findByTestId('stop-btn'))
    expect(sender.send.mock.calls.map(([frame]) => frame).filter(frame => frame.type === 'cancel')).toEqual([
      expect.objectContaining({ type: 'cancel', session_id: SID, shown: expect.objectContaining({ turn_id: oldTurn }) }),
    ])
    expect(replyWithText(oldText)).toHaveAttribute('data-status', 'incomplete')
    expectFallback(oldText)
    expectStopCount(1)

    act(() => store().sendMessage(newQuestion, { clientMessageId: 'delayed-next-send' }))
    deliver({ type: 'session_state', session_id: SID, user_id: 'u1', pending_approvals: [], emitted_at: STAMP,
      history_state: { status: 'available' }, active_turn: { turn_id: newTurn, agent_id: 'jim', started_at: STAMP } })
    begin(newTurn, newText)
    const bucket = () => store().sessionsById[SID]
    const reply = (turnId: string) => Object.values(stored()).find(row => row.role === 'assistant' && row.turnId === turnId)
    expect(bucket().activeTurnId, 'the next turn is active before the old error arrives').toBe(newTurn)
    expect(reply(newTurn)).toMatchObject({ content: newText, isStreaming: true })
    expectStopCount(1)

    deliver(stopError)
    expect.soft(notes(replyWithText(newText)), 'the new reply must not acquire the old Stop note').toHaveLength(0)
    expect.soft(reply(newTurn), 'the new reply must keep streaming').toMatchObject({ content: newText, isStreaming: true })
    expect.soft(bucket().activeTurnId, 'the old error must not clear the active turn').toBe(newTurn)
    expect.soft(replyWithText(oldText), 'the stopped reply stays incomplete').toHaveAttribute('data-status', 'incomplete')
    const visible = notes(thread())
    const oldReplyText = screen.getByText(oldText, { exact: true })
    const newUserText = screen.getByText(newQuestion, { exact: true })
    const oldTurnNotes = visible.filter(note =>
      (oldReplyText.compareDocumentPosition(note) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0
      && (note.compareDocumentPosition(newUserText) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0,
    )
    expect.soft(oldTurnNotes, 'exactly one note remains between the stopped reply and the next question').toHaveLength(1)
    expect(visible, 'exactly one Stop note survives in the chat').toHaveLength(1)
  })

  it('late Stop before any answer text: the next reply starts and keeps writing', async () => {
    const oldTurn = 'empty-late-old'
    const nextTurn = 'empty-late-next'
    const oldQuestion = 'Start a long answer.'
    const nextQuestion = 'Answer a different question now.'
    const firstWords = 'Here is the second answer.'
    const continuation = ' It keeps going.'
    await mount()
    sendQuestion(oldQuestion, oldTurn)
    announceTurn(oldTurn)
    fireEvent.click(await screen.findByTestId('stop-btn'))
    expect(sender.send.mock.calls.map(([frame]) => frame).filter(frame => frame.type === 'cancel'), 'the old turn was stopped before any text').toEqual([
      expect.objectContaining({ type: 'cancel', session_id: SID, shown: { turn_id: oldTurn, code_points: 0 } }),
    ])

    sendQuestion(nextQuestion, nextTurn)
    announceTurn(nextTurn)
    expect(store().sessionsById[SID].activeTurnId, 'the next turn started before the old Stop error').toBe(nextTurn)
    begin(nextTurn, firstWords)
    expect.soft(screen.queryByText(firstWords, { exact: true }), 'the next turn’s first words are shown before the old Stop error').toBeInTheDocument()
    expect.soft(assistantFor(nextTurn), 'the next turn accepts its first token').toMatchObject({ content: firstWords, isStreaming: true })

    deliver(stopError)
    expect.soft(store().sessionsById[SID].activeTurnId, 'the late Stop error does not clear the next active turn').toBe(nextTurn)
    expect.soft(assistantFor(nextTurn), 'the next reply remains streaming after the late Stop error').toMatchObject({ content: firstWords, isStreaming: true })
    begin(nextTurn, continuation)
    expect.soft(screen.queryByText(firstWords + continuation, { exact: true }), 'another token extends the same visible answer').toBeInTheDocument()
    expect.soft(assistantFor(nextTurn), 'the continued reply is still streaming').toMatchObject({ content: firstWords + continuation, isStreaming: true })
    expect.soft(store().sessionsById[SID].activeTurnId, 'the newer reply is still the active turn').toBe(nextTurn)
    expect.soft(stopNotesAfter(oldQuestion, nextQuestion), 'one Stop note in the empty old turn before the next question').toHaveLength(1)
    expectStopCount(1)
  })

  it('late Stop after completion of the next answer: the only note stays on the old turn', async () => {
    const oldTurn = 'completed-late-old'
    const nextTurn = 'completed-late-next'
    const oldText = 'Unfinished first answer.'
    const nextQuestion = 'Give me the final summary instead.'
    const nextText = 'The summary is complete.'
    await mount()
    sendQuestion('Start the first answer.', oldTurn)
    begin(oldTurn, oldText)
    fireEvent.click(await screen.findByTestId('stop-btn'))
    sendQuestion(nextQuestion, nextTurn)
    announceTurn(nextTurn)
    begin(nextTurn, nextText)
    deliver({ type: 'done', session_id: SID, turn_id: nextTurn, stats: { tokens: 1, cost: 0 } })
    expect(replyWithText(nextText), 'the next reply already completed before the old Stop error').toHaveAttribute('data-status', 'complete')
    expect(store().sessionsById[SID].activeTurnId).toBeNull()

    deliver(stopError)
    expect.soft(replyWithText(oldText)).toHaveAttribute('data-status', 'incomplete')
    expect.soft(replyWithText(nextText), 'the already-completed answer is unchanged').toHaveAttribute('data-status', 'complete')
    expect.soft(stopNotesAfter(oldText, nextQuestion), 'the note is after the old partial and before the next question').toHaveLength(1)
    expect.soft(stopNotesAfter(nextQuestion), 'no stray Stop note anywhere in or after the finished turn').toHaveLength(0)
    expectStopCount(1)
  })

  it('matching late done after the old Stop error: the newer reply accepts more text', async () => {
    const oldTurn = 'done-late-old'
    const nextTurn = 'done-late-next'
    const oldText = 'The old draft is incomplete.'
    const nextQuestion = 'Draft a second document.'
    const nextText = 'The second draft is underway.'
    const continuation = ' Here is the next paragraph.'
    await mount()
    sendQuestion('Draft the first document.', oldTurn)
    begin(oldTurn, oldText)
    fireEvent.click(await screen.findByTestId('stop-btn'))
    sendQuestion(nextQuestion, nextTurn)
    announceTurn(nextTurn)
    begin(nextTurn, nextText)
    deliver(stopError)
    expect(assistantFor(nextTurn), 'the next reply is streaming after the old error but before the matching done').toMatchObject({ content: nextText, isStreaming: true })
    expect(store().sessionsById[SID].activeTurnId).toBe(nextTurn)

    deliver(cancelledDone(oldTurn))
    expect.soft(assistantFor(nextTurn), 'the old done must not close the next reply').toMatchObject({ content: nextText, isStreaming: true })
    expect.soft(store().sessionsById[SID].activeTurnId, 'the old done must not clear the newer active turn').toBe(nextTurn)
    begin(nextTurn, continuation)
    expect.soft(assistantFor(nextTurn), 'another token after the old done extends the same streaming answer').toMatchObject({ content: nextText + continuation, isStreaming: true })
    expect.soft(screen.queryByText(nextText + continuation, { exact: true })).toBeInTheDocument()
    expect.soft(stopNotesAfter(oldText, nextQuestion), 'the one note belongs to the stopped reply').toHaveLength(1)
    expectStopCount(1)
  })

  it('two sequential live Stops put one note at each stopped answer without reloading', async () => {
    const first = 'live-pair-first'
    const second = 'live-pair-second'
    const firstText = 'Partial answer for the first task.'
    const secondText = 'Partial answer for the second task.'
    const secondQuestion = 'Start the second task.'
    await mount()
    sendQuestion('Start the first task.', first)
    begin(first, firstText)
    fireEvent.click(await screen.findByTestId('stop-btn'))
    deliver(stopError, cancelledDone(first))
    expectStopCount(1)

    sendQuestion(secondQuestion, second)
    announceTurn(second)
    begin(second, secondText)
    fireEvent.click(await screen.findByTestId('stop-btn'))
    deliver(stopError, cancelledDone(second))
    expect(replyWithText(firstText)).toHaveAttribute('data-status', 'incomplete')
    expect(replyWithText(secondText)).toHaveAttribute('data-status', 'incomplete')
    expect(stopNotesAfter(firstText, secondQuestion), 'the first note is after its partial, before the second question').toHaveLength(1)
    expect(stopNotesAfter(secondText), 'the second note is after its own partial').toHaveLength(1)
    expectStopCount(2)
  })
})

describe('one truthful ending note per stopped turn, in other tabs and after a reload', () => {
  it('second open tab: a remote stop mark alone puts one note under the partial reply', async () => {
    const turn = 'remote-turn'
    const content = 'A reply from another tab.'
    seed([question('remote-question')])
    await mount()
    begin(turn, content)
    deliver(cancelledDone(turn))
    expect(sender.send.mock.calls.map(([frame]) => frame.type), 'this tab never sent Stop').not.toContain('cancel')
    expect(store().messages.filter(row => row.content === STOPPED), 'no separate ending line was delivered or stored').toHaveLength(0)
    expectFallback(content)
    expectStopCount(1)
  })

  it('reload: a fresh store and screen show the saved system error, not a second fallback', async () => {
    const turn = 'reloaded-turn'
    const content = 'Saved partial after reload.'
    const user = question('saved-question')
    // The REST history adapter delivers the saved Stop as a system error,
    // without a separate system-line payload or terminal marker.
    const saved: ChatMessage = {
      id: `${turn}-reason`, turnId: turn, role: 'system', status: 'error', content: STOPPED, timestamp: STAMP,
    }
    seed([question('previous-screen')])
    await mount()
    cleanup()
    queryClient.clear()
    resetChat()
    expect(store().messages, 'no rows survive from the previous screen').toHaveLength(0)
    readPage.mockResolvedValue(normalizedPage([user, partial(turn, content), saved], [1, 2, 3]))
    await act(async () => { await store().loadLatestHistory(SID) })
    expect(store().sessionsById[SID].history.historyLoaded, 'the fresh history read committed').toBe(true)
    expect(stored()[saved.id], 'the real saved error row is loaded').toMatchObject({ ...saved, historyPosition: pos(3) })
    expect(stored()[saved.id]).not.toHaveProperty('systemLine')
    await mount()
    expectInfoFor(turn)
    expect.soft(notes(replyWithText(content)), 'the reloaded partial has no fallback when the saved error is present').toHaveLength(0)
    expectStopCount(1)
  })

  it('reconnect without reloading: each of two saved Stops has one note at its own answer', async () => {
    function savedStop(rank: number, turnId: string, asked: string, answer: string) {
      const savedQuestion = entry(rank, { id: `${turnId}-question`, role: 'user', content: asked })
      const savedReply = entry(rank + 1, { id: `${turnId}-answer`, role: 'assistant', content: answer, turn_id: turnId })
      const savedError = entry(rank + 2, { id: `${turnId}-error`, type: 'system', role: 'system', status: 'error', content: STOPPED, turn_id: turnId })
      // Each saved record has its own origin; the partial and the error share
      // the persisted turn ID, not their entry IDs or history positions.
      const origin = (source: ReturnType<typeof entry>, position: string) => ({
        position, entry_id: source.id, timestamp: source.timestamp,
        ...(source.turn_id === undefined ? {} : { turn_id: source.turn_id }),
      })
      const frames: ServerFrame[] = [
        { ...replay(savedQuestion, SID), history_origin: origin(savedQuestion, pos(rank)) },
        {
          ...replay(savedReply, SID), truncated: true, truncation_reason: 'cancelled',
          history_origin: origin(savedReply, pos(rank + 1)),
        },
        {
          type: 'replay_error', session_id: SID, entry_id: savedError.id, timestamp: savedError.timestamp, kind: 'error', message: STOPPED,
          agent_id: savedError.agent_id, history_origin: origin(savedError, pos(rank + 2)),
          payload: { llm_error: { code: 'turn_canceled', message: STOPPED, retryable: false, message_assembled: true } },
        },
      ]
      return { asked, answer, savedQuestion, entries: [savedQuestion, savedReply, savedError], frames }
    }

    const first = savedStop(1, 'reconnect-first-stop', 'Tell me the first part.', 'This is the first saved partial answer.')
    const second = savedStop(4, 'reconnect-second-stop', 'Tell me a different part.', 'This is the second saved partial answer.')
    const entries = [...first.entries, ...second.entries]
    const replayPage = snapshot(page(entries, { sessionId: SID }))
    seed([question(first.savedQuestion.id, first.asked)])
    await mount()
    expect(screen.getByText(first.asked, { exact: true })).toBeInTheDocument()
    expectStopCount(0)
    const restReads = readPage.mock.calls.length

    // Keep the original screen and its bucket; reconnect without a REST copy
    // of either Stop notice before the socket replays the saved history.
    act(() => {
      useConnectionStore.getState().recordDisconnect(null)
      store().clearStreamingState()
      useConnectionStore.getState().setConnected(true)
      store().setReplaying(true)
    })
    deliver(
      replayPage,
      { type: 'session_state', session_id: SID, user_id: 'u1', pending_approvals: [], emitted_at: STAMP, history_state: { status: 'available' } },
      ...first.frames,
      ...second.frames,
      { type: 'done', session_id: SID, stats: { frames_emitted: entries.length } },
      { type: 'catch_up_complete', session_id: SID, seq: replayPage.seq, boot_id: replayPage.boot_id, mode: 'snapshot' },
    )
    const bucket = store().sessionsById[SID]
    expect(bucket.isReplaying, 'the reconnect replay has ended').toBe(false)
    expect(bucket.history.readerPositions, 'the replay applied all six saved sources').toEqual([pos(1), pos(2), pos(3), pos(4), pos(5), pos(6)])
    expect(readPage, 'no additional REST read covered up an error in the replay projection').toHaveBeenCalledTimes(restReads)
    expect(replyWithText(first.answer), 'the first stopped reply remains incomplete').toHaveAttribute('data-status', 'incomplete')
    expect(replyWithText(second.answer), 'the second stopped reply remains incomplete').toHaveAttribute('data-status', 'incomplete')
    expect.soft(stopNotesAfter(first.answer, second.asked), 'exactly one note after the first partial and before the next question').toHaveLength(1)
    expect.soft(stopNotesAfter(second.answer), 'exactly one note after the second partial').toHaveLength(1)
    expectStopCount(2)
  })

  it('older paging: a reply whose ending line was not loaded gets one fallback', async () => {
    const turn = 'older-turn'
    const content = 'The older report is incomplete.'
    // The latest page meets its 20-row target. The older response contains the
    // cancelled reply but no ending line. Ask the real paging owner to merge it.
    const later = Array.from({ length: 20 }, (_, i) => question(`later-${i}`))
    const latest = normalizedPage(later, later.map((_, i) => i + 4), { earlier: true, info: { limit: 20 } })
    const older = normalizedPage([question('older-question'), partial(turn, content)], [1, 2], { later: true, info: { mode: 'older', limit: 20, min_rows: 2 } })
    readPage.mockImplementation(async (_sid, options) => options?.before ? older : latest)
    await act(async () => { await store().loadLatestHistory(SID, { limit: 20, min_rows: 20 }) })
    await mount()
    expect(screen.queryByText(content, { exact: true }), 'the partial has not been loaded yet').not.toBeInTheDocument()
    await act(async () => { await store().loadOlderHistory(SID, { limit: 20, min_rows: 2 }) })
    expect(readPage, 'page backwards from the actual first loaded source').toHaveBeenCalledWith(SID, expect.objectContaining({ before: pos(4) }))
    expect(Object.values(stored()).filter(row => row.content === STOPPED), 'the reason is outside the loaded data, not merely offscreen').toHaveLength(0)
    expectFallback(content)
    expectStopCount(1)
  })

  it('consecutive stops: the first line cannot suppress the second turn’s fallback', async () => {
    const first = 'first-turn'
    const second = 'second-turn'
    const firstText = 'The first reply was stopped.'
    const secondText = 'The second reply was also stopped.'
    seed([question('q1'), partial(first, firstText), stopLine(first), question('q2'), partial(second, secondText)])
    await mount()
    expectInfoFor(first)
    expect(notes(replyWithText(firstText)), 'first turn relies on its own stored reason').toHaveLength(0)
    expectFallback(secondText)
    expectStopCount(2)
  })

  it('Stop before the first token: the otherwise empty assistant row still explains the ending once', async () => {
    await mount()
    act(() => {
      store().sendMessage('Wait for a long response', { clientMessageId: 'empty-send' })
      store().cancelStream()
    })
    deliver(cancelledDone('empty-turn', 0))
    const empty = store().messages.filter(row => row.role === 'assistant')
    expect(empty.map(row => row.content), 'the stopped reply has no response text').toStrictEqual([''])
    expectStopCount(1)
  })

  it.each(['verbose', 'debug'] as const)('%s keeps one note even when more detail is shown', async (level) => {
    const turn = 'detail-turn'
    const content = 'Half of the detailed answer.'
    seed([question('detail-question'), partial(turn, content), stopLine(turn)])
    await mount()
    act(() => useChatPreferencesStore.getState().setDetailLevel(level))
    expect(useChatPreferencesStore.getState().detailLevel).toBe(level)
    expectInfoFor(turn)
    expectStopCount(1)
    expect(notes(replyWithText(content)), 'detail settings never resurrect the fallback').toHaveLength(0)
  })

  it('/clear: the stored clear reason is the one note, not a claim that the user pressed Stop', async () => {
    const turn = 'cleared-turn'
    const content = 'The reply before the context was cleared.'
    seed([question('clear-question')])
    await mount()
    begin(turn, content)
    submit('/clear')
    expect(sender.send).toHaveBeenCalledWith(expect.objectContaining({ type: 'message', content: '/clear', session_id: SID }))
    // The screen contract starts with the stored outcome of the clear, not a
    // fabricated turn ID on the transport's context marker.
    seed([question('clear-question'), partial(turn, content), {
      id: 'clear-reason', turnId: turn, role: 'system', status: 'done', content: CLEAR, timestamp: STAMP,
    }])
    expect(replyWithText(content)).toBeInTheDocument()
    expect(notes(thread(), CLEAR), 'the real context clear marker stays visible exactly once').toHaveLength(1)
    expectStopCount(0)
  })

  it('server restart: the stored error that explains the interruption stays, with no false Stop', async () => {
    const turn = 'restarted-turn'
    const content = 'The partial reply saved before restart.'
    seed([question('restart-question'), partial(turn, content), {
      id: 'restart-reason', turnId: turn, role: 'system', status: 'error', content: RESTART, timestamp: STAMP,
      historyBoundary: 'terminal_outcome',
    }])
    await mount()
    expect(replyWithText(content)).toBeInTheDocument()
    const errors = notes(thread(), RESTART)
    expect(errors, 'exactly one truthful restart reason').toHaveLength(1)
    expect(errors[0]!.closest('[data-line-type="error"]')).toBeInTheDocument()
    expectStopCount(0)
  })

  it('scrolling off a stored same-turn line does not create a fallback under the still-visible reply', async () => {
    layout = installHistoryLayout({ virtual: true })
    const turn = 'offscreen-turn'
    const content = 'A stopped reply at the top of the loaded history.'
    // Thirty independent rows exceed the browser fixture's viewport and the
    // virtualizer overscan, separating the mounted ranges of reply and reason.
    const intervening = Array.from({ length: 30 }, (_, i) => question(`scroll-${i}`))
    const archive = [question('scroll-question'), partial(turn, content), ...intervening, stopLine(turn)]
    const fullSize = archive.length
    seed(archive)
    // Returning to latest fetches the saved tail of the same conversation.
    // Its window may be shorter than the seed, but always includes the reason.
    readPage.mockImplementation(async (_sid, options) => {
      const limit = options?.limit ?? fullSize
      const start = Math.max(0, fullSize - limit)
      const rows = archive.slice(start)
      return normalizedPage(rows, rows.map((_, i) => start + i + 1), {
        earlier: start > 0, info: { limit, min_rows: options?.min_rows ?? fullSize },
      })
    })
    await mount()
    await scrollTo('bottom')
    await waitFor(() => expectInfoFor(turn))
    expectStopCount(1)
    await scrollTo('top')
    await waitFor(() => expect(replyWithText(content)).toBeInTheDocument())
    expect(thread().querySelector(`[data-message-id="${turn}-reason"]`), 'the reason is unmounted, not hidden by CSS or lost from data').toBeNull()
    expect(stored()[`${turn}-reason`], 'the same-turn note is still stored').toMatchObject({ turnId: turn, content: STOPPED })
    expect(notes(replyWithText(content)), 'the mounted reply has no new fallback').toHaveLength(0)
    expectStopCount(0)
    const history = () => store().sessionsById[SID].history
    expect(history().viewMode, 'scrolling away enters history-reading mode').toBe('historical')
    const callsBeforeReturn = readPage.mock.calls.length
    await scrollTo('bottom')
    await waitFor(() => {
      expect(readPage, 'returning to the bottom makes a fresh history request').toHaveBeenCalledTimes(callsBeforeReturn + 1)
      expect(history().viewMode, 'the latest response has been applied').toBe('latest')
      expect(history().requests.latest.status).toBe('idle')
      expectInfoFor(turn)
    })
    expect(readPage).toHaveBeenLastCalledWith(SID, expect.objectContaining({ limit: expect.any(Number), min_rows: expect.any(Number) }))
    expect(stored()[`${turn}-reason`].historyPosition, 'the remounted line is the same saved reason').toBe(pos(fullSize))
    expectStopCount(1)
  })

  it('/stop-redirect leaves the partial reply and adds zero notes', async () => {
    const content = 'The part before the redirect.'
    seed([question('redirect-question')])
    await mount()
    begin('redirect-turn', content)
    submit('/stop-redirect Start with a different example')
    expect(sender.send).toHaveBeenCalledWith(expect.objectContaining({ type: 'redirect', session_id: SID, instruction: 'Start with a different example' }))
    deliver(stopError)
    expect(replyWithText(content)).toBeInTheDocument()
    expectStopCount(0)
  })
})
