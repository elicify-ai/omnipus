// RED: WU-15 SPA room view. Each oracle is a spec label/outcome.
// Backend effects (admission, cost allocation, audit, pause fences) are not
// proven by these socket fixtures; see the browser/UAT rows in the RED plan.
import type { ComponentType } from 'react'
import { afterEach, beforeAll, beforeEach, describe, expect, it } from 'vitest'
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRoute, createRouter, Outlet, RouterProvider } from '@tanstack/react-router'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { RoomDeliveryState, RoomEntryFrame, RoomMetaFrame } from '@/lib/api/generated/asyncapi-types'
import type { PanelContentProps } from '@/components/panel-shell/types'
import type { WsConnection } from '@/lib/ws'
import { roomsQueryKeys } from '@/lib/api/rooms'
import { queryClient } from '@/lib/queryClient'
import { useConnectionStore } from '@/store/connection'
import {
  Network, connectSocket, delivery, entry, json, loadRoomScreen, loadRoomStore,
  mountAt, openRoom, requiredExport, resetRealStores, ROOM_ID, room, snapshot, stopHarness, WS,
} from '../../../tests/l1-room-ui/harness'

const roomQueryStaleTime = queryClient.getDefaultOptions().queries?.staleTime
let net: Network
let connection: WsConnection | undefined
let panelRoot: Root | undefined
let panelHolder: HTMLElement | undefined
// #616 / vite.config.ts: module transformation belongs to the existing
// 60-second setup budget, not the first scenario's 30-second test budget.
beforeAll(async () => { await loadRoomScreen() })
beforeEach(() => { resetRealStores(); net = new Network(); connection = undefined })
afterEach(() => {
  panelRoot?.unmount()
  panelHolder?.remove()
  panelRoot = undefined
  panelHolder = undefined
  stopHarness(connection)
})

/** Members, status and cost moved off the page header into this panel (S-52, FR-033). */
async function showParticipants(): Promise<void> {
  const Panel = await requiredExport<ComponentType<{ shellProps?: PanelContentProps }>>(
    '/src/components/rooms/ParticipantsPanel.tsx',
    'ParticipantsPanel',
    'FR-034; S-52',
  )
  const shellProps: PanelContentProps = {
    context: { workspaceId: WS, roomId: ROOM_ID },
    presentation: 'docked',
    close() {},
    expand() {},
    registerExpandContext() {},
    onWidthSettle() {},
  }
  // MainChatLink and membership use the router. A bare root never mounts the panel (S-52).
  const root = createRootRoute({ component: () => <QueryClientProvider client={queryClient}><Outlet /></QueryClientProvider> })
  const route = createRoute({ getParentRoute: () => root, path: '/', component: () => <Panel shellProps={shellProps} /> })
  const router = createRouter({
    routeTree: root.addChildren([route]),
    history: createMemoryHistory({ initialEntries: ['/'] }),
    defaultPendingMinMs: 0,
  })
  await act(async () => { await router.load() })
  panelHolder = document.createElement('div')
  document.body.appendChild(panelHolder)
  panelRoot = createRoot(panelHolder)
  await act(async () => { panelRoot?.render(<RouterProvider router={router} />) })
}

async function open(state = snapshot()) {
  const harness = await openRoom(net, state)
  connection = harness.connection
  return harness
}

function meta(overrides: Partial<RoomMetaFrame> = {}): RoomMetaFrame {
  return {
    type: 'room_meta', room_id: ROOM_ID, seq: 2,
    members: ['mia', 'jim', 'researcher2'], muted: [], paused: false,
    generation: 0, allocated_cost_micro_usd: 10_000,
    allocated_cost_unpriced: false, ...overrides,
  }
}

async function compose(text: string) {
  const user = userEvent.setup()
  const input = screen.getByRole('combobox', { name: 'Message the group' })
  await user.type(input, text)
  await user.click(screen.getByRole('button', { name: /^send(?: message)?$/i }))
  return user
}

