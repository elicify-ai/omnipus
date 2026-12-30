import { QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRoute, createRouter, RouterProvider } from '@tanstack/react-router'
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { AppShell } from '@/components/layout/AppShell'
import { decodeBrowserInput } from '@/lib/browserInputCodec'
import { queryClient } from '@/lib/queryClient'
import { useConnectionStore } from '@/store/connection'
import { useUiStore } from '@/store/ui'
import type { BrowserPeerIdentity, BrowserViewerOffer } from '@/lib/browserWebRTC'
import { tabFixture, tabId } from '../../../tests/browser-live-tab-operand'
import { BrowserLiveView } from './BrowserLiveView'

vi.mock('@/lib/api', async (original) => {
  const api = await original<typeof import('@/lib/api')>()
  return {
    ...api,
    fetchAppState: vi.fn<typeof api.fetchAppState>().mockResolvedValue({ onboarding_complete: true,
      dev_mode_bypass: false, identity: { mode: 'local', edition: 'core', signed_in: true, blocked_reason: 'none' } }),
    fetchNotifications: vi.fn<typeof api.fetchNotifications>().mockResolvedValue({ items: [], unread_count: 0, revision: 0 }),
    fetchTasks: vi.fn<typeof api.fetchTasks>().mockResolvedValue([]),
    fetchAgents: vi.fn<typeof api.fetchAgents>().mockResolvedValue([]),
    fetchWorkspaces: vi.fn<typeof api.fetchWorkspaces>().mockResolvedValue([]),
    fetchSessions: vi.fn<typeof api.fetchSessions>().mockResolvedValue([]),
    fetchProviders: vi.fn<typeof api.fetchProviders>().mockResolvedValue([]),
    fetchActivity: vi.fn<typeof api.fetchActivity>().mockResolvedValue({ events: [] }),
    fetchSkills: vi.fn<typeof api.fetchSkills>().mockResolvedValue([]),
    fetchPerformanceSettings: vi.fn<typeof api.fetchPerformanceSettings>().mockResolvedValue({}),
    fetchGodMode: vi.fn<typeof api.fetchGodMode>().mockResolvedValue({ enabled: false, persisted: false, supported: true, available: true }),
    fetchVersion: vi.fn<typeof api.fetchVersion>().mockResolvedValue({ version: '0.1.1', build_sha: 'address-refusal-fixture' }),
  }
})

const offerSdp = 'v=0\r\na=candidate:1 1 udp 2122260223 192.0.2.1 5000 typ host\r\n'

vi.mock('@/lib/browserWebRTC', async (original) => {
  const actual = await original<typeof import('@/lib/browserWebRTC')>()
  class FakeMedia {
    state = 'idle'
    private offerId = 0
    private stream?: (stream: MediaStream, identity: BrowserPeerIdentity) => void
    onStream(cb: NonNullable<typeof this.stream>) { this.stream = cb }
    onConnectionEvent() {}
    onFallback() {}
    setICEServers() {}
    applyState() {}
    start(send: (offer: BrowserViewerOffer) => boolean) {
      if (this.state !== 'idle') return
      this.state = 'offering'
      send({ sdp: offerSdp, offer_id: ++this.offerId })
    }
    stop() { this.state = 'idle' }
    applyAnswer(answer: { offer_id: number; capture_id: string; capture_generation: number }) {
      if (this.state !== 'offering' || answer.offer_id !== this.offerId) return false
      this.state = 'connected'
      this.stream?.({ id: 'media', getVideoTracks: () => [] } as unknown as MediaStream, {
        offerId: answer.offer_id, captureId: answer.capture_id, generation: answer.capture_generation,
      })
      return true
    }
  }
  return {
    ...actual,
    get BrowserWebRTCSession() { return FakeMedia },
  }
})

class Socket {
  static OPEN = 1
  static instances: Socket[] = []
  readyState = 1
  bufferedAmount = 0
  frames: Record<string, unknown>[] = []
  onopen?: () => void
  onmessage?: (event: { data: string }) => void
  constructor(readonly url: string) { Socket.instances.push(this) }
  send(data: string) { this.frames.push(JSON.parse(data)) }
  close() { this.readyState = 3 }
  publish(frame: unknown) { act(() => this.onmessage?.({ data: JSON.stringify(frame) })) }
}

class Channel {
  readyState = 'open'
  bufferedAmount = 0
  onmessage: ((event: MessageEvent) => void) | null = null
  onclose: (() => void) | null = null
  sent: ReturnType<typeof decodeBrowserInput>[] = []
  send(bytes: Uint8Array) { this.sent.push(decodeBrowserInput(bytes)) }
  close = vi.fn(() => { this.readyState = 'closed'; this.onclose?.() })
}

