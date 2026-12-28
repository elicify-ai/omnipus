import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { Profiler } from 'react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { decodeBrowserInput } from '@/lib/browserInputCodec'
import type { BrowserPeerIdentity, BrowserViewerOffer, BrowserWebRTCSession } from '@/lib/browserWebRTC'
import { useChatStore } from '@/store/chat'
import { emptySessionState } from '@/store/chat/session'
import { serverReport } from '../../../tests/browser-input-v2-packet-fixture'
import { emitBrowserFrame, installBrowserFrameCallbacks } from './browserFrameTestUtils'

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
  constructor() { Socket.instances.push(this) }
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
afterEach(() => { cleanup(); vi.restoreAllMocks(); vi.unstubAllGlobals(); vi.useRealTimers() })

async function time(ms = 0) { await act(async () => { await vi.advanceTimersByTimeAsync(ms) }) }

function picture(socket: Socket, generation: number, dimensions = size) {
  const marker = 100 * generation
  const video = screen.getByTestId<HTMLVideoElement>('browser-live-video')
  Object.defineProperties(video, {
    videoWidth: { value: dimensions.width, configurable: true },
    videoHeight: { value: dimensions.height, configurable: true },
  })
  fireEvent.loadedMetadata(video)
  socket.publish({ type: 'browser_video_health', session_id: 's1', state: 'recovered', capture_id: capture,
    capture_generation: generation, rtp_timestamp: marker, css_width: dimensions.width, css_height: dimensions.height })
  act(() => emitBrowserFrame(video, { rtpTimestamp: marker, expectedDisplayTime: performance.now() }))
  return video
}

function acknowledge(socket: Socket, command: Record<string, unknown>, generation: number) {
  socket.publish({ type: 'browser_input_control_ack', session_id: 's1', ok: true,
    input_epoch: command.input_epoch, control_epoch: command.control_epoch, capture_id: capture, capture_generation: generation })
}

