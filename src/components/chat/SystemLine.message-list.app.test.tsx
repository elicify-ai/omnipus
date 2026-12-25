// Saved system lines and a failure met while the connection was down, in the
// running app. #1604.
//
// Notifications spec §7.5 (a saved line renders the same live, after a reload and
// in paged history, and is shown once by line_id; S-55, S-106), §11.1 (one
// renderer; the line type's sign and hidden prefix; a live line is announced
// once, replayed and paged history never), look rules LK-3 (only the sign
// carries colour, and only while the problem is open), §12.2 (a Verbose record
// line is not shown at Normal) and #1081 (narration never hides a terminal
// error).
//
// The app, its router, stores and screens are real; only HTTP, the WebSocket and
// the browser layout are doubles. The reload and reconnect frames follow what the
// gateway sends for these records.
import { act, fireEvent, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Check, Warning } from '@phosphor-icons/react'
import { afterEach, describe, expect, it } from 'vitest'
import type { ServerFrame } from '@/lib/api/generated/asyncapi-types'
import type { Message } from '@/lib/api/generated/openapi-types'
import { llmErrorUserMessages } from '@/lib/api/generated/llm-error-messages'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useConnectionStore } from '@/store/connection'
import { compactText, expectTypedLine, iconsOf, LIVE_REGIONS, watchSpoken } from '@/test/errorLine'
import { json, MAIN_ID, TestSocket } from '../../../tests/l1-room-ui/harness'
import {
  emitFromGateway, mountStage1App, resetStage1App, settledMainChat, Stage1Network, stopStage1App,
} from '../../../tests/l1-room-ui/stage1-harness'
import { drainVirtualScrollTimer, entry, page, replay, snapshot, STAMP } from '../../../tests/chat-history-paging/fixtures'
import { wirePage } from '../../../tests/chat-history-paging/application'
import { installHistoryLayout } from '../../../tests/chat-history-paging/measurement-layout'

type LineFrame = Extract<ServerFrame, { type: 'system_line' }>
type Line = LineFrame['line']

// §13.2: the Stop-did-not-fully-work sentence; §11.3: the restored record.
const STOP = "I couldn't stop all of this reply's work: some of it could not be reached and may still be running. Press Stop again."
const RESTORED = 'Connection to openrouter restored after 2 retries (14 s).'
const stopLine: Line = { line_id: 'saved-stop-line', line_type: 'warning', min_level: 'normal', text: STOP, created_at: STAMP }
const recordLine: Line = { line_id: 'saved-record-line', line_type: 'resolved', min_level: 'verbose', text: RESTORED, created_at: STAMP }
// §13.2: the Stop sentence for tool requests already approved, here two of them.
const APPROVED = "Stop couldn't withdraw tool requests you had already approved: 2 of them may already have run. Check their results in this chat."
const approvedLine: Line = { line_id: 'saved-approved-line', line_type: 'warning', min_level: 'normal', text: APPROVED, created_at: STAMP }
// Any red line: only the region that announces it matters.
const FAULT = 'A fixture red line.'
const faultLine: Line = { line_id: 'saved-fault-line', line_type: 'error', min_level: 'normal', text: FAULT, created_at: STAMP }

// The boot the harness attaches under; its own attach ends at sequence 1.
const BOOT = 'stage1-fixture'
const BEFORE = 'Question before the line'
const AFTER = 'Question after the line'
const NEWEST = 'Newest question'
const WARNING_SIGN = 'text-[var(--color-warning)]'
const MUTED_SIGN = 'text-[var(--color-muted)]'

// A separate store for these lines is emptied between rows where the tree still
// has one; the rows themselves read the screen only.
const oldLineStores = Object.values(import.meta.glob<{
  useSystemLinesStore?: { setState(state: { bySession: Record<string, never> }): void }
}>('/src/store/chat/system-lines.ts', { eager: true }))
const emptyOldLineStore = () => oldLineStores[0]?.useSystemLinesStore?.setState({ bySession: {} })

let layout: ReturnType<typeof installHistoryLayout> | undefined
let network: Stage1Network | undefined
const watchers: Array<() => void> = []

