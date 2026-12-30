import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { decodeBrowserInput } from '@/lib/browserInputCodec'
import { useUiStore } from '@/store/ui'
import { tabButtonId, tabFixture, tabId, tabOperand } from '../../../tests/browser-live-tab-operand'
import { serverReport } from '../../../tests/browser-input-v2-packet-fixture'
import { BrowserLiveView } from './BrowserLiveView'
import { emitBrowserFrame, installBrowserFrameCallbacks } from './browserFrameTestUtils'

// Native transport fixtures adapted from BrowserLiveView.2334-v2.test.tsx.
// Both WebRTC sessions, signaling, frame gating and input handlers stay real.
const offerSdp = 'v=0\r\na=candidate:1 1 udp 2122260223 192.0.2.1 5000 typ host\r\n'

class Socket {
  static OPEN = 1
  static instances: Socket[] = []
  readyState = Socket.OPEN
  bufferedAmount = 0
  frames: Record<string, unknown>[] = []
  onopen?: () => void
  onmessage?: (event: { data: string }) => void
  constructor() { Socket.instances.push(this) }
  send(data: string) { this.frames.push(JSON.parse(data)) }
  close() { this.readyState = 3 }
  publish(frame: unknown) { act(() => this.onmessage?.({ data: JSON.stringify(frame) })) }
  ofType(type: string) { return this.frames.filter(frame => frame.type === type) }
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
// Order items 1–3 refer to the wording/placement already pinned in the #2334 fixtures.
const lostText = "The browser didn't respond. Your last clicks and keys were not carried out."
const disconnected = "The live view isn't connected."
const noticeId = 'browser-live-inputs-dropped'
const firstRetryMs = 1_000 // First automatic retry in the existing #2334 S9 schedule.
const flushMs = 100 // Drain the coalesced wheel and pointer sends, well before the first retry.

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

function acknowledge(socket: Socket, cmd: Record<string, unknown>, ok: boolean, generation: number) {
  socket.publish({ type: 'browser_input_control_ack', session_id, ok,
    input_epoch: cmd.input_epoch, control_epoch: cmd.control_epoch,
    ...(ok ? { capture_id, capture_generation: generation } : {}) })
}

function picture(socket: Socket, generation: number, id: string) {
  // Matching server/compositor markers identify this fixture picture, not elapsed time.
  const marker = 100 * generation
  const video = screen.getByTestId<HTMLVideoElement>('browser-live-video')
  Object.defineProperties(video, {
    videoWidth: { value: size.width, configurable: true },
    videoHeight: { value: size.height, configurable: true },
  })
  fireEvent.loadedMetadata(video)
  socket.publish({ type: 'browser_video_health', session_id, state: 'recovered', capture_id,
    capture_generation: generation, rtp_timestamp: marker, css_width: size.width, css_height: size.height, ...tabOperand(id) })
  act(() => emitBrowserFrame(video, { rtpTimestamp: marker, expectedDisplayTime: performance.now() }))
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
  picture(socket, 1, tabId.a)
  const frame = screen.getByTestId('browser-live-frame')
  const panel = frame.closest<HTMLElement>('[data-input-mode="dedicated"]')
  if (!panel) throw new Error('Fixture: no dedicated input panel')
  expect(panel).toHaveAttribute('data-input-state', 'ready')
  return { ...view, socket, frame, panel }
}

type View = Awaited<ReturnType<typeof openPanel>>

async function refuseSizeAndOpenTab() {
  const s = await openPanel()
  vi.spyOn(s.frame, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, size.width, size.height))
  fireEvent(window, new Event('resize'))
  await time(900) // From #2334's viewport fixture: pass debounce plus settle, not an input retry.
  fireEvent.click(screen.getByRole('button', { name: 'Open new tab' }))
  const commands = s.socket.frames.filter(f => f.type === 'browser_viewport' || f.type === 'browser_tab_action')
  expect(commands, 'L07: one ordered size command, then one ordered open-tab command').toEqual([
    expect.objectContaining({ type: 'browser_viewport', ...size, input_epoch: 1, control_epoch: 1 }),
    expect.objectContaining({ type: 'browser_tab_action', action: 'open', input_epoch: 1, control_epoch: 2 }),
  ])
  expect(s.panel).toHaveAttribute('data-input-state', 'switching')
  acknowledge(s.socket, commands[0], false, 1)
  acknowledge(s.socket, commands[1], false, 1)
  s.socket.publish({ type: 'browser_tabs', session_id, active_index: 1, tabs: [tabA, tabB] })
  expect(screen.getByTestId(tabButtonId(tabId.b)), 'L07: B has opened despite the negative control acknowledgements').toHaveAttribute('aria-pressed', 'true')
  picture(s.socket, 2, tabId.b)
  expect(s.panel, 'L07: the picture wait has ended but input is still down').toHaveAttribute('data-input-blocked-by', 'input-state:failed')
  const releases = s.socket.ofType('browser_control')
  expect(releases, 'fixture: failed input requested one retirement').toEqual([
    expect.objectContaining({ action: 'release', input_epoch: 1, control_epoch: 3 }),
  ])
  const [release] = releases
  const failedAt = Date.now()
  return {
    ...s,
    async beginRetry() {
      acknowledge(s.socket, release, true, 2)
      await time(failedAt + firstRetryMs - Date.now() - 1)
      expect(s.socket.ofType('browser_input_offer'), 'no retry offer before the first deadline').toHaveLength(1)
      await time(1)
      expect(s.panel, 'L07: new picture still visible; retry is now negotiating').toHaveAttribute('data-input-blocked-by', 'input-state:connecting')
      const offers = s.socket.ofType('browser_input_offer')
      expect(offers, 'automatic retry actually sent a second offer').toHaveLength(2)
      expect(offers[1]).toMatchObject({ input_epoch: 2, control_epoch: 3 })
      return offers[1]
    },
  }
}