describe('RoomScreen header and request states — FR-171/175/201; §6.11', () => {
  it('[#2310; S-52] the panel shows current members without showing money', async () => {
    await open()
    await showParticipants()
    const panel = await screen.findByTestId('participants-panel')
    for (const name of ['Mia', 'Jim', 'Researcher2']) expect(within(panel).getByText(name, { exact: true })).toBeVisible()
    expect(panel).not.toHaveTextContent(/\$/)
    expect(panel).not.toHaveTextContent(/cost\s+so\s+far/i)
    expect(panel).not.toHaveTextContent(/incomplete/i)
  })

  it('[#2310; S-57] an unpriced turn leaves members visible without money or an incomplete marker', async () => {
    net.currentRoom = room({ allocated_cost_unpriced: true })
    await open(snapshot({ allocated_cost_unpriced: true }))
    await showParticipants()
    const panel = await screen.findByTestId('participants-panel')
    expect(within(panel).getByText('Mia', { exact: true })).toBeVisible()
    expect(panel).not.toHaveTextContent(/\$/)
    expect(panel).not.toHaveTextContent(/incomplete/i)
  })

  it('[#2310; K45; S-52] live metadata shows the new mute without money or an incomplete marker', async () => {
    const harness = await open()
    await showParticipants()
    const panel = await screen.findByTestId('participants-panel')
    const jim = within(panel).getByTestId('participant-row-jim')
    expect(within(jim).queryByText('muted', { exact: true })).toBeNull()
    await harness.emit(meta({ muted: ['jim'], allocated_cost_micro_usd: 20_000, allocated_cost_unpriced: true }))
    expect(await within(jim).findByText('muted', { exact: true })).toBeVisible()
    expect(panel).not.toHaveTextContent(/\$/)
    expect(panel).not.toHaveTextContent(/incomplete/i)
  })

  it.each([
    { scenario: 'reads and displays the ready summary once', text: 'The launch plan needs a second reviewer.' },
    { scenario: 'does not keep reading when the ready record has no text', text: undefined },
  ])('[#2310; FR-045] G3 late-open $scenario', async ({ text }) => {
    // The harness removes the production freshness window; keep the first room read fresh on panel mount.
    const testDefaults = queryClient.getDefaultOptions()
    queryClient.setDefaultOptions({ ...testDefaults, queries: { ...testDefaults.queries, staleTime: roomQueryStaleTime } })
    const detailKey = roomsQueryKeys.detail(ROOM_ID)
    const roomReads = () => net.requests.filter(({ method, path }) => method === 'GET' && path === `/api/v1/rooms/${ROOM_ID}`).length
    const generating = room({ invitation_context_status: 'generating' })
    net.currentRoom = generating
    const harness = await open(snapshot())
    await waitFor(() => expect(queryClient.getQueryData(detailKey)).toEqual(generating))
    expect(roomReads()).toBe(1)
    expect(screen.queryByTestId('participants-panel')).not.toBeInTheDocument()

    const ready = room({
      invitation_context_status: 'ready',
      invitation_context: { status: 'ready', author_agent_id: 'mia', ...(text === undefined ? {} : { text }) },
    })
    net.currentRoom = ready
    await harness.emit(meta({ invitation_context_status: 'ready' }))
    expect(roomReads()).toBe(1)
    expect(queryClient.getQueryData(detailKey)).toEqual(generating)

    await showParticipants()
    const context = await screen.findByTestId('invitation-context')
    expect(context).toHaveAttribute('data-status', 'ready')
    await userEvent.setup().click(within(context).getByRole('button', { name: 'Invitation context' }))
    const loadingBar = () => context.querySelector('[aria-hidden="true"][data-visible="true"]')
    await waitFor(() => expect(roomReads(), `Group reads after opening; loading bar visible: ${!!loadingBar()}`).toBe(2))
    await waitFor(() => expect(queryClient.getQueryState(detailKey)).toMatchObject({ data: ready, fetchStatus: 'idle' }))

    if (text !== undefined) {
      expect(await within(context).findByText(text, { exact: true })).toBeVisible()
    } else {
      await waitFor(() => expect(loadingBar()).toBeVisible())
      await harness.emit(meta({ seq: 3, invitation_context_status: 'ready', muted: ['jim'] }))
      expect(await screen.findByText('muted', { exact: true })).toBeVisible()
      expect(within(context).queryByTestId('invitation-context-text')).not.toBeInTheDocument()
    }
    expect(roomReads(), 'One initial group read and one late-open read').toBe(2)
  })

  it.each([
    { scenario: 'refresh with a cached record', hasCache: true, readsBeforeOpen: 2 },
    { scenario: 'first load without a cached record', hasCache: false, readsBeforeOpen: 1 },
  ])('[#2310; FR-045] G3 in-flight $scenario', async ({ hasCache, readsBeforeOpen }) => {
    const testDefaults = queryClient.getDefaultOptions()
    queryClient.setDefaultOptions({ ...testDefaults, queries: { ...testDefaults.queries, staleTime: roomQueryStaleTime } })
    const detailKey = roomsQueryKeys.detail(ROOM_ID)
    const roomPath = `/api/v1/rooms/${ROOM_ID}`
    const roomReads = () => net.requests.filter(({ method, path }) => method === 'GET' && path === roomPath).length
    const generating = room({ invitation_context_status: 'generating' })
    const text = 'The launch plan needs a second reviewer.'
    const ready = room({
      invitation_context_status: 'ready',
      invitation_context: { status: 'ready', author_agent_id: 'mia', text },
    })
    let releaseOlderRead!: () => void
    const olderRead = new Promise<Response>((resolve) => { releaseOlderRead = () => resolve(json(generating)) })
    let holdNextRead = !hasCache
    let refresh: Promise<void> | undefined
    net.currentRoom = generating
    net.respond('GET', roomPath, () => {
      if (!holdNextRead) return json(net.currentRoom)
      holdNextRead = false
      return olderRead
    })

    try {
      const harness = await open(snapshot({ complete: hasCache }))
      if (hasCache) {
        await waitFor(() => expect(queryClient.getQueryData(detailKey)).toEqual(generating))
        holdNextRead = true
        refresh = queryClient.refetchQueries({ queryKey: detailKey, exact: true })
      }
      await waitFor(() => expect(roomReads()).toBe(readsBeforeOpen))
      expect(queryClient.getQueryState(detailKey)).toMatchObject({ fetchStatus: 'fetching' })
      expect(queryClient.getQueryData(detailKey)).toEqual(hasCache ? generating : undefined)
      await harness.emit(meta({ invitation_context_status: 'generating' }))
      net.currentRoom = ready
      await harness.emit(meta({ seq: 3, invitation_context_status: 'ready' }))
      expect(screen.queryByTestId('participants-panel')).not.toBeInTheDocument()
      expect(roomReads()).toBe(readsBeforeOpen)

      await showParticipants()
      if (!hasCache) expect(screen.getByTestId('participants-loading')).toBeVisible()
      await act(async () => { releaseOlderRead(); await refresh })
      const context = await screen.findByTestId('invitation-context')
      expect(context).toHaveAttribute('data-status', 'ready')
      await userEvent.setup().click(within(context).getByRole('button', { name: 'Invitation context' }))
      await waitFor(() => {
        const loadingBar = context.querySelector('[aria-hidden="true"][data-visible="true"]')
        expect(roomReads(), `Group reads after the older answer; loading bar visible: ${!!loadingBar}`).toBe(readsBeforeOpen + 1)
      })
      expect(await within(context).findByText(text, { exact: true })).toBeVisible()
      expect(roomReads()).toBe(readsBeforeOpen + 1)
    } finally {
      releaseOlderRead()
    }
  })

  const labels: Array<{ state: RoomDeliveryState['state']; reason?: string; label: string }> = [
    { state: 'recorded', label: 'sending…' },
    { state: 'awaiting_approval', label: "awaiting your approval — in Jim's main chat" },
    { state: 'admitted', label: 'queued' },
    { state: 'held', label: 'held — Jim is stopped' },
    { state: 'working', label: 'working' },
    { state: 'waiting_on_user', label: "waiting for you in Jim's main chat" },
    { state: 'refused', label: 'refused' },
    { state: 'failed', reason: 'provider', label: 'failed: provider' },
    { state: 'interrupted', label: 'interrupted' },
    { state: 'unavailable', reason: 'rate_limit', label: 'unavailable: rate limit' },
    { state: 'cancelled', label: 'cancelled' },
    { state: 'cancelled', reason: 'removed', label: 'cancelled — removed' },
    { state: 'unknown', label: 'unknown' },
  ]

  it.each(labels)('[FR-201/213/252; §6.11; S-52] $state ($reason) renders "$label"', async ({ state, reason, label }) => {
    await open(snapshot({ member_states: [delivery(state, reason ? { reason } : {})] }))
    await showParticipants()
    const panel = await screen.findByTestId('participants-panel')
    expect(await within(panel).findByText(label, { exact: true })).toBeVisible()
    if (state === 'unknown' || state === 'held') expect(screen.queryByText('working', { exact: true })).toBeNull()
    // The group line has its own Ask again (notifications spec §11.1 LK-1);
    // this checks the one in Participants.
    if (state === 'interrupted') expect(within(panel).getByRole('button', { name: /^ask again$/i })).toBeEnabled()
    if (state === 'awaiting_approval' || state === 'waiting_on_user') {
      // #1449 FR-028 adds a second Jim link on the working line;
      // FR-035 / S-52 separately require this link in Participants.
      const link = within(panel).getByRole('link', { name: /Jim.*main chat|main chat.*Jim/i })
      expect(link.getAttribute('href')).toMatch(/main-jim-sales|agent_id=jim/)
      expect(screen.queryByRole('button', { name: /approve|deny|save secret/i })).toBeNull()
    }
  })

  it('[FR-166/201; §6.11] answered is represented by Jim’s authored answer, not a fabricated working status', async () => {
    await open(snapshot({
      entries: [entry({ author: { kind: 'agent', agent_id: 'jim' }, text: 'The launch plan is ready.', client_message_id: undefined })],
      member_states: [delivery('answered')],
    }))
    expect(screen.getByText('The launch plan is ready.', { exact: true })).toBeVisible()
    expect(screen.getAllByText('Jim', { exact: true }).length).toBeGreaterThanOrEqual(1)
    expect(screen.queryByText('working', { exact: true })).toBeNull()
  })

  it('[FR-201; §6.11] a late update of an older request never replaces the newest request’s held state', async () => {
    const harness = await open(snapshot({
      seq: 3,
      entries: [entry({ deliveries: [delivery('admitted', { request_id: 'jim-old' })] }), entry({ id: 'room-message-2', seq: 2, text: 'second request', deliveries: [delivery('held', { request_id: 'jim-new' })] })],
      member_states: [delivery('admitted', { request_id: 'jim-old' }), delivery('held', { request_id: 'jim-new' })],
    }))
    await showParticipants()
    await harness.emit({ type: 'room_member_state', room_id: ROOM_ID, seq: 4, delivery: delivery('working', { request_id: 'jim-old' }) })
    const jim = await screen.findByTestId('participant-row-jim')
    expect(jim).toHaveTextContent('held — Jim is stopped')
    expect(jim).not.toHaveTextContent('working')
  })

  it('[FR-201; K45; SC-019] a live state in a different room cannot contaminate the selected room', async () => {
    const harness = await open(snapshot({ member_states: [delivery('held')] }))
    await showParticipants()
    await harness.emit({ type: 'room_member_state', room_id: 'other-room', seq: 2, delivery: delivery('working') })
    const panel = await screen.findByTestId('participants-panel')
    expect(within(panel).getByText('held — Jim is stopped', { exact: true })).toBeVisible()
    expect(within(panel).queryByText('working', { exact: true })).toBeNull()
  })
})