afterEach(async () => {
  watchers.splice(0).forEach((stop) => stop())
  await stopStage1App()
  await drainVirtualScrollTimer()
  layout?.restore()
  layout = undefined
  act(() => { emptyOldLineStore() })
  sessionStorage.clear()
  expect(network?.unexpected, 'every request stays on a declared edge').toStrictEqual([])
  network = undefined
})

async function settle() {
  await act(async () => { layout?.flushResize() })
}

/**
 * The main chat, open and attached. With `reload`, the frames answer the attach.
 * With `older`, the history read of the page before answers with those records.
 */
async function openMainChat(
  { reload, older, level = 'normal' }: { reload?: ServerFrame[]; older?: Message[]; level?: 'normal' | 'verbose' } = {},
) {
  // The arrival rows depend on the order of the scroll event and the chat's own code.
  layout = installHistoryLayout({ virtual: true, scrollEventNextFrame: true })
  resetStage1App()
  act(() => {
    emptyOldLineStore()
    useChatPreferencesStore.getState().setDetailLevel(level)
  })
  network = new Stage1Network()
  // The tab reports a lost connection after it reconnects (§14.4).
  network.respond('POST', '/api/v1/client-events/connection-outage', () => new Response(null, { status: 204 }))
  // A reload is answered over the socket; the competing history read stays open.
  if (reload) {
    network.respond('GET', `/api/v1/sessions/${MAIN_ID}/messages`, (read) =>
      older && new URLSearchParams(read.query).has('before') ? json(wirePage(older)) : new Promise<Response>(() => {}))
  }
  const options = reload ? { initialAttachResponse: 'caller' as const } : {}
  const app = await mountStage1App(undefined, options)
  await settledMainChat(app.socket, options)
  for (const frame of reload ?? []) await emitFromGateway(app.socket, frame)
  await settle()
  return app
}

const conversation = () => screen.getByRole('region', { name: 'Conversation history' })

/** The node's text without what the live regions inside it hold. */
function outsideLiveRegions(node: Node): string {
  if (node instanceof Element && node.matches(LIVE_REGIONS)) return ''
  return node.nodeType === Node.TEXT_NODE ? node.textContent ?? '' : Array.from(node.childNodes, outsideLiveRegions).join('')
}

/** The innermost elements under `root` that draw `text`, live regions aside. */
function drawn(root: HTMLElement, text: string): HTMLElement[] {
  const wanted = compactText(text)
  const holds = (node: Element) => !node.closest(LIVE_REGIONS) && compactText(outsideLiveRegions(node)).includes(wanted)
  return Array.from(root.querySelectorAll<HTMLElement>('*')).filter((node) => holds(node) && !Array.from(node.children).some(holds))
}

/** Document position of `element` inside the message list; -1 outside it. */
const placeInList = (element: Element | undefined) =>
  element ? Array.from(conversation().querySelectorAll('*')).indexOf(element) : -1

/** The line is shown exactly once, in the message list, between the two messages. */
async function expectLineInItsPlace(text: string) {
  await waitFor(() => expect(drawn(conversation(), AFTER), 'instrument: both messages are drawn').toHaveLength(1))
  await waitFor(() => expect(drawn(document.body, text), 'instrument: the line is drawn').not.toHaveLength(0))
  const lines = drawn(document.body, text)
  expect.soft(lines, 'the line is shown exactly once').toHaveLength(1)
  const places = lines.map(placeInList)
  expect.soft(places.every((place) => place > -1), 'every copy of the line is in the message list').toBe(true)
  expect.soft(places.every((place) => place > placeInList(drawn(conversation(), BEFORE)[0])), 'after the earlier message').toBe(true)
  expect.soft(places.every((place) => place > -1 && place < placeInList(drawn(conversation(), AFTER)[0])), 'before the later message').toBe(true)
  return lines
}

const question = (id: string, content: string): ServerFrame =>
  ({ type: 'user_message', session_id: MAIN_ID, id, content, timestamp: STAMP })
const liveLine = (line: Line, seq: number): ServerFrame => ({ type: 'system_line', session_id: MAIN_ID, seq, line })

/** A saved question and a saved system line, as the history page holds them (no agent: ''). */
const asked = (rank: number, id: string, content: string) => entry(rank, { id, content })
const savedLine = (rank: number, line: Line): Message =>
  entry(rank, { id: line.line_id, type: 'system', role: 'system', agent_id: '', system_subtype: 'system_line', content: line.text, system_line: line })

