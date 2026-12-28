import { createMemoryHistory, createRouter, RouterProvider } from '@tanstack/react-router'
import { QueryClientProvider } from '@tanstack/react-query'
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { RouteFallback } from '@/components/shared/RouteFallback'
import type { ServerFrame, SubagentStateFrame } from '@/lib/api/generated/asyncapi-types'
import type { Session, SessionPage } from '@/lib/api/generated/openapi-types'
import { queryClient } from '@/lib/queryClient'
import { routeTree } from '@/routeTree.gen'
import { sendFrames, sendSnapshot } from '../../tests/chat-history-paging/application'
import { availableDetail, deferred, entry, page, session, STAMP } from '../../tests/chat-history-paging/fixtures'
import { json, MAIN_ID, TestSocket } from '../../tests/l1-room-ui/harness'
import { MAIN_PATH, resetStage1App, Stage1Network, stopStage1App } from '../../tests/l1-room-ui/stage1-harness'

const MAIN = { ...session(MAIN_ID), type: 'main', protected: true, needs_attention: false } satisfies Session
const FIRST = { ...session('activity-first-child'), type: 'delegate', parent_session_id: MAIN_ID, title: 'Compare the invoices' } satisfies Session
const SECOND = { ...FIRST, id: 'activity-second-child', title: 'Summarize the receipts' } satisfies Session
const MAIN_TEXT = 'The main conversation has the original plan.'
const FIRST_TEXT = 'The first conversation has the invoice comparison.'
const SECOND_TEXT = 'The second conversation has the receipt summary.'
const RESTORING = 'Restoring your conversation…'
const SESSION_LIST = '/api/v1/sessions'
const mainPage = transcript(MAIN, 1, MAIN_TEXT)
const firstPage = transcript(FIRST, 2, FIRST_TEXT)
const secondPage = transcript(SECOND, 3, SECOND_TEXT)
const STATES = {
  running: { lifecycle_state: 'working', execution: 'running' },
  queued: { lifecycle_state: 'working', execution: 'queued' },
  needs_input: { lifecycle_state: 'waiting_for_answer' },
  completed: { lifecycle_state: 'done', status: 'archived' },
} satisfies Record<string, Partial<Session>>

type ChildState = keyof typeof STATES
let network: Stage1Network

beforeEach(() => {
  resetStage1App()
  network = new Stage1Network()
  const roots: SessionPage = { sessions: [MAIN] }
  network.respond('GET', SESSION_LIST, () => json(roots))
  serveTranscript(MAIN, mainPage)
})

afterEach(async () => {
  await stopStage1App()
  expect(network.unexpected, 'every HTTP request is declared at the gateway boundary').toStrictEqual([])
})

function transcript(identity: Session, rank: number, content: string) {
  return page([entry(rank, { role: 'assistant', content })], { sessionId: identity.id })
}

function serveTranscript(identity: Session, history: ReturnType<typeof transcript>, hold?: Promise<void>) {
  const detail = availableDetail(history, identity)
  network.respond('GET', `${SESSION_LIST}/${identity.id}`, async () => {
    await hold
    return json(detail)
  })
  network.respond('GET', `${SESSION_LIST}/${identity.id}/messages`, () => json(history))
}

async function startInMainChat() {
  // Start in an already selected main chat; its text still has to arrive from the gateway.
  const history = createMemoryHistory({ initialEntries: [`${MAIN_PATH}?open=${MAIN_ID}`] })
  const router = createRouter({
    routeTree,
    history,
    // Use the same pending UI and delay as the app startup router, not test markup.
    defaultPendingComponent: RouteFallback,
    defaultPendingMs: 150,
  })
  await act(async () => { await router.load() })
  render(<QueryClientProvider client={queryClient}><RouterProvider router={router} /></QueryClientProvider>)
  await waitFor(() => expect(TestSocket.instances, 'one real app connection').toHaveLength(1))
  const socket = TestSocket.instances[0]!
  await act(async () => socket.open())
  await expectAttach(socket, 0, MAIN_ID)
  await sendSnapshot(socket, mainPage)
  expect(await screen.findByText(MAIN_TEXT, { exact: true })).toBeVisible()
  return { socket, history }
}