describe('RoomScreen transcript, pause and reachability — FR-166/170/217; K45', () => {
  it('[AS-3/4; BDD-17.3/4] renders ordered user requests and agent-authored answers from the real room frames', async () => {
    const harness = await open(snapshot({ entries: [entry()] }))
    const answer: RoomEntryFrame = { type: 'room_entry', room_id: ROOM_ID, seq: 2, entry: entry({
      id: 'jim-answer-1', seq: 2, author: { kind: 'agent', agent_id: 'jim' },
      client_message_id: undefined, text: '@Mia can you draft the email?', addressees: ['mia'],
    }) }
    await harness.emit(answer)
    expect(screen.getByText('status?', { exact: true })).toBeVisible()
    const reply = await screen.findByText('@Mia can you draft the email?', { exact: true })
    expect(reply).toBeVisible()
    expect(screen.getAllByText('Jim', { exact: true }).length).toBeGreaterThanOrEqual(1)
    expect(screen.getByText('status?', { exact: true }).compareDocumentPosition(reply) & Node.DOCUMENT_POSITION_FOLLOWING).toBe(Node.DOCUMENT_POSITION_FOLLOWING)
  })

  it('[AS-14; FR-216; BDD-17.27/32; K45] a replayed entry id is rendered exactly once', async () => {
    const first = entry()
    const harness = await open(snapshot({ entries: [first] }))
    await harness.emit({ type: 'room_entry', room_id: ROOM_ID, seq: 1, entry: first })
    expect(screen.getAllByText('status?', { exact: true })).toHaveLength(1)
  })

  it('[AS-5/14; FR-170/217; BDD-17.17/29] an after-pause answer keeps that mark across resume metadata', async () => {
    const harness = await open(snapshot({ paused: true, generation: 1 }))
    await harness.emit({ type: 'room_entry', room_id: ROOM_ID, seq: 2, entry: entry({
      id: 'jim-after-pause', seq: 2, author: { kind: 'agent', agent_id: 'jim' }, text: '@Mia finished after the pause',
      after_pause: true, addressees: [], client_message_id: undefined,
    }) })
    expect(await screen.findByText('after pause', { exact: true })).toBeVisible()
    await harness.emit(meta({ seq: 3, generation: 1, paused: false }))
    expect(screen.getByText('after pause', { exact: true })).toBeVisible()
    expect(screen.getAllByText('@Mia finished after the pause', { exact: true })).toHaveLength(1)
    expect(net.writes()).toEqual([])
  })

  it('[AS-5; FR-170; BDD-17.6] a paused room still records a user message through its room endpoint', async () => {
    net.currentRoom = room({ paused: true, generation: 1 })
    await open(snapshot({ paused: true, generation: 1 }))
    expect(screen.getByText('paused', { exact: false })).toBeVisible()
    await compose('note while paused')
    await waitFor(() => expect(net.writes()).toHaveLength(1))
    const write = net.writes()[0]!
    expect({ method: write.method, path: write.path, body: write.body }).toEqual({
      method: 'POST', path: `/api/v1/rooms/${ROOM_ID}/messages`,
      body: { client_message_id: expect.any(String), text: 'note while paused', mentions: [] },
    })
  })

  it('[FR-204; BDD-17.20] a one-agent room displays the server’s read-only reason and blocks sending', async () => {
    const reason = 'a room needs at least two agents'
    net.currentRoom = room({ members: ['mia'], read_only_reason: reason })
    await open(snapshot({ members: ['mia'], read_only_reason: reason }))
    expect(screen.getByText(reason, { exact: true })).toBeVisible()
    expect(screen.getByRole('button', { name: /^send(?: message)?$/i })).toBeDisabled()
    expect(net.writes()).toEqual([])
  })

  it('[§6.3; K23] a failed room read exposes Error and Retry, never an empty successful room', async () => {
    const RoomScreen = await loadRoomScreen()
    const store = await loadRoomStore()
    act(() => store.setState(store.getInitialState(), true))
    const linked = connectSocket(); connection = linked.connection
    net.respond('GET', `/api/v1/rooms/${ROOM_ID}`, () => json({ error: 'room unavailable' }, 404))
    await mountAt(<RoomScreen workspaceId={WS} roomId={ROOM_ID} />)
    expect(await screen.findByRole('button', { name: /^retry$/i })).toBeEnabled()
    expect(screen.getByText(/could not|failed|unavailable/i)).toBeVisible()
    const send = screen.queryByRole('button', { name: /^send(?: message)?$/i })
    if (send) expect(send).toBeDisabled()
    expect(net.writes()).toEqual([])
  })

  it('[§6.3; K45] an incomplete snapshot cannot enable sending before the room is resolved', async () => {
    await open(snapshot({ complete: false }))
    expect(screen.getByRole('button', { name: /^send(?: message)?$/i })).toBeDisabled()
    expect(net.writes()).toEqual([])
  })

  it('[§6.3; K45] a disconnected room retains its transcript, says reconnecting, and blocks sending', async () => {
    await open(snapshot({ entries: [entry()] }))
    act(() => useConnectionStore.getState().setConnected(false))
    expect(screen.getByText('status?', { exact: true })).toBeVisible()
    expect(screen.getByText(/reconnecting/i)).toBeVisible()
    expect(screen.getByRole('button', { name: /^send(?: message)?$/i })).toBeDisabled()
  })

  it('[§6.3; K26] uncertain message save says not confirmed and Retry preserves the client message id', async () => {
    await open()
    net.respond('POST', `/api/v1/rooms/${ROOM_ID}/messages`, () => { throw new TypeError('network disconnected') })
    await compose('keep this exact request')
    expect(await screen.findByText(/not confirmed/i)).toBeVisible()
    const first = net.writes()[0]!
    expect(first.body).toEqual({ client_message_id: expect.any(String), text: 'keep this exact request', mentions: [] })
    net.respond('POST', `/api/v1/rooms/${ROOM_ID}/messages`, () => new Response(null, { status: 202 }))
    await userEvent.setup().click(screen.getByRole('button', { name: /^retry$/i }))
    await waitFor(() => expect(net.writes()).toHaveLength(2))
    expect(net.writes()[1]?.body).toEqual(first.body)
  })

  it('[FR-207; BDD-17.24] a room created from a main chat starts empty and has a link back to that main', async () => {
    net.currentRoom = room({ kind: 'adhoc', members: ['mia', 'jim'], origin_session_id: 'main-mia-sales' })
    await open(snapshot({ members: ['mia', 'jim'], entries: [] }))
    // FR-207 requires the link, not a header location. #1449 D13 removes
    // the header member list; FR-035 / S-52 put member links in the panel.
    await showParticipants()
    const panel = await screen.findByTestId('participants-panel')
    const back = within(panel).getByRole('link', { name: /Mia.*main chat|main chat.*Mia|back to.*chat/i })
    expect(back.getAttribute('href')).toMatch(/main-mia-sales|agent_id=mia/)
    const log = messageRegion()
    expect(within(log).queryByText('status?', { exact: true })).toBeNull()
    expect(net.writes()).toEqual([])
  })
})

