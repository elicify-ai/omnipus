import { QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRoute, createRouter, RouterProvider } from '@tanstack/react-router'
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { Profiler } from 'react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { AppShell } from '@/components/layout/AppShell'
import { decodeBrowserInput } from '@/lib/browserInputCodec'
import { queryClient } from '@/lib/queryClient'
import { useConnectionStore } from '@/store/connection'
import { useUiStore } from '@/store/ui'
import type { BrowserPeerIdentity, BrowserViewerOffer, BrowserWebRTCSession } from '@/lib/browserWebRTC'
import { useChatStore } from '@/store/chat'
import { emptySessionState } from '@/store/chat/session'
import { tabId, tabFixture, tabButtonId, tabCloseButtonId, tabOperand } from '../../../tests/browser-live-tab-operand'
import { serverReport } from '../../../tests/browser-input-v2-packet-fixture'
import { emitBrowserFrame, installBrowserFrameCallbacks } from './browserFrameTestUtils'

// Companion REST data for the real AppShell. Notice creation, storage,
// rendering and both panel transports stay on the production paths.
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
    fetchVersion: vi.fn<typeof api.fetchVersion>().mockResolvedValue({ version: '0.1.1', build_sha: 'browser-notice-fixture' }),
  }
})

const offerSdp = 'v=0\r\na=candidate:1 1 udp 2122260223 192.0.2.1 5000 typ host\r\n'
type MediaStart = Parameters<BrowserWebRTCSession['start']>
let observeRealMediaStart: ((session: BrowserWebRTCSession, send: MediaStart[0]) => void) | undefined

// #2334: most rows stub the media transport. The offer-order rows use the
// real session and answer matching with only the native peer simulated.
vi.mock('@/lib/browserWebRTC', async (original) => {
  const actual = await original<typeof import('@/lib/browserWebRTC')>()
  class ObservedMedia extends actual.BrowserWebRTCSession {
    override start(...args: MediaStart) {
      observeRealMediaStart?.(this, args[0])
      super.start(...args)
    }
  }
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
    get BrowserWebRTCSession() { return observeRealMediaStart ? ObservedMedia : FakeMedia },
  }
})
import { BrowserLiveView } from './BrowserLiveView'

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
  offers(type: 'browser_input_offer' | 'browser_webrtc_offer') { return this.frames.filter(f => f.type === type) }
}