async function expectAttach(socket: TestSocket, since: number, sessionId: string) {
  await waitFor(() => {
    const attaches = socket.sent.slice(since).flatMap(frame => frame.type === 'attach_session' ? [frame.session_id] : [])
    expect(attaches.at(-1), `the new attach must identify ${sessionId}, not the previously open conversation`).toBe(sessionId)
    expect([...new Set(attaches)], 'no new attach targets a different conversation').toEqual([sessionId])
  })
}

function lifecycle(child: Session, state: SubagentStateFrame['state']): SubagentStateFrame {
  return { type: 'subagent_state', session_id: MAIN_ID, child_session_id: child.id, span_id: `span-${child.id}`, state, created_at: STAMP }
}

async function announceChild(socket: TestSocket, child: Session, state: ChildState) {
  const start: ServerFrame = {
    type: 'subagent_start', session_id: MAIN_ID, child_session_id: child.id,
    span_id: `span-${child.id}`, parent_call_id: `call-${child.id}`, task_label: child.title,
  }
  await sendFrames(socket, [start, lifecycle(child, state)])
}

async function openAgents() {
  fireEvent.click(await screen.findByRole('button', { name: /^Agents — /u }))
}

async function clickOpen(child: Session, section?: HTMLElement) {
  // Resolve by label, not row order. Multiple children may be visible together.
  const button = await waitFor(() => {
    const rows = (section ? within(section) : screen).queryAllByTestId('activity-row')
    const matching = rows.filter(candidate => within(candidate).queryByText(child.title, { exact: true }))
    expect(matching, `exactly one Activity row for ${child.title}`).toHaveLength(1)
    return within(matching[0]!).getByRole('button', { name: 'Open', exact: true })
  })
  fireEvent.click(button)
}

async function showConversation(socket: TestSocket, since: number, history: ReturnType<typeof transcript>, text: string, previous: string) {
  await expectAttach(socket, since, history.session_id)
  await sendSnapshot(socket, history)
  expect(await screen.findByText(text, { exact: true }), 'the selected transcript must render, not just navigate').toBeVisible()
  expect(screen.queryByText(previous, { exact: true }), 'the previous transcript must not remain on screen').not.toBeInTheDocument()
}

function stallSessionList() {
  const pending = new Promise<Response>(() => {})
  network.respond('GET', SESSION_LIST, () => pending)
}

function expectSessionListRequested() {
  return waitFor(() => expect(network.requests.some(request => request.method === 'GET' && request.path === SESSION_LIST),
    'the session list was actually requested and the gateway has not answered it').toBe(true))
}

function loadingIndicators() {
  const main = document.getElementById('main-content')
  if (!main) return []
  const loadingStatuses = within(main).queryAllByRole('status').filter(status => /opening|loading|restoring/i.test(status.textContent ?? ''))
  const visibleSkeletons = main.querySelectorAll('.skeleton-shimmer[data-visible="true"]')
  return [...loadingStatuses, ...visibleSkeletons]
}