// Ruling Q2 wins where it differs from K45's old "complete flag gates Send":
// Send is blocked only while no snapshot has arrived. `complete: false` does
// not block. `has_older` is a quiet note, not a send gate.
const MESSAGE_PATH = `/api/v1/rooms/${ROOM_ID}/messages`
// The old "Earlier messages aren't shown" hint is retired. The shared history
// control is the one the group uses (US-6). Both strings are rejected when
// no earlier page exists, so the retired hint cannot linger.
const EARLIER = 'Show earlier messages'
const RETIRED_EARLIER = "Earlier messages aren't shown"
const DRAFT = 'keep this note'

function messagePosts() {
  return net.writes().filter((request) => request.method === 'POST' && request.path === MESSAGE_PATH)
}

function sendButton() {
  return screen.getByRole('button', { name: /^send(?: message)?$/i })
}

function composer() {
  return screen.getByRole('combobox', { name: 'Message the group' })
}

async function mountUnresolved() {
  const RoomScreen = await loadRoomScreen()
  const store = await loadRoomStore()
  act(() => store.setState(store.getInitialState(), true))
  const linked = connectSocket()
  connection = linked.connection
  await mountAt(<RoomScreen workspaceId={WS} roomId={ROOM_ID} />)
  await waitFor(() => {
    if (!linked.socket.sent.some((frame) => frame.type === 'attach_room' && frame.room_id === ROOM_ID)) {
      throw new Error('K45: RoomScreen must attach its room before the snapshot')
    }
  })
  await screen.findByRole('combobox', { name: 'Message the group' })
  return linked
}