class Channel {
  readyState = 'open'
  bufferedAmount = 0
  onmessage: ((event: MessageEvent) => void) | null = null
  onclose: (() => void) | null = null
  sent: ReturnType<typeof decodeBrowserInput>[] = []
  send(bytes: Uint8Array) { this.sent.push(decodeBrowserInput(bytes)) }
  receive(data: Uint8Array) { act(() => this.onmessage?.(new MessageEvent('message', { data }))) }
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

const capture = 'a'.repeat(64)
const size = { width: 1280, height: 720 }
const disconnected = "The live view isn't connected."
const loss = "The browser didn't respond. Your last clicks and keys were not carried out."
const newTabLoss = "The new tab wasn't on screen yet, so your last click or key wasn't carried out. Try again."

// #2334 P3, first-sign sources 297/300, and the one clock (291/304).
// Profiler fires in the commit phase; driving the peer edge there is not
// equivalent to waiting for act() to return and all passive effects to drain.
it.each([false, true])('keeps the original 15-second deadline when input fails in the ready commit (video lost=%s)', async (videoLost) => {
  const openingAt = Date.now()
  const firstSigns: number[] = []
  render(<Profiler id="input-ready-commit" onRender={() => {
    if (firstSigns.length || !document.querySelector('[data-input-state="ready"]')) return
    const [socket] = Socket.instances
    firstSigns.push(Date.now())
    // The failed transport cannot retire input on this socket. No close
    // event is emitted here, so only the peer/optional picture reports are
    // the first sign. Drive real DOM-facing transport callbacks, not state.
    socket.readyState = 3
    Peer.instances.at(-1)!.close()
    if (videoLost) socket.onmessage?.({ data: JSON.stringify({
      type: 'browser_video_health', session_id: 's1', state: 'lost',
    }) })
  }}><BrowserLiveView sessionId="s1" agentId="a1" /></Profiler>)

  const [socket] = Socket.instances
  const publishInputAnswer = () => socket.publish({ type: 'browser_input_answer', session_id: 's1', sdp: 'answer',
    offer_id: 1, input_epoch: 1, control_epoch: 0 })
  act(() => socket.onopen?.())
  socket.publish({ type: 'browser_status', state: 'attached' })
  socket.publish({ type: 'browser_webrtc_state', available: true })
  socket.publish({ type: 'browser_tabs', session_id: 's1', active_index: 0, tabs: sharedTabs })
  await time(1_000) // distinguish the first trouble deadline from opening
  expect(socket.offers('browser_input_offer')).toHaveLength(1)
  const [media] = socket.offers('browser_webrtc_offer')
  socket.publish({ type: 'browser_webrtc_answer', sdp: 'answer', offer_id: media.offer_id, capture_id: capture, capture_generation: 1 })
  const video = picture(socket, 1)
  expect(screen.queryByTestId('browser-live-waiting-overlay')).not.toBeInTheDocument()
  expect(firstSigns).toEqual([])
  publishInputAnswer()
  await time()
  expect(firstSigns, 'the real input peer must fail once in the ready commit').toEqual([openingAt + 1_000])
  expect(video.closest('[data-input-mode]')).toHaveAttribute('data-input-state', 'failed')
  expect(screen.getAllByTestId('browser-live-video')).toEqual([video])
  expect(screen.queryAllByText(disconnected)).toEqual([])
  const onset = Date.now()
  expect(onset).toBe(firstSigns[0])
  if (videoLost) {
    await time(800)
    socket.publish({ type: 'browser_video_health', session_id: 's1', state: 'recovering', attempt: 2, max_attempts: 3 })
  }
  await time(14_900 - (Date.now() - onset))
  expect(Date.now() - onset).toBe(14_900)
  expect(screen.queryAllByText(disconnected)).toEqual([])
  expect(screen.queryAllByRole('button', { name: 'Retry' })).toEqual([])
  expect(video.hasAttribute('data-dimmed')).toBe(videoLost)
  await time(99)
  expect(screen.queryAllByText(disconnected)).toEqual([])
  await time(1)
  expect(Date.now() - onset).toBe(15_000)
  expect(screen.queryAllByText(disconnected), 'P3 at exactly 15 seconds from the first sign').toHaveLength(1)
  expect(screen.getAllByRole('button', { name: 'Retry' })).toHaveLength(1)
})

// #2334 P1/P3 and one clock (285–295, 300, 304, 306): losing input
// before any picture was shown is part of the opening interruption.
it('keeps the opening 15-second deadline when input fails before any picture is shown', async () => {
  const openingAt = Date.now()
  const { container } = render(<BrowserLiveView sessionId="s1" agentId="a1" />)
  const [socket] = Socket.instances
  act(() => socket.onopen?.())
  socket.publish({ type: 'browser_status', state: 'attached' })
  socket.publish({ type: 'browser_webrtc_state', available: true })
  await time(1_000)
  expect(socket.offers('browser_webrtc_offer')).toHaveLength(1)
  expect(socket.offers('browser_input_offer')).toHaveLength(1)
  const [input] = socket.offers('browser_input_offer')
  socket.publish({ type: 'browser_input_answer', session_id: 's1', sdp: 'answer',
    offer_id: input.offer_id, input_epoch: input.input_epoch, control_epoch: input.control_epoch })
  await time()
  const panel = container.querySelector('[data-input-mode="dedicated"]')
  expect(panel).toHaveAttribute('data-input-state', 'ready')
  expect(screen.queryAllByTestId('browser-live-video')).toEqual([])
  expect(screen.queryAllByText('Connecting to the live browser…')).toHaveLength(1)

  const failureAt = Date.now()
  expect(failureAt - openingAt).toBe(1_000)
  act(() => {
    socket.readyState = 3 // cannot retire the failed input attached to this socket
    Peer.instances.at(-1)!.close()
  })
  await time()
  expect(panel).toHaveAttribute('data-input-state', 'failed')
  expect(screen.queryAllByTestId('browser-live-video')).toEqual([])
  await time(14_900 - (Date.now() - openingAt))
  expect(Date.now() - openingAt).toBe(14_900)
  expect(screen.queryAllByText(disconnected)).toEqual([])
  expect(screen.queryAllByRole('button', { name: 'Retry' })).toEqual([])
  await time(99)
  expect(screen.queryAllByText(disconnected)).toEqual([])
  await time(1)
  expect(Date.now() - openingAt).toBe(15_000)
  expect(Date.now() - failureAt).toBe(14_000)
  expect(screen.queryAllByText(disconnected), 'P3 at exactly 15 seconds from opening, not from input failure').toHaveLength(1)
  expect(screen.getAllByRole('button', { name: 'Retry' })).toHaveLength(1)
})

installBrowserFrameCallbacks()
beforeEach(() => {
  vi.useFakeTimers()
  Socket.instances = []
  Peer.instances = []
  vi.stubGlobal('WebSocket', Socket)
  vi.stubGlobal('RTCPeerConnection', Peer)
  // jsdom releases without PointerEvent otherwise discard pointer coordinates.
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

function picture(socket: Socket, generation: number, dimensions = size, id: string = tabId.a, scope = document.body) {
  const marker = 100 * generation
  const video = within(scope).getByTestId<HTMLVideoElement>('browser-live-video')
  Object.defineProperties(video, {
    videoWidth: { value: dimensions.width, configurable: true },
    videoHeight: { value: dimensions.height, configurable: true },
  })
  fireEvent.loadedMetadata(video)
  socket.publish({ type: 'browser_video_health', session_id: 's1', state: 'recovered', capture_id: capture,
    capture_generation: generation, rtp_timestamp: marker, css_width: dimensions.width, css_height: dimensions.height, ...tabOperand(id) })
  act(() => emitBrowserFrame(video, { rtpTimestamp: marker, expectedDisplayTime: performance.now() }))
  return video
}

function acknowledge(socket: Socket, command: Record<string, unknown>, generation: number) {
  socket.publish({ type: 'browser_input_control_ack', session_id: 's1', ok: true,
    input_epoch: command.input_epoch, control_epoch: command.control_epoch, capture_id: capture, capture_generation: generation })
}

async function open(socket: Socket, attached = true, firstList = true, scope = document.body) {
  act(() => socket.onopen?.())
  if (attached) socket.publish({ type: 'browser_status', state: 'attached' })
  if (firstList) socket.publish({ type: 'browser_tabs', session_id: 's1', active_index: 0, tabs: sharedTabs })
  socket.publish({ type: 'browser_webrtc_state', available: true })
  await time(1)
  const [input] = socket.offers('browser_input_offer')
  const [media] = socket.offers('browser_webrtc_offer')
  expect(socket.offers('browser_input_offer'), 'one real input offer from this attachment').toHaveLength(1)
  expect(socket.offers('browser_webrtc_offer'), 'one picture offer from this attachment').toHaveLength(1)
  socket.publish({ type: 'browser_input_answer', session_id: 's1', sdp: 'answer',
    offer_id: input.offer_id, input_epoch: input.input_epoch, control_epoch: input.control_epoch })
  socket.publish({ type: 'browser_webrtc_answer', sdp: 'answer', offer_id: media.offer_id, capture_id: capture, capture_generation: 1 })
  const video = picture(socket, 1, size, tabId.a, scope)
  await time()
  const frame = within(scope).getByTestId('browser-live-frame')
  vi.spyOn(frame, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, size.width, size.height))
  await time(900) // let the initial viewport finish before exercising input
  const viewport = socket.frames.filter(f => f.type === 'browser_viewport').at(-1)
  if (viewport && typeof viewport.control_epoch === 'number') acknowledge(socket, viewport, 1)
  await time()
  expect(frame.closest('[data-input-mode="dedicated"]')).toHaveAttribute('data-input-state', 'ready')
  return { socket, video, frame, inputEpoch: Number(input.input_epoch), peer: Peer.instances.at(-1)! }
}

async function setup() {
  render(<BrowserLiveView sessionId="s1" agentId="a1" />)
  return open(Socket.instances[0])
}

type View = Awaited<ReturnType<typeof setup>>

function pointer(frame: HTMLElement, event: 'down' | 'up' | 'move', x = 20, y = 30) {
  const fire = event === 'down' ? fireEvent.pointerDown : event === 'up' ? fireEvent.pointerUp : fireEvent.pointerMove
  fire(frame, { clientX: x, clientY: y, pointerId: 1, pointerType: 'mouse', button: 0, buttons: event === 'up' ? 0 : 1 })
}

function key(frame: HTMLElement, event: 'down' | 'up') {
  const fire = event === 'down' ? fireEvent.keyDown : fireEvent.keyUp
  fire(frame, { key: 'ArrowLeft', code: 'ArrowLeft', keyCode: 37 })
}

function back(s: View, expectedRound?: number) {
  fireEvent.click(screen.getByRole('button', { name: 'Go back' }))
  const command = s.socket.frames.filter(f => f.type === 'browser_input' && f.kind === 'navigate_back').at(-1)
  if (!command || typeof command.control_epoch !== 'number') throw new Error('test fixture expected an ordered Back command')
  if (expectedRound !== undefined) expect(command.control_epoch).toBe(expectedRound)
  acknowledge(s.socket, command, command.control_epoch + 1)
  picture(s.socket, command.control_epoch + 1)
  return command.control_epoch
}

function reachRound(s: View, round: number) {
  // The initial viewport can open its own control round. Read that command's
  // identity to establish the fixture, not to choose the expected round.
  const viewport = s.socket.frames.filter(f => f.type === 'browser_viewport').at(-1)
  const start = Number(viewport?.control_epoch ?? 0)
  for (let i = start; i < round; i++) back(s, i + 1)
}

function report(s: View, round: number, through: number, lost: boolean) {
  s.peer.reliable.receive(serverReport({ type: 'browser_input_dropped', input_epoch: s.inputEpoch,
    control_epoch: round, through_seq: through, lost_unstarted: lost }))
}

// #2334 P2/M2 and S11/K10: an older control round on the same connection
// remains reportable, even after two further Back commands.
it.each([true, false])('after click in round 3 and two Back commands shows P2 only for lost_unstarted=%s', async lost => {
  const s = await setup()
  reachRound(s, 3)
  pointer(s.frame, 'down'); pointer(s.frame, 'up')
  expect(s.peer.reliable.sent.map(f => [f.kind, f.control_epoch, f.reliable_seq])).toEqual([['mouse_down', 3, 1], ['mouse_up', 3, 2]])
  back(s, 4); back(s, 5)
  expect(screen.queryAllByText(loss)).toHaveLength(0)
  report(s, 3, 2, lost)
  expect(screen.queryAllByText(loss)).toHaveLength(lost ? 1 : 0)
  expect(Peer.instances).toHaveLength(1)
  key(s.frame, 'down')
  expect(screen.queryAllByText(loss)).toHaveLength(0)
  expect(s.peer.reliable.sent.map(f => [f.kind, f.control_epoch, f.reliable_seq])).toEqual([
    ['mouse_down', 3, 1], ['mouse_up', 3, 2], ['key_down', 5, 1],
  ])
})

// #2334 B11, M1/M2, S15/K3: the running input finishes first; the
// drop can follow three seconds later. M1 does not release a held press.
it.each(['button', 'key'] as const)('sends the %s release between M1 and delayed M2, then keeps the same connection', async released => {
  const s = await setup()
  reachRound(s, 3)
  const finished = (through: number) => s.peer.reliable.receive(serverReport({
    type: 'browser_input_finished', input_epoch: s.inputEpoch, control_epoch: 3, finished_through_seq: through,
  }))
  const sent = () => s.peer.reliable.sent.map(f => [f.kind, f.control_epoch, f.reliable_seq])
  const presses = [['mouse_down', 3, 1], ['key_down', 3, 2]]
  pointer(s.frame, 'down')
  key(s.frame, 'down')
  expect(sent(), 'running press and queued press').toEqual(presses)

  await time(3_000)
  finished(1)
  await time(2_999)
  expect(screen.queryAllByText(loss), 'M1 has not reported dropped input').toHaveLength(0)
  if (released === 'button') pointer(s.frame, 'up')
  else key(s.frame, 'up')
  const withRelease = [...presses, [released === 'button' ? 'mouse_up' : 'key_up', 3, 3]]
  expect(sent(), 'the release immediately before M2 is still sent on the ordered channel').toEqual(withRelease)

  await time(1)
  report(s, 3, 2, true)
  expect(screen.queryAllByText(loss), 'the delayed M2 reports loss').toHaveLength(1)
  if (released === 'button') key(s.frame, 'up')
  else pointer(s.frame, 'up')
  expect(sent(), 'M2 forgets the other covered press without another release or re-press').toEqual(withRelease)

  // Cross the original 10s watchdog and 1s retry deadlines before the
  // newer release gets its own M1, so that M1 cannot mask an unsettled M2.
  await time(5_001)
  expect(Peer.instances, 'M1 and M2 settled the original sends').toEqual([s.peer])
  expect(s.peer.close).toHaveBeenCalledTimes(0)
  expect(s.socket.offers('browser_input_offer')).toHaveLength(1)
  expect(screen.queryAllByText(disconnected)).toHaveLength(0)
  finished(3)
  await time(5_000)
  expect(s.frame.closest('[data-input-mode="dedicated"]')).toHaveAttribute('data-input-state', 'ready')
  expect(Peer.instances).toEqual([s.peer])
  expect(sent()).toEqual(withRelease)
})

it('after a covered drag and key press, sends the next queued move as hover and never replays their releases', async () => {
  const s = await setup()
  reachRound(s, 3)
  pointer(s.frame, 'down')
  key(s.frame, 'down')
  pointer(s.frame, 'move', 40, 50)
  await time(100) // establish the sent drag before testing the report, not its pacing
  expect(s.peer.reliable.sent.map(f => [f.kind, f.reliable_seq])).toEqual([['mouse_down', 1], ['key_down', 2], ['mouse_move', 3]])
  report(s, 3, 3, true)
  // #2334 S15: the physical buttons/keys are still down, but M2 says the
  // server released them. A new move waits as plain hover, and the person's
  // subsequent physical releases must not send redundant ups or new downs.
  pointer(s.frame, 'move', 60, 70)
  expect(s.peer.hover.sent).toEqual([])
  await time(100)
  expect(s.peer.hover.sent.map(f => [f.kind, f.x, f.y, f.button, f.reliable_seq, f.hover_seq])).toEqual([
    ['mouse_move', 60, 70, undefined, undefined, 1],
  ])
  pointer(s.frame, 'up'); key(s.frame, 'up')
  await time(100)
  expect(s.peer.reliable.sent.map(f => [f.kind, f.reliable_seq])).toEqual([['mouse_down', 1], ['key_down', 2], ['mouse_move', 3]])
  expect(screen.queryAllByText(loss)).toHaveLength(1)
})

it.each(['later sequence', 'later round'] as const)('still sends the physical release for a press from a %s than M2 covers', async scenario => {
  const s = await setup()
  reachRound(s, 3)
  for (let i = 0; i < 12; i++) { key(s.frame, 'down'); key(s.frame, 'up') }
  expect(s.peer.reliable.sent.at(-1)?.reliable_seq, 'fixture: 24 earlier ordered frames in round 3').toBe(24)
  if (scenario === 'later round') { back(s, 4); back(s, 5) }
  pointer(s.frame, 'down')
  const seq = scenario === 'later sequence' ? 25 : 1
  const round = scenario === 'later sequence' ? 3 : 5
  const recent = () => s.peer.reliable.sent.filter(f => f.kind === 'mouse_down' || f.kind === 'mouse_up')
    .map(f => [f.kind, f.control_epoch, f.reliable_seq])
  expect(recent()).toEqual([['mouse_down', round, seq]])
  report(s, 3, 23, true)
  expect(screen.queryAllByText(loss)).toHaveLength(1)
  pointer(s.frame, 'up')
  expect(recent()).toEqual([['mouse_down', round, seq], ['mouse_up', round, seq + 1]])
})

it('terminates once on an unreadable report, never retries automatically, and recovers on Retry', async () => {
  const s = await setup()
  const lateCallback = s.peer.reliable.onmessage
  const unreadable = serverReport({ type: 'browser_input_dropped', input_epoch: s.inputEpoch, control_epoch: 0, through_seq: 1, lost_unstarted: true }).slice(0, -1)
  s.peer.reliable.receive(unreadable)
  const retry = screen.getByRole('button', { name: /^Retry$/ })
  expect(screen.getAllByText(disconnected)).toHaveLength(1)
  expect(retry).toBeEnabled()
  expect(s.peer.close).toHaveBeenCalledTimes(1)
  expect(s.peer.reliable.close).toHaveBeenCalledTimes(1)
  expect(s.peer.hover.close).toHaveBeenCalledTimes(1)
  act(() => lateCallback?.(new MessageEvent('message', { data: unreadable })))
  const release = s.socket.frames.find(f => f.type === 'browser_control' && f.action === 'release')
  if (!release) throw new Error('expected one server-side retirement request for the failed input')
  acknowledge(s.socket, release, 1)
  // The entire specified nine-step 1s–256s schedule sums to 511 seconds.
  await time(512_000)
  expect(s.peer.close).toHaveBeenCalledTimes(1)
  expect(s.socket.frames.filter(f => f.type === 'browser_control' && f.action === 'release')).toEqual([release])
  expect(Peer.instances).toEqual([s.peer])
  expect(Socket.instances).toEqual([s.socket])
  expect(s.socket.offers('browser_input_offer')).toHaveLength(1)
  expect(screen.getAllByText(disconnected)).toHaveLength(1)
  fireEvent.click(retry)
  await time()
  expect(Socket.instances).toHaveLength(2)
  const fresh = await open(Socket.instances[1])
  expect(screen.queryAllByText(disconnected)).toHaveLength(0)
  expect(screen.queryByRole('button', { name: /^Retry$/ })).not.toBeInTheDocument()
  pointer(fresh.frame, 'down'); pointer(fresh.frame, 'up')
  expect(fresh.peer.reliable.sent.map(f => f.kind)).toEqual(['mouse_down', 'mouse_up'])
  expect(s.peer.reliable.sent).toEqual([])
})

// #2334 B11/S9: nine retries after the initial attempt, with these exact waits.
const retryWaits = [1_000, 2_000, 4_000, 8_000, 16_000, 32_000, 64_000, 128_000, 256_000]

async function openWithRefusedInputOffers() {
  // Refuse at the native WebRTC boundary, before any input offer reaches the
  // server. No retirement ACK or successful answer can restart the budget.
  const attempt = vi.spyOn(Peer.prototype, 'createOffer').mockRejectedValue(new Error('input offer refused by fixture'))
  const view = render(<BrowserLiveView sessionId="s1" agentId="a1" />)
  const [socket] = Socket.instances
  act(() => socket.onopen?.())
  socket.publish({ type: 'browser_status', state: 'attached' })
  socket.publish({ type: 'browser_webrtc_state', available: true })
  await time()
  expect(attempt, 'the initial panel input attempt was made').toHaveBeenCalledTimes(1)
  return { ...view, attempt, socket }
}

it('retries the panel input at the nine exponential deadlines and never makes a tenth retry', async () => {
  const { attempt, socket } = await openWithRefusedInputOffers()
  for (const [index, delay] of retryWaits.entries()) {
    await time(delay - 1)
    expect(attempt, `retry ${index + 1} must not start before ${delay} ms`).toHaveBeenCalledTimes(index + 1)
    await time(1)
    expect(attempt, `retry ${index + 1} must start at ${delay} ms`).toHaveBeenCalledTimes(index + 2)
  }
  await time(512_001) // strictly beyond a tenth doubled wait, if the cap were ignored
  expect(attempt, 'no tenth automatic retry after the ninth failed').toHaveBeenCalledTimes(10)
  expect(socket.offers('browser_input_offer')).toEqual([])
})

it('cancels the pending ninth input retry when the panel closes', async () => {
  const { attempt, socket, unmount } = await openWithRefusedInputOffers()
  for (const delay of retryWaits.slice(0, -1)) await time(delay)
  expect(attempt, 'initial attempt and eight retries before closing').toHaveBeenCalledTimes(9)
  unmount()
  expect(socket.readyState, 'panel teardown closed the signaling socket').toBe(3)
  await time(256_001) // strictly beyond the longest specified wait (the ninth)
  expect(attempt, 'no further input attempt after panel stop').toHaveBeenCalledTimes(9)
  expect(socket.offers('browser_input_offer')).toEqual([])
})

it('starts a new control round with nothing pressed and sends no old physical release', async () => {
  const s = await setup()
  reachRound(s, 3)
  const ordered = () => s.peer.reliable.sent.map(f => [f.kind, f.control_epoch, f.reliable_seq, f.gesture_barrier])
  pointer(s.frame, 'down')
  key(s.frame, 'down')
  const priorPresses = [['mouse_down', 3, 1, 1], ['key_down', 3, 2, 2]]
  expect(ordered(), 'both inputs were held in the old round').toEqual(priorPresses)

  const socketStart = s.socket.frames.length
  expect(back(s, 4)).toBe(4)
  expect(s.socket.frames.slice(socketStart).filter(f => f.type === 'browser_input' || f.type === 'browser_control')).toEqual([
    { type: 'browser_input', kind: 'navigate_back', ...tabOperand(tabId.a), input_epoch: s.inputEpoch, control_epoch: 4 },
  ])
  expect(ordered().slice(0, 2)).toEqual(priorPresses)
  expect(ordered().slice(2)).toEqual(expect.arrayContaining([
    ['mouse_up', 3, expect.any(Number), expect.any(Number)],
    ['key_up', 3, expect.any(Number), expect.any(Number)],
  ]))
  expect(ordered()).toHaveLength(4)
  expect(ordered().slice(2).map(f => f.slice(2))).toEqual([[3, 3], [4, 4]])
  const retired = ordered()
  fireEvent.pointerMove(s.frame, { clientX: 60, clientY: 70, pointerId: 1, pointerType: 'mouse', buttons: 0 })
  expect(s.peer.hover.sent, 'the new round starts unpressed: the move is coalesced, not flushed as a drag').toEqual([])
  await time(100) // drain the coalesced move before observing physical releases
  expect(s.peer.hover.sent.map(f => [f.kind, f.control_epoch, f.hover_seq, f.gesture_barrier, f.button, f.reliable_seq]))
    .toEqual([['mouse_move', 4, 1, 0, undefined, undefined]])
  expect(ordered(), 'the unpressed move sends no ordered input').toEqual(retired)

  pointer(s.frame, 'up')
  key(s.frame, 'up')
  expect(ordered(), 'old button and key releases must not enter the new round').toEqual(retired)
  pointer(s.frame, 'down'); pointer(s.frame, 'up')
  expect(ordered(), 'the first new gesture starts at ordered sequence one').toEqual([
    ...retired, ['mouse_down', 4, 1, 1], ['mouse_up', 4, 2, 2],
  ])
})

it('sends one native ordered binary wheel and no duplicate on the browser WebSocket', async () => {
  const s = await setup()
  reachRound(s, 3)
  // Back is deliberately sent on the browser socket. Count only the gesture
  // window after those commands, independently of the ordered-channel proof.
  const socketStart = s.socket.frames.length
  // A full WebSocket send buffer would close on an attempted input send even
  // if the client refused to serialize that wheel; the native peer is idle.
  s.socket.bufferedAmount = 64 * 1024
  fireEvent.wheel(s.frame, { clientX: 20, clientY: 30, deltaMode: 0, deltaX: -12, deltaY: 34 })
  await time(100)
  expect(s.peer.reliable.sent, 'exactly one wheel on the ordered binary channel').toEqual([{
    type: 'browser_input', kind: 'wheel', ...tabOperand(tabId.a), x: 20, y: 30, capture_width: 1280, capture_height: 720,
    delta_x: -12, delta_y: 34, modifiers: 0, input_epoch: s.inputEpoch, control_epoch: 3,
    reliable_seq: 1, gesture_barrier: 0,
  }])
  expect(s.peer.hover.sent, 'the lossy channel must not send a wheel').toEqual([])
  expect(s.socket.frames.slice(socketStart).filter(f => f.type === 'browser_input'),
    'ordered binary delivery must not also send the wheel over the browser WebSocket').toEqual([])
  expect(s.socket.readyState, 'the native wheel must not hit WebSocket input backpressure').toBe(Socket.OPEN)
})

// #2334 B3/M3 and the architect's resize row: hand off an already queued
// wheel using its original CSS size before sending the new viewport.
it('sends one pending ordered wheel before publishing the new viewport', async () => {
  vi.stubGlobal('devicePixelRatio', 1)
  const s = await setup()
  reachRound(s, 3)
  const orderedSend = vi.spyOn(s.peer.reliable, 'send')
  const socketSend = vi.spyOn(s.socket, 'send')
  const dimensions = { width: 960, height: 600 }
  vi.mocked(s.frame.getBoundingClientRect).mockReturnValue(new DOMRect(0, 0, dimensions.width, dimensions.height))
  fireEvent(window, new Event('resize'))
  // The fake-clock stimulus enters 1 ms before debounce (400 ms) plus
  // settle (250 ms) expires, so the regular wheel timer cannot win the race.
  await time(649)
  fireEvent.wheel(s.frame, { clientX: 480, clientY: 300, deltaMode: 0, deltaX: -12, deltaY: 34 })
  expect(orderedSend.mock.calls, 'the wheel must still be pending before resize sends').toEqual([])
  expect(socketSend.mock.calls, 'resize must not yet have sent').toEqual([])
  await time(1)
  const wheel = {
    type: 'browser_input', kind: 'wheel', ...tabOperand(tabId.a), x: 640, y: 360, capture_width: 1280, capture_height: 720,
    delta_x: -12, delta_y: 34, modifiers: 0, input_epoch: s.inputEpoch, control_epoch: 3,
    reliable_seq: 1, gesture_barrier: 0,
  }
  const viewport = {
    type: 'browser_viewport', session_id: 's1', agent_id: 'a1', ...dimensions, device_scale_factor: 1,
    input_epoch: s.inputEpoch, control_epoch: 4,
  }
  const checkOrderedSends = () => {
    expect(s.peer.reliable.sent).toEqual([wheel])
    expect(s.peer.hover.sent).toEqual([])
    expect(socketSend.mock.calls.map(([line]) => JSON.parse(line))).toEqual([viewport])
    expect(orderedSend.mock.invocationCallOrder[0]).toBeLessThan(socketSend.mock.invocationCallOrder[0])
  }
  checkOrderedSends()
  await time(50) // pass the regular wheel timer; there must be no duplicate
  checkOrderedSends()
})

// #2334 input/picture independence: initial sizing must not prevent typing
// a destination and submitting it before a first picture is available.
it('accepts an address immediately after attachment and presents the picture at the panel size without an error', async () => {
  render(<BrowserLiveView sessionId="s1" agentId="a1" fillContainer />)
  const [socket] = Socket.instances
  act(() => socket.onopen?.())
  socket.publish({ type: 'browser_status', state: 'attached' })
  socket.publish({ type: 'browser_webrtc_state', available: true })
  socket.publish({ type: 'browser_tabs', session_id: 's1', active_index: 0, tabs: sharedTabs })
  const dimensions = { width: 960, height: 600 }
  const address = screen.getByRole('textbox', { name: 'Address bar' })
  const form = address.closest('form')
  if (!form) throw new Error('address bar must have a form to submit')
  act(() => address.focus())
  const url = 'https://example.com/immediate'
  fireEvent.change(address, { target: { value: url } })
  await time(1) // finish the transport's offer microtasks, not viewport settle or picture
  fireEvent.submit(form)
  expect(address, 'the typed address is accepted').toHaveValue(url)
  const navigations = socket.frames.filter(f => f.type === 'browser_input' && f.kind === 'navigate')
  expect(navigations.map(f => f.url), 'one navigation before any viewport settle or picture').toEqual([url])
  expect(address.closest('[data-input-mode="dedicated"]')).toHaveAttribute('data-live-notice', 'opening')
  expect(screen.getAllByText('Connecting to the live browser…'), 'only the non-error opening message').toHaveLength(1)
  expect(screen.queryAllByRole('alert')).toEqual([])
  expect(screen.queryAllByRole('button', { name: /^Retry/ })).toEqual([])
  act(() => address.blur())

  await time(1)
  const input = socket.offers('browser_input_offer')[0]
  const media = socket.offers('browser_webrtc_offer')[0]
  if (!input || !media) throw new Error('the attached panel must negotiate input and picture')
  const navigation = navigations[0]
  socket.publish({ type: 'browser_input_answer', session_id: 's1', sdp: 'answer',
    offer_id: input.offer_id, input_epoch: input.input_epoch, control_epoch: input.control_epoch })
  acknowledge(socket, navigation, 1)
  socket.publish({ type: 'browser_webrtc_answer', sdp: 'answer', offer_id: media.offer_id, capture_id: capture, capture_generation: 1 })
  const frame = screen.getByTestId('browser-live-frame')
  vi.spyOn(frame, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, dimensions.width, dimensions.height))
  fireEvent(window, new Event('resize'))
  await time(900) // let viewport debounce/settle complete, still without a picture
  const viewport = socket.frames.filter(f => f.type === 'browser_viewport').at(-1)
  expect(viewport, 'the panel requests the actual box size, not the default capture size').toMatchObject(dimensions)
  if (viewport && typeof viewport.control_epoch === 'number') acknowledge(socket, viewport, 1)
  const video = picture(socket, 1, dimensions)
  await time()
  expect(video).toBeVisible()
  expect(frame.closest('[data-input-mode="dedicated"]')).not.toHaveAttribute('data-live-notice')
  expect(screen.queryAllByRole('alert')).toEqual([])
  pointer(frame, 'down'); pointer(frame, 'up')
  expect(Peer.instances[0].reliable.sent.map(f => [f.kind, f.x, f.y, f.capture_width, f.capture_height]),
    'the presented picture uses the new dimensions for input mapping').toEqual([
    ['mouse_down', 20, 30, 960, 600], ['mouse_up', 20, 30, 960, 600],
  ])
})

const requestedResize = { width: 960, height: 600 }
const measuredResize = { width: 1024, height: 640 }
const oldResizeMessage = /Browser resize did not finish|Resizing browser\. Input will resume/

async function requestChangedViewport(s: View) {
  const requestedAt = Date.now()
  const marker = s.socket.frames.length
  vi.mocked(s.frame.getBoundingClientRect).mockReturnValue(new DOMRect(0, 0, requestedResize.width, requestedResize.height))
  fireEvent(window, new Event('resize'))
  await time(900) // settle and send the viewport; it is not picture evidence
  const requests = s.socket.frames.slice(marker).filter(f => f.type === 'browser_viewport')
  expect(requests.map(f => [f.width, f.height]), 'one resize request to the new geometry').toEqual([[960, 600]])
  const [resize] = requests
  // The control ACK can release input while still referring to the old picture.
  if (typeof resize.control_epoch === 'number') acknowledge(s.socket, resize, 1)
  return requestedAt
}

function announceResizeGeneration(s: View, generation: number, measured?: typeof requestedResize) {
  s.socket.publish({ type: 'browser_video_health', session_id: 's1', state: 'transitioning',
    ...tabOperand(tabId.a), capture_id: capture, capture_generation: generation,
    ...(measured === undefined ? {} : { css_width: measured.width, css_height: measured.height }),
  })
  return Date.now()
}

function expectNoResizeNotice(checkpoint: string) {
  expect(screen.queryAllByText(disconnected), `${checkpoint}: no P3`).toEqual([])
  expect(screen.queryAllByRole('button', { name: /^Retry/ }), `${checkpoint}: no Retry`).toEqual([])
  expect(screen.queryAllByRole('alert'), `${checkpoint}: no alert`).toEqual([])
  expect(screen.queryByText(oldResizeMessage)).not.toBeInTheDocument()
}

function expectResizeP3(checkpoint: string) {
  expect(screen.queryAllByText(disconnected), `${checkpoint}: exactly one P3`).toHaveLength(1)
  expect(screen.getAllByRole('button', { name: /^Retry/ })).toEqual([screen.getByRole('button', { name: 'Retry' })])
  expect(screen.queryByText(oldResizeMessage)).not.toBeInTheDocument()
  expect(screen.queryAllByRole('alert'), 'no additional error alongside P3').toEqual([])
}

// #2334 S7, P3 and the 22:42Z ruling: a viewport request is not a first sign.
it('keeps resize input working without a notice when no new generation is announced', async () => {
  const s = await setup()
  const requestedAt = await requestChangedViewport(s)
  key(s.frame, 'down'); key(s.frame, 'up')
  const sent = s.peer.reliable.sent
  expect(sent.map(f => [f.kind, f.key, f.reliable_seq]), 'keys are accepted before any replacement picture').toEqual([
    ['key_down', 'ArrowLeft', 1], ['key_up', 'ArrowLeft', 2],
  ])
  s.peer.reliable.receive(serverReport({ type: 'browser_input_finished', input_epoch: s.inputEpoch,
    control_epoch: sent[1].control_epoch!, finished_through_seq: 2 }))
  for (const elapsed of [14_999, 15_000, 20_000]) {
    await time(requestedAt + elapsed - Date.now())
    expect(Date.now() - requestedAt).toBe(elapsed)
    expectNoResizeNotice(`${elapsed} ms from the size request with no announcement`)
  }
  expect(screen.getAllByTestId('browser-live-video')).toEqual([s.video])
  expect(s.video).not.toHaveAttribute('data-dimmed')
  expect(s.frame.closest('[data-input-mode="dedicated"]')).toHaveAttribute('data-input-state', 'ready')
  key(s.frame, 'down'); key(s.frame, 'up')
  expect(sent.slice(2).map(f => [f.kind, f.key, f.reliable_seq]), 'keys still reach the peer at 20 seconds').toEqual([
    ['key_down', 'ArrowLeft', 3], ['key_up', 'ArrowLeft', 4],
  ])
})

// #2334 §2 one clock / 22:42Z: start it at the announced unconfirmed picture.
it('shows P3 exactly 15 seconds after resize announces one unconfirmed generation', async () => {
  const s = await setup()
  const requestedAt = await requestChangedViewport(s)
  await time(1_100) // send and announcement have different deadlines
  const first = announceResizeGeneration(s, 2, requestedResize)
  expect(first - requestedAt).toBe(2_000)
  await time(requestedAt + 15_000 - Date.now())
  expectNoResizeNotice('15 seconds from the request is still early')
  expect(s.video).toHaveAttribute('data-dimmed', 'true')
  await time(first + 14_999 - Date.now())
  expect(Date.now() - first).toBe(14_999)
  expectNoResizeNotice('14,999 ms from the new generation announcement')
  await time(1)
  expect(Date.now() - first).toBe(15_000)
  expectResizeP3('15,000 ms from the new generation announcement')
})

it('shows no resize notice 15 seconds after the same size is repeated', async () => {
  const s = await setup()
  await requestChangedViewport(s)
  picture(s.socket, 2, requestedResize)
  const repeatedAt = Date.now()
  const marker = s.socket.frames.length
  fireEvent(window, new Event('resize')) // the exact dimensions are still 960 × 600
  // Repeated same-generation geometry on the wire is not a new announcement.
  s.socket.publish({ type: 'browser_video_health', session_id: 's1', state: 'recovered',
    ...tabOperand(tabId.a), capture_id: capture, capture_generation: 2, rtp_timestamp: 200,
    css_width: requestedResize.width, css_height: requestedResize.height,
  })
  await time(15_000)
  expect(Date.now() - repeatedAt).toBe(15_000)
  expect(s.socket.frames.slice(marker).filter(f => f.type === 'browser_viewport'), 'identical viewport is deduplicated').toEqual([])
  expectNoResizeNotice('15 seconds after repeated unchanged geometry')
  expect(s.video).not.toHaveAttribute('data-dimmed')
})

it('shows no resize notice at 15 seconds once the changed-size generation is presented', async () => {
  const s = await setup()
  await requestChangedViewport(s)
  const first = announceResizeGeneration(s, 2, requestedResize)
  await time(3_000)
  expect(s.video).toHaveAttribute('data-dimmed', 'true')
  expect(picture(s.socket, 2, requestedResize)).toBe(s.video)
  expect(s.video).not.toHaveAttribute('data-dimmed')
  await time(first + 15_000 - Date.now())
  expect(Date.now() - first).toBe(15_000)
  expectNoResizeNotice('15 seconds from the now-presented replacement generation')
})

// #2334 §2 one clock / 22:44Z: the first announcement starts it; only the
// newest generation's picture ends it. Server-measured geometry can differ.
it('shows no resize notice when only the newest of two announced generations is presented', async () => {
  const s = await setup()
  await requestChangedViewport(s)
  const first = announceResizeGeneration(s, 2) // no dimensions for the first number
  await time(2_000)
  const newest = announceResizeGeneration(s, 3, measuredResize)
  expect(newest - first).toBe(2_000)
  await time(2_000)
  expect(s.video).toHaveAttribute('data-dimmed', 'true')
  expect(picture(s.socket, 3, measuredResize)).toBe(s.video)
  expect(s.video).not.toHaveAttribute('data-dimmed')
  await time(first + 15_000 - Date.now())
  expectNoResizeNotice('15 seconds from the first announcement')
  await time(newest + 15_000 - Date.now())
  expectNoResizeNotice('15 seconds from the newest announcement')
  pointer(s.frame, 'down', 480, 300); pointer(s.frame, 'up', 480, 300)
  expect(s.peer.reliable.sent.map(f => [f.kind, f.x, f.y, f.capture_width, f.capture_height]),
    'the confirmed newest picture uses the server-measured CSS size, not the requested size').toEqual([
    ['mouse_down', 512, 320, 1024, 640], ['mouse_up', 512, 320, 1024, 640],
  ])
})

it('shows P3 15 seconds after the first of two announced resize generations when neither is presented', async () => {
  const s = await setup()
  await requestChangedViewport(s)
  const first = announceResizeGeneration(s, 2)
  await time(2_000)
  const newest = announceResizeGeneration(s, 3, measuredResize)
  expect(newest - first).toBe(2_000)
  await time(first + 14_999 - Date.now())
  expect(Date.now() - first).toBe(14_999)
  expectNoResizeNotice('14,999 ms from the first announcement')
  await time(1)
  expect(Date.now() - first).toBe(15_000)
  expect(Date.now() - newest).toBe(13_000)
  expectResizeP3('15,000 ms from the first announcement, not the newest')
})

// The architect's resize rule: a click made on the picture before the resize
// was never on the rearranged page, so it is dropped once the new picture is
// confirmed; a click made on that first post-resize picture goes out once,
// with the new picture's size.
it('drops a click made before a resize once the rearranged picture is confirmed, and sends a click on that picture with its size', async () => {
  const s = await setup()
  vi.mocked(s.frame.getBoundingClientRect).mockReturnValue(new DOMRect(0, 0, requestedResize.width, requestedResize.height))
  const marker = s.socket.frames.length
  fireEvent(window, new Event('resize'))
  await time(900) // settle and send the viewport; the control ACK is still outstanding
  const resize = s.socket.frames.slice(marker).find(f => f.type === 'browser_viewport')
  expect(resize, 'one resize request for the new box size').toMatchObject(requestedResize)

  // The shown picture is still the pre-resize one (rtp 100, 1280 × 720).
  pointer(s.frame, 'down', 480, 300)
  pointer(s.frame, 'up', 480, 300)
  await time(100)
  expectNoRemotePageTraffic(s, 'the pre-resize click waits while the resize is unconfirmed')
  expect(lossNotices(), 'no lost-input line stands while the resize picture is unconfirmed').toEqual([])

  // The page rearranges: the first picture after the resize arrives (rtp 200,
  // 1024 × 640) and the viewport control is acknowledged.
  picture(s.socket, 2, measuredResize)
  acknowledge(s.socket, resize!, 2)
  await time()

  expectNoRemotePageTraffic(s, 'the pre-resize click is never carried out on the rearranged page')
  expectOneLostInputNotice('pre-resize click once the rearranged picture is confirmed', loss)

  pointer(s.frame, 'down', 480, 300)
  pointer(s.frame, 'up', 480, 300)
  await time()
  expect(s.peer.reliable.sent.map(f => [f.kind, f.x, f.y, f.capture_width, f.capture_height]),
    'a click on the first post-resize picture goes out once, mapped to that picture\'s size').toEqual([
    ['mouse_down', 512, 320, 1024, 640], ['mouse_up', 512, 320, 1024, 640],
  ])
})

// #2334 §2 one clock / S8n and architect 22:42Z: a new page without a
// confirmed picture starts the clock even if no viewport was requested.
async function waitForMissingPagePictureNotice() {
  render(<BrowserLiveView sessionId="s1" agentId="a1" />)
  const [socket] = Socket.instances
  const attach = { type: 'browser_attach', session_id: 's1', agent_id: 'a1', input_mode: 'dedicated' }
  act(() => socket.onopen?.())
  expect(socket.frames).toEqual([attach])
  socket.publish({ type: 'browser_status', state: 'attached' })
  socket.publish({ type: 'browser_tabs', session_id: 's1', active_index: 0, tabs: sharedTabs })
  socket.publish({ type: 'browser_webrtc_state', available: true })
  await time(1)
  expect(socket.offers('browser_input_offer')).toHaveLength(1)
  expect(socket.offers('browser_webrtc_offer')).toHaveLength(1)
  const [input] = socket.offers('browser_input_offer')
  const [offer] = socket.offers('browser_webrtc_offer')
  const generation = 1
  socket.publish({ type: 'browser_input_answer', session_id: 's1', sdp: 'answer',
    offer_id: input.offer_id, input_epoch: input.input_epoch, control_epoch: input.control_epoch })
  socket.publish({ type: 'browser_webrtc_answer', session_id: 's1', sdp: 'answer',
    offer_id: offer.offer_id, capture_id: capture, capture_generation: generation })
  const video = picture(socket, generation)
  const stream = video.srcObject
  const panel = video.closest('[data-input-mode="dedicated"]')
  const [peer] = Peer.instances
  const expectSameConnectionAndPicture = () => {
    expect(Socket.instances).toEqual([socket])
    expect(socket.readyState).toBe(Socket.OPEN)
    expect(Peer.instances).toEqual([peer])
    expect(peer.connectionState).toBe('connected')
    expect(peer.reliable.readyState).toBe('open')
    expect(panel).toHaveAttribute('data-input-state', 'ready')
    expect(screen.getAllByTestId('browser-live-video')).toEqual([video])
    expect(video).toBeVisible()
    expect(video.srcObject).toBe(stream)
    expect(socket.frames.filter(f => f.type === 'browser_viewport'), 'no resize request on this attachment').toEqual([])
  }
  await time() // commit the accepted input answer before passing the opening deadline
  expectSameConnectionAndPicture()
  expectNoResizeNotice('both paths established before advancing the clock')
  await time(16_000) // pass the opening deadline while both paths are healthy
  expectSameConnectionAndPicture()
  expect(video).not.toHaveAttribute('data-dimmed')
  expect(panel).not.toHaveAttribute('data-live-notice')
  expectNoResizeNotice('healthy before the page change')

  const announcedAt = Date.now()
  socket.publish({ type: 'browser_video_health', session_id: 's1', state: 'transitioning',
    ...tabOperand(tabId.a), capture_id: capture, capture_generation: generation + 1 })
  await time(14_999)
  expect(Date.now() - announcedAt).toBe(14_999)
  expectSameConnectionAndPicture()
  expect(video).toHaveAttribute('data-dimmed', 'true')
  expect(panel).not.toHaveAttribute('data-live-notice')
  expectNoResizeNotice('14,999 ms from the page announcement')

  await time(1)
  expect(Date.now() - announcedAt).toBe(15_000)
  expectSameConnectionAndPicture()
  expect(video).toHaveAttribute('data-dimmed', 'true')
  expectResizeP3('15,000 ms from the page announcement without a viewport request')
  expect(screen.getByText(disconnected)).toBeVisible()
  return { socket, attach, panel, video, generation, expectSameConnectionAndPicture }
}

it('offers a fresh connection after 15 seconds without the new page picture, even without a resize', async () => {
  const { socket, attach } = await waitForMissingPagePictureNotice()
  fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
  expect(Socket.instances).toHaveLength(2)
  expect(socket.readyState).toBe(3)
  expect(socket.frames.filter(f => f.type === 'browser_attach')).toEqual([attach])
  const replacement = Socket.instances[1]
  expect(replacement).not.toBe(socket)
  expect(replacement.frames).toEqual([])
  act(() => replacement.onopen?.())
  expect(replacement.frames).toEqual([attach])
})

// #2334 §2 P3 / architect 02:15Z: once picture and input both work,
// the connection notice and its action disappear without a click.
it('clears the connection message and Retry when the new page picture arrives on its own', async () => {
  const { socket, attach, panel, video, generation, expectSameConnectionAndPicture } = await waitForMissingPagePictureNotice()
  await time(1_000)
  const nextGeneration = generation + 1
  const marker = 100 * nextGeneration
  socket.publish({ type: 'browser_video_health', session_id: 's1', state: 'recovered',
    ...tabOperand(tabId.a), capture_id: capture, capture_generation: nextGeneration, rtp_timestamp: marker,
    css_width: size.width, css_height: size.height })
  expectResizeP3('the new picture has been announced but not presented')
  expect(video).toHaveAttribute('data-dimmed', 'true')
  act(() => emitBrowserFrame(video, { rtpTimestamp: marker, expectedDisplayTime: performance.now() }))
  expectSameConnectionAndPicture()
  expect(video, 'the confirmed new page picture is no longer dimmed').not.toHaveAttribute('data-dimmed')
  expectNoResizeNotice('after the new page picture is confirmed without pressing Retry')
  expect(panel).not.toHaveAttribute('data-live-notice')
  expect(socket.frames.filter(f => f.type === 'browser_attach')).toEqual([attach])
})

// #2334 §2 kept messages / architect 23:19Z: this status is not a lost live view.
it('shows the other-viewer status error without P3 while the picture is running', async () => {
  const s = await setup()
  const message = 'Another viewer is driving this browser, so the shared tab keeps their window size. ' +
    'The picture will fit your panel once they release control.'
  expect(screen.queryAllByText(message)).toEqual([])
  const errorAt = Date.now()
  s.socket.publish({ type: 'browser_status', state: 'error', session_id: 's1', message })
  for (const elapsed of [0, 15_000, 20_000]) {
    await time(errorAt + elapsed - Date.now())
    expect(Date.now() - errorAt).toBe(elapsed)
    expect(screen.getAllByText(message), `${elapsed} ms: the exact status is shown once`).toHaveLength(1)
    expect(screen.getByText(message)).toBeVisible()
    expect(screen.queryAllByText(disconnected), `${elapsed} ms: a status error is not P3`).toEqual([])
    expect(screen.getAllByTestId('browser-live-video')).toEqual([s.video])
    expect(s.video).toBeVisible()
    expect(s.video).not.toHaveAttribute('data-dimmed')
  }
})

// #2334 §2 one clock/current picture (291, 298, 304), architect 23:19Z.
it('keeps the picture dimmed and the first resize deadline when only an older generation is presented', async () => {
  const s = await setup()
  await requestChangedViewport(s)
  const first = announceResizeGeneration(s, 2)
  s.socket.publish({ type: 'browser_video_health', session_id: 's1', state: 'recovered',
    ...tabOperand(tabId.a), capture_id: capture, capture_generation: 2, rtp_timestamp: 200,
    css_width: requestedResize.width, css_height: requestedResize.height,
  }) // bind the old RTP boundary, but do not present its picture yet
  await time(2_000)
  const newest = announceResizeGeneration(s, 3, measuredResize)
  s.socket.publish({ type: 'browser_video_health', session_id: 's1', state: 'recovered',
    ...tabOperand(tabId.a), capture_id: capture, capture_generation: 3, rtp_timestamp: 300,
    css_width: measuredResize.width, css_height: measuredResize.height,
  }) // the gateway knows the new boundary; the browser will never present it
  expect(newest - first).toBe(2_000)
  await time(2_000)
  expect(s.video, 'missing newest picture is dimmed before the old callback').toHaveAttribute('data-dimmed', 'true')
  const nextFrame = vi.spyOn(s.video, 'requestVideoFrameCallback')
  act(() => emitBrowserFrame(s.video, { rtpTimestamp: 200, expectedDisplayTime: performance.now() }))
  expect(nextFrame, 'the native callback was consumed and subscribed to the next frame').toHaveBeenCalledTimes(1)
  expect(screen.getAllByTestId('browser-live-video')).toEqual([s.video])
  expect(s.video, 'presentation of generation 2 must not undim while generation 3 is unconfirmed').toHaveAttribute('data-dimmed', 'true')
  await time(first + 14_999 - Date.now())
  expect(Date.now() - first).toBe(14_999)
  expectNoResizeNotice('14,999 ms from the first announcement despite the older picture')
  expect(s.video).toHaveAttribute('data-dimmed', 'true')
  await time(1)
  expect(Date.now() - first).toBe(15_000)
  expect(Date.now() - newest).toBe(13_000)
  expectResizeP3('15,000 ms from the first announcement despite the older picture')
  expect(s.video).toHaveAttribute('data-dimmed', 'true')
})

// #2334 Q10 and architect 28 Dec 00:00Z: accepting an answer and
// deciding which picture to show are two independent operations.
class NativeMediaPeer extends Peer {
  iceConnectionState: RTCIceConnectionState = 'new'
  oniceconnectionstatechange?: () => void
  ontrack?: (event: RTCTrackEvent) => void
  addTransceiver() {}
  override setRemoteDescription = vi.fn<(description?: RTCSessionDescriptionInit) => Promise<void>>(async () => {})
  presentStream(id: string) {
    const track = { kind: 'video', readyState: 'live', muted: false }
    const audio: MediaStreamTrack[] = []
    const stream = { id, getVideoTracks: () => [track], getAudioTracks: () => [...audio],
      addTrack: (next: MediaStreamTrack) => audio.push(next) } as unknown as MediaStream
    act(() => {
      this.iceConnectionState = 'connected'
      this.oniceconnectionstatechange?.()
      this.ontrack?.({ streams: [stream], track } as unknown as RTCTrackEvent)
    })
    return stream
  }
}

async function checkNewerPictureAfterOfferAnswer(order: 'health-first' | 'answer-first' | 'first-opening') {
  const firstOpening = order === 'first-opening'
  const openedAt = Date.now()
  let startBoundOffer: (() => void) | undefined
  observeRealMediaStart = (session, send) => {
    // Q10 leaves panel starts unbound. For A/B only, supply a numbered
    // offer using the real session API and the panel's real WS sender.
    startBoundOffer = () => {
      session.stop()
      session.start(send, { captureId: capture, generation: 4 })
    }
  }
  vi.stubGlobal('RTCPeerConnection', NativeMediaPeer)
  try {
    render(<BrowserLiveView sessionId="s1" agentId="a1" />)
    const [socket] = Socket.instances
    act(() => socket.onopen?.())
    socket.publish({ type: 'browser_status', state: 'attached' })
    socket.publish({ type: 'browser_tabs', session_id: 's1', active_index: 0, tabs: sharedTabs })
    socket.publish({ type: 'browser_webrtc_state', available: true })
    await time(1)
    const [input] = socket.offers('browser_input_offer')
    socket.publish({ type: 'browser_input_answer', session_id: 's1', sdp: 'input answer',
      offer_id: input.offer_id, input_epoch: input.input_epoch, control_epoch: input.control_epoch })
    const firstOffers = socket.offers('browser_webrtc_offer')
    expect(firstOffers, 'one first media offer').toHaveLength(1)
    const [firstOffer] = firstOffers
    expect(firstOffer).not.toHaveProperty('capture_id')
    expect(firstOffer).not.toHaveProperty('capture_generation')
    const publishAnswer = (offer: Record<string, unknown>, generation: number, sdp: string) => {
      socket.publish({ type: 'browser_webrtc_answer', session_id: 's1', sdp, offer_id: offer.offer_id,
        capture_id: capture, capture_generation: generation })
    }
    const getMediaPeer = () => {
      const peer = Peer.instances.filter(p => p instanceof NativeMediaPeer && p.ontrack).at(-1)
      if (!(peer instanceof NativeMediaPeer)) throw new Error('test fixture expected a native media receiver')
      return peer
    }
    let previousVideo: HTMLVideoElement | undefined
    if (!firstOpening) {
      publishAnswer(firstOffer, 3, 'previous picture answer')
      await time()
      const firstStream = getMediaPeer().presentStream('picture 3 stream')
      previousVideo = picture(socket, 3)
      expect(previousVideo.srcObject).toBe(firstStream)
      expect(previousVideo).not.toHaveAttribute('data-dimmed')
      expect(screen.queryAllByTestId('browser-live-waiting-overlay')).toEqual([])
      if (!startBoundOffer) throw new Error('test fixture did not observe the media offer sender')
      act(startBoundOffer)
      await time()
    }

    const offers = socket.offers('browser_webrtc_offer')
    expect(offers, 'only the arranged current offer is pending').toHaveLength(firstOpening ? 1 : 2)
    const currentOffer = offers.at(-1)!
    const peer = getMediaPeer()
    if (!firstOpening) {
      expect(currentOffer).toMatchObject({ offer_id: 2, capture_id: capture, capture_generation: 4 })
    }
    const announcementAt = Date.now()
    const announce6 = () => socket.publish({ type: 'browser_video_health', session_id: 's1', state: 'recovered',
      ...tabOperand(tabId.a), capture_id: capture, capture_generation: 6, rtp_timestamp: 600, css_width: size.width, css_height: size.height })
    if (order !== 'answer-first') announce6()
    if (!firstOpening) {
      publishAnswer(currentOffer, 6, 'wrong answer for the numbered offer')
      await time()
      expect(peer.setRemoteDescription.mock.calls, 'answer 6 cannot set up an offer that named 4').toEqual([])
    }
    expect(peer.setRemoteDescription.mock.calls, 'no accepted answer before delivery of answer 4').toEqual([])
    publishAnswer(currentOffer, 4, 'matching answer for the current offer')
    await time()
    expect(peer.setRemoteDescription.mock.calls, 'answer 4 sets up this offer even if the picture will be 6').toEqual([
      [{ type: 'answer', sdp: 'matching answer for the current offer' }],
    ])
    if (order === 'answer-first') announce6()
    const stream = peer.presentStream('answered peer delivers picture 6')
    const video = screen.getByTestId<HTMLVideoElement>('browser-live-video')
    expect(video.srcObject, 'the answered peer supplies the panel picture').toBe(stream)
    fireEvent.loadedMetadata(video)
    if (previousVideo) {
      expect(video).toBe(previousVideo)
      await time(2_000)
      expect(video, 'the old picture stays dimmed until the new picture is actually presented').toHaveAttribute('data-dimmed', 'true')
    } else {
      expect(screen.getAllByTestId('browser-live-waiting-overlay')).toHaveLength(1)
      await time(1_000)
    }

    // Do not announce 6 again after the answer. Present only its picture;
    // there is no generation-4 frame or boundary to rescue a panel waiting for 4.
    act(() => emitBrowserFrame(video, { rtpTimestamp: 600, expectedDisplayTime: performance.now() }))
    expect(Date.now() - openedAt).toBe(firstOpening ? 1_001 : 2_001)
    expect(video).toBeVisible()
    expect(video, 'picture 6 clears dimming without ever presenting picture 4').not.toHaveAttribute('data-dimmed')
    expect(screen.queryAllByTestId('browser-live-waiting-overlay')).toEqual([])
    expectNoResizeNotice('as soon as picture 6 is presented')
    const checkpoints = firstOpening ? [15_000, 30_000] : [15_000, 20_000]
    for (const elapsed of checkpoints) {
      await time(announcementAt + elapsed - Date.now())
      expectNoResizeNotice(`${elapsed} ms after the announcement, without picture 4`)
      expect(screen.queryAllByTestId('browser-live-waiting-overlay')).toEqual([])
      expect(video).not.toHaveAttribute('data-dimmed')
      expect(socket.offers('browser_webrtc_offer'), 'no extra offer while picture 6 is working').toEqual(offers)
    }
  } finally {
    cleanup()
    observeRealMediaStart = undefined
  }
}

it('shows the newer picture when the older offer is answered after the announcement', async () => {
  await checkNewerPictureAfterOfferAnswer('health-first')
})

it('shows the newer picture when the older offer is answered before the announcement', async () => {
  await checkNewerPictureAfterOfferAnswer('answer-first')
})

it('shows the newer picture on first opening when its announcement comes before the answer', async () => {
  await checkNewerPictureAfterOfferAnswer('first-opening')
})

// #2334 M5 / CA 18:10Z: a discarded *video offer* says nothing about audio
// on the live video. An ordinary state change afterward is the control.
it('preserves available and unmuted audio when a different video offer is superseded', async () => {
  const s = await setup()
  fireEvent.click(screen.getByRole('button', { name: 'Unmute audio' }))
  expect(s.video.muted).toBe(false)
  expect(screen.getByRole('button', { name: 'Mute audio' })).toBeVisible()
  s.socket.publish({ type: 'browser_webrtc_state', available: true, reason: 'offer_superseded', offer_id: 2 })
  expect(screen.getByRole('button', { name: 'Mute audio' })).toBeVisible()
  expect(s.video.muted).toBe(false)
  s.socket.publish({ type: 'browser_webrtc_state', available: true })
  expect(screen.getByRole('button', { name: 'Mute audio' })).toBeVisible()
  expect(screen.getByRole('button', { name: 'Mute audio' })).toHaveAttribute('aria-pressed', 'true')
  expect(s.video.muted).toBe(false)
})

// Sound coverage uses the real signaling and WebRTC session code. Socket,
// peer and compositor notifications are supplied at native-browser boundaries.
function mountSoundPanel() {
  observeRealMediaStart = () => {}
  vi.stubGlobal('RTCPeerConnection', NativeMediaPeer)
  render(<BrowserLiveView sessionId="s1" agentId="a1" />)
  return Socket.instances[0]
}

async function admitSoundPanel(socket: Socket) {
  act(() => socket.onopen?.())
  socket.publish({ type: 'browser_status', state: 'attached' })
  socket.publish({ type: 'browser_webrtc_state', available: true })
  await time(1)
  const offers = socket.offers('browser_input_offer')
  expect(offers, 'the signaling attachment gets its own input offer').toHaveLength(1)
  const [input] = offers
  socket.publish({ type: 'browser_input_answer', session_id: 's1', sdp: 'input answer',
    offer_id: input.offer_id, input_epoch: input.input_epoch, control_epoch: input.control_epoch })
  await time()
}

function announceSoundPicture(socket: Socket, id: string, generation: number) {
  socket.publish({ type: 'browser_video_health', session_id: 's1', state: 'recovered', capture_id: id,
    capture_generation: generation, rtp_timestamp: generation * 100, css_width: size.width, css_height: size.height })
}

function presentSoundPicture(generation: number) {
  const video = screen.getByTestId<HTMLVideoElement>('browser-live-video')
  Object.defineProperties(video, {
    videoWidth: { value: size.width, configurable: true },
    videoHeight: { value: size.height, configurable: true },
  })
  fireEvent.loadedMetadata(video)
  act(() => emitBrowserFrame(video, { rtpTimestamp: generation * 100, expectedDisplayTime: performance.now() }))
  expect(video, 'the live picture is visible').toBeVisible()
  expect(screen.queryByTestId('browser-live-waiting-overlay'), 'the compositor presented the live picture').not.toBeInTheDocument()
  return video
}

async function answerSoundPicture(socket: Socket, id: string, generation: number, expectedOffers: number) {
  const offers = socket.offers('browser_webrtc_offer')
  expect(offers, 'the current signaling attachment has the expected number of video offers').toHaveLength(expectedOffers)
  const offer = offers.at(-1)!
  socket.publish({ type: 'browser_webrtc_answer', session_id: 's1', sdp: 'video answer', offer_id: offer.offer_id,
    capture_id: id, capture_generation: generation })
  await time()
  const peer = Peer.instances.filter(p => p instanceof NativeMediaPeer && p.ontrack).at(-1)
  if (!(peer instanceof NativeMediaPeer)) throw new Error('test fixture expected a native media receiver')
  const stream = peer.presentStream(`sound-panel picture ${id}:${generation}`)
  announceSoundPicture(socket, id, generation)
  const video = presentSoundPicture(generation)
  expect(video.srcObject, 'the picture belongs to the answered peer').toBe(stream)
  return video
}

function switchSoundPanelTab(socket: Socket) {
  const tabs = [tabFixture(tabId.a, { title: 'Tone A' }), tabFixture(tabId.b, { title: 'Tone B' })]
  socket.publish({ type: 'browser_tabs', session_id: 's1', active_index: 0, tabs })
  fireEvent.click(screen.getByTestId(tabButtonId(tabId.b)))
  const commands = socket.frames.filter(f => f.type === 'browser_tab_action')
  expect(commands).toHaveLength(1)
  const [command] = commands
  expect(command).toMatchObject({ session_id: 's1', agent_id: 'a1', action: 'switch', ...tabOperand(tabId.b) })
  acknowledge(socket, command, 2)
  socket.publish({ type: 'browser_tabs', session_id: 's1', active_index: 1, tabs })
  expect(screen.getByTestId(tabButtonId(tabId.b))).toHaveAttribute('aria-pressed', 'true')
  announceSoundPicture(socket, capture, 2)
  return presentSoundPicture(2)
}

async function reconnectSoundPanel(socket: Socket) {
  const before = Socket.instances.length
  const transport = socket as Socket & { onclose: (event: CloseEvent) => void }
  act(() => {
    transport.readyState = 3
    transport.onclose(new CloseEvent('close', { code: 1006 }))
  })
  await time(1_000)
  expect(Socket.instances, 'signaling really reconnected without remounting the panel').toHaveLength(before + 1)
  return Socket.instances[before]
}

it('S2: keeps the sound control with the live picture without any audio state hints', async () => {
  const socket = mountSoundPanel()
  const checkControl = (checkpoint: string) => {
    expect(screen.getByTestId('browser-live-video'), `${checkpoint}: picture remains visible`).toBeVisible()
    expect.soft(screen.queryByTestId('browser-live-mute-toggle'), `S2: ${checkpoint}: mute control remains visible`).toBeVisible()
  }
  try {
    await admitSoundPanel(socket)
    const video = await answerSoundPicture(socket, capture, 1, 1)
    checkControl('first presented picture')
    socket.publish({ type: 'browser_webrtc_state', available: true, active: true })
    checkControl('later state without audio')
    expect(switchSoundPanelTab(socket)).toBe(video)
    checkControl('after switching tabs and presenting the new picture')

    const replaced = 'b'.repeat(64)
    announceSoundPicture(socket, replaced, 1)
    await time()
    socket.publish({ type: 'browser_webrtc_state', available: true, reason: 'offer_superseded', offer_id: 1 })
    checkControl('while the old offer is superseded and the last picture stays')
    await answerSoundPicture(socket, replaced, 1, 2)
    checkControl('after the replacement offer presents its picture')

    const replacementSocket = await reconnectSoundPanel(socket)
    checkControl('while signaling reconnects and the last picture stays')
    await admitSoundPanel(replacementSocket)
    const reconnected = await answerSoundPicture(replacementSocket, replaced, 1, 1)
    checkControl('after the reconnected picture is presented')

    const message = 'Another viewer is driving this browser, so the shared tab keeps their window size. ' +
      'The picture will fit your panel once they release control.'
    const stream = reconnected.srcObject
    replacementSocket.publish({ type: 'browser_status', state: 'error', session_id: 's1', message })
    expect(screen.getByText(message)).toBeVisible()
    expect(reconnected.srcObject, 'the status error did not remove the picture').toBe(stream)
    checkControl('after an error that leaves the live picture')
  } finally {
    cleanup()
    observeRealMediaStart = undefined
  }
})

it('S4: one unmute survives a tab switch, a new stream and signaling reconnect on the open panel', async () => {
  const socket = mountSoundPanel()
  try {
    await admitSoundPanel(socket)
    const video = await answerSoundPicture(socket, capture, 1, 1)
    expect(video.muted, 'S4 step 1 (initial picture): video starts muted').toBe(true)
    const toggle = screen.queryByTestId('browser-live-mute-toggle')
    if (!toggle) throw new Error('S4 step 2 (one click): no sound control to unmute the first presented picture')
    fireEvent.click(toggle)
    expect(video.muted, 'S4 step 2 (one click): the actual video element unmutes').toBe(false)
    expect(switchSoundPanelTab(socket).muted, 'S4 step 3 (tab switch): video stays unmuted').toBe(false)

    const priorStream = video.srcObject
    const changed = 'c'.repeat(64)
    announceSoundPicture(socket, changed, 1)
    await time()
    const newVideo = await answerSoundPicture(socket, changed, 1, 2)
    expect(newVideo.srcObject, 'S4 step 4 (new stream): the replacement is a different stream').not.toBe(priorStream)
    expect(newVideo.muted, 'S4 step 4 (new stream): video stays unmuted').toBe(false)

    const replacement = await reconnectSoundPanel(socket)
    await admitSoundPanel(replacement)
    const reconnected = await answerSoundPicture(replacement, changed, 1, 1)
    expect(reconnected.muted, 'S4 step 5 (reconnect without remount): video stays unmuted').toBe(false)
  } finally {
    cleanup()
    observeRealMediaStart = undefined
  }
})

it('T8: keeps the sound control when restarted capture presents video before its audio', async () => {
  const socket = mountSoundPanel()
  try {
    await admitSoundPanel(socket)
    const original = await answerSoundPicture(socket, capture, 1, 1)
    const first = original.srcObject
    const restartedCapture = 'd'.repeat(64)
    announceSoundPicture(socket, restartedCapture, 1)
    await time()
    const video = await answerSoundPicture(socket, restartedCapture, 1, 2)
    const stream = video.srcObject as MediaStream
    expect(stream, 'T8 replacement has its own live stream').not.toBe(first)
    expect(stream.getAudioTracks(), 'T8 replacement answer has produced picture but no audio event yet').toEqual([])
    const peer = Peer.instances.filter(p => p instanceof NativeMediaPeer && p.ontrack).at(-1)
    if (!(peer instanceof NativeMediaPeer)) throw new Error('T8 fixture: no native media peer for the replacement answer')
    const toggle = () => screen.queryByTestId('browser-live-mute-toggle')
    const checkpoint = (name: string) => {
      expect(video, `T8 ${name}: replacement picture remains visible`).toBeVisible()
      expect(video.srcObject, `T8 ${name}: still attached to the same replacement stream`).toBe(stream)
      expect.soft(toggle(), `T8 ${name}: the sound control remains visible`).toBeVisible()
    }
    checkpoint('first replacement picture without audio')
    await time(3_000)
    expect(stream.getAudioTracks(), 'T8 replacement still has no audio after the old two-second grace').toEqual([])
    checkpoint('three seconds after replacement picture without audio')
    const audio = { kind: 'audio', readyState: 'live', muted: false, id: 'late-replacement-audio' } as MediaStreamTrack
    stream.addTrack(audio)
    act(() => peer.ontrack?.({ streams: [stream], track: audio } as unknown as RTCTrackEvent))
    await time()
    expect(stream.getAudioTracks(), 'T8 late audio arrives on the same replacement stream').toEqual([audio])
    expect(socket.offers('browser_webrtc_offer'), 'T8 late audio must not require another offer').toHaveLength(2)
    checkpoint('late audio on the same stream')
  } finally {
    cleanup()
    observeRealMediaStart = undefined
  }
})

it('keeps the requested sound on when one stream must play muted and restores it on the next', async () => {
  const refusedCapture = 'e'.repeat(64)
  const allowedCapture = 'f'.repeat(64)
  const refusedID = `sound-panel picture ${refusedCapture}:1`
  const allowedID = `sound-panel picture ${allowedCapture}:1`
  const playback: { stream: string; muted: boolean; accepted: boolean }[] = []
  let rejectAudiblePlayback: (() => void) | undefined
  vi.spyOn(HTMLMediaElement.prototype, 'play').mockImplementation(function (this: HTMLMediaElement) {
    const stream = (this.srcObject as MediaStream | null)?.id ?? ''
    const accepted = stream !== refusedID || this.muted
    playback.push({ stream, muted: this.muted, accepted })
    if (accepted) return Promise.resolve()
    return new Promise<void>((_, reject) => {
      rejectAudiblePlayback = () => reject(new DOMException('autoplay with sound refused', 'NotAllowedError'))
    })
  })
  const socket = mountSoundPanel()
  try {
    await admitSoundPanel(socket)
    const first = await answerSoundPicture(socket, capture, 1, 1)
    const firstStream = first.srcObject
    fireEvent.click(screen.getByRole('button', { name: 'Unmute audio' }))
    await time()
    expect(first.muted, 'the single click enables sound on the original picture').toBe(false)
    expect(screen.getByRole('button', { name: 'Mute audio' })).toHaveAttribute('aria-pressed', 'true')

    announceSoundPicture(socket, refusedCapture, 1)
    await time()
    const muted = await answerSoundPicture(socket, refusedCapture, 1, 2)
    const refuse = rejectAudiblePlayback
    if (!refuse) throw new Error('browser fixture: the replacement stream did not request audible playback')
    await act(async () => { refuse() })
    expect(muted.srcObject, 'browser policy was exercised on a distinct replacement stream').not.toBe(firstStream)
    const refusedStream = muted.srcObject
    const attempts = playback.filter(({ stream }) => stream === refusedID)
    expect(attempts[0], 'browser rejected the requested audible playback for this stream').toEqual({ stream: refusedID, muted: false, accepted: false })
    expect(attempts.slice(1), 'the browser accepted a muted retry on the same stream').toContainEqual({ stream: refusedID, muted: true, accepted: true })
    expect(muted.muted, 'the video really is muted during the refusal').toBe(true)
    expect(screen.getByRole('button', { name: 'Unmute audio' })).toHaveAttribute('aria-pressed', 'false')
    expect(presentSoundPicture(1).srcObject, 'the refused stream still presents its picture after fallback').toBe(refusedStream)

    announceSoundPicture(socket, allowedCapture, 1)
    await time()
    const next = await answerSoundPicture(socket, allowedCapture, 1, 3)
    await time()
    expect(next.srcObject, 'the next picture comes from a replacement for the refused stream').not.toBe(refusedStream)
    expect.soft(next.muted, 'the next stream restores the requested sound without another click').toBe(false)
    expect.soft(playback, 'the browser accepted audible playback for the next stream').toContainEqual({ stream: allowedID, muted: false, accepted: true })
    expect(screen.getByTestId('browser-live-mute-toggle'), 'the sound symbol reports playback is unmuted').toHaveAccessibleName('Mute audio')
  } finally {
    cleanup()
    observeRealMediaStart = undefined
  }
})

const sharedTabs = [tabFixture(tabId.a, { title: 'Page A', url: 'https://example.com/a' }),
  tabFixture(tabId.b, { title: 'Page B', url: 'https://example.com/b' })]

function announceActiveTab(s: View, index: number) {
  s.socket.publish({ type: 'browser_tabs', session_id: 's1', active_index: index, tabs: sharedTabs })
  expect(screen.getByTestId(tabButtonId(sharedTabs[index].id))).toHaveAttribute('aria-pressed', 'true')
}

it.each(['switch', 'close'] as const)('sends the clicked tab ID for %s after a preceding tab disappears, even with duplicate titles', async action => {
  const s = await setup()
  const first = tabFixture(tabId.a, { title: 'Preceding tab' })
  const left = tabFixture(tabId.b, { title: 'Duplicate title' })
  const right = tabFixture(tabId.c, { title: 'Duplicate title' })
  s.socket.publish({ type: 'browser_tabs', session_id: 's1', active_index: 1, tabs: [first, left, right] })
  expect(screen.getByTestId(tabButtonId(left.id))).toHaveAttribute('aria-pressed', 'true')
  s.socket.publish({ type: 'browser_tabs', session_id: 's1', active_index: 0, tabs: [left, right] })
  expect(screen.queryByTestId(tabButtonId(first.id))).not.toBeInTheDocument()
  expect(screen.getByTestId(tabButtonId(left.id))).toHaveAttribute('aria-pressed', 'true')
  expect(screen.getByTestId(tabButtonId(right.id))).toHaveAttribute('aria-pressed', 'false')
  expect(screen.getAllByRole('button', { name: 'Duplicate title' })).toHaveLength(2)

  const button = action === 'switch' ? tabButtonId(right.id) : tabCloseButtonId(right.id)
  fireEvent.click(screen.getByTestId(button))
  const commands = s.socket.frames.filter(f => f.type === 'browser_tab_action')
  expect(commands, 'one wire action targets the clicked identity, not its title or list position').toEqual([
    { type: 'browser_tab_action', session_id: 's1', agent_id: 'a1', action, ...tabOperand(right.id),
      input_epoch: s.inputEpoch, control_epoch: expect.any(Number) },
  ])
})

async function openNoticeViews(two = false) {
  vi.stubGlobal('matchMedia', (media: string) => ({
    matches: media.includes('min-width'), media, onchange: null,
    addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {}, dispatchEvent: () => false,
  }))
  const root = createRootRoute({ component: AppShell })
  const labels = two ? ['First live view', 'Second live view'] : ['First live view']
  const route = createRoute({ getParentRoute: () => root, path: '/', component: () => <>
    {labels.map(label => <section key={label} aria-label={label}><BrowserLiveView sessionId="s1" agentId="a1" /></section>)}
  </> })
  const router = createRouter({ routeTree: root.addChildren([route]), history: createMemoryHistory({ initialEntries: ['/'] }) })
  await act(async () => { await router.load() })
  render(<QueryClientProvider client={queryClient}><RouterProvider router={router} /></QueryClientProvider>)
  const browserSockets = Socket.instances.filter(socket => new URL(socket.url).pathname === '/api/v1/browser/ws')
  expect(browserSockets, 'one browser socket per view, excluding the shell chat socket').toHaveLength(labels.length)
  const views = []
  for (const [index, label] of labels.entries()) {
    const region = screen.getByRole('region', { name: label })
    views.push({ ...await open(browserSockets[index], true, true, region), region })
  }
  return views
}

async function openNoticeView() {
  const [view] = await openNoticeViews()
  return view
}

it.each(['switch', 'close'] as const)('shows a stale %s refusal without switching or closing a surviving tab', async action => {
  const s = await openNoticeView()
  const current = tabFixture(tabId.a, { title: 'Current page' })
  const gone = tabFixture(tabId.b, { title: 'Same title' })
  const other = tabFixture(tabId.c, { title: 'Same title' })
  const publish = (tabs: ReturnType<typeof tabFixture>[]) => s.socket.publish({
    type: 'browser_tabs', session_id: 's1', active_index: 0, tabs,
  })
  publish([current, gone, other])
  expect(screen.queryByText('That tab is no longer open.')).not.toBeInTheDocument()
  fireEvent.click(screen.getByTestId(action === 'switch' ? tabButtonId(gone.id) : tabCloseButtonId(gone.id)))
  const commands = () => s.socket.frames.filter(f => f.type === 'browser_tab_action')
  expect(commands().map(f => [f.action, f.tab_id])).toEqual([[action, gone.id]])

  // Another actor closes the target; the old slot now belongs to the survivor.
  publish([current, other])
  const [command] = commands()
  s.socket.publish({ type: 'browser_input_control_ack', session_id: 's1', ok: false,
    input_epoch: command.input_epoch, control_epoch: command.control_epoch })
  s.socket.publish({ type: 'browser_status', state: 'error', session_id: 's1', operation_only: true,
    message: 'That tab is no longer open.' })
  await time(100)
  expect(screen.getAllByText('That tab is no longer open.')).toHaveLength(1)
  expect(screen.getByText('That tab is no longer open.')).toBeVisible()
  expect(commands().map(f => [f.action, f.tab_id]), 'the refusal must not retry against the old list position').toEqual([[action, gone.id]])
  expect(screen.getByTestId(tabButtonId(current.id))).toHaveAttribute('aria-pressed', 'true')
  expect(screen.getByTestId(tabButtonId(other.id))).toHaveAttribute('aria-pressed', 'false')
  expect(screen.queryByTestId(tabButtonId(gone.id))).not.toBeInTheDocument()
})

it.each(['panel first', 'server first'] as const)('shows one notice for the same lost click when both reports arrive (%s)', async order => {
  const s = await openNoticeView()
  announceActiveTab(s, 0)
  reachRound(s, 3)
  const refusal = {
    type: 'browser_status', state: 'error', session_id: 's1', operation_only: true,
    message: 'browser input failed: browser live: the tab changed at that moment, so your last click or key may not have arrived; look at the page and do it again if it is still needed',
  }
  pointer(s.frame, 'down'); pointer(s.frame, 'up')
  const sent = () => s.peer.reliable.sent.map(f => [f.kind, f.control_epoch, f.reliable_seq])
  expect(sent(), 'one click was sent to the old tab before it changed').toEqual([['mouse_down', 3, 1], ['mouse_up', 3, 2]])
  announceActiveTab(s, 1)
  expect(screen.queryAllByText(loss)).toHaveLength(0)
  expect(screen.queryAllByRole('alert')).toHaveLength(0)

  const panelNotice = () => report(s, 3, 2, true) // same click’s reliable input sequence
  const serverNotice = () => s.socket.publish(refusal)
  if (order === 'panel first') {
    panelNotice()
    expect(screen.getByText(loss)).toBeVisible()
    serverNotice()
  } else {
    serverNotice()
    expect(screen.getByRole('alert')).toBeVisible()
    panelNotice()
  }
  const notices = [...screen.queryAllByTestId('browser-live-inputs-dropped'), ...screen.queryAllByRole('alert')]
  expect(notices, 'both deliveries of the same refused click must not yield two notices').toHaveLength(1)
  expect(notices[0]).toBeVisible()
  expect(sent(), 'neither report replays input onto the new tab').toEqual([['mouse_down', 3, 1], ['mouse_up', 3, 2]])
})

function physicalKey(target: HTMLElement, letter: string, down: boolean) {
  const send = down ? fireEvent.keyDown : fireEvent.keyUp
  send(target, { key: letter, code: `Key${letter.toUpperCase()}`, keyCode: letter.toUpperCase().charCodeAt(0) })
}

it('rejects a word across a tab change until the new picture is presented', async () => {
  const s = await setup()
  announceActiveTab(s, 0)
  const input = s.peer.reliable.sent
  physicalKey(s.frame, 'a', true)
  expect(input.map(f => [f.kind, f.key])).toEqual([['key_down', 'a']])
  const oldRound = input[0].control_epoch

  // The agent switched the tab: there is no local switch command to trigger cleanup.
  announceActiveTab(s, 1)
  const atChange = input.map(f => [f.kind, f.key, f.control_epoch])
  physicalKey(s.frame, 'b', true)
  physicalKey(s.frame, 'b', false)
  fireEvent.input(screen.getByLabelText('Remote browser text input'), { target: { value: '中' }, inputType: 'insertText', data: '中' })
  s.socket.publish({ type: 'browser_video_health', session_id: 's1', state: 'recovered',
    ...tabOperand(tabId.b), capture_id: capture, capture_generation: 2, rtp_timestamp: 200, css_width: size.width, css_height: size.height })
  act(() => emitBrowserFrame(s.video, { rtpTimestamp: 100, expectedDisplayTime: performance.now() }))
  physicalKey(s.frame, 'c', true)
  physicalKey(s.frame, 'c', false)
  physicalKey(s.frame, 'a', false)
  await time(100)
  expect(input.map(f => [f.kind, f.key, f.control_epoch]), 'drop the word and text; release only the old held key in its old round')
    .toEqual([['key_down', 'a', oldRound], ['key_up', 'a', oldRound]])
  expect(atChange, 'the tab change itself releases the old press before physical keyup').toEqual([
    ['key_down', 'a', oldRound], ['key_up', 'a', oldRound],
  ])
  expect(screen.getByText(newTabLoss)).toBeVisible()

  act(() => emitBrowserFrame(s.video, { rtpTimestamp: 200, expectedDisplayTime: performance.now() }))
  physicalKey(s.frame, 'd', true)
  physicalKey(s.frame, 'd', false)
  await time(100)
  expect(input.map(f => [f.kind, f.key]), 'only an input made with the new picture visible can reach the new page')
    .toEqual([['key_down', 'a'], ['key_up', 'a'], ['key_down', 'd'], ['key_up', 'd']])
})

it('notices a standalone paste dropped during a tab change and never replays it', async () => {
  const s = await openNoticeView()
  announceActiveTab(s, 0)
  const sink = screen.getByRole('textbox', { name: 'Remote browser text input' })
  const text = () => s.peer.reliable.sent.map(f => [f.kind, f.text])
  act(() => sink.focus())
  const paste = (value: string) => fireEvent.paste(sink, { clipboardData: { getData: () => value } })
  paste('old tab')
  await time()
  expect(text(), 'the paste fixture reaches the old page').toEqual([['text', 'old tab']])
  // The old positive control is delivered normally; leaving it unacknowledged
  // would fail the connection watchdog during the longer no-replay observation.
  const [delivered] = s.peer.reliable.sent
  s.peer.reliable.receive(serverReport({ type: 'browser_input_finished', input_epoch: s.inputEpoch,
    control_epoch: delivered.control_epoch!, finished_through_seq: delivered.reliable_seq! }))

  announceActiveTab(s, 1)
  act(() => sink.focus())
  expect(s.frame.closest('[data-input-mode="dedicated"]')).toHaveAttribute('data-input-blocked-by', 'new-tab-not-shown')
  expect(lossNotices(), 'a tab change by itself does not produce a loss notice').toEqual([])
  paste('during wait')
  await time()
  expectOneLostInputNotice('standalone paste', newTabLoss)
  expect(text(), 'paste during the picture wait never goes out').toEqual([['text', 'old tab']])
  expect(s.peer.hover.sent).toEqual([])
  expect(s.socket.frames.filter(f => f.type === 'browser_input')).toEqual([])

  picture(s.socket, 2, size, tabId.b)
  await time(10_001)
  expect(text(), 'the dropped paste is not replayed after B is shown').toEqual([['text', 'old tab']])
  paste('new tab')
  await time()
  expect(text(), 'only the fresh paste reaches the new tab').toEqual([['text', 'old tab'], ['text', 'new tab']])
  expect(tabInput(s)).toEqual([['text', tabId.a, 'old tab'], ['text', tabId.b, 'new tab']])
  expect(s.peer.hover.sent).toEqual([])
  expect(s.socket.frames.filter(f => f.type === 'browser_input')).toEqual([])
})

it.each(['agent', 'viewer'] as const)('drops clicks across a tab change along with drags and wheel, and never replays them (%s)', async source => {
  const s = await setup()
  announceActiveTab(s, 0)
  const input = s.peer.reliable.sent
  pointer(s.frame, 'down')
  expect(input.map(f => f.kind)).toEqual(['mouse_down'])
  const oldRound = input[0].control_epoch
  if (source === 'viewer') fireEvent.click(screen.getByTestId(tabButtonId(tabId.b)))
  const commands = s.socket.frames.filter(f => f.type === 'browser_tab_action')
  expect(commands).toEqual(source === 'viewer' ? [expect.objectContaining({ action: 'switch', ...tabOperand(tabId.b) })] : [])
  // An agent-driven change has no local command or ACK to block the click.
  announceActiveTab(s, 1)
  const atChange = input.map(f => [f.kind, f.control_epoch])
  if (source === 'viewer') acknowledge(s.socket, commands[0], 2)
  pointer(s.frame, 'down', 80, 90)
  pointer(s.frame, 'up', 80, 90)
  pointer(s.frame, 'down', 90, 100)
  pointer(s.frame, 'move', 100, 110)
  pointer(s.frame, 'up', 100, 110)
  fireEvent.wheel(s.frame, { clientX: 80, clientY: 90, deltaY: 120 })
  await time(100)
  expect(input.map(f => f.kind), 'only the old press and its release went out before a new picture')
    .toEqual(['mouse_down', 'mouse_up'])
  expect(atChange, 'the tab changed only after the release was sent in the old round').toEqual([
    ['mouse_down', oldRound], ['mouse_up', oldRound],
  ])
  expect(s.peer.hover.sent, 'the intervening wheel sends nothing').toEqual([])
  expect(s.socket.frames.filter(f => f.type === 'browser_input'), 'the intervening wheel sends nothing').toEqual([])
  expect(lossNotices(), 'no lost-input line stands while the new tab picture is unconfirmed').toEqual([])
  // The new tab's picture arrives: the boundary rejects the press made on A's picture.
  picture(s.socket, 2, size, tabId.b)
  expect(input.map(f => f.kind), 'the rejected old-picture click is never replayed onto the new tab')
    .toEqual(['mouse_down', 'mouse_up'])
  expect(s.peer.hover.sent, 'the intervening wheel is never replayed onto the new tab').toEqual([])
  expect(s.socket.frames.filter(f => f.type === 'browser_input'), 'no fallback click is replayed onto the new tab').toEqual([])
  expectOneLostInputNotice('tab change', newTabLoss)
  pointer(s.frame, 'down', 120, 130)
  pointer(s.frame, 'up', 120, 130)
  await time(100)
  expect(input.map(f => f.kind), 'the new click works and all pre-picture events stay dropped')
    .toEqual(['mouse_down', 'mouse_up', 'mouse_down', 'mouse_up'])
  expect(s.peer.hover.sent).toEqual([])
})

it('reports a tab picture that never arrives at the usual deadline and offers Retry', async () => {
  const s = await setup()
  announceActiveTab(s, 0)
  await time(16_000) // The original connection is healthy past its opening deadline.
  expect(screen.queryByText(disconnected)).not.toBeInTheDocument()
  announceActiveTab(s, 1)
  // No picture, health announcement, or resize follows the tab status.
  await time(14_999)
  expect(screen.queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument()
  await time(1)
  expect(screen.getByText(disconnected)).toBeVisible()
  expect(screen.getAllByRole('button', { name: 'Retry' })).toHaveLength(1)
})

it('disables Back, Reload and the address field until attached', async () => {
  render(<BrowserLiveView sessionId="s1" agentId="a1" />)
  const [socket] = Socket.instances
  act(() => socket.onopen?.())
  const controls = [screen.getByRole('button', { name: 'Go back' }),
    screen.getByRole('button', { name: 'Refresh page' }), screen.getByRole('textbox', { name: 'Address bar' })]
  expect(controls.map(control => (control as HTMLInputElement | HTMLButtonElement).disabled), 'open transport is not yet attached')
    .toEqual([true, true, true])
  socket.publish({ type: 'browser_status', state: 'attached' })
  for (const control of controls) expect(control).toBeEnabled()
})

async function enterText(value: string) {
  const sink = screen.getByRole('textbox', { name: 'Remote browser text input' })
  act(() => sink.focus())
  fireEvent.compositionStart(sink)
  fireEvent.compositionEnd(sink, { data: value })
  // Native composition commits after the focus transition has settled.
  await time()
}

function submitAddress(url: string) {
  const address = screen.getByRole('textbox', { name: 'Address bar' })
  fireEvent.change(address, { target: { value: url } })
  const form = address.closest('form')
  if (!form) throw new Error('test fixture expected an address form')
  fireEvent.submit(form)
  return address
}

it.each([false, true])('sends each first gesture once without an ownership request (agent working: %s)', async working => {
  const { sessionsById } = useChatStore.getState()
  act(() => useChatStore.setState({ sessionsById: {
    ...sessionsById, s1: { ...emptySessionState(), isStreaming: working },
  } }))
  try {
    const s = await setup()
    const input = s.peer.reliable.sent
    expect(s.socket.frames.filter(f => f.type === 'browser_control')).toEqual([])
    const checkpoint = s.socket.frames.length
    expect(input).toEqual([])
    pointer(s.frame, 'down'); pointer(s.frame, 'up')
    expect(input.map(f => f.kind), 'one first click').toEqual(['mouse_down', 'mouse_up'])
    physicalKey(s.frame, 'a', true); physicalKey(s.frame, 'a', false)
    expect(input.slice(2).map(f => [f.kind, f.key]), 'one first key press and physical release')
      .toEqual([['key_down', 'a'], ['key_up', 'a']])
    fireEvent.wheel(s.frame, { clientX: 20, clientY: 30, deltaY: 120 })
    await time(100)
    expect(input.slice(4).map(f => [f.kind, f.delta_y]), 'one first wheel action').toEqual([['wheel', 120]])
    await enterText('日本')
    expect(input.slice(5).map(f => [f.kind, f.text]), 'one first text commit').toEqual([['text', '日本']])
    expect(input.map(f => f.reliable_seq)).toEqual([1, 2, 3, 4, 5, 6])
    expect(s.peer.hover.sent).toEqual([])
    expect(s.socket.frames.slice(checkpoint).filter(f => /browser_(control|input|tab_action)$/.test(String(f.type))))
      .toEqual([])
  } finally {
    act(() => useChatStore.setState({ sessionsById }))
  }
})

it.each([true, false, undefined])('gates picture, address and tab commands on watch_only=%s', async watchOnly => {
  const s = await setup()
  const permission = watchOnly === undefined ? {} : { watch_only: watchOnly }
  s.socket.publish({ type: 'browser_status', state: 'attached', ...permission })
  announceActiveTab(s, 0)
  const checkpoint = s.socket.frames.length
  const button = screen.getByTestId(tabButtonId(tabId.b))
  expect(button.hasAttribute('disabled')).toBe(watchOnly === true)
  pointer(s.frame, 'down'); pointer(s.frame, 'up')
  physicalKey(s.frame, 'b', true); physicalKey(s.frame, 'b', false)
  fireEvent.wheel(s.frame, { clientX: 20, clientY: 30, deltaY: 120 })
  await time(100)
  await enterText('中')
  fireEvent.click(button)
  const tab = s.socket.frames.slice(checkpoint).filter(f => f.type === 'browser_tab_action')
  if (watchOnly !== true) {
    expect(tab).toHaveLength(1)
    expect(tab[0]).toMatchObject({ action: 'switch', ...tabOperand(tabId.b) })
    acknowledge(s.socket, tab[0], 1)
  }
  const url = 'https://example.com/permission'
  expect(submitAddress(url).hasAttribute('disabled')).toBe(watchOnly === true)
  const frames = s.socket.frames.slice(checkpoint)
  expect(s.peer.reliable.sent.map(f => f.kind)).toEqual(watchOnly === true ? [] : ['mouse_down', 'mouse_up', 'key_down', 'key_up', 'wheel', 'text'])
  expect(frames.filter(f => f.type === 'browser_control')).toEqual([])
  expect(frames.filter(f => f.type === 'browser_tab_action')).toHaveLength(watchOnly === true ? 0 : 1)
  expect(frames.filter(f => f.type === 'browser_input').map(f => [f.kind, f.url]))
    .toEqual(watchOnly === true ? [] : [['navigate', url]])
})

it('releases the held key exactly once when permission changes to watch-only', async () => {
  const s = await setup()
  physicalKey(s.frame, 'a', true)
  expect(s.peer.reliable.sent.map(f => [f.kind, f.key])).toEqual([['key_down', 'a']])
  s.socket.publish({ type: 'browser_status', state: 'attached', watch_only: true })
  expect(s.peer.reliable.sent.map(f => [f.kind, f.key])).toEqual([['key_down', 'a'], ['key_up', 'a']])
  s.socket.publish({ type: 'browser_status', state: 'attached', watch_only: false })
  physicalKey(s.frame, 'a', false)
  physicalKey(s.frame, 'b', true); physicalKey(s.frame, 'b', false)
  expect(s.peer.reliable.sent.map(f => [f.kind, f.key])).toEqual([['key_down', 'a'], ['key_up', 'a'], ['key_down', 'b'], ['key_up', 'b']])
})

const releaseCauses = ['window blur', 'hidden', 'focus loss', 'pointer cancel', 'annotate', 'new address', 'close'] as const
it.each(releaseCauses)('releases held presses once on %s', async cause => {
    const view = render(<BrowserLiveView sessionId="s1" agentId="a1" canAnnotate />)
    const s = await open(Socket.instances[0])
    const old = () => s.peer.reliable.sent.map(f => [f.kind, f.key, f.control_epoch])
    pointer(s.frame, 'down')
    physicalKey(s.frame, 'a', true)
    const round = s.peer.reliable.sent[0]?.control_epoch
    const held = [['mouse_down', undefined, round], ['key_down', 'a', round]]
    expect(old()).toEqual(held)
    if (cause === 'window blur') fireEvent(window, new Event('blur'))
    if (cause === 'hidden') {
      const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true)
      const state = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden')
      fireEvent(document, new Event('visibilitychange'))
      hidden.mockRestore(); state.mockRestore()
    }
    if (cause === 'focus loss') fireEvent.blur(s.frame, { relatedTarget: screen.getByRole('textbox', { name: 'Address bar' }) })
    if (cause === 'pointer cancel') fireEvent.pointerCancel(s.frame, { pointerId: 1, pointerType: 'mouse' })
    if (cause === 'annotate') fireEvent.click(screen.getByRole('button', { name: 'Annotate a region' }))
    if (cause === 'new address') submitAddress('https://example.com/next')
    if (cause === 'close') view.unmount()
    // Cleanup order among different pressed controls isn't part of the contract.
    const releases = [['mouse_up', undefined, round], ['key_up', 'a', round]]
    expect(old().slice(2), 'the exit itself sends one release for each held press').toEqual(expect.arrayContaining(releases))
    expect(old()).toHaveLength(4)
    if (cause !== 'close') {
      pointer(s.frame, 'up'); physicalKey(s.frame, 'a', false)
      fireEvent(window, new Event('blur'))
      expect(old(), 'late physical releases and a second cleanup cannot duplicate a release').toHaveLength(4)
    }
  })

it('releases the macOS Command chord without releasing a Shift held before it', async () => {
  const s = await setup()
  const input = () => s.peer.reliable.sent.map(f => [f.kind, f.key])
  const shift = { key: 'Shift', code: 'ShiftLeft', keyCode: 16 }
  const command = { key: 'Meta', code: 'MetaLeft', keyCode: 91 }
  fireEvent.keyDown(s.frame, { ...shift, shiftKey: true })
  fireEvent.keyDown(s.frame, { ...command, shiftKey: true, metaKey: true })
  fireEvent.keyDown(s.frame, { key: 'A', code: 'KeyA', keyCode: 65, shiftKey: true, metaKey: true })
  expect(input()).toEqual([['key_down', 'Shift'], ['key_down', 'Meta'], ['key_down', 'A']])
  fireEvent.keyUp(s.frame, { ...command, shiftKey: true })
  expect(input().slice(3)).toEqual(expect.arrayContaining([['key_up', 'Meta'], ['key_up', 'A']]))
  expect(input()).toHaveLength(5)
  fireEvent.keyUp(s.frame, { key: 'A', code: 'KeyA', keyCode: 65, shiftKey: true })
  expect(input()).toHaveLength(5)
  fireEvent.keyUp(s.frame, shift)
  expect(input().slice(5)).toEqual([['key_up', 'Shift']])
  fireEvent(window, new Event('blur'))
  expect(input()).toHaveLength(6)
})

it.each([false, true])('waits for attached before sending page and tab actions (reconnect: %s)', async reconnect => {
  render(<BrowserLiveView sessionId="s1" agentId="a1" />)
  const socket = reconnect ? await reconnectSoundPanel((await open(Socket.instances[0])).socket) : Socket.instances[0]
  const { frame, video, peer } = await open(socket, false)
  expect(video).toBeVisible()
  socket.publish({ type: 'browser_tabs', session_id: 's1', active_index: 0, tabs: sharedTabs })
  const tab = screen.getByTestId(tabButtonId(tabId.b))
  const checkpoint = socket.frames.length
  expect(tab).toBeDisabled()
  fireEvent.click(tab)
  fireEvent.click(screen.getByRole('button', { name: 'Go back' }))
  fireEvent.click(screen.getByRole('button', { name: 'Refresh page' }))
  submitAddress('https://example.com/not-attached')
  physicalKey(frame, 'b', true); physicalKey(frame, 'b', false)
  pointer(frame, 'down'); pointer(frame, 'up')
  await time(100)
  expect(socket.frames.slice(checkpoint).filter(f => /browser_(control|input|tab_action)$/.test(String(f.type)))).toEqual([])
  expect(peer.reliable.sent).toEqual([])
  socket.publish({ type: 'browser_status', state: 'attached' })
  expect(tab).toBeEnabled()
  physicalKey(frame, 'c', true); physicalKey(frame, 'c', false)
  expect(peer.reliable.sent.map(f => [f.kind, f.key])).toEqual([['key_down', 'c'], ['key_up', 'c']])
  fireEvent.click(tab)
  const commands = socket.frames.slice(checkpoint).filter(f => f.type === 'browser_tab_action')
  expect(commands).toEqual([expect.objectContaining({ action: 'switch', ...tabOperand(tabId.b) })])
})

it.each(['address', 'tabs', 'Stop', 'F6'] as const)('keeps %s usable before the active tab picture arrives', async control => {
  const s = await setup()
  announceActiveTab(s, 0)
  physicalKey(s.frame, 'a', true)
  announceActiveTab(s, 1)
  const checkpoint = s.socket.frames.length
  const address = screen.getByRole('textbox', { name: 'Address bar' })
  const sent = () => s.socket.frames.slice(checkpoint).filter(f => /browser_(control|input|tab_action)$/.test(String(f.type)))
  if (control === 'address') {
    const url = 'https://example.com/while-waiting'
    expect(address).toBeEnabled()
    submitAddress(url)
    expect(sent()).toEqual([expect.objectContaining({ type: 'browser_input', kind: 'navigate', url })])
  } else if (control === 'tabs') {
    const button = screen.getByTestId(tabButtonId(tabId.a))
    expect(button).toBeEnabled()
    fireEvent.click(button)
    expect(sent()).toEqual([expect.objectContaining({ type: 'browser_tab_action', action: 'switch', ...tabOperand(tabId.a) })])
  } else if (control === 'Stop') {
    const stop = screen.getByRole('button', { name: 'Stop loading' })
    expect(stop).toBeEnabled()
    fireEvent.click(stop)
    expect(sent()).toEqual([expect.objectContaining({ type: 'browser_input', kind: 'stop_loading' })])
  } else {
    fireEvent.keyDown(s.frame, { key: 'F6', code: 'F6', keyCode: 117 })
    fireEvent.keyUp(s.frame, { key: 'F6', code: 'F6', keyCode: 117 })
    expect(address).toHaveFocus()
    expect(sent()).toEqual([])
  }
  expect(s.peer.reliable.sent.map(f => [f.kind, f.key])).toEqual([['key_down', 'a'], ['key_up', 'a']])
})

// Input names its tab: these component tests observe only the panel's output
// from ordinary controls; the native transports are fixtures, not a live target.
const tabInput = (s: View) => s.peer.reliable.sent.map(({ kind, tab_id, key, text }) => [kind, tab_id, key ?? text ?? null])

function refuseLostClick(socket: Socket) {
  socket.publish({ type: 'browser_status', state: 'error', session_id: 's1', operation_only: true,
    message: 'browser input failed: browser live: the tab changed at that moment, so your last click or key may not have arrived; look at the page and do it again if it is still needed' })
}

it('reviewed input notices: a server refusal restarts the visible line without adding a toast', async () => {
  const s = await openNoticeView()
  pointer(s.frame, 'down'); pointer(s.frame, 'up')
  expect(tabInput(s)).toEqual([['mouse_down', tabId.a, null], ['mouse_up', tabId.a, null]])
  const release = s.peer.reliable.sent[1]
  report(s, release.control_epoch!, release.reliable_seq!, true)
  expect(screen.getByText(loss)).toBeVisible()
  await time(6_000)
  refuseLostClick(s.socket)
  expect(screen.getAllByText(loss)).toHaveLength(1)
  expect(screen.queryAllByRole('alert')).toEqual([])
  // The documented visible lifetime is 10 seconds, now counted from refusal.
  await time(4_000)
  expect.soft(screen.queryByText(loss), 'survives the original ten-second deadline').toBeVisible()
  await time(5_999)
  expect.soft(screen.queryByText(loss), 'visible one millisecond before the refreshed deadline').toBeVisible()
  await time(1)
  expect(screen.queryByText(loss)).not.toBeInTheDocument()
  expect(screen.queryAllByRole('alert')).toEqual([])
})

it('reviewed input notices: a second live view keeps its visible server message', async () => {
  const [first, second] = await openNoticeViews(true)
  expect(first.socket).not.toBe(second.socket)
  expect(first.peer).not.toBe(second.peer)
  for (const s of [first, second]) {
    pointer(s.frame, 'down'); pointer(s.frame, 'up')
    expect(tabInput(s)).toEqual([['mouse_down', tabId.a, null], ['mouse_up', tabId.a, null]])
    refuseLostClick(s.socket)
  }
  const [firstToast, secondToast] = screen.getAllByRole('alert')
  expect(screen.getAllByRole('alert')).toHaveLength(2)
  expect(firstToast).toBeVisible()
  expect(secondToast).toBeVisible()
  const release = first.peer.reliable.sent[1]
  report(first, release.control_epoch!, release.reliable_seq!, true)
  expect(within(first.region).getByText(loss)).toBeVisible()
  expect(within(second.region).queryByText(loss)).not.toBeInTheDocument()
  expect(firstToast, 'the first view replaces only its own server message').not.toBeInTheDocument()
  expect(screen.queryAllByRole('alert'), 'the independent visible message survives unchanged').toEqual([secondToast])
  expect(secondToast).toBeVisible()
})

it('reviewed input notices: a modifier alone does not report lost input', async () => {
  const s = await setup()
  announceActiveTab(s, 1)
  fireEvent.keyDown(s.frame, { key: 'Shift', code: 'ShiftLeft', keyCode: 16, shiftKey: true })
  fireEvent.keyUp(s.frame, { key: 'Shift', code: 'ShiftLeft', keyCode: 16 })
  expect(screen.queryByTestId('browser-live-inputs-dropped'), 'Shift alone leaves no lost-input line').toBeNull()
  expect.soft(screen.queryByText(newTabLoss), 'no action or text was lost by Shift alone').not.toBeInTheDocument()
  expect.soft(screen.queryByText(loss), "no browser-didn't-respond line by Shift alone").not.toBeInTheDocument()
  expect(tabInput(s)).toEqual([])
  physicalKey(s.frame, 'b', true); physicalKey(s.frame, 'b', false)
  expect(screen.getByText(newTabLoss), 'a real dropped letter still shows a visible notice').toBeVisible()
  expect(tabInput(s)).toEqual([])
})

it('reviewed input notices: Tab on Retry remains local and does not leave a loss line', async () => {
  const s = await setup()
  announceActiveTab(s, 1)
  await time(15_000)
  const retry = screen.getByRole('button', { name: 'Retry' })
  act(() => retry.focus())
  expect(retry).toHaveFocus()
  expect(fireEvent.keyDown(retry, { key: 'Tab', code: 'Tab', keyCode: 9 }), 'native focus navigation is not cancelled').toBe(true)
  expect(tabInput(s)).toEqual([])
  picture(s.socket, 2, size, tabId.b)
  expect(screen.queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument()
  // The Retry error takes precedence; check for a latched loss once it leaves.
  expect(screen.queryByTestId('browser-live-inputs-dropped'), 'recovering the picture reveals no lost-input line').toBeNull()
  expect(screen.queryByText(newTabLoss), 'recovering the picture does not reveal a false loss from Tab').not.toBeInTheDocument()
  expect(screen.queryByText(loss), "recovering the picture reveals no browser-didn't-respond line").not.toBeInTheDocument()
})

it.each(['paste shortcut', 'dead key'] as const)('reviewed input notices: a %s does not report loss before its text arrives', async kind => {
  const s = await setup()
  announceActiveTab(s, 1)
  const sink = screen.getByRole('textbox', { name: 'Remote browser text input' })
  act(() => sink.focus())
  expect(sink).toHaveFocus()
  if (kind === 'paste shortcut') {
    expect(fireEvent.keyDown(sink, { key: 'v', code: 'KeyV', keyCode: 86, ctrlKey: true })).toBe(true)
  } else {
    expect(fireEvent.keyDown(sink, { key: 'Dead', code: 'Quote', keyCode: 222 })).toBe(true)
  }
  expect(screen.queryByTestId('browser-live-inputs-dropped'), 'the keydown alone shows no lost-input line').toBeNull()
  expect.soft(screen.queryByText(newTabLoss), 'no text was lost on this keydown').not.toBeInTheDocument()
  expect.soft(screen.queryByText(loss), "no browser-didn't-respond line on this keydown").not.toBeInTheDocument()
  expect(tabInput(s)).toEqual([])
  if (kind === 'paste shortcut') {
    fireEvent.paste(sink, { clipboardData: { getData: () => 'clipboard text' } })
  } else {
    fireEvent.compositionEnd(sink, { data: 'é' })
  }
  await time()
  expect(screen.getByText(newTabLoss), 'the actual discarded text must show the visible notice').toBeVisible()
  expect(screen.queryByText(loss), "the discarded text shows no browser-didn't-respond line").not.toBeInTheDocument()
  expect(tabInput(s)).toEqual([])
  picture(s.socket, 2, size, tabId.b)
  physicalKey(s.frame, 'z', true); physicalKey(s.frame, 'z', false)
  expect(tabInput(s), 'only a fresh action reaches the new tab').toEqual([['key_down', tabId.b, 'z'], ['key_up', tabId.b, 'z']])
})

it('reviewed input notices: an empty tab list releases held keys and blocks input until the next picture', async () => {
  const s = await setup()
  physicalKey(s.frame, 'a', true)
  expect(tabInput(s)).toEqual([['key_down', tabId.a, 'a']])
  s.socket.publish({ type: 'browser_tabs', session_id: 's1', active_index: 0, tabs: [] })
  expect(screen.queryByTestId(tabButtonId(tabId.a))).not.toBeInTheDocument()
  const released = [['key_down', tabId.a, 'a'], ['key_up', tabId.a, 'a']]
  expect.soft(tabInput(s), 'closing the last tab releases the old press immediately').toEqual(released)
  physicalKey(s.frame, 'b', true); physicalKey(s.frame, 'b', false)
  expect.soft(tabInput(s), 'no input is sent while there are no tabs').toEqual(released)
  announceActiveTab(s, 1)
  physicalKey(s.frame, 'c', true); physicalKey(s.frame, 'c', false)
  expect.soft(tabInput(s), 'the list alone does not reopen input on the old picture').toEqual(released)
  picture(s.socket, 2, size, tabId.b)
  physicalKey(s.frame, 'a', false)
  physicalKey(s.frame, 'z', true); physicalKey(s.frame, 'z', false)
  expect(tabInput(s), 'no old keys replay; a fresh key goes to the replacement tab')
    .toEqual([...released, ['key_down', tabId.b, 'z'], ['key_up', tabId.b, 'z']])
})

it('names the displayed tab on the first typing, clicking, scrolling and text input', async () => {
  const s = await setup()
  physicalKey(s.frame, 'a', true); physicalKey(s.frame, 'a', false)
  pointer(s.frame, 'down'); pointer(s.frame, 'up')
  fireEvent.wheel(s.frame, { clientX: 20, clientY: 30, deltaY: 120 })
  await time(100)
  await enterText('日本')
  expect(tabInput(s), 'all input made on the fully presented A names A').toEqual([
    ['key_down', tabId.a, 'a'], ['key_up', tabId.a, 'a'], ['mouse_down', tabId.a, null], ['mouse_up', tabId.a, null],
    ['wheel', tabId.a, null], ['text', tabId.a, '日本'],
  ])
  const [last] = s.peer.reliable.sent.slice(-1)
  const original = tabInput(s)
  report(s, last.control_epoch!, last.reliable_seq!, true)
  expect(screen.getAllByText(loss), 'one refused batch is reported once').toHaveLength(1)
  announceActiveTab(s, 1)
  picture(s.socket, 2, size, tabId.b)
  await time(100)
  expect(tabInput(s), 'a refused batch is never replayed into the next picture').toEqual(original)
})

it('keeps composition pinned to its start tab or visibly drops it; a fresh composition uses the new tab', async () => {
  const s = await setup()
  await enterText('始')
  expect(tabInput(s), 'composition works on A before the switch').toEqual([['text', tabId.a, '始']])
  const sink = screen.getByRole('textbox', { name: 'Remote browser text input' })
  fireEvent.compositionStart(sink)
  announceActiveTab(s, 1)
  picture(s.socket, 2, size, tabId.b)
  fireEvent.compositionEnd(sink, { data: '途中' })
  await time()
  const oldCommit = tabInput(s).slice(1)
  if (oldCommit.length) expect(oldCommit, 'an earlier composition can only name its original tab').toEqual([['text', tabId.a, '途中']])
  else expect(screen.getByText(newTabLoss), 'dropping a composition must be visible').toBeVisible()
  act(() => sink.blur()) // a fresh editing gesture after the earlier native composition ends
  await enterText('次')
  expect(tabInput(s).slice(1 + oldCommit.length), 'the new composition is independent').toEqual([['text', tabId.b, '次']])
})

it.each([false, true])('waits for the picture of the tab in the list (A→B→A: %s)', async returnToA => {
  const s = await setup()
  announceActiveTab(s, 1)
  picture(s.socket, 2, size, tabId.a)
  physicalKey(s.frame, 'x', true); physicalKey(s.frame, 'x', false)
  expect.soft(tabInput(s), 'newer generation of a different tab must not resume input').toEqual([])
  if (returnToA) {
    announceActiveTab(s, 0)
    picture(s.socket, 3, size, tabId.b)
    physicalKey(s.frame, 'y', true); physicalKey(s.frame, 'y', false)
    expect.soft(tabInput(s), 'an intermediate B picture must not accept input on a return to A').toEqual([])
  }
  const destination = returnToA ? tabId.a : tabId.b
  picture(s.socket, 4, size, destination)
  physicalKey(s.frame, 'z', true); physicalKey(s.frame, 'z', false)
  expect(tabInput(s), 'only fresh input reaches the picture matching the current tab').toEqual([
    ['key_down', destination, 'z'], ['key_up', destination, 'z'],
  ])
})

it('keeps held keys and the whole drag on their original tab and never duplicates releases', async () => {
  const s = await setup()
  physicalKey(s.frame, 'a', true)
  pointer(s.frame, 'down')
  pointer(s.frame, 'move', 60, 70)
  await time(100)
  const presses = [['key_down', tabId.a, 'a'], ['mouse_down', tabId.a, null], ['mouse_move', tabId.a, null]]
  expect.soft(tabInput(s), 'press and dragging move name the displayed origin').toEqual(presses)
  announceActiveTab(s, 1)
  const releases = [['key_up', tabId.a, 'a'], ['mouse_up', tabId.a, null]]
  expect.soft(tabInput(s).slice(3), 'tab change releases both held controls in A').toEqual(expect.arrayContaining(releases))
  picture(s.socket, 2, size, tabId.b)
  physicalKey(s.frame, 'a', false)
  pointer(s.frame, 'up', 90, 100)
  expect(tabInput(s), 'physical releases after the switch never go to B').toHaveLength(5)
})

const lossNotices = () => [...screen.queryAllByTestId('browser-live-inputs-dropped'), ...screen.queryAllByRole('alert')]

function expectOneLostInputNotice(action: string, text: string) {
  const shown = lossNotices()
  expect(shown, `${action}: exactly one visible lost-input notice`).toHaveLength(1)
  expect(shown[0], `${action}: the notice tells the viewer the input was lost`).toHaveTextContent(text)
  expect(shown[0].textContent?.replace(/\s+/g, ' ').trim(), `${action}: the notice says the approved words exactly`).toBe(text)
  expect(shown[0]).toBeVisible()
}

function expectNoRemotePageTraffic(s: View, checkpoint: string) {
  expect(s.peer.reliable.sent, `${checkpoint}: no reliable page input`).toEqual([])
  expect(s.peer.hover.sent, `${checkpoint}: no hover or drag input`).toEqual([])
  expect(s.socket.frames.filter(f => f.type === 'browser_input'), `${checkpoint}: no fallback page input`).toEqual([])
}

it.each(['new-tab-not-shown', 'input-state:switching'] as const)('drops a click alone with exactly one notice and no replay (%s)', async gate => {
  const s = await openNoticeView()
  const panel = s.frame.closest('[data-input-mode="dedicated"]')
  expect(panel).not.toHaveAttribute('data-input-blocked-by')
  if (gate === 'new-tab-not-shown') announceActiveTab(s, 1)
  else fireEvent.click(screen.getByTestId(tabButtonId(tabId.b)))
  const commands = s.socket.frames.filter(f => f.type === 'browser_tab_action')
  expect(commands).toEqual(gate === 'new-tab-not-shown' ? [] : [expect.objectContaining({ action: 'switch', tab_id: tabId.b })])
  expect(panel).toHaveAttribute('data-input-blocked-by', gate)
  expect(lossNotices(), 'a tab change without picture input does not show a notice').toEqual([])
  expectNoRemotePageTraffic(s, 'before the click')

  const noticeText = gate === 'new-tab-not-shown' ? newTabLoss : loss
  pointer(s.frame, 'down')
  if (gate === 'new-tab-not-shown') {
    // The new tab's picture is unconfirmed: the click may still be carried out
    // on the old picture, so nothing is sent and no lost-input line stands yet.
    expect(lossNotices(), 'no lost-input line stands on the press before its fate is known').toEqual([])
  } else {
    expectOneLostInputNotice(`standalone click (${gate})`, noticeText)
  }
  pointer(s.frame, 'up')
  await time(100)
  if (gate === 'new-tab-not-shown') {
    expect(lossNotices(), 'no lost-input line stands on the release before the new picture is confirmed').toEqual([])
  } else {
    expectOneLostInputNotice(`completed click (${gate})`, noticeText)
  }
  expectNoRemotePageTraffic(s, 'while the input gate is closed')

  if (gate === 'input-state:switching') {
    announceActiveTab(s, 1)
    acknowledge(s.socket, commands[0], 2)
  }
  picture(s.socket, 2, size, tabId.b)
  if (gate === 'new-tab-not-shown') {
    // B's picture is confirmed: the press made on A's picture is now known lost.
    expectNoRemotePageTraffic(s, 'the rejected old-picture click is never replayed onto B')
    expectOneLostInputNotice('old-picture click after B is shown', newTabLoss)
  }
  await time(10_001)
  expect(panel, 'B is now shown and input can flow').not.toHaveAttribute('data-input-blocked-by')
  expectNoRemotePageTraffic(s, 'after the new picture and the notice deadline')
  physicalKey(s.frame, 'z', true); physicalKey(s.frame, 'z', false)
  expect(tabInput(s), 'a fresh key reaches only B, with no delayed click').toEqual([
    ['key_down', tabId.b, 'z'], ['key_up', tabId.b, 'z'],
  ])
})

const isolatedInputs: [name: string, send: (s: View) => void | Promise<void>][] = [
  ['wheel', s => { fireEvent.wheel(s.frame, { clientX: 20, clientY: 30, deltaY: 120 }) }],
  ['key', s => { physicalKey(s.frame, 'q', true); physicalKey(s.frame, 'q', false) }],
  ['drag start', s => { pointer(s.frame, 'down'); pointer(s.frame, 'move', 60, 70); pointer(s.frame, 'up', 60, 70) }],
  ['text', async () => { await enterText('日本') }],
]

it.each(isolatedInputs)('drops a standalone %s while the new tab is not shown and never replays it', async (name, send) => {
  const s = await openNoticeView()
  announceActiveTab(s, 1)
  const panel = s.frame.closest('[data-input-mode="dedicated"]')
  expect(panel).toHaveAttribute('data-input-blocked-by', 'new-tab-not-shown')
  expect(lossNotices()).toEqual([])
  await send(s)
  await time(100)
  if (name === 'drag start') {
    // Advancing 100 ms does not establish that the press was on the old picture:
    // it is kept, zero input leaves, and no lost-input line stands yet.
    expectNoRemotePageTraffic(s, 'while the old-picture press waits for B')
    expect(lossNotices(), 'no lost-input line stands before the press is known lost').toEqual([])
  } else {
    expectOneLostInputNotice(name, newTabLoss)
    expectNoRemotePageTraffic(s, 'before the picture')
  }
  picture(s.socket, 2, size, tabId.b)
  if (name === 'drag start') {
    // B's picture is confirmed and its boundary rejects the old-picture press.
    expectNoRemotePageTraffic(s, 'the rejected old-picture drag is never replayed onto B')
    expectOneLostInputNotice(name, newTabLoss)
  }
  await time(10_001)
  expect(panel, 'B is now shown and input can flow').not.toHaveAttribute('data-input-blocked-by')
  expectNoRemotePageTraffic(s, 'after the new picture and the notice deadline')
})

it.each([
  ['Go back', 'navigate_back'], ['Refresh page', 'reload'], ['Stop loading', 'stop_loading'], ['Address bar', 'navigate'],
] as const)('uses the active tab strip identity for %s before the picture changes', async (control, kind) => {
  const s = await openNoticeView()
  const url = 'https://example.com/typed-address'
  const address = screen.getByRole('textbox', { name: 'Address bar' })
  if (kind === 'navigate') {
    act(() => address.focus())
    fireEvent.change(address, { target: { value: url } })
  }
  announceActiveTab(s, 1)
  expect(s.frame.closest('[data-input-mode="dedicated"]')).toHaveAttribute('data-input-blocked-by', 'new-tab-not-shown')
  expect(lossNotices()).toEqual([])
  expectNoRemotePageTraffic(s, 'before the toolbar action')
  if (kind === 'navigate') {
    const form = address.closest('form')
    if (!form) throw new Error('test fixture expected an address form')
    fireEvent.submit(form)
  } else {
    fireEvent.click(screen.getByRole('button', { name: control }))
  }
  const frames = () => s.socket.frames.filter(f => f.type === 'browser_input')
  expect(frames(), 'one toolbar command is sent while waiting for the picture').toHaveLength(1)
  const [frame] = frames()
  expect.soft(frame, 'toolbar uses B in the tab strip, not displayed A').toMatchObject({ kind, tab_id: tabId.b })
  expect(lossNotices(), 'a toolbar action is not lost picture input').toEqual([])
  if (kind === 'navigate') {
    expect(frame).toHaveProperty('url', url)
    s.socket.publish({ type: 'browser_input_control_ack', session_id: 's1', ok: false,
      input_epoch: frame.input_epoch, control_epoch: frame.control_epoch })
    await time()
    expect(address, 'the refused address remains available to correct or resubmit').toHaveValue(url)
    expect(frames(), 'the panel does not retry the refused location').toHaveLength(1)
  } else acknowledge(s.socket, frame, 2)
  picture(s.socket, 2, size, tabId.b)
  await time(10_001)
  expect(frames(), 'no second command or page input after the picture').toEqual([frame])
  expect(s.peer.reliable.sent, 'toolbar commands do not send reliable picture input').toEqual([])
  expect(s.peer.hover.sent, 'toolbar commands do not send hover input').toEqual([])
})

it('drops paste, key and click before the first list after an own switch with exactly one notice', async () => {
  const s = await openNoticeView()
  fireEvent.click(screen.getByTestId(tabButtonId(tabId.b)))
  const commands = s.socket.frames.filter(f => f.type === 'browser_tab_action')
  expect(commands).toEqual([expect.objectContaining({ action: 'switch', tab_id: tabId.b })])
  const sink = screen.getByRole('textbox', { name: 'Remote browser text input' })
  act(() => sink.focus())
  fireEvent.paste(sink, { clipboardData: { getData: () => 'discarded paste' } })
  physicalKey(s.frame, 'b', true); physicalKey(s.frame, 'b', false)
  pointer(s.frame, 'down'); pointer(s.frame, 'up')
  await time(100)
  expect.soft(tabInput(s), 'waiting for the first list sends no picture input').toEqual([])
  expect.soft(s.peer.hover.sent).toEqual([])
  const shown = [...screen.queryAllByTestId('browser-live-inputs-dropped'), ...screen.queryAllByRole('alert')]
  expect.soft(shown, 'all dropped actions in this switch show one notice').toHaveLength(1)
  if (shown[0]) expect(shown[0]).toBeVisible()
  announceActiveTab(s, 1)
  acknowledge(s.socket, commands[0], 2)
  picture(s.socket, 2, size, tabId.b)
  physicalKey(s.frame, 'c', true); physicalKey(s.frame, 'c', false)
  expect(tabInput(s), 'no queued input is replayed; a fresh key targets B').toEqual([
    ['key_down', tabId.b, 'c'], ['key_up', tabId.b, 'c'],
  ])
})

it.each([true, false])('settles an already presented first picture only when its tab matches the first list (%s)', async matches => {
  render(<BrowserLiveView sessionId="s1" agentId="a1" />)
  const s = await open(Socket.instances[0], true, false)
  const destination = matches ? tabId.a : tabId.b
  expect(screen.queryByTestId(tabButtonId(tabId.a)), 'no tab list preceded the first rendered picture').not.toBeInTheDocument()
  expect(s.video).toBeVisible()
  announceActiveTab(s, matches ? 0 : 1)
  if (matches) {
    await time(15_000)
    expect.soft(s.video, 'matching first list must not dim the already displayed picture').not.toHaveAttribute('data-dimmed')
    expect.soft(screen.queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument()
    expect.soft(screen.queryByText(disconnected)).not.toBeInTheDocument()
  } else {
    physicalKey(s.frame, 'x', true); physicalKey(s.frame, 'x', false)
    expect.soft(tabInput(s), 'first list naming another tab does not enable input').toEqual([])
    picture(s.socket, 2, size, destination)
  }
  physicalKey(s.frame, 'z', true); physicalKey(s.frame, 'z', false)
  expect(tabInput(s), 'only the tab that has both matching picture and list gets a fresh key').toEqual([
    ['key_down', destination, 'z'], ['key_up', destination, 'z'],
  ])
})

it('does not impose a new-tab picture wait for a URL update within the same tab', async () => {
  const s = await setup()
  announceActiveTab(s, 0)
  const priorPicture = s.video
  fireEvent.click(screen.getByRole('button', { name: 'Go back' }))
  const commands = s.socket.frames.filter(f => f.type === 'browser_input' && f.kind === 'navigate_back')
  expect(commands).toHaveLength(1)
  s.socket.publish({ type: 'browser_tabs', session_id: 's1', active_index: 0,
    tabs: [{ ...sharedTabs[0], title: 'Earlier page', url: 'https://example.com/earlier' }, sharedTabs[1]] })
  expect(screen.getByTestId(tabButtonId(tabId.a))).toHaveAttribute('aria-pressed', 'true')
  physicalKey(s.frame, 'a', true); physicalKey(s.frame, 'a', false)
  expect(s.peer.reliable.sent, 'the same-tab command still waits for its own acknowledgement').toEqual([])
  acknowledge(s.socket, commands[0], 2)
  // No B generation or compositor callback follows the acknowledgement.
  physicalKey(s.frame, 'b', true); physicalKey(s.frame, 'b', false)
  expect(s.peer.reliable.sent.map(f => [f.kind, f.key, f.control_epoch, f.reliable_seq])).toEqual([
    ['key_down', 'b', commands[0].control_epoch, 1], ['key_up', 'b', commands[0].control_epoch, 2],
  ])
  expect(screen.getByTestId('browser-live-video')).toBe(priorPicture)
  expect(screen.queryByText(loss)).not.toBeInTheDocument()
  expect(screen.queryByText(newTabLoss)).not.toBeInTheDocument()
})
