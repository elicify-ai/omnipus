// Tests for keeping a click made in the gap right after a tab change, before
// the panel has proof the new tab's picture is on screen (FACTS.md).
// The real frame gate, input session and panel stay real; only the native
// transports are doubles, the same ones BrowserLiveView.lost-press uses.
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { decodeBrowserInput } from '@/lib/browserInputCodec'
import { useUiStore } from '@/store/ui'
import { tabFixture, tabId } from '../../../tests/browser-live-tab-operand'
import { BrowserLiveView } from './BrowserLiveView'
import { emitBrowserFrame, installBrowserFrameCallbacks } from './browserFrameTestUtils'

const offerSdp = 'v=0\r\na=candidate:1 1 udp 2122260223 192.0.2.1 5000 typ host\r\n'

class Socket {
  static OPEN = 1
  static instances: Socket[] = []
  readyState = Socket.OPEN
  bufferedAmount = 0
  frames: Record<string, unknown>[] = []
  onopen?: () => void
  onmessage?: (event: { data: string }) => void
  onclose?: (event: CloseEvent) => void
  constructor() { Socket.instances.push(this) }
  send(data: string) { this.frames.push(JSON.parse(data)) }
  close() { this.readyState = 3 }
  publish(frame: unknown) { act(() => this.onmessage?.({ data: JSON.stringify(frame) })) }
  ofType(type: string) { return this.frames.filter(frame => frame.type === type) }
  disconnect(code = 1006) {
    act(() => {
      this.readyState = 3
      this.onclose?.(new CloseEvent('close', { code }))
    })
  }
}

class Channel {
  readyState = 'open'
  bufferedAmount = 0
  onmessage: ((event: MessageEvent) => void) | null = null
  onclose: (() => void) | null = null
  sent: ReturnType<typeof decodeBrowserInput>[] = []
  sends: unknown[] = []
  send(bytes: Uint8Array) { this.sends.push(bytes); this.sent.push(decodeBrowserInput(bytes)) }
  receive(data: Uint8Array) { act(() => this.onmessage?.(new MessageEvent('message', { data }))) }
  close() { this.readyState = 'closed'; this.onclose?.() }
}

class Peer {
  static inputs: Peer[] = []
  static media: Peer | undefined
  readonly reliable = new Channel()
  readonly hover = new Channel()
  readonly mediaInput = new Channel()
  iceGatheringState = 'complete'
  iceConnectionState: RTCIceConnectionState = 'connected'
  connectionState = 'connected'
  localDescription = { sdp: offerSdp }
  onconnectionstatechange?: () => void
  ontrack?: (event: RTCTrackEvent) => void
  addTransceiver() { Peer.media = this }
  createDataChannel(label: string) {
    if (label === 'input-reliable') { Peer.inputs.push(this); return this.reliable }
    if (label === 'input-hover') return this.hover
    if (label === 'input') return this.mediaInput
    throw new Error(`Unexpected native data channel: ${label}`)
  }
  async createOffer() { return { sdp: offerSdp } }
  async setLocalDescription() {}
  async setRemoteDescription() {}
  close() { this.connectionState = 'closed'; this.onconnectionstatechange?.() }
  presentStream() {
    const track = { kind: 'video', readyState: 'live', muted: false }
    const stream = { id: 'media', getVideoTracks: () => [track], getAudioTracks: () => [] }
    act(() => this.ontrack?.({ streams: [stream], track } as unknown as RTCTrackEvent))
  }
}

const session_id = 's1'
const capture_id = 'a'.repeat(64)
const size = { width: 960, height: 600 }
const tabA = tabFixture(tabId.a, { title: 'Page A' })
const tabB = tabFixture(tabId.b, { title: 'Page B' })
const oldLostText = "The browser didn't respond. Your last clicks and keys were not carried out."
const newTabLostText = "The new tab wasn't on screen yet, so your last click or key wasn't carried out. Try again."
const noticeId = 'browser-live-inputs-dropped'