class Peer {
  static instances: Peer[] = []
  iceGatheringState = 'complete'
  connectionState = 'connected'
  localDescription = { sdp: offerSdp }
  reliable = new Channel()
  hover = new Channel()
  onconnectionstatechange?: () => void
  constructor() { Peer.instances.push(this) }
  createDataChannel(label: string) { return label === 'input-reliable' ? this.reliable : this.hover }
  async createOffer() { return { sdp: offerSdp } }
  async setLocalDescription() {}
  async setRemoteDescription() {}
  close = vi.fn(() => { this.connectionState = 'closed'; this.onconnectionstatechange?.() })
}

const REFUSAL = 'navigation canceled because the active tab changed'
const ADDRESS_A = 'https://example.com/address-a'
const ADDRESS_B = 'https://example.com/address-b'
const sharedTabs = [tabFixture(tabId.a, { title: 'Page A', url: 'https://example.com/a' }),
  tabFixture(tabId.b, { title: 'Page B', url: 'https://example.com/b' })]

beforeEach(() => {
  vi.useFakeTimers()
  Socket.instances = []
  Peer.instances = []
  vi.stubGlobal('WebSocket', Socket)
  vi.stubGlobal('RTCPeerConnection', Peer)
  if (!globalThis.PointerEvent) vi.stubGlobal('PointerEvent', MouseEvent)
})
afterEach(() => {
  cleanup()
  queryClient.clear()
  useConnectionStore.setState(useConnectionStore.getInitialState(), true)
  useUiStore.setState({ toasts: [] })
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

async function time(ms = 0) { await act(async () => { await vi.advanceTimersByTimeAsync(ms) }) }

async function openAddressPanel() {
  vi.stubGlobal('matchMedia', (media: string) => ({
    matches: media.includes('min-width'), media, onchange: null,
    addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {}, dispatchEvent: () => false,
  }))
  const root = createRootRoute({ component: AppShell })
  const route = createRoute({ getParentRoute: () => root, path: '/', component: () => (
    <section aria-label="Live view"><BrowserLiveView sessionId="s1" agentId="a1" /></section>
  ) })
  const router = createRouter({ routeTree: root.addChildren([route]), history: createMemoryHistory({ initialEntries: ['/'] }) })
  await act(async () => { await router.load() })
  render(<QueryClientProvider client={queryClient}><RouterProvider router={router} /></QueryClientProvider>)
  const sockets = Socket.instances.filter(socket => new URL(socket.url).pathname === '/api/v1/browser/ws')
  expect(sockets).toHaveLength(1)
  const socket = sockets[0]
  act(() => socket.onopen?.())
  socket.publish({ type: 'browser_status', state: 'attached' })
  socket.publish({ type: 'browser_tabs', session_id: 's1', active_index: 0, tabs: sharedTabs })
  socket.publish({ type: 'browser_webrtc_state', available: true })
  await time(1)
  const address = screen.getByRole('textbox', { name: 'Address bar' })
  return { socket, address }
}

function submitAddress(address: HTMLElement) {
  const form = address.closest('form')
  if (!form) throw new Error('test fixture expected an address form')
  fireEvent.submit(form)
}

function navigateUrls(socket: Socket) {
  return socket.frames.filter(f => f.type === 'browser_input' && f.kind === 'navigate').map(f => f.url)
}

function refuseAddress(socket: Socket) {
  socket.publish({ type: 'browser_status', state: 'error', session_id: 's1', operation_only: true, message: REFUSAL })
}

function expectRefusalMessageShown() {
  const alerts = screen.getAllByRole('alert')
  expect(alerts).toHaveLength(1)
  expect(alerts[0]).toBeVisible()
  expect(screen.getAllByText(REFUSAL)).toHaveLength(1)
}

it('puts the sent address back when it is refused and nothing was typed since', async () => {
  const { socket, address } = await openAddressPanel()
  act(() => address.focus())
  fireEvent.change(address, { target: { value: ADDRESS_A } })
  submitAddress(address)
  expect(navigateUrls(socket)).toEqual([ADDRESS_A])
  expect(address).toHaveFocus()
  refuseAddress(socket)
  expect(address).toHaveValue(ADDRESS_A)
})

it('keeps the address typed after sending when the earlier sent address is refused', async () => {
  const { socket, address } = await openAddressPanel()
  act(() => address.focus())
  fireEvent.change(address, { target: { value: ADDRESS_A } })
  submitAddress(address)
  expect(navigateUrls(socket)).toEqual([ADDRESS_A])
  fireEvent.change(address, { target: { value: ADDRESS_B } })
  expect(address).toHaveValue(ADDRESS_B)
  expect(address).toHaveFocus()
  refuseAddress(socket)
  expect(address).toHaveValue(ADDRESS_B)
  expectRefusalMessageShown()
})

it('keeps the address typed after sending when the field was left before the refusal', async () => {
  const { socket, address } = await openAddressPanel()
  act(() => address.focus())
  fireEvent.change(address, { target: { value: ADDRESS_A } })
  submitAddress(address)
  expect(navigateUrls(socket)).toEqual([ADDRESS_A])
  fireEvent.change(address, { target: { value: ADDRESS_B } })
  act(() => address.blur())
  expect(address).not.toHaveFocus()
  expect(address).toHaveValue(ADDRESS_B)
  refuseAddress(socket)
  expect(address).toHaveValue(ADDRESS_B)
  expectRefusalMessageShown()
})

it('returns the second address after it is sent and refused following the first refusal', async () => {
  const { socket, address } = await openAddressPanel()
  act(() => address.focus())
  fireEvent.change(address, { target: { value: ADDRESS_A } })
  submitAddress(address)
  expect(navigateUrls(socket)).toEqual([ADDRESS_A])
  fireEvent.change(address, { target: { value: ADDRESS_B } })
  refuseAddress(socket)
  expect(address).toHaveValue(ADDRESS_B)
  submitAddress(address)
  expect(navigateUrls(socket)).toEqual([ADDRESS_A, ADDRESS_B])
  refuseAddress(socket)
  expect(address).toHaveValue(ADDRESS_B)
})

it('puts the same address back again when it is sent again and refused again', async () => {
  const { socket, address } = await openAddressPanel()
  act(() => address.focus())
  fireEvent.change(address, { target: { value: ADDRESS_A } })
  submitAddress(address)
  expect(navigateUrls(socket)).toEqual([ADDRESS_A])
  refuseAddress(socket)
  expect(address).toHaveValue(ADDRESS_A)
  submitAddress(address)
  expect(navigateUrls(socket)).toEqual([ADDRESS_A, ADDRESS_A])
  refuseAddress(socket)
  expect(address).toHaveValue(ADDRESS_A)
})

const PAGE_ADDRESS = 'https://example.com/page-address'

function changeActivePageAddress(socket: Socket, url: string) {
  socket.publish({ type: 'browser_tabs', session_id: 's1', active_index: 0,
    tabs: [{ ...sharedTabs[0], url }, sharedTabs[1]] })
}

it('returns the second address after the page\'s own address replaced it', async () => {
  const { socket, address } = await openAddressPanel()
  act(() => address.focus())
  fireEvent.change(address, { target: { value: ADDRESS_A } })
  submitAddress(address)
  expect(navigateUrls(socket)).toEqual([ADDRESS_A])
  fireEvent.change(address, { target: { value: ADDRESS_B } })
  refuseAddress(socket)
  expect(address).toHaveValue(ADDRESS_B)
  submitAddress(address)
  expect(navigateUrls(socket)).toEqual([ADDRESS_A, ADDRESS_B])
  changeActivePageAddress(socket, PAGE_ADDRESS)
  expect(address).toHaveValue(PAGE_ADDRESS)
  refuseAddress(socket)
  expect(address).toHaveValue(ADDRESS_B)
  expectRefusalMessageShown()
})

it('returns a first address after the page\'s own address replaced it', async () => {
  const { socket, address } = await openAddressPanel()
  act(() => address.focus())
  fireEvent.change(address, { target: { value: ADDRESS_A } })
  submitAddress(address)
  expect(navigateUrls(socket)).toEqual([ADDRESS_A])
  changeActivePageAddress(socket, PAGE_ADDRESS)
  expect(address).toHaveValue(PAGE_ADDRESS)
  refuseAddress(socket)
  expect(address).toHaveValue(ADDRESS_A)
  expectRefusalMessageShown()
})

it('keeps the address being typed after sending when the page reports its own address', async () => {
  const { socket, address } = await openAddressPanel()
  act(() => address.focus())
  fireEvent.change(address, { target: { value: ADDRESS_A } })
  submitAddress(address)
  expect(navigateUrls(socket)).toEqual([ADDRESS_A])
  fireEvent.change(address, { target: { value: ADDRESS_B } })
  socket.publish({ type: 'browser_tabs', session_id: 's1', active_index: 0,
    tabs: [{ ...sharedTabs[0], title: 'Loaded', url: ADDRESS_A }, sharedTabs[1]] })
  expect(screen.getByText('Loaded')).toBeVisible()
  expect(address).toHaveValue(ADDRESS_B)
  refuseAddress(socket)
  expect(address).toHaveValue(ADDRESS_B)
})