function pointer(target: HTMLElement, event: 'down' | 'up' | 'move', x = 20, y = 30, buttons = event === 'up' ? 0 : 1) {
  const fire = event === 'down' ? fireEvent.pointerDown : event === 'up' ? fireEvent.pointerUp : fireEvent.pointerMove
  fire(target, { clientX: x, clientY: y, pointerId: 1, pointerType: 'mouse', button: 0, buttons })
}

function clickPicture(video: HTMLElement, x = 20, y = 30) {
  pointer(video, 'down', x, y)
  pointer(video, 'up', x, y)
}

function textSink() {
  const sink = screen.getByRole('textbox', { name: 'Remote browser text input' })
  act(() => sink.focus())
  expect(sink, 'fixture: the native text entry target has focus').toHaveFocus()
  return sink
}

const gestures = {
  press: () => clickPicture(screen.getByTestId('browser-live-video')),
  wheel: ({ frame }: View) => fireEvent.wheel(frame, { clientX: 20, clientY: 30, deltaY: 120 }),
  key: ({ frame }: View) => {
    const key = { key: 'ArrowLeft', code: 'ArrowLeft', keyCode: 37 }
    fireEvent.keyDown(frame, key)
    fireEvent.keyUp(frame, key)
  },
  'typed text': () => {
    const sink = textSink()
    fireEvent.compositionStart(sink)
    fireEvent.compositionEnd(sink, { data: 'é' })
  },
  'drag start': ({ frame }: View) => {
    pointer(frame, 'down')
    pointer(frame, 'move', 60, 70)
    pointer(frame, 'up', 60, 70)
  },
  paste: () => fireEvent.paste(textSink(), { clipboardData: { getData: () => 'only on the clipboard' } }),
}

function expectNoTraffic(socket: Socket, stage: string) {
  expect(Peer.inputs.flatMap(peer => peer.reliable.sent), `${stage}: ordered inputs`).toEqual([])
  expect(Peer.inputs.flatMap(peer => peer.hover.sent), `${stage}: hover inputs`).toEqual([])
  expect(Peer.media?.mediaInput.sends, `${stage}: no fallback to the media channel`).toEqual([])
  expect(socket.ofType('browser_input'), `${stage}: no fallback to signaling for page input`).toEqual([])
}