installBrowserFrameCallbacks()
beforeEach(() => {
  vi.useFakeTimers()
  Socket.instances = []
  Peer.inputs = []
  Peer.media = undefined
  vi.stubGlobal('WebSocket', Socket)
  vi.stubGlobal('RTCPeerConnection', Peer)
  if (!globalThis.PointerEvent) vi.stubGlobal('PointerEvent', MouseEvent)
})
afterEach(() => {
  cleanup()
  useUiStore.setState({ toasts: [] })
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

async function time(ms = 0) {
  await act(async () => { await vi.advanceTimersByTimeAsync(ms) })
}

function answerInput(socket: Socket, offer: Record<string, unknown>) {
  socket.publish({ type: 'browser_input_answer', session_id, sdp: 'input answer',
    offer_id: offer.offer_id, input_epoch: offer.input_epoch, control_epoch: offer.control_epoch })
}

function acknowledge(socket: Socket, cmd: Record<string, unknown>, generation: number) {
  socket.publish({ type: 'browser_input_control_ack', session_id, ok: true,
    input_epoch: cmd.input_epoch, control_epoch: cmd.control_epoch,
    capture_id, capture_generation: generation })
}

function setVideoDims(video: HTMLVideoElement, dims: { width: number; height: number }) {
  Object.defineProperties(video, {
    videoWidth: { value: dims.width, configurable: true },
    videoHeight: { value: dims.height, configurable: true },
  })
  fireEvent.loadedMetadata(video)
}

function emitFrame(video: HTMLVideoElement, rtpTimestamp: number) {
  act(() => emitBrowserFrame(video, { rtpTimestamp, expectedDisplayTime: performance.now() }))
}

function emitFrameWithoutPresentationTime(video: HTMLVideoElement, rtpTimestamp: number) {
  act(() => emitBrowserFrame(video, { rtpTimestamp }))
}

function deliverFrame(video: HTMLVideoElement, rtpTimestamp: number, expectedDisplayTime: number) {
  act(() => emitBrowserFrame(video, { rtpTimestamp, expectedDisplayTime }))
}

function picture(socket: Socket, generation: number, id: string) {
  const marker = 100 * generation
  const video = screen.getByTestId<HTMLVideoElement>('browser-live-video')
  setVideoDims(video, size)
  socket.publish({ type: 'browser_video_health', session_id, state: 'recovered', capture_id,
    capture_generation: generation, rtp_timestamp: marker, css_width: size.width, css_height: size.height, tab_id: id })
  emitFrame(video, marker)
  expect(video, 'fixture: a picture is visible').toBeVisible()
  expect(screen.queryAllByTestId('browser-live-waiting-overlay'), 'fixture: the new picture has been presented').toEqual([])
  return video
}

async function openPanel() {
  const view = render(<BrowserLiveView sessionId={session_id} agentId="a1" canAnnotate />)
  expect(Socket.instances, 'fixture: one panel signaling socket').toHaveLength(1)
  const [socket] = Socket.instances
  act(() => socket.onopen?.())
  socket.publish({ type: 'browser_status', state: 'attached' })
  socket.publish({ type: 'browser_tabs', session_id, active_index: 0, tabs: [tabA] })
  socket.publish({ type: 'browser_webrtc_state', available: true })
  await time(1)
  const offers = socket.ofType('browser_input_offer')
  const mediaOffers = socket.ofType('browser_webrtc_offer')
  expect(offers, 'fixture: initial input offer').toHaveLength(1)
  expect(mediaOffers, 'fixture: initial picture offer').toHaveLength(1)
  answerInput(socket, offers[0])
  socket.publish({ type: 'browser_webrtc_answer', sdp: 'video answer', offer_id: mediaOffers[0].offer_id, capture_id, capture_generation: 1 })
  await time()
  if (!Peer.media) throw new Error('Fixture: no native media receiver')
  Peer.media.presentStream()
  const video = picture(socket, 1, tabId.a)
  const frame = screen.getByTestId('browser-live-frame')
  vi.spyOn(frame, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, size.width, size.height))
  // Let the opening viewport command settle and acknowledge it, so input is
  // ready and no control round is pending.
  await time(900)
  const viewport = socket.frames.filter(f => f.type === 'browser_viewport').at(-1)
  if (viewport && typeof viewport.control_epoch === 'number') acknowledge(socket, viewport, 1)
  await time()
  const panel = frame.closest<HTMLElement>('[data-input-mode="dedicated"]')
  if (!panel) throw new Error('Fixture: no dedicated input panel')
  expect(panel, 'fixture: input starts ready').toHaveAttribute('data-input-state', 'ready')
  return { ...view, socket, frame, panel, video }
}

function announceTabs(socket: Socket, activeIndex: number) {
  socket.publish({ type: 'browser_tabs', session_id, active_index: activeIndex, tabs: [tabA, tabB] })
}

function publishMarker(
  socket: Socket,
  options: { generation?: number; rtpTimestamp?: number; tab?: string; css?: { width: number; height: number } } = {},
) {
  const { generation = 2, rtpTimestamp = 200, tab = tabId.b, css = size } = options
  socket.publish({ type: 'browser_video_health', session_id, state: 'recovered', capture_id,
    capture_generation: generation, rtp_timestamp: rtpTimestamp,
    css_width: css.width, css_height: css.height, tab_id: tab })
}

function pointer(target: HTMLElement, event: 'down' | 'up' | 'move', x = 40, y = 50, buttons = event === 'up' ? 0 : 1) {
  const fire = event === 'down' ? fireEvent.pointerDown : event === 'up' ? fireEvent.pointerUp : fireEvent.pointerMove
  fire(target, { clientX: x, clientY: y, pointerId: 1, pointerType: 'mouse', button: 0, buttons })
}
const press = (target: HTMLElement, x?: number, y?: number) => pointer(target, 'down', x, y)
const release = (target: HTMLElement, x?: number, y?: number) => pointer(target, 'up', x, y)
function clickPicture(target: HTMLElement, x?: number, y?: number) {
  press(target, x, y)
  release(target, x, y)
}

function physicalKey(target: HTMLElement, letter: string, down: boolean) {
  const send = down ? fireEvent.keyDown : fireEvent.keyUp
  send(target, { key: letter, code: `Key${letter.toUpperCase()}`, keyCode: letter.toUpperCase().charCodeAt(0) })
}

const reliableSent = () => Peer.inputs.flatMap(peer => peer.reliable.sent)
const hoverSent = () => Peer.inputs.flatMap(peer => peer.hover.sent)

function expectNoPageInput(socket: Socket, stage: string) {
  expect(reliableSent(), `${stage}: no ordered page input`).toEqual([])
  expect(hoverSent(), `${stage}: no hover or drag input`).toEqual([])
  expect(Peer.media?.mediaInput.sends, `${stage}: no fallback to the media channel`).toEqual([])
  expect(socket.ofType('browser_input'), `${stage}: no fallback to signaling for page input`).toEqual([])
}

function expectNoLossLine(stage: string) {
  expect(screen.queryAllByTestId(noticeId), `${stage}: no lost-input line`).toEqual([])
  expect(screen.queryAllByText(oldLostText), `${stage}: no browser-didn't-respond line`).toEqual([])
  expect(screen.queryAllByText(newTabLostText), `${stage}: no new-tab line`).toEqual([])
  expect(useUiStore.getState().toasts, `${stage}: no toast`).toEqual([])
}

function rows(sent: ReturnType<typeof decodeBrowserInput>[]) {
  return sent.map(({ kind, tab_id, key, x, y, capture_width, capture_height, reliable_seq }) =>
    [kind, tab_id, key, x, y, capture_width, capture_height, reliable_seq])
}

// Finishes the opening handshake of a panel whose socket already exists: answer
// both offers, present the stream and the picture of the given generation for
// the given tab, and acknowledge the opening viewport so input is ready.
async function attachPanel(socket: Socket, activeIndex: number, generation: number, tab: string, settleMs: number) {
  act(() => socket.onopen?.())
  socket.publish({ type: 'browser_status', state: 'attached' })
  socket.publish({ type: 'browser_tabs', session_id, active_index: activeIndex, tabs: [tabA, tabB] })
  socket.publish({ type: 'browser_webrtc_state', available: true })
  await time(1)
  const offers = socket.ofType('browser_input_offer')
  const mediaOffers = socket.ofType('browser_webrtc_offer')
  expect(offers, 'fixture: fresh input offer').toHaveLength(1)
  expect(mediaOffers, 'fixture: fresh picture offer').toHaveLength(1)
  answerInput(socket, offers[0])
  socket.publish({ type: 'browser_webrtc_answer', sdp: 'video answer', offer_id: mediaOffers[0].offer_id, capture_id, capture_generation: generation })
  await time()
  if (!Peer.media) throw new Error('Fixture: no native media receiver')
  Peer.media.presentStream()
  const video = picture(socket, generation, tab)
  const frame = screen.getByTestId('browser-live-frame')
  const rect = new DOMRect(0, 0, size.width, size.height)
  if (vi.isMockFunction(frame.getBoundingClientRect)) vi.mocked(frame.getBoundingClientRect).mockReturnValue(rect)
  else vi.spyOn(frame, 'getBoundingClientRect').mockReturnValue(rect)
  await time(settleMs)
  const viewport = socket.frames.filter(f => f.type === 'browser_viewport').at(-1)
  if (viewport && typeof viewport.control_epoch === 'number') acknowledge(socket, viewport, generation)
  await time()
  const panel = frame.closest<HTMLElement>('[data-input-mode="dedicated"]')
  if (!panel) throw new Error('Fixture: no dedicated input panel')
  expect(panel, 'fixture: input is ready').toHaveAttribute('data-input-state', 'ready')
  return { socket, frame, panel, video }
}

// ── 1: B's frame on screen, marker not yet there: the click is kept and sent ─
it("1: sends a click made on B's picture before the marker arrives once, in order, to B when the marker comes, with no line", async () => {
  const s = await openPanel()
  announceTabs(s.socket, 1)
  emitFrame(s.video, 200) // B's frame is on screen; its boundary marker has not arrived
  clickPicture(s.video, 40, 50)
  await time(100)
  expectNoPageInput(s.socket, 'before the marker')
  publishMarker(s.socket, { generation: 2, rtpTimestamp: 200, tab: tabId.b })
  await time(100)
  expect(rows(reliableSent()), 'press then release, once, in order, to B').toEqual([
    ['mouse_down', tabId.b, undefined, 40, 50, 960, 600, 1],
    ['mouse_up', tabId.b, undefined, 40, 50, 960, 600, 2],
  ])
  expect(hoverSent(), 'no hover channel traffic').toEqual([])
  expect(s.socket.ofType('browser_input'), 'no signaling page input').toEqual([])
  expectNoLossLine('after the marker')
  await time(100)
  expect(reliableSent(), 'still sent exactly once').toHaveLength(2)
})

// ── 2: press while the old tab's picture is on screen ────────────────────────
it("2: a press while the old tab's picture is on screen never reaches B and shows the new wording", async () => {
  const s = await openPanel()
  announceTabs(s.socket, 1)
  emitFrame(s.video, 100) // A's last frame is still the picture on screen
  clickPicture(s.video, 40, 50)
  // B's picture and marker arrive afterwards; the click was meant for A
  emitFrame(s.video, 200)
  publishMarker(s.socket, { generation: 2, rtpTimestamp: 200, tab: tabId.b })
  await time(100)
  expectNoPageInput(s.socket, 'press on the old picture')
  const line = screen.getByTestId(noticeId)
  expect(line, 'one visible lost-input line').toBeVisible()
  expect(line.textContent, 'the new wording').toBe(newTabLostText)
  expect(screen.queryAllByText(oldLostText), "no browser-didn't-respond line").toEqual([])
  expect(useUiStore.getState().toasts, 'no toast elsewhere').toEqual([])
})

it("2b: a press while A's last frame is on screen is not sent to B when B's confirmation arrives right after it", async () => {
  const s = await openPanel()
  announceTabs(s.socket, 1)
  emitFrame(s.video, 100) // A's last frame is still on screen
  press(s.video, 40, 50)
  publishMarker(s.socket, { generation: 2, rtpTimestamp: 200, tab: tabId.b }) // confirmation right after the press
  release(s.video, 40, 50)
  emitFrame(s.video, 200) // B's frame presented, so the gate opens
  await time(100)
  expectNoPageInput(s.socket, 'press on A frame, B confirmation right after')
  const line = screen.getByTestId(noticeId)
  expect(line, 'one visible lost-input line').toBeVisible()
  expect(line.textContent, 'the new wording').toBe(newTabLostText)
})

// ── 3: press before B's frame, release after it ──────────────────────────────
it("3: a press before B's picture and its release after it sends nothing half", async () => {
  const s = await openPanel()
  announceTabs(s.socket, 1)
  press(s.video, 40, 50) // before any B frame
  emitFrame(s.video, 200)
  publishMarker(s.socket, { generation: 2, rtpTimestamp: 200, tab: tabId.b })
  await time()
  expect(s.panel, 'fixture: B is now shown and input is open').not.toHaveAttribute('data-input-blocked-by')
  release(s.video, 40, 50)
  await time(100)
  expectNoPageInput(s.socket, 'press before B, release after B')
})

// ── 4: kept click thrown away ────────────────────────────────────────────────
it("4a: throws away a kept click when the tab changes again before B's confirmation, with the line", async () => {
  const s = await openPanel()
  announceTabs(s.socket, 1)
  emitFrame(s.video, 200)
  clickPicture(s.video, 40, 50)
  await time(100)
  announceTabs(s.socket, 0) // tab changes again before the marker
  publishMarker(s.socket, { generation: 2, rtpTimestamp: 200, tab: tabId.b })
  await time(100)
  expectNoPageInput(s.socket, 'tab changed again')
  expect(screen.getByTestId(noticeId), 'the line is shown').toBeVisible()
})

it("4b: throws away a kept click when the panel closes before B's confirmation", async () => {
  const s = await openPanel()
  announceTabs(s.socket, 1)
  emitFrame(s.video, 200)
  clickPicture(s.video, 40, 50)
  await time(100)
  s.unmount()
  publishMarker(s.socket, { generation: 2, rtpTimestamp: 200, tab: tabId.b })
  await time(100)
  expectNoPageInput(s.socket, 'panel closed')
  expect(screen.queryAllByTestId(noticeId), 'no line without a panel').toEqual([])
})

it("4c: throws away a kept click when the connection is lost before B's confirmation, with the line", async () => {
  const s = await openPanel()
  announceTabs(s.socket, 1)
  emitFrame(s.video, 200)
  clickPicture(s.video, 40, 50)
  await time(100)
  s.socket.disconnect()
  publishMarker(s.socket, { generation: 2, rtpTimestamp: 200, tab: tabId.b })
  await time(100)
  expectNoPageInput(s.socket, 'connection lost')
  expect(screen.getByTestId(noticeId), 'the line is shown').toBeVisible()
})

it("4d: throws away a kept click still waiting after more than one second, with the line", async () => {
  const s = await openPanel()
  announceTabs(s.socket, 1)
  emitFrame(s.video, 200)
  clickPicture(s.video, 40, 50)
  await time(1_001)
  publishMarker(s.socket, { generation: 2, rtpTimestamp: 200, tab: tabId.b })
  await time(100)
  expectNoPageInput(s.socket, 'more than one second waiting')
  expect(screen.getByTestId(noticeId), 'the line is shown').toBeVisible()
})

// ── 5: Stop throws it away ───────────────────────────────────────────────────
it("5: Stop throws away a kept click before B's confirmation", async () => {
  const s = await openPanel()
  announceTabs(s.socket, 1)
  emitFrame(s.video, 200)
  clickPicture(s.video, 40, 50)
  await time(100)
  fireEvent.click(screen.getByRole('button', { name: 'Stop loading' }))
  publishMarker(s.socket, { generation: 2, rtpTimestamp: 200, tab: tabId.b })
  await time(100)
  expect(reliableSent(), 'kept click not sent after Stop').toEqual([])
  expect(hoverSent()).toEqual([])
  expect(Peer.media?.mediaInput.sends).toEqual([])
  expect(s.socket.ofType('browser_input').map(f => f.kind), 'only the Stop command went out').toEqual(['stop_loading'])
})

// ── 6: double click and the typing after it ──────────────────────────────────
it("6: replays a double click and the typing after it whole, in order, once when B is confirmed", async () => {
  const s = await openPanel()
  announceTabs(s.socket, 1)
  emitFrame(s.video, 200)
  clickPicture(s.video, 40, 50)
  clickPicture(s.video, 40, 50)
  physicalKey(s.frame, 'h', true)
  physicalKey(s.frame, 'h', false)
  physicalKey(s.frame, 'i', true)
  physicalKey(s.frame, 'i', false)
  await time(100)
  expectNoPageInput(s.socket, 'before the marker')
  publishMarker(s.socket, { generation: 2, rtpTimestamp: 200, tab: tabId.b })
  await time(100)
  expect(rows(reliableSent()), 'double click then the two letters, whole and in order, once').toEqual([
    ['mouse_down', tabId.b, undefined, 40, 50, 960, 600, 1],
    ['mouse_up', tabId.b, undefined, 40, 50, 960, 600, 2],
    ['mouse_down', tabId.b, undefined, 40, 50, 960, 600, 3],
    ['mouse_up', tabId.b, undefined, 40, 50, 960, 600, 4],
    ['key_down', tabId.b, 'h', undefined, undefined, undefined, undefined, 5],
    ['key_up', tabId.b, 'h', undefined, undefined, undefined, undefined, 6],
    ['key_down', tabId.b, 'i', undefined, undefined, undefined, undefined, 7],
    ['key_up', tabId.b, 'i', undefined, undefined, undefined, undefined, 8],
  ])
  expect(hoverSent()).toEqual([])
  expect(s.socket.ofType('browser_input')).toEqual([])
  expectNoLossLine('after confirmation')
  await time(100)
  expect(reliableSent(), 'still sent exactly once').toHaveLength(8)
})

it("6b: keeps a drag's movement in order between its press and release when B is confirmed", async () => {
  const s = await openPanel()
  announceTabs(s.socket, 1)
  emitFrame(s.video, 200)
  press(s.video, 40, 50)
  pointer(s.video, 'move', 60, 70) // button still down: drag movement
  release(s.video, 60, 70)
  await time(100)
  expectNoPageInput(s.socket, 'before the marker')
  publishMarker(s.socket, { generation: 2, rtpTimestamp: 200, tab: tabId.b })
  await time(100)
  expect(rows(reliableSent()), 'press, move, release in order').toEqual([
    ['mouse_down', tabId.b, undefined, 40, 50, 960, 600, 1],
    ['mouse_move', tabId.b, undefined, 60, 70, 960, 600, 2],
    ['mouse_up', tabId.b, undefined, 60, 70, 960, 600, 3],
  ])
  expect(hoverSent()).toEqual([])
})

// ── 10: scrolling while a click is kept ──────────────────────────────────────
it('10: scrolling while a click is kept sends the click whole and once, sends no scroll, and shows no line', async () => {
  const s = await openPanel()
  announceTabs(s.socket, 1)
  emitFrame(s.video, 200)
  clickPicture(s.video, 40, 50)
  await time(50)
  fireEvent.wheel(s.frame, { clientX: 60, clientY: 70, deltaY: 120 })
  await time(50)
  expectNoPageInput(s.socket, 'scroll while the click is kept')
  publishMarker(s.socket, { generation: 2, rtpTimestamp: 200, tab: tabId.b })
  await time(100)
  expect(rows(reliableSent()), 'the click goes whole and once, with no scroll').toEqual([
    ['mouse_down', tabId.b, undefined, 40, 50, 960, 600, 1],
    ['mouse_up', tabId.b, undefined, 40, 50, 960, 600, 2],
  ])
  expect(hoverSent(), 'no scroll or hover traffic').toEqual([])
  expect(s.socket.ofType('browser_input'), 'no signaling page input').toEqual([])
  expectNoLossLine('after the marker')
  await time(100)
  expect(reliableSent(), 'still sent exactly once').toHaveLength(2)
})

// ── 11: a press before B's picture then one after it ─────────────────────────
it("11a: a press before B's picture then one after it before confirmation sends only the second, with no line", async () => {
  const s = await openPanel()
  announceTabs(s.socket, 1)
  emitFrame(s.video, 100) // A's last frame is still on screen
  clickPicture(s.video, 30, 40) // press before B's picture
  emitFrame(s.video, 200) // B's frame is on screen, marker not yet there
  clickPicture(s.video, 60, 70) // press after B's picture, before the confirmation
  await time(100)
  expectNoPageInput(s.socket, 'before the marker')
  publishMarker(s.socket, { generation: 2, rtpTimestamp: 200, tab: tabId.b })
  await time(100)
  expect(rows(reliableSent()), "only the click made on B's picture is sent, whole and once").toEqual([
    ['mouse_down', tabId.b, undefined, 60, 70, 960, 600, 1],
    ['mouse_up', tabId.b, undefined, 60, 70, 960, 600, 2],
  ])
  expect(hoverSent(), 'no hover traffic from the dropped press').toEqual([])
  expect(s.socket.ofType('browser_input'), 'no signaling page input').toEqual([])
  expectNoLossLine('after the marker')
  await time(100)
  expect(reliableSent(), 'still sent exactly once').toHaveLength(2)
})

it("11b: the press after B's picture is dropped as the last one after more than one second, with one line", async () => {
  const s = await openPanel()
  announceTabs(s.socket, 1)
  emitFrame(s.video, 200)
  clickPicture(s.video, 40, 50)
  await time(1_001)
  expectNoPageInput(s.socket, 'after the wait with no confirmation')
  const lines = screen.queryAllByTestId(noticeId)
  expect(lines, 'the line appears once').toHaveLength(1)
  expect(lines[0], 'the line is shown').toBeVisible()
  expect(lines[0].textContent, 'the new wording').toBe(newTabLostText)
  expect(screen.queryAllByText(oldLostText), "no browser-didn't-respond line").toEqual([])
  publishMarker(s.socket, { generation: 2, rtpTimestamp: 200, tab: tabId.b })
  await time(100)
  expectNoPageInput(s.socket, 'late confirmation after the wait')
  expect(screen.queryAllByTestId(noticeId), 'still one line').toHaveLength(1)
})

// ── 7: coordinates mapped with B's page size ─────────────────────────────────
it("7: maps the kept click with B's page size, not the old tab's", async () => {
  const s = await openPanel() // A's page size is 960 x 600
  announceTabs(s.socket, 1)
  const bCss = { width: 1920, height: 1200 }
  emitFrame(s.video, 200)
  clickPicture(s.video, 240, 150)
  await time(100)
  expectNoPageInput(s.socket, 'before the marker')
  publishMarker(s.socket, { generation: 2, rtpTimestamp: 200, tab: tabId.b, css: bCss })
  await time(100)
  expect(rows(reliableSent()), "mapped into B's 1920 x 1200 page, not A's 960 x 600").toEqual([
    ['mouse_down', tabId.b, undefined, 480, 300, 1920, 1200, 1],
    ['mouse_up', tabId.b, undefined, 480, 300, 1920, 1200, 2],
  ])
  expectNoLossLine('after the marker')
})

// ── 8: presentation time unknown: as today ───────────────────────────────────
it("8: with presentation time unknown, a click on B's picture after the marker is sent at once as today, with no line", async () => {
  const s = await openPanel()
  announceTabs(s.socket, 1)
  emitFrameWithoutPresentationTime(s.video, 200)
  publishMarker(s.socket, { generation: 2, rtpTimestamp: 200, tab: tabId.b })
  await time()
  expect(s.panel, 'fixture: input is open as today').not.toHaveAttribute('data-input-blocked-by')
  clickPicture(s.video, 40, 50)
  await time(100)
  expect(rows(reliableSent()), 'sent straight to B without waiting').toEqual([
    ['mouse_down', tabId.b, undefined, 40, 50, 960, 600, 1],
    ['mouse_up', tabId.b, undefined, 40, 50, 960, 600, 2],
  ])
  expectNoLossLine('after the click')
})

it("8b: with presentation time unknown, a press before the marker is dropped as today and never replayed", async () => {
  const s = await openPanel()
  announceTabs(s.socket, 1)
  emitFrameWithoutPresentationTime(s.video, 200)
  clickPicture(s.video, 40, 50)
  await time(100)
  publishMarker(s.socket, { generation: 2, rtpTimestamp: 200, tab: tabId.b })
  await time(100)
  expectNoPageInput(s.socket, 'press before the marker with unknown presentation time')
  expect(screen.getByTestId(noticeId), 'the line is shown as today').toBeVisible()
})

// ── 9: watch-only ────────────────────────────────────────────────────────────
it('9: watch-only sends nothing and shows no line of this kind', async () => {
  const s = await openPanel()
  s.socket.publish({ type: 'browser_status', state: 'attached', watch_only: true })
  announceTabs(s.socket, 1)
  emitFrame(s.video, 200)
  clickPicture(s.video, 40, 50)
  await time(100)
  publishMarker(s.socket, { generation: 2, rtpTimestamp: 200, tab: tabId.b })
  await time(100)
  expectNoPageInput(s.socket, 'watch only')
  expectNoLossLine('watch only')
})

// ── 1b: the one-second budget on the confirming side ─────────────────────────
it('1b: sends a real click confirmed just before the one-second wait ends (about 950 ms), with no line', async () => {
  const s = await openPanel()
  announceTabs(s.socket, 1)
  emitFrame(s.video, 200)
  clickPicture(s.video, 40, 50)
  await time(950)
  expectNoPageInput(s.socket, '950 ms waiting for the marker')
  expectNoLossLine('950 ms: just before the one-second wait ends')
  publishMarker(s.socket, { generation: 2, rtpTimestamp: 200, tab: tabId.b })
  await time(49) // 999 ms since the click: still inside the one-second wait
  expect(rows(reliableSent()), 'the click confirmed at 950 ms is sent once, in order, to B').toEqual([
    ['mouse_down', tabId.b, undefined, 40, 50, 960, 600, 1],
    ['mouse_up', tabId.b, undefined, 40, 50, 960, 600, 2],
  ])
  expect(hoverSent(), 'no hover channel traffic').toEqual([])
  expect(s.socket.ofType('browser_input'), 'no signaling page input').toEqual([])
  expectNoLossLine('after the 950 ms confirmation')
  await time(100)
  expect(reliableSent(), 'still sent exactly once').toHaveLength(2)
  expectNoLossLine('after the second passed')
})

// ── 1c: the end of the one-second wait ───────────────────────────────────────
it('1c: shows the line at the end of the one-second wait, never just before, and a late confirmation sends nothing', async () => {
  const s = await openPanel()
  announceTabs(s.socket, 1)
  emitFrame(s.video, 200)
  clickPicture(s.video, 40, 50)
  await time(999)
  expectNoPageInput(s.socket, '999 ms with no confirmation')
  expectNoLossLine('999 ms: just before the end')
  await time(1)
  const lines = screen.queryAllByTestId(noticeId)
  expect(lines, 'the line appears once at the end of the one-second wait').toHaveLength(1)
  expect(lines[0], 'the line is shown').toBeVisible()
  expect(lines[0].textContent, 'the new wording').toBe(newTabLostText)
  expect(screen.queryAllByText(oldLostText), "no browser-didn't-respond line").toEqual([])
  publishMarker(s.socket, { generation: 2, rtpTimestamp: 200, tab: tabId.b })
  await time(100)
  expectNoPageInput(s.socket, 'late confirmation after the wait ended')
  expect(screen.queryAllByTestId(noticeId), 'still one line').toHaveLength(1)
})

// ── 2c: a picture delivered for a later display is not yet seen ──────────────
it("2c: a picture delivered but scheduled for display later is not seen until displayed: a press before it is on the old picture, after it on the new", async () => {
  const s = await openPanel() // A's picture (rtp 100) is on screen
  announceTabs(s.socket, 1) // B is active; B's picture has not been displayed
  const displayAt = performance.now() + 400
  deliverFrame(s.video, 200, displayAt) // B's frame callback arrives now; displayed 400 ms later
  clickPicture(s.video, 30, 40) // before B's display: still a press on A's picture (rtp 100)
  await time(400) // B's picture is displayed now
  clickPicture(s.video, 60, 70) // after B's display: a press on B's picture (rtp 200)
  await time(100)
  expectNoPageInput(s.socket, 'before the marker')
  expectNoLossLine('before the marker')
  publishMarker(s.socket, { generation: 2, rtpTimestamp: 200, tab: tabId.b })
  await time(100)
  expect(rows(reliableSent()), "only the click made after B's picture was displayed is sent, whole and once").toEqual([
    ['mouse_down', tabId.b, undefined, 60, 70, 960, 600, 1],
    ['mouse_up', tabId.b, undefined, 60, 70, 960, 600, 2],
  ])
  expect(hoverSent(), 'no hover traffic from the dropped press').toEqual([])
  expect(s.socket.ofType('browser_input'), 'no signaling page input').toEqual([])
  expectNoLossLine('after the marker')
})

// ── 2d: a kept click on a picture newer than the announced mark ──────────────
it('2d: sends a kept click made on a picture newer than the announced mark', async () => {
  const s = await openPanel()
  announceTabs(s.socket, 1)
  emitFrame(s.video, 200) // B's picture (rtp 200) is on screen; its marker has not arrived
  clickPicture(s.video, 40, 50)
  await time(100)
  expectNoPageInput(s.socket, 'before the marker')
  // The announced mark is the floor after the page change (141), below the picture (200).
  publishMarker(s.socket, { generation: 2, rtpTimestamp: 141, tab: tabId.b })
  await time(100)
  expect(rows(reliableSent()), 'the click made on picture 200 (newer than mark 141) is sent once, in order, to B').toEqual([
    ['mouse_down', tabId.b, undefined, 40, 50, 960, 600, 1],
    ['mouse_up', tabId.b, undefined, 40, 50, 960, 600, 2],
  ])
  expect(hoverSent(), 'no hover channel traffic').toEqual([])
  expect(s.socket.ofType('browser_input'), 'no signaling page input').toEqual([])
  expectNoLossLine('after the marker')
})

// ── 4e: lost connection and reconnection ─────────────────────────────────────
it('4e: after a lost connection and reconnect, sends no old input and a fresh click works', async () => {
  const s = await openPanel()
  announceTabs(s.socket, 1)
  emitFrame(s.video, 200)
  clickPicture(s.video, 40, 50)
  await time(100)
  expectNoPageInput(s.socket, 'before the connection is lost')
  s.socket.disconnect()
  expect(screen.getByTestId(noticeId), 'the lost-input line is shown when the connection is lost').toBeVisible()
  await time(1_000)
  expect(Socket.instances, 'fixture: the panel reconnected by itself').toHaveLength(2)
  const socket = Socket.instances[1]
  const reconnected = await attachPanel(socket, 1, 2, tabId.b, 700)
  expectNoPageInput(socket, "after reconnect and B's picture")
  expect(s.socket.ofType('browser_input'), 'the old socket got no fallback input').toEqual([])
  clickPicture(reconnected.video, 80, 90)
  await time(100)
  expect(rows(reliableSent()), 'only the fresh click after reconnect is sent, whole and once').toEqual([
    ['mouse_down', tabId.b, undefined, 80, 90, 960, 600, 1],
    ['mouse_up', tabId.b, undefined, 80, 90, 960, 600, 2],
  ])
  expect(hoverSent(), 'no old hover or drag input').toEqual([])
})

// ── 4f: closing and reopening the panel within the second ────────────────────
it('4f: after closing and reopening the panel within the second, sends no old input and a fresh click works', async () => {
  const s = await openPanel()
  announceTabs(s.socket, 1)
  emitFrame(s.video, 200)
  clickPicture(s.video, 40, 50)
  await time(100)
  expectNoPageInput(s.socket, 'before closing')
  s.unmount()
  await time()
  render(<BrowserLiveView sessionId={session_id} agentId="a1" canAnnotate />)
  expect(Socket.instances, 'fixture: the reopened panel has its own socket').toHaveLength(2)
  const socket = Socket.instances[1]
  const reopened = await attachPanel(socket, 1, 2, tabId.b, 700)
  expectNoPageInput(socket, 'after reopening within the second')
  expect(s.socket.ofType('browser_input'), 'the closed panel sent no fallback input').toEqual([])
  await time(300) // past the original one-second wait of the closed panel
  expectNoPageInput(socket, 'after the original one-second wait passed')
  clickPicture(reopened.video, 80, 90)
  await time(100)
  expect(rows(reliableSent()), 'only the fresh click after reopening is sent, whole and once').toEqual([
    ['mouse_down', tabId.b, undefined, 80, 90, 960, 600, 1],
    ['mouse_up', tabId.b, undefined, 80, 90, 960, 600, 2],
  ])
  expect(hoverSent(), 'no old hover or drag input').toEqual([])
})