describe('Activity Open (#2424)', () => {
  it.each([
    ['running', 'activity-section-running'],
    ['queued', 'activity-section-queued'],
    ['needs_input', 'activity-section-waiting'],
  ] as const)('opens the %s child conversation, not the parent', async (state, sectionId) => {
    serveTranscript({ ...FIRST, ...STATES[state] }, firstPage)
    const { socket } = await startInMainChat()
    await announceChild(socket, FIRST, state)
    await openAgents()
    const since = socket.sent.length
    await clickOpen(FIRST, await screen.findByTestId(sectionId))
    await showConversation(socket, since, firstPage, FIRST_TEXT, MAIN_TEXT)
  })

  it('opens a finished child conversation, not the parent', async () => {
    serveTranscript({ ...FIRST, ...STATES.completed }, firstPage)
    const { socket } = await startInMainChat()
    await announceChild(socket, FIRST, 'running')
    await openAgents()
    await screen.findByTestId('activity-section-running')
    // Keep the panel open across the transition and open the now-finished row.
    await sendFrames(socket, [lifecycle(FIRST, 'completed'), {
      type: 'subagent_end', session_id: MAIN_ID, span_id: `span-${FIRST.id}`, status: 'success',
    }])
    await screen.findByText('Recently finished', { exact: true })
    expect(screen.queryByTestId('activity-section-running')).not.toBeInTheDocument()
    const since = socket.sent.length
    await clickOpen(FIRST)
    await showConversation(socket, since, firstPage, FIRST_TEXT, MAIN_TEXT)
  })

  async function openWithListStalled() {
    stallSessionList()
    serveTranscript({ ...FIRST, ...STATES.running }, firstPage)
    const app = await startInMainChat()
    await expectSessionListRequested()
    await announceChild(app.socket, FIRST, 'running')
    await openAgents()
    const since = app.socket.sent.length
    await clickOpen(FIRST)
    await showConversation(app.socket, since, firstPage, FIRST_TEXT, MAIN_TEXT)
    return app
  }

  it('opens the running child while the session list has not answered', async () => {
    await openWithListStalled()
  })

  it('returns to the main conversation while the session list has not answered', async () => {
    const { history, socket } = await openWithListStalled()
    const since = socket.sent.length
    await act(async () => history.back())
    await showConversation(socket, since, mainPage, MAIN_TEXT, FIRST_TEXT)
    expect(screen.queryByText(RESTORING, { exact: true })).not.toBeInTheDocument()
  })

  it('shows the second child after going back, never the first child transcript', async () => {
    serveTranscript({ ...FIRST, ...STATES.running }, firstPage)
    serveTranscript({ ...SECOND, ...STATES.running }, secondPage)
    const { history, socket } = await startInMainChat()
    await announceChild(socket, FIRST, 'running')
    await announceChild(socket, SECOND, 'running')
    await openAgents()
    let since = socket.sent.length
    await clickOpen(FIRST)
    await showConversation(socket, since, firstPage, FIRST_TEXT, MAIN_TEXT)

    since = socket.sent.length
    await act(async () => history.back())
    await showConversation(socket, since, mainPage, MAIN_TEXT, FIRST_TEXT)
    // Both are still live on the parent. Send the authoritative lifecycle again
    // after its replay, which replaces the previous snapshot's live Activity rows.
    await announceChild(socket, FIRST, 'running')
    await announceChild(socket, SECOND, 'running')
    await openAgents()
    const seenFirst: string[] = []
    const collect = (records: MutationRecord[]) => {
      for (const record of records) {
        for (const text of [record.oldValue, ...Array.from(record.addedNodes, node => node.textContent)]) {
          if (text?.includes(FIRST_TEXT)) seenFirst.push(FIRST_TEXT)
        }
      }
    }
    const observer = new MutationObserver(collect)
    observer.observe(document.getElementById('main-content')!, { subtree: true, childList: true, characterData: true, characterDataOldValue: true })
    try {
      since = socket.sent.length
      await clickOpen(SECOND)
      await showConversation(socket, since, secondPage, SECOND_TEXT, FIRST_TEXT)
      expect(screen.queryByText(MAIN_TEXT, { exact: true })).not.toBeInTheDocument()
      collect(observer.takeRecords())
      expect(seenFirst, 'the first child transcript must not flash during the second open').toEqual([])
    } finally {
      observer.disconnect()
    }
  })

  it('shows visible loading until the child detail arrives, then shows the child transcript', async () => {
    const detail = deferred<void>()
    serveTranscript({ ...FIRST, ...STATES.running }, firstPage, detail.promise)
    const { socket } = await startInMainChat()
    await announceChild(socket, FIRST, 'running')
    await openAgents()
    const since = socket.sent.length
    // Do not accept a pre-existing page or sidebar shimmer as click feedback.
    expect(loadingIndicators()).toEqual([])
    await clickOpen(FIRST)
    try {
      await waitFor(() => expect(network.requests.map(request => request.path)).toContain(`${SESSION_LIST}/${FIRST.id}`))
      expect(screen.queryByText(FIRST_TEXT, { exact: true }), 'the gateway is still withholding the detail').not.toBeInTheDocument()
      await waitFor(() => expect(loadingIndicators()[0], 'Open must show a visible loading indicator while the response is held').toBeVisible())
    } finally {
      await act(async () => detail.resolve())
    }
    await showConversation(socket, since, firstPage, FIRST_TEXT, MAIN_TEXT)
    expect(loadingIndicators()).toEqual([])
  })
})