const replayedLine = (saved: Message): ServerFrame => ({
  type: 'system_line', session_id: MAIN_ID, line: saved.system_line!,
  history_origin: { position: saved.history_position!, entry_id: saved.id, timestamp: saved.timestamp },
})

const attachTail = (boot = 'history-boot'): ServerFrame[] => [
  { type: 'done', session_id: MAIN_ID },
  { type: 'catch_up_complete', session_id: MAIN_ID, boot_id: boot, seq: 100, mode: 'snapshot' },
]
const sessionState: ServerFrame = {
  type: 'session_state', session_id: MAIN_ID, user_id: 'stage1-tester', emitted_at: STAMP, pending_approvals: [], history_state: { status: 'available' },
}

const replayed = (record: Message): ServerFrame => (record.system_line ? replayedLine(record) : replay(record, MAIN_ID))

/** The connection drops and the page asks for the chat again on a new one. */
async function reconnect(socket: TestSocket) {
  await act(async () => { socket.close(1006, 'connection lost') })
  await waitFor(() => expect(TestSocket.instances.length, 'instrument: the page reconnects').toBe(2), { timeout: 15_000 })
  const next = TestSocket.instances[1]!
  await act(async () => { next.open() })
  await waitFor(() => expect(
    next.sent.some((frame) => frame.type === 'attach_session' && frame.session_id === MAIN_ID),
    'instrument: the page asks for the chat again',
  ).toBe(true))
  return next
}

/** The answer to that attach when the missed frames are gone: the history again. */
function snapshotAgain(records: Message[]): ServerFrame[] {
  return [
    { ...snapshot(page(records, { sessionId: MAIN_ID }), 'retention_exceeded'), boot_id: BOOT },
    sessionState,
  ]
}

/**
 * The attach answer of a reload: the saved records replayed in their order. With
 * `earlier`, older records wait behind the page, cut off by its byte budget.
 */
function reloadFrames(records: Message[], earlier = false): ServerFrame[] {
  const cut = { limit: 20, min_rows: records.length, stop_reason: 'byte_budget' as const }
  return [
    snapshot(page(records, { sessionId: MAIN_ID, earlier, ...(earlier ? { info: cut } : {}) })),
    sessionState,
    ...records.map(replayed),
    ...attachTail(),
  ]
}

/** Opens a chat on its newest question and pages back to the older records. */
async function openAndPageBack(older: Message[], level: 'normal' | 'verbose' = 'normal') {
  const newest = asked(older.length + 1, 'q-newest', NEWEST)
  await openMainChat({ reload: reloadFrames([newest], true), older, level })
  // A page too short to fill the screen reads the one before it on its own;
  // where it waits for the person instead, they press the button.
  const button = screen.queryByRole('button', { name: /^Show earlier messages$/ })
  const readBefore = () => network!.requests.some((read) => new URLSearchParams(read.query).has('before'))
  if (button && !readBefore()) await userEvent.setup().click(button)
  await waitFor(() => expect(drawn(conversation(), BEFORE), 'instrument: the older page is drawn').toHaveLength(1))
  expect(readBefore(), 'instrument: the page before was read from history').toBe(true)
  await settle()
}

const PATHS = ['live', 'after a reload', 'from an earlier history page'] as const
type Path = (typeof PATHS)[number]

/** Puts `line` between two questions, arriving by `path`. */
async function arrive(path: Path, line: Line, level: 'normal' | 'verbose' = 'normal') {
  const records = [asked(1, 'q-before', BEFORE), savedLine(2, line), asked(3, 'q-after', AFTER)]
  if (path === 'live') {
    const { socket } = await openMainChat({ level })
    await emitFromGateway(socket, question('q-before', BEFORE))
    await emitFromGateway(socket, liveLine(line, 2))
    await emitFromGateway(socket, question('q-after', AFTER))
    await settle()
  } else if (path === 'after a reload') {
    await openMainChat({ reload: reloadFrames(records), level })
  } else {
    await openAndPageBack(records, level)
  }
  await waitFor(() => expect(drawn(conversation(), AFTER), 'instrument: the chat is drawn').toHaveLength(1))
}