function expectNoLoss(stage: string) {
  expect(screen.queryAllByText(lostText), `${stage}: no lost-input message`).toEqual([])
  expect(screen.queryAllByTestId(noticeId), `${stage}: no loss strip with different wording`).toEqual([])
  expect(useUiStore.getState().toasts, `${stage}: no notification elsewhere`).toEqual([])
}

function expectOneLoss(panel: HTMLElement, stage: string, expectedText = lostText) {
  const strips = within(panel).queryAllByTestId(noticeId)
  // Keep the no-send/no-replay assertions running on the unfixed build, too.
  expect.soft(strips.map(node => node.textContent), `${stage}: one existing in-panel lost-input message`).toEqual([expectedText])
  if (strips.length === 1) {
    expect(strips[0]).toBeVisible()
    expect(strips[0]).toHaveRole('status')
    expect(screen.queryAllByText(expectedText), 'no additional copy elsewhere').toEqual(strips)
  }
  expect(useUiStore.getState().toasts, `${stage}: no duplicate toast`).toEqual([])
}

const outages = ['failed with retry pending', 'connecting'] as const

it.each(outages.flatMap(outage => Object.entries(gestures).map(([label, gesture]) => ({ outage, label, gesture }))))(
  'reports a lost $label once without sending or replaying it while $outage',
  async ({ outage, label, gesture }) => {
    const s = await refuseSizeAndOpenTab()
    const retry = outage === 'connecting' ? await s.beginRetry() : undefined
    expectNoLoss('before the gesture')
    gesture(s)
    await time(flushMs)
    expectNoTraffic(s.socket, 'blocked gesture')
    expectOneLoss(s.panel, `${label} while ${outage}`)

    answerInput(s.socket, retry ?? await s.beginRetry())
    await time(flushMs)
    expect(s.panel, 'fixture: the retry answer opened input again').toHaveAttribute('data-input-state', 'ready')
    expectNoTraffic(s.socket, 'after input recovers, without another gesture')
    expectOneLoss(s.panel, 'after recovery but before the fresh press')
    const video = screen.getByTestId('browser-live-video')
    pointer(video, 'down', 80, 90) // Not the discarded gesture's position.
    expectNoLoss('first fresh press, before release')
    pointer(video, 'up', 80, 90)
    await time(flushMs)
    expect(Peer.inputs.flatMap(peer => peer.reliable.sent.map(({ kind, tab_id, x, y, input_epoch, reliable_seq }) =>
      [kind, tab_id, x, y, input_epoch, reliable_seq])), 'only one fresh click goes to tab B on the replacement peer').toEqual([
      ['mouse_down', tabId.b, 80, 90, 2, 1], ['mouse_up', tabId.b, 80, 90, 2, 2],
    ])
    expect(Peer.inputs.flatMap(peer => peer.hover.sent)).toEqual([])
    expect(Peer.media?.mediaInput.sends).toEqual([])
    expect(s.socket.ofType('browser_input')).toEqual([])
  },
)

it('pins the exact visible in-panel message during the existing switching state', async () => {
  const s = await openPanel()
  fireEvent.click(screen.getByRole('button', { name: 'Open new tab' }))
  expect(s.panel).toHaveAttribute('data-input-blocked-by', 'input-state:switching')
  expectNoLoss('pending control without a press')
  gestures.press()
  expectOneLoss(s.panel, 'press while switching', "The new tab wasn't on screen yet, so your last click or key wasn't carried out. Try again.")
  expectNoTraffic(s.socket, 'switching')
})

it('leaves only the connection message and one Retry after terminal input failure', async () => {
  const s = await openPanel()
  const [peer] = Peer.inputs
  peer.reliable.receive(serverReport({ type: 'browser_input_dropped', input_epoch: 1,
    control_epoch: 0, through_seq: 1, lost_unstarted: true }).slice(0, -1))
  expect(s.panel).toHaveAttribute('data-input-state', 'failed')
  const [release] = s.socket.ofType('browser_control')
  expect(release, 'fixture: the failed peer was retired').toMatchObject({ action: 'release', input_epoch: 1 })
  acknowledge(s.socket, release, true, 1)
  await time(firstRetryMs)
  expect(s.socket.ofType('browser_input_offer'), 'terminal failure is not in the automatic-retry window').toHaveLength(1)
  expect(screen.getByRole('button', { name: 'Retry' })).toBeVisible()
  gestures.press()
  await time(flushMs)
  expectNoLoss('terminal failure with its own message')
  expect(screen.getByText(disconnected)).toBeVisible()
  expect(screen.getAllByRole('button', { name: 'Retry' })).toHaveLength(1)
  expectNoTraffic(s.socket, 'terminal failure')
})