async function open(socket: Socket) {
  act(() => socket.onopen?.())
  socket.publish({ type: 'browser_status', state: 'attached' })
  socket.publish({ type: 'browser_webrtc_state', available: true, has_audio: true })
  await time(1)
  const [input] = socket.offers('browser_input_offer')
  const [media] = socket.offers('browser_webrtc_offer')
  expect(socket.offers('browser_input_offer'), 'one real input offer from this attachment').toHaveLength(1)
  expect(socket.offers('browser_webrtc_offer'), 'one picture offer from this attachment').toHaveLength(1)
  socket.publish({ type: 'browser_input_answer', session_id: 's1', sdp: 'answer',
    offer_id: input.offer_id, input_epoch: input.input_epoch, control_epoch: input.control_epoch })
  socket.publish({ type: 'browser_webrtc_answer', sdp: 'answer', offer_id: media.offer_id, capture_id: capture, capture_generation: 1 })
  const video = picture(socket, 1)
  await time()
  socket.publish({ type: 'browser_status', state: 'controlling' })
  const frame = screen.getByTestId('browser-live-frame')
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
  socket.publish({ type: 'browser_webrtc_state', available: true, has_audio: true })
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

  // Back deliberately releases old presses before it starts a round. Use
  // the actual Take over action, where the round change itself retires them.
  const { sessionsById } = useChatStore.getState()
  const socketStart = s.socket.frames.length
  try {
    s.socket.publish({ type: 'browser_status', state: 'released' })
    act(() => useChatStore.setState({ sessionsById: {
      ...sessionsById, s1: { ...emptySessionState(), isStreaming: true },
    } }))
    fireEvent.click(screen.getByRole('button', { name: /take over/i }))
    const [take] = s.socket.frames.slice(socketStart)
    expect(s.socket.frames.slice(socketStart)).toEqual([
      { type: 'browser_control', action: 'take', input_epoch: s.inputEpoch, control_epoch: 4 },
    ])
    expect(ordered(), 'the presses survived until the explicit round change').toEqual(priorPresses)
    acknowledge(s.socket, take, 1)
    s.socket.publish({ type: 'browser_status', state: 'controlling' })
  } finally {
    act(() => useChatStore.setState({ sessionsById }))
  }
  fireEvent.pointerMove(s.frame, { clientX: 60, clientY: 70, pointerId: 1, pointerType: 'mouse', buttons: 0 })
  expect(s.peer.hover.sent, 'the new round starts unpressed: the move is coalesced, not flushed as a drag').toEqual([])
  await time(100) // drain the coalesced move before observing physical releases
  expect(s.peer.hover.sent.map(f => [f.kind, f.control_epoch, f.hover_seq, f.gesture_barrier, f.button, f.reliable_seq]))
    .toEqual([['mouse_move', 4, 1, 0, undefined, undefined]])
  expect(ordered(), 'transition and unpressed move send no ordered input').toEqual(priorPresses)

  pointer(s.frame, 'up')
  key(s.frame, 'up')
  expect(ordered(), 'old button and key releases must not enter the new round').toEqual(priorPresses)
  pointer(s.frame, 'down'); pointer(s.frame, 'up')
  expect(ordered(), 'the first new gesture starts at ordered sequence one').toEqual([
    ...priorPresses, ['mouse_down', 4, 1, 1], ['mouse_up', 4, 2, 2],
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
    type: 'browser_input', kind: 'wheel', x: 20, y: 30, capture_width: 1280, capture_height: 720,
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
    type: 'browser_input', kind: 'wheel', x: 640, y: 360, capture_width: 1280, capture_height: 720,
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
it('accepts an address immediately on open and presents the picture at the panel size without an error', async () => {
  render(<BrowserLiveView sessionId="s1" agentId="a1" fillContainer />)
  const [socket] = Socket.instances
  act(() => socket.onopen?.())
  socket.publish({ type: 'browser_status', state: 'attached' })
  socket.publish({ type: 'browser_webrtc_state', available: true, has_audio: true })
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
  socket.publish({ type: 'browser_status', state: 'controlling' })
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
    capture_id: capture, capture_generation: generation,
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
    capture_id: capture, capture_generation: 2, rtp_timestamp: 200,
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

// #2334 §2 one clock / S8n and architect 22:42Z: a new page without a
// confirmed picture starts the clock even if no viewport was requested.
async function waitForMissingPagePictureNotice() {
  render(<BrowserLiveView sessionId="s1" agentId="a1" />)
  const [socket] = Socket.instances
  const attach = { type: 'browser_attach', session_id: 's1', agent_id: 'a1', input_mode: 'dedicated' }
  act(() => socket.onopen?.())
  expect(socket.frames).toEqual([attach])
  socket.publish({ type: 'browser_status', state: 'attached' })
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
    capture_id: capture, capture_generation: generation + 1 })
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
    capture_id: capture, capture_generation: nextGeneration, rtp_timestamp: marker,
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
  const message = 'another viewer is driving this browser, so the shared tab keeps their window size — ' +
    'your clicks and typing still work, and the picture will fit your panel once they release control'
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
    capture_id: capture, capture_generation: 2, rtp_timestamp: 200,
    css_width: requestedResize.width, css_height: requestedResize.height,
  }) // bind the old RTP boundary, but do not present its picture yet
  await time(2_000)
  const newest = announceResizeGeneration(s, 3, measuredResize)
  s.socket.publish({ type: 'browser_video_health', session_id: 's1', state: 'recovered',
    capture_id: capture, capture_generation: 3, rtp_timestamp: 300,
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
    const stream = { id, getVideoTracks: () => [track] } as unknown as MediaStream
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
      capture_id: capture, capture_generation: 6, rtp_timestamp: 600, css_width: size.width, css_height: size.height })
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
  s.socket.publish({ type: 'browser_webrtc_state', available: true, has_audio: false })
  expect(screen.queryByRole('button', { name: /mute audio/i })).not.toBeInTheDocument()
})