/** The sign of the line that draws `text`: its type sign inside the typed line. */
function signOf(text: string): SVGElement {
  const lines = drawn(document.body, text)
  const line = lines[0]?.closest<HTMLElement>('[data-line-type="warning"]')
  expect(line, 'instrument: a warning line draws the sentence').toBeTruthy()
  const signs = iconsOf(line!, Warning)
  expect(signs, 'instrument: the line has its warning sign').toHaveLength(1)
  return signs[0]!
}

describe('a saved system line is one row of the message list (§7.5, §11.1)', () => {
  it.each(PATHS)('%s: shown once, at its time, as a warning line', async (path) => {
    await arrive(path, stopLine)
    const lines = await expectLineInItsPlace(STOP)
    for (const line of lines) expectTypedLine(line, 'warning', Warning, 'Warning:', { soft: true })
  })

  it('shown live and then replayed by a reconnect: still once, at its time (S-55)', async () => {
    const { socket } = await openMainChat()
    await emitFromGateway(socket, question('q-before', BEFORE))
    await emitFromGateway(socket, liveLine(stopLine, 2))
    await emitFromGateway(socket, question('q-after', AFTER))
    await settle()
    await waitFor(() => expect(drawn(document.body, STOP), 'instrument: the live line is drawn').toHaveLength(1))

    const next = await reconnect(socket)
    const records = [asked(1, 'q-before', BEFORE), savedLine(2, stopLine), asked(3, 'q-after', AFTER)]
    for (const frame of [...snapshotAgain(records), ...records.map(replayed), ...attachTail(BOOT)]) {
      await emitFromGateway(next, frame)
    }
    await settle()
    const lines = await expectLineInItsPlace(STOP)
    for (const line of lines) expectTypedLine(line, 'warning', Warning, 'Warning:', { soft: true })
  }, 30_000)

  it.each(PATHS)('%s: a Verbose record line is not shown at Normal', async (path) => {
    await arrive(path, recordLine)
    expect(drawn(document.body, RESTORED), 'no record line at Normal').toHaveLength(0)
  })

  it.each(PATHS)('%s: a Verbose record line is shown once at Verbose, as a resolved line', async (path) => {
    await arrive(path, recordLine, 'verbose')
    await waitFor(() => expect(drawn(document.body, RESTORED), 'instrument: the line is drawn').not.toHaveLength(0))
    const lines = drawn(document.body, RESTORED)
    expect(lines, 'shown exactly once').toHaveLength(1)
    expectTypedLine(lines[0]!, 'resolved', Check, 'Resolved:')
  })
})

describe('an old Stop warning turns grey once the person has carried on (LK-3)', () => {
  it('live: amber while it is the latest thing, grey after a newer message', async () => {
    const { socket } = await openMainChat()
    await emitFromGateway(socket, question('q-before', BEFORE))
    await emitFromGateway(socket, liveLine(stopLine, 2))
    await settle()
    await waitFor(() => expect(drawn(document.body, STOP), 'instrument: the line is drawn').toHaveLength(1))
    expect(signOf(STOP).classList.contains(WARNING_SIGN), 'amber while the problem is open').toBe(true)

    await emitFromGateway(socket, question('q-after', AFTER))
    await settle()
    expect(signOf(STOP).classList.contains(MUTED_SIGN), 'grey once the person has sent a newer message').toBe(true)
    expect(signOf(STOP).classList.contains(WARNING_SIGN), 'no amber on the old warning').toBe(false)
  })

  it('after a reload: grey when a newer message of the person follows it', async () => {
    await arrive('after a reload', stopLine)
    await waitFor(() => expect(drawn(document.body, STOP), 'instrument: the line is drawn').not.toHaveLength(0))
    expect(signOf(STOP).classList.contains(MUTED_SIGN), 'grey: the person has carried on').toBe(true)
    expect(signOf(STOP).classList.contains(WARNING_SIGN), 'no amber on the old warning').toBe(false)
  })

  it('after a reload: still amber when nothing newer follows it', async () => {
    await openMainChat({ reload: reloadFrames([asked(1, 'q-before', BEFORE), savedLine(2, stopLine)]) })
    await waitFor(() => expect(drawn(document.body, STOP), 'instrument: the line is drawn').not.toHaveLength(0))
    expect(signOf(STOP).classList.contains(WARNING_SIGN), 'amber while the problem is open').toBe(true)
  })
})