it.each(outages)('shows no lost-input message for a buttonless mouse move while %s', async outage => {
  const s = await refuseSizeAndOpenTab()
  if (outage === 'connecting') await s.beginRetry()
  pointer(screen.getByTestId('browser-live-video'), 'move', 60, 70, 0)
  await time(flushMs)
  expectNoLoss('unpressed mouse move')
  expectNoTraffic(s.socket, 'unpressed mouse move')
})

it.each(['watch only', 'annotate'] as const)('shows no lost-input message for a local press in %s mode', async mode => {
  const s = await refuseSizeAndOpenTab()
  await s.beginRetry()
  if (mode === 'watch only') {
    s.socket.publish({ type: 'browser_status', state: 'attached', watch_only: true })
    expect(screen.getByRole('button', { name: 'Open new tab' })).toBeDisabled()
  } else {
    fireEvent.click(screen.getByRole('button', { name: 'Annotate a region' }))
    expect(screen.getByRole('button', { name: 'Exit annotate mode' })).toHaveAttribute('aria-pressed', 'true')
  }
  expect(s.panel, 'fixture: input is still trying to connect').toHaveAttribute('data-input-state', 'connecting')
  if (mode === 'annotate') {
    pointer(s.frame, 'down')
    pointer(s.frame, 'move', 60, 70)
    expect(screen.getByTestId('annotate-selection-box'), 'the drag is handled locally').toBeVisible()
  } else gestures.press()
  await time(flushMs)
  expectNoLoss(mode)
  expectNoTraffic(s.socket, mode)
})

it('shows no lost-input message or replay after the panel closes during a retry wait', async () => {
  const s = await refuseSizeAndOpenTab()
  const oldPicture = screen.getByTestId('browser-live-video')
  s.unmount()
  clickPicture(oldPicture)
  await time(firstRetryMs + 1)
  expect(screen.queryAllByTestId('browser-live-frame')).toEqual([])
  expect(s.socket.readyState).toBe(3)
  expect(s.socket.ofType('browser_input_offer')).toHaveLength(1)
  expect(Peer.inputs).toHaveLength(1)
  expectNoLoss('closed panel')
  expectNoTraffic(s.socket, 'closed panel')
})

// A retry can still be waiting for the server to confirm the release after its own
// timer has run out. A press in that time is lost and has to be reported.
it('reports a lost press while failed after the retry deadline, release ACK still pending', async () => {
  const s = await refuseSizeAndOpenTab()
  await time(firstRetryMs + 1)
  expect(s.panel).toHaveAttribute('data-input-state', 'failed')
  expect(s.socket.ofType('browser_input_offer'), 'no retry offer while the release is unacknowledged').toHaveLength(1)
  gestures.press()
  await time(flushMs)
  expectOneLoss(s.panel, 'press while failed awaiting release ACK after retry deadline')
  expectNoTraffic(s.socket, 'press while the release is unconfirmed')
})

// A refused release ends the automatic retries. The connection message covers this
// state after 15 seconds; the lost-input line belongs only to a retry that is waiting.
it('shows no lost-input message after a refused release, before the 15 s connection message', async () => {
  const s = await refuseSizeAndOpenTab()
  const [release] = s.socket.ofType('browser_control')
  acknowledge(s.socket, release, false, 1)
  await time(firstRetryMs + 200)
  expect(s.panel).toHaveAttribute('data-input-state', 'failed')
  expect(screen.queryByText(disconnected), 'fixture: the 15 s connection message is not yet shown').toBeNull()
  gestures.press()
  await time(flushMs)
  expectNoLoss('press after refused release, before connection message')
  expectNoTraffic(s.socket, 'press after a refused release')
})