async function typeDraft() {
  const user = userEvent.setup()
  await user.type(composer(), DRAFT)
  return user
}

describe('Send waits for a snapshot, never for the complete flag (ruling Q2; §6.3)', () => {
  it('[§6.3; ruling Q2] non-empty text cannot send before any snapshot, and the same text can send once a snapshot arrives', async () => {
    const linked = await mountUnresolved()
    const user = await typeDraft()
    expect(sendButton()).toBeDisabled()
    await user.keyboard('{Enter}')
    expect(messagePosts()).toEqual([])
    expect(composer()).toHaveValue(DRAFT)

    await linked.emit(snapshot())
    await waitFor(() => expect(sendButton()).toBeEnabled())
    expect(composer()).toHaveValue(DRAFT)
    await user.keyboard('{Enter}')
    await waitFor(() => expect(messagePosts()).toHaveLength(1))
    const body = messagePosts()[0]?.body as { client_message_id?: string; text?: string; mentions?: string[] }
    expect(body.text).toBe(DRAFT)
    expect(body.mentions).toEqual([])
    expect(body.client_message_id).toEqual(expect.any(String))
    expect(body.client_message_id?.length).toBeGreaterThan(0)
  })

  it('[ruling Q2] a snapshot with complete false does not disable Send for non-empty text', async () => {
    const linked = await mountUnresolved()
    const user = await typeDraft()
    await linked.emit(snapshot({ complete: false, entries: [entry()] }))
    await waitFor(() => expect(sendButton()).toBeEnabled())
    expect(screen.queryByText(EARLIER, { exact: true })).toBeNull()
    expect(screen.queryByText(RETIRED_EARLIER, { exact: true })).toBeNull()
    await user.keyboard('{Enter}')
    await waitFor(() => expect(messagePosts()).toHaveLength(1))
    expect(messagePosts()[0]?.body).toMatchObject({ text: DRAFT, mentions: [] })
  })

  it('[§6.3] disconnected non-empty text stays unsent and the transcript says reconnecting', async () => {
    await open(snapshot({ entries: [entry()] }))
    const user = await typeDraft()
    act(() => useConnectionStore.getState().setConnected(false))
    expect(screen.getByText('status?', { exact: true })).toBeVisible()
    expect(screen.getByText(/reconnecting/i)).toBeVisible()
    expect(sendButton()).toBeDisabled()
    await user.keyboard('{Enter}')
    expect(messagePosts()).toEqual([])
    expect(composer()).toHaveValue(DRAFT)
  })

  it('[FR-204; K23] read-only non-empty text stays unsent and the server reason stays visible', async () => {
    const reason = 'a room needs at least two agents'
    net.currentRoom = room({ members: ['mia'], read_only_reason: reason })
    await open(snapshot({ members: ['mia'], read_only_reason: reason }))
    const user = await typeDraft()
    expect(screen.getByText(reason, { exact: true })).toBeVisible()
    expect(sendButton()).toBeDisabled()
    await user.keyboard('{Enter}')
    expect(messagePosts()).toEqual([])
    expect(composer()).toHaveValue(DRAFT)
  })

  it('[ruling Q2] after a snapshot, a re-attach blocks non-empty Send until the next snapshot arrives', async () => {
    const linked = await mountUnresolved()
    await linked.emit(snapshot({ entries: [entry({ text: 'first window' })] }))
    expect(await screen.findByText('first window', { exact: true })).toBeVisible()
    const attachCount = () => linked.socket.sent.filter((frame) => frame.type === 'attach_room' && frame.room_id === ROOM_ID).length
    const before = attachCount()

    act(() => useConnectionStore.getState().setConnected(false))
    expect(screen.getByText(/reconnecting/i)).toBeVisible()
    act(() => useConnectionStore.getState().setConnected(true))
    await waitFor(() => {
      if (attachCount() <= before) throw new Error('re-attach did not send attach_room')
      if (screen.queryByText(/reconnecting/i)) throw new Error('still disconnected')
    })

    const user = await typeDraft()
    expect(sendButton()).toBeDisabled()
    await user.keyboard('{Enter}')
    expect(messagePosts()).toEqual([])
    expect(composer()).toHaveValue(DRAFT)

    await linked.emit(snapshot({ seq: 2, has_older: false }))
    await waitFor(() => expect(sendButton()).toBeEnabled())
    await user.keyboard('{Enter}')
    await waitFor(() => expect(messagePosts()).toHaveLength(1))
    expect(messagePosts()[0]?.body).toMatchObject({ text: DRAFT, mentions: [] })
  })
})