/**
 * Counts the announcements of `text`: what a live region already holds, plus each
 * piece of text put into one afterwards, even when it is removed again at once.
 */
function watchAnnouncements(text: string): () => number {
  const wanted = compactText(text)
  const already = Array.from(document.body.querySelectorAll(LIVE_REGIONS))
    .filter((region) => compactText(region.textContent ?? '').includes(wanted)).length
  const watch = watchSpoken(text)
  watchers.push(watch.stop)
  return () => already + watch.heard().length
}

/** The person scrolls the message list to its top or its bottom. */
async function scrollMessages(end: 'top' | 'bottom') {
  const history = conversation()
  await act(async () => {
    fireEvent.wheel(history, { deltaY: end === 'top' ? -10_000 : 10_000 })
    history.scrollTop = end === 'top' ? 0 : history.scrollHeight
    fireEvent.scroll(history)
  })
  await settle()
}

describe('a saved system line is announced once (§11.1)', () => {
  it('live: once, by the chat, and not again when it scrolls out of view and back', async () => {
    const { socket } = await openMainChat()
    // Scrolling back to the end reads the latest page again; that read stays
    // open here, so the chat keeps the rows it has.
    network!.respond('GET', `/api/v1/sessions/${MAIN_ID}/messages`, () => new Promise<Response>(() => {}))
    for (let index = 1; index <= 30; index += 1) {
      await emitFromGateway(socket, question(`fill-${index}`, `Fill message ${index}`))
    }
    const newest = 'Fill message 30'
    const announced = watchAnnouncements(STOP)
    await emitFromGateway(socket, liveLine(stopLine, 2))
    await settle()
    await waitFor(() => expect(drawn(document.body, STOP), 'instrument: the line is drawn').not.toHaveLength(0))
    expect(announced(), 'announced once when it arrives').toBe(1)

    const speaking = Array.from(document.body.querySelectorAll(LIVE_REGIONS))
      .filter((region) => compactText(region.textContent ?? '').includes(compactText(STOP)))
    expect.soft(speaking, 'one announcer holds the words').toHaveLength(1)
    expect.soft(speaking[0]?.closest('[data-line-type]') ?? null, 'the chat announces it, not the line itself').toBeNull()
    expect.soft(speaking[0]?.matches('[role="alert"], [aria-live="assertive"]'), 'a warning is announced politely').toBe(false)
    expect.soft(compactText(speaking[0]?.textContent ?? ''), 'announced with its hidden prefix').toContain(compactText(`Warning: ${STOP}`))

    await scrollMessages('top')
    await waitFor(() => expect(drawn(conversation(), newest), 'instrument: the newest message left the screen').toHaveLength(0))
    expect.soft(drawn(document.body, STOP), 'the line leaves the screen with the messages around it').toHaveLength(0)
    await scrollMessages('bottom')
    await waitFor(() => expect(drawn(conversation(), newest), 'instrument: the newest message is back').toHaveLength(1))
    expect.soft(drawn(conversation(), STOP), 'the line is in the message list').toHaveLength(1)
    expect(announced(), 'scrolling back does not announce it again').toBe(1)
  })

  it('after a reload a saved line is not announced', async () => {
    const announced = watchAnnouncements(STOP)
    await arrive('after a reload', stopLine)
    await waitFor(() => expect(drawn(document.body, STOP), 'instrument: the line is drawn').not.toHaveLength(0))
    expect(announced(), 'a replayed line is never announced').toBe(0)
  })
})

/**
 * Delivers the frames within one screen frame, as the gateway sends them back to
 * back: the socket client hands them to the chat together. Returns the size of
 * each batch it handed over.
 */
async function emitTogether(socket: TestSocket, ...frames: ServerFrame[]): Promise<number[]> {
  const client = useConnectionStore.getState().connection as unknown as {
    callbacks: { onFrames: (batch: ServerFrame[]) => void }
  }
  const deliver = client.callbacks.onFrames
  const batches: number[] = []
  client.callbacks.onFrames = (batch) => { batches.push(batch.length); deliver(batch) }
  try {
    await act(async () => { frames.forEach((frame) => socket.receive(frame)) })
    await waitFor(() => expect(batches.reduce((sum, size) => sum + size, 0), 'instrument: the frames reach the chat').toBe(frames.length))
  } finally {
    client.callbacks.onFrames = deliver
  }
  await settle()
  return batches
}

/** Which of `lines` were put into a live region from now on, one entry per time, in order. */
function listenFor(...lines: string[]): () => string[] {
  const watch = watchSpoken('')
  watchers.push(watch.stop)
  return () => {
    const spoken = compactText(watch.heard().join(''))
    const found: Array<[number, string]> = []
    for (const line of lines) {
      const wanted = compactText(line)
      for (let from = spoken.indexOf(wanted); from > -1; from = spoken.indexOf(wanted, from + wanted.length)) found.push([from, line])
    }
    return found.sort((a, b) => a[0] - b[0]).map(([, line]) => line)
  }
}

describe('lines that arrive together, and how they are read out (§11.1)', () => {
  it('two Stop warnings that arrive together are each announced once, in order', async () => {
    const { socket } = await openMainChat()
    const heard = listenFor(APPROVED, STOP)
    const batches = await emitTogether(socket, liveLine(approvedLine, 2), liveLine(stopLine, 3))
    expect(batches, 'instrument: the two lines arrive as one batch').toStrictEqual([2])
    await waitFor(() => expect(drawn(conversation(), STOP), 'instrument: the lines are drawn').toHaveLength(1))
    expect(drawn(conversation(), APPROVED), 'instrument: both rows are drawn').toHaveLength(1)
    await waitFor(() => expect(heard(), 'each warning announced once, in the order sent').toStrictEqual([APPROVED, STOP]))
    await emitTogether(socket, question('q-after', AFTER))
    expect(heard(), 'a later message repeats nothing').toStrictEqual([APPROVED, STOP])
  })

  it('at Normal, a warning that arrives with a Verbose line is announced, the Verbose line is not', async () => {
    const { socket } = await openMainChat()
    const heard = listenFor(STOP, RESTORED)
    const batches = await emitTogether(socket, liveLine(stopLine, 2), liveLine(recordLine, 3))
    expect(batches, 'instrument: the two lines arrive as one batch').toStrictEqual([2])
    await waitFor(() => expect(drawn(conversation(), STOP), 'instrument: the warning is drawn').toHaveLength(1))
    expect(drawn(conversation(), RESTORED), 'instrument: the Verbose line is hidden at Normal').toHaveLength(0)
    await waitFor(() => expect(heard(), 'the warning once, the hidden line not at all').toStrictEqual([STOP]))
    await emitTogether(socket, question('q-after', AFTER))
    expect(heard(), 'a later message repeats nothing').toStrictEqual([STOP])
  })

  it('a line hidden at Normal is not announced when the level changes to Verbose', async () => {
    const { socket } = await openMainChat()
    const heard = listenFor(RESTORED)
    await emitTogether(socket, liveLine(recordLine, 2))
    expect(drawn(conversation(), RESTORED), 'instrument: hidden at Normal').toHaveLength(0)
    // What the Detail level control sets, while the chat stays open.
    await act(async () => { useChatPreferencesStore.getState().setDetailLevel('verbose') })
    await settle()
    await waitFor(() => expect(drawn(conversation(), RESTORED), 'instrument: the line is drawn at Verbose').toHaveLength(1))
    expect(heard(), 'showing it later announces nothing').toStrictEqual([])
  })

  // WAI-ARIA 1.2: status and alert read their whole region again by default
  // (aria-atomic true), which would repeat earlier lines.
  it('both announcing regions read only what is added to them (aria-atomic="false")', async () => {
    const { socket } = await openMainChat()
    const regionsWith = (text: string) => Array.from(document.body.querySelectorAll(LIVE_REGIONS))
      .filter((region) => compactText(region.textContent ?? '').includes(compactText(text)))
    await emitTogether(socket, liveLine(stopLine, 2))
    await waitFor(() => expect(regionsWith(STOP), 'instrument: the warning is announced').toHaveLength(1))
    const polite = regionsWith(STOP)[0]!
    expect(polite.getAttribute('role'), 'instrument: the polite region').toBe('status')
    expect.soft(polite.getAttribute('aria-atomic'), 'the status region reads only what is added').toBe('false')

    await emitTogether(socket, liveLine(faultLine, 3))
    await waitFor(() => expect(regionsWith(FAULT), 'instrument: the red line is announced').toHaveLength(1))
    const urgent = regionsWith(FAULT)[0]!
    expect(urgent.getAttribute('role'), 'instrument: the alert region').toBe('alert')
    expect(urgent.getAttribute('aria-atomic'), 'the alert region reads only what is added').toBe('false')
  })
})