describe('truncated snapshot note (ruling Q2)', () => {
  it('[ruling Q2] has_older true keeps Send enabled and shows the quiet earlier-messages row', async () => {
    const linked = await mountUnresolved()
    const user = await typeDraft()
    await linked.emit(snapshot({
      has_older: true,
      entries: [
        entry({ id: 'kept-old', seq: 1, text: 'older kept line' }),
        entry({ id: 'kept-new', seq: 2, text: 'newer kept line' }),
      ],
    }))
    const note = await screen.findByText(EARLIER, { exact: true })
    expect(screen.queryByText(RETIRED_EARLIER, { exact: true })).toBeNull()
    expect(note).toBeVisible()
    expect(note.closest('[role="alert"]')).toBeNull()
    const log = messageRegion()
    const shown = messageRows(log).map((row) => row.textContent)
    expect(shown).toEqual([
      expect.stringContaining('older kept line'),
      expect.stringContaining('newer kept line'),
    ])
    expect(note.compareDocumentPosition(messageRows(log)[0]!) & Node.DOCUMENT_POSITION_FOLLOWING)
      .toBe(Node.DOCUMENT_POSITION_FOLLOWING)
    await waitFor(() => expect(sendButton()).toBeEnabled())
    await user.keyboard('{Enter}')
    await waitFor(() => expect(messagePosts()).toHaveLength(1))
    expect(messagePosts()[0]?.body).toMatchObject({ text: DRAFT, mentions: [] })
  })

  it.each([
    ['false', { has_older: false as const }],
    ['absent', {}],
  ])('[ruling Q2] has_older %s shows no earlier-messages row and still allows Send', async (_label, extra) => {
    const linked = await mountUnresolved()
    const user = await typeDraft()
    await linked.emit(snapshot({ entries: [entry({ text: 'visible line' })], ...extra }))
    expect(await screen.findByText('visible line', { exact: true })).toBeVisible()
    expect(screen.queryByText(EARLIER, { exact: true })).toBeNull()
    expect(screen.queryByText(RETIRED_EARLIER, { exact: true })).toBeNull()
    await waitFor(() => expect(sendButton()).toBeEnabled())
    await user.keyboard('{Enter}')
    await waitFor(() => expect(messagePosts()).toHaveLength(1))
  })

  it('[ruling Q2, chief 2026-10-15] a cursor re-attach with has_older false keeps earlier entries and adds new ones once', async () => {
    const linked = await mountUnresolved()
    const already = entry({ id: 'e1', seq: 1, text: 'already on screen' })
    const second = entry({ id: 'e2', seq: 2, text: 'second line' })
    await linked.emit(snapshot({ seq: 2, has_older: false, entries: [already, second] }))
    expect(await screen.findByText('second line', { exact: true })).toBeVisible()

    // The room's cursor is 2. Reconnecting asks only for entries after it.
    act(() => useConnectionStore.getState().setConnected(false))
    expect(screen.getByText(/reconnecting/i)).toBeVisible()
    act(() => useConnectionStore.getState().setConnected(true))
    await waitFor(() => {
      const attaches = linked.socket.sent.filter((frame) => frame.type === 'attach_room' && frame.room_id === ROOM_ID)
      const latest = attaches[attaches.length - 1]
      if (latest?.type !== 'attach_room' || latest.after_seq !== 2) {
        throw new Error(`cursor re-attach must resume after seq 2, got ${latest?.type === 'attach_room' ? latest.after_seq : 'no attach'}`)
      }
    })

    await linked.emit(snapshot({
      seq: 4, has_older: false,
      entries: [second, entry({ id: 'e3', seq: 4, text: 'new line' })],
    }))
    const shown = messageRows(messageRegion()).map((row) => row.textContent)
    expect(shown).toEqual([
      expect.stringContaining('already on screen'),
      expect.stringContaining('second line'),
      expect.stringContaining('new line'),
    ])
    expect(screen.getAllByText('second line', { exact: true })).toHaveLength(1)
    expect(screen.queryByText(EARLIER, { exact: true })).toBeNull()
    expect(screen.queryByText(RETIRED_EARLIER, { exact: true })).toBeNull()
  })

  it('[ruling Q2, chief 2026-10-15] a snapshot with has_older true drops local entries it does not contain and shows the row', async () => {
    const linked = await mountUnresolved()
    await linked.emit({
      type: 'room_entry', room_id: ROOM_ID, seq: 1,
      entry: entry({ id: 'ancient', seq: 1, text: 'ancient note' }),
    })
    expect(await screen.findByText('ancient note', { exact: true })).toBeVisible()
    await linked.emit(snapshot({
      seq: 8, has_older: true, complete: true,
      entries: [entry({ id: 'newest', seq: 8, text: 'newest note' })],
    }))
    expect(screen.queryByText('ancient note', { exact: true })).toBeNull()
    expect(screen.getByText('newest note', { exact: true })).toBeVisible()
    expect(screen.getByText(EARLIER, { exact: true })).toBeVisible()
    expect(screen.queryByText(RETIRED_EARLIER, { exact: true })).toBeNull()
  })
})

/** The shared history region, or the old room log until that region lands. */
function messageRegion(): HTMLElement {
  return screen.queryByRole('region', { name: 'Conversation history' }) ?? screen.getByRole('log')
}

/** A message row: the shared list's data-message-id, or the old article. */
function messageRows(region: HTMLElement): HTMLElement[] {
  return [...region.querySelectorAll<HTMLElement>('article, [data-message-id]')]
}