// The half-written reply and the failure the server saved after it, in the
// gateway's order: the question, the failed reply, then the streamed text.
const HALF = 'Half an answer that '
const FAILURE = llmErrorUserMessages.provider_auth_failed
const TURN = 'mia-turn-1'

const LLM_ERROR = { code: 'provider_auth_failed' as const, message: FAILURE, retryable: false }

/** A reply that streamed half its text, then the connection dropped. */
async function loseConnectionMidReply() {
  const { socket } = await openMainChat()
  await emitFromGateway(socket, question('q-before', BEFORE))
  await emitFromGateway(socket, { type: 'turn_started', session_id: MAIN_ID, active_turn: { turn_id: TURN, agent_id: 'mia', started_at: STAMP } })
  await emitFromGateway(socket, { type: 'token', session_id: MAIN_ID, message_id: 'half-reply', turn_id: TURN, agent_id: 'mia', content: HALF, seq: 2 })
  await settle()
  await waitFor(() => expect(drawn(conversation(), HALF.trim()), 'instrument: half a reply is on screen').toHaveLength(1))
  return reconnect(socket)
}

/** The failed reply shows the error sentence, and no red line holds the half-written text. */
async function expectFailureLine() {
  await waitFor(() => expect(drawn(conversation(), FAILURE), 'instrument: the failure is shown').not.toHaveLength(0))
  const red = Array.from(conversation().querySelectorAll<HTMLElement>('[data-line-type="error"]'))
  expect(red, 'one red failed line').toHaveLength(1)
  expect(drawn(red[0]!, FAILURE), 'the red line shows the real error sentence').toHaveLength(1)
  expect(compactText(red[0]!.textContent ?? ''), 'the red line does not show the half-written reply').not.toContain(compactText(HALF))
}

describe('a reply that fails while the connection is down (#1081)', () => {
  it.each([
    ['with no turn on the saved failure', false],
    ['with the saved failure naming its turn (S-64)', true],
  ])('reconnect with a history snapshot, %s', async (_name, namesTurn) => {
    const next = await loseConnectionMidReply()
    const asking = asked(1, 'q-before', BEFORE)
    const failed = entry(2, { id: 'failed-reply', type: 'system', role: 'system', status: 'error', content: FAILURE, ...(namesTurn ? { turn_id: TURN } : {}) })
    const half = entry(3, { id: 'half-reply', role: 'assistant', content: HALF, turn_id: TURN })
    const frames: ServerFrame[] = [
      ...snapshotAgain([asking, failed, half]),
      replay(asking, MAIN_ID),
      { type: 'replay_error', session_id: MAIN_ID, entry_id: failed.id, agent_id: 'mia', timestamp: STAMP, kind: 'error', message: FAILURE,
        history_origin: { position: failed.history_position!, entry_id: failed.id, timestamp: STAMP, ...(namesTurn ? { turn_id: TURN } : {}) },
        payload: { llm_error: LLM_ERROR } },
      { ...replay(half, MAIN_ID), history_origin: { position: half.history_position!, entry_id: half.id, timestamp: STAMP, turn_id: TURN } },
      ...attachTail(BOOT),
    ]
    for (const frame of frames) await emitFromGateway(next, frame)
    await settle()
    await expectFailureLine()
  }, 30_000)

  it('reconnect that resends the missed live frames', async () => {
    const next = await loseConnectionMidReply()
    await emitFromGateway(next, sessionState)
    await emitFromGateway(next, { type: 'error', session_id: MAIN_ID, seq: 3, message: FAILURE, payload: { llm_error: LLM_ERROR } })
    await emitFromGateway(next, { type: 'done', session_id: MAIN_ID, seq: 4, message_id: 'half-reply', turn_id: TURN, stats: { turn_failed: true } })
    await emitFromGateway(next, { type: 'catch_up_complete', session_id: MAIN_ID, boot_id: BOOT, seq: 4, mode: 'incremental' })
    await settle()
    await expectFailureLine()
  }, 30_000)
})
