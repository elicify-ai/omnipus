import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { decodeBrowserInput } from '@/lib/browserInputCodec'
import { useUiStore } from '@/store/ui'
import { serverReport } from '../../../tests/browser-input-v2-packet-fixture'
import { tabFixture, tabId } from '../../../tests/browser-live-tab-operand'
import { BrowserLiveView } from './BrowserLiveView'
import { emitBrowserFrame, installBrowserFrameCallbacks } from './browserFrameTestUtils'

// Keep the panel, signaling, frame gate and dedicated input state machine real.
// Only the native sockets, peers, compositor, geometry and clock are fixtures.
const offerSdp = 'v=0\r\na=candidate:1 1 udp 2122260223 192.0.2.1 5000 typ host\r\n'
const sessionId = 's1'
const captureId = 'a'.repeat(64)
const size = { width: 960, height: 600 }
const resized = { width: 1024, height: 640 }
const tabA = tabFixture(tabId.a, { title: 'Page A' })
const tabB = tabFixture(tabId.b, { title: 'Page B' })
const noticeId = 'browser-live-inputs-dropped'
const tabNotice = "The new tab wasn't on screen yet, so your last click or key wasn't carried out. Try again."
const browserNotice = "The browser didn't respond. Your last clicks and keys were not carried out."
const noticeLifetime = 10_000 // Click-repair brief: ten seconds.
const afterTabChange = 300 // Outside the excluded first 250 ms after a different tab is shown.
const viewportSettle = 900 // Same viewport fixture window as clickKeep.
const point = { x: 40, y: 50 }

type Frame = Record<string, unknown>

class Socket {
  static OPEN = 1
  static instances: Socket[] = []
  readyState = Socket.OPEN
  bufferedAmount = 0
  frames: Frame[] = []
  onopen?: () => void
  onmessage?: (event: { data: string }) => void
  onclose?: (event: CloseEvent) => void
  constructor() { Socket.instances.push(this) }
  send(data: string) { this.frames.push(JSON.parse(data)) }
  close() { this.readyState = 3 }
  publish(frame: unknown) { act(() => this.onmessage?.({ data: JSON.stringify(frame) })) }
  ofType(type: string) { return this.frames.filter(frame => frame.type === type) }
  disconnect() {
    act(() => {
      this.close()
      this.onclose?.(new CloseEvent('close', { code: 1006 }))
    })
  }
}

class Channel {
  readyState = 'open'
  bufferedAmount = 0
  onmessage: ((event: MessageEvent) => void) | null = null
  onclose: (() => void) | null = null
  sent: ReturnType<typeof decodeBrowserInput>[] = []
  send(bytes: Uint8Array) { this.sent.push(decodeBrowserInput(bytes)) }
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
  connectionState: RTCPeerConnectionState = 'connected'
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

function answerInput(socket: Socket, offer: Frame) {
  socket.publish({ type: 'browser_input_answer', session_id: sessionId, sdp: 'input answer',
    offer_id: offer.offer_id, input_epoch: offer.input_epoch, control_epoch: offer.control_epoch })
}

function acknowledge(socket: Socket, cmd: Frame, generation: number, ok = true) {
  socket.publish({ type: 'browser_input_control_ack', session_id: sessionId, ok,
    input_epoch: cmd.input_epoch, control_epoch: cmd.control_epoch,
    ...(ok ? { capture_id: captureId, capture_generation: generation } : { reason: 'Browser control failed. Retry input.' }) })
}

function announceTabs(socket: Socket, index: number, tabs = [tabA, tabB]) {
  socket.publish({ type: 'browser_tabs', session_id: sessionId, active_index: index, tabs })
}

function announcePicture(socket: Socket, generation: number, tab: string, dims = size) {
  socket.publish({ type: 'browser_video_health', session_id: sessionId, state: 'recovered', capture_id: captureId,
    capture_generation: generation, rtp_timestamp: 100 * generation, css_width: dims.width, css_height: dims.height, tab_id: tab })
}

function picture(socket: Socket, generation: number, tab: string) {
  const video = screen.getByTestId<HTMLVideoElement>('browser-live-video')
  Object.defineProperties(video, {
    videoWidth: { value: size.width, configurable: true },
    videoHeight: { value: size.height, configurable: true },
  })
  fireEvent.loadedMetadata(video)
  announcePicture(socket, generation, tab)
  act(() => emitBrowserFrame(video, { rtpTimestamp: 100 * generation, expectedDisplayTime: performance.now() }))
  expect(video, 'fixture: a picture is visible').toBeVisible()
  expect(screen.queryByTestId('browser-live-waiting-overlay'), 'fixture: the picture is presented').toBeNull()
  return video
}

async function attach(socket: Socket, shown: boolean, generation: number, activeIndex: 0 | 1 | null = 0) {
  act(() => socket.onopen?.())
  socket.publish({ type: 'browser_status', state: 'attached' })
  if (activeIndex !== null) announceTabs(socket, activeIndex)
  socket.publish({ type: 'browser_webrtc_state', available: true })
  await time(1)
  const offers = socket.ofType('browser_input_offer')
  const mediaOffers = socket.ofType('browser_webrtc_offer')
  expect(offers, 'fixture: one input offer').toHaveLength(1)
  expect(mediaOffers, 'fixture: one picture offer').toHaveLength(1)
  answerInput(socket, offers[0])
  socket.publish({ type: 'browser_webrtc_answer', sdp: 'video answer', offer_id: mediaOffers[0].offer_id,
    capture_id: captureId, capture_generation: generation })
  await time()
  if (!Peer.media) throw new Error('Fixture: no native media receiver')
  Peer.media.presentStream()
  if (shown) picture(socket, generation, tabId.a)
  const frame = screen.getByTestId('browser-live-frame')
  const bounds = new DOMRect(0, 0, size.width, size.height)
  if (vi.isMockFunction(frame.getBoundingClientRect)) vi.mocked(frame.getBoundingClientRect).mockReturnValue(bounds)
  else vi.spyOn(frame, 'getBoundingClientRect').mockReturnValue(bounds)
  await time(viewportSettle)
  const viewport = socket.ofType('browser_viewport').at(-1)
  if (viewport && typeof viewport.control_epoch === 'number') acknowledge(socket, viewport, generation)
  await time()
  return { socket, frame, panel: frame.closest('[data-input-mode="dedicated"]') }
}

async function openPanel(shown = true) {
  render(<BrowserLiveView sessionId={sessionId} agentId="a1" />)
  expect(Socket.instances, 'fixture: one panel signaling connection').toHaveLength(1)
  const s = await attach(Socket.instances[0], shown, 1)
  expect(s.panel, 'fixture: the input connection starts ready').toHaveAttribute('data-input-state', 'ready')
  return s
}

type View = Awaited<ReturnType<typeof openPanel>>

const tabButton = (name: 'Page A' | 'Page B') => screen.getByRole('button', { name })
const tapTab = (name: 'Page A' | 'Page B') => fireEvent.click(tabButton(name))
const commands = (socket: Socket) => socket.ofType('browser_tab_action')
const tabActions = (socket: Socket) => commands(socket).map(({ action, tab_id }) => [action, tab_id])
const reliable = () => Peer.inputs.flatMap(peer => peer.reliable.sent)

function clickPicture(frame: HTMLElement, x = point.x, y = point.y) {
  const event = { clientX: x, clientY: y, pointerId: 1, pointerType: 'mouse', button: 0, buttons: 1 }
  fireEvent.pointerDown(frame, event)
  fireEvent.pointerUp(frame, { ...event, buttons: 0 })
}

const keys = [
  { key: 'a', code: 'KeyA', keyCode: 65, text: 'a', modifiers: 0 },
  { key: 'Shift', code: 'ShiftLeft', keyCode: 16, text: undefined, modifiers: 8 },
  { key: 'Enter', code: 'Enter', keyCode: 13, text: undefined, modifiers: 0 },
] as const

function pressKey(frame: HTMLElement, key = 'a', code = 'KeyA', keyCode = 65) {
  fireEvent.keyDown(frame, { key, code, keyCode, shiftKey: key === 'Shift' })
  fireEvent.keyUp(frame, { key, code, keyCode, shiftKey: false })
}

function expectNotice(text: string, why: string) {
  const lines = screen.queryAllByTestId(noticeId)
  expect(lines.map(line => line.textContent), why).toEqual([text])
  expect(lines[0], `${why}: visible on screen`).toBeVisible()
}

function expectNoPageInput(socket: Socket) {
  expect(reliable(), 'the refused gesture sends no ordered input').toEqual([])
  expect(Peer.inputs.flatMap(peer => peer.hover.sent), 'the refused gesture sends no hover input').toEqual([])
  expect(Peer.media?.mediaInput.sent, 'the refused gesture does not fall back to the picture connection').toEqual([])
  expect(socket.ofType('browser_input'), 'the refused gesture does not fall back to signaling').toEqual([])
}

function expectOneClick(tab: string, from = 0) {
  expect(reliable().slice(from).map(({ kind, tab_id, x, y }) => [kind, tab_id, x, y]), 'one complete click reaches the displayed page').toEqual([
    ['mouse_down', tab, point.x, point.y], ['mouse_up', tab, point.x, point.y],
  ])
}

function completeSwitch(s: View, command: Frame, target: 'Page A' | 'Page B', generation: number) {
  const id = target === 'Page A' ? tabId.a : tabId.b
  announceTabs(s.socket, target === 'Page A' ? 0 : 1)
  acknowledge(s.socket, command, generation)
  picture(s.socket, generation, id)
  expect(tabButton(target)).toHaveAttribute('aria-pressed', 'true')
}

it('leaves the shown front tab alone and sends the very next click once without a message', async () => {
  const s = await openPanel()
  expect(tabButton('Page A')).toHaveAttribute('aria-pressed', 'true')
  tapTab('Page A')
  clickPicture(s.frame)
  await time()
  expect.soft(tabActions(s.socket), 'tapping the already shown tab sends no tab command').toEqual([])
  expectOneClick(tabId.a)
  expect(screen.queryByTestId(noticeId), 'the click shows no refusal').toBeNull()
})

it.each([false, true])('sends rapid taps on the other tab and back in order and returns to the first tab (unrelated list update: %s)', async unrelatedList => {
  const s = await openPanel()
  tapTab('Page B')
  if (unrelatedList) announceTabs(s.socket, 0, [tabA, { ...tabB, url: 'https://example.com/updated-title' }])
  expect(tabButton('Page A'), 'no command answer has made the other tab active').toHaveAttribute('aria-pressed', 'true')
  tapTab('Page A')
  expect(tabActions(s.socket), 'both taps go out before either command is answered').toEqual([
    ['switch', tabId.b], ['switch', tabId.a],
  ])
  announceTabs(s.socket, 1)
  acknowledge(s.socket, commands(s.socket)[0], 2)
  completeSwitch(s, commands(s.socket)[1], 'Page A', 3)
  expect(tabButton('Page B')).toHaveAttribute('aria-pressed', 'false')
})

it('lets a tap return to the shown tab when the switch is accepted before the tab list changes', async () => {
  const s = await openPanel()
  tapTab('Page B')
  expect(tabActions(s.socket), 'the first tap sends one switch').toEqual([['switch', tabId.b]])
  acknowledge(s.socket, commands(s.socket)[0], 2)
  expect(tabButton('Page A'), 'the reply alone has not changed the front tab').toHaveAttribute('aria-pressed', 'true')
  tapTab('Page A')
  const sent = [['switch', tabId.b], ['switch', tabId.a]]
  expect(tabActions(s.socket), 'a return tap still goes out before the list changes').toEqual(sent)
  announceTabs(s.socket, 1)
  completeSwitch(s, commands(s.socket)[1], 'Page A', 3)
  await time(afterTabChange)
  tapTab('Page A')
  expect(tabActions(s.socket), 'a tap sends nothing once the reply, list and picture agree').toEqual(sent)
})

it('lets a tap on the newly shown front tab go through while the switch reply is still due', async () => {
  const s = await openPanel()
  tapTab('Page B')
  expect(tabActions(s.socket), 'the first tap sends one switch').toEqual([['switch', tabId.b]])
  announceTabs(s.socket, 1)
  picture(s.socket, 2, tabId.b)
  expect(tabButton('Page B'), 'the list already puts the new picture’s tab in front').toHaveAttribute('aria-pressed', 'true')
  await time(afterTabChange)
  tapTab('Page B')
  const sent = [['switch', tabId.b], ['switch', tabId.b]]
  expect(tabActions(s.socket), 'the list and picture alone do not make this tap a no-op').toEqual(sent)
  acknowledge(s.socket, commands(s.socket)[0], 2)
  completeSwitch(s, commands(s.socket)[1], 'Page B', 3)
  await time(afterTabChange)
  tapTab('Page B')
  expect(tabActions(s.socket), 'after both the numbered reply and list, a front-tab tap sends nothing').toEqual(sent)
})

it('leaves the front tab alone and sends a click when the tab just switched to has already closed', async () => {
  const s = await openPanel()
  tapTab('Page B')
  const sent = [['switch', tabId.b]]
  expect(tabActions(s.socket), 'the first tap sends one switch').toEqual(sent)
  acknowledge(s.socket, commands(s.socket)[0], 2)
  announceTabs(s.socket, 0, [tabA]) // The accepted target closed before the next tab list.
  expect(tabButton('Page A')).toHaveAttribute('aria-pressed', 'true')
  expect(screen.queryByRole('button', { name: 'Page B' })).toBeNull()
  picture(s.socket, 3, tabId.a)
  await time(afterTabChange)
  tapTab('Page A')
  clickPicture(s.frame)
  expect.soft(tabActions(s.socket), 'the missing target does not keep the old switch pending').toEqual(sent)
  expectOneClick(tabId.a)
})

it('leaves the newly shown front tab alone after the switch has been answered', async () => {
  const s = await openPanel()
  tapTab('Page B')
  expect(tabActions(s.socket)).toEqual([['switch', tabId.b]])
  completeSwitch(s, commands(s.socket)[0], 'Page B', 2)
  await time(afterTabChange)
  tapTab('Page B')
  expect(tabActions(s.socket), 'only the command that changed the front tab was sent').toEqual([['switch', tabId.b]])
})

it('leaves the front tab alone and accepts a click after a switch is refused and input recovers', async () => {
  const s = await openPanel()
  tapTab('Page B')
  expect(tabActions(s.socket)).toEqual([['switch', tabId.b]])
  acknowledge(s.socket, commands(s.socket)[0], 1, false)
  s.socket.publish({ type: 'browser_status', state: 'error', session_id: sessionId, operation_only: true,
    message: 'That tab is no longer open.' })
  const releases = s.socket.ofType('browser_control').filter(f => f.action === 'release')
  expect(releases, 'fixture: failed input has one release to acknowledge').toHaveLength(1)
  acknowledge(s.socket, releases[0], 1)
  await time(1_000) // Covers the first automatic input retry; the original picture stays.
  const offers = s.socket.ofType('browser_input_offer')
  expect(offers, 'fixture: a fresh input offer after the refusal').toHaveLength(2)
  answerInput(s.socket, offers[1])
  await time()
  expect(s.panel, 'fixture: input has recovered').toHaveAttribute('data-input-state', 'ready')
  expect(tabButton('Page A')).toHaveAttribute('aria-pressed', 'true')
  tapTab('Page A')
  clickPicture(s.frame)
  expect.soft(tabActions(s.socket), 'the refused switch no longer makes a front-tab tap send a command').toEqual([['switch', tabId.b]])
  expectOneClick(tabId.a)
})

it('leaves the front tab alone and accepts a click after losing the connection during a switch', async () => {
  const s = await openPanel()
  tapTab('Page B')
  expect(tabActions(s.socket)).toEqual([['switch', tabId.b]])
  s.socket.disconnect()
  await time(1_000) // Same signaling reconnect window as clickKeep.
  expect(Socket.instances, 'fixture: the panel reconnected').toHaveLength(2)
  const recovered = await attach(Socket.instances[1], true, 2)
  expect(recovered.panel, 'fixture: input is ready on the replacement connection').toHaveAttribute('data-input-state', 'ready')
  expect(tabButton('Page A')).toHaveAttribute('aria-pressed', 'true')
  tapTab('Page A')
  clickPicture(recovered.frame)
  expect.soft(tabActions(recovered.socket), 'the lost command does not keep a switch pending on the new connection').toEqual([])
  expectOneClick(tabId.a)
})

// Characterization controls: the brief explicitly preserves these taps as today.
it('still sends a tap on the front tab when its first picture has not arrived', async () => {
  const s = await openPanel(false)
  expect(tabButton('Page A')).toHaveAttribute('aria-pressed', 'true')
  tapTab('Page A')
  expect(tabActions(s.socket)).toEqual([['switch', tabId.a]])
})

const tabCommands = [
  { action: 'switch', control: 'Page B', id: tabId.b },
  { action: 'open', control: 'Open new tab', id: undefined },
  { action: 'close', control: 'Close tab: Page A', id: tabId.a },
] as const

it.each(tabCommands.slice(1))('still sends a tap on the front tab while waiting for $control to finish', async ({ action, control, id }) => {
  const s = await openPanel()
  fireEvent.click(screen.getByRole('button', { name: control }))
  expect(tabButton('Page A')).toHaveAttribute('aria-pressed', 'true')
  tapTab('Page A')
  expect(tabActions(s.socket)).toEqual([[action, id], ['switch', tabId.a]])
})

async function withRefusal(kind: 'new tab' | 'browser did not respond') {
  const s = await openPanel()
  if (kind === 'new tab') {
    tapTab('Page B')
    expect(tabActions(s.socket)).toEqual([['switch', tabId.b]])
    announceTabs(s.socket, 1)
    acknowledge(s.socket, commands(s.socket)[0], 2)
    pressKey(s.frame)
    expectNoPageInput(s.socket)
    expectNotice(tabNotice, 'fixture: the key was lost before the new picture')
    picture(s.socket, 2, tabId.b)
    await time(afterTabChange)
    return { ...s, text: tabNotice, tab: tabId.b, elapsed: afterTabChange }
  }
  clickPicture(s.frame)
  expectOneClick(tabId.a)
  const input = reliable().at(-1)!
  Peer.inputs.at(-1)!.reliable.receive(serverReport({ type: 'browser_input_dropped', input_epoch: input.input_epoch!,
    control_epoch: input.control_epoch!, through_seq: input.reliable_seq!, lost_unstarted: true }))
  expectNotice(browserNotice, 'fixture: the server confirms that the click was not carried out')
  return { ...s, text: browserNotice, tab: tabId.a, elapsed: 0 }
}

const refusals = ['new tab', 'browser did not respond'] as const

it.each(refusals.flatMap(reason => keys.map(key => ({ reason, ...key }))))('keeps the $reason message while forwarding $key unchanged', async ({ reason, key, code, keyCode, text, modifiers }) => {
  const s = await withRefusal(reason)
  const before = reliable().length
  pressKey(s.frame, key, code, keyCode)
  expect(reliable().slice(before).map(f => [f.kind, f.tab_id, f.key, f.code, f.key_code, f.text, f.modifiers ?? 0]),
    'the page receives the exact physical key and any typed character').toEqual([
    ['key_down', s.tab, key, code, keyCode, text, modifiers], ['key_up', s.tab, key, code, keyCode, undefined, 0],
  ])
  expectNotice(s.text, 'typing does not dismiss the refusal')
})

it.each(refusals)('clears the %s message on F6 without sending F6 to the page', async reason => {
  const s = await withRefusal(reason)
  const before = reliable().length
  pressKey(s.frame, 'F6', 'F6', 117)
  expect(screen.queryByTestId(noticeId)).toBeNull()
  expect(reliable().slice(before)).toEqual([])
  expect(screen.getByRole('textbox', { name: 'Address bar' })).toHaveFocus()
})

it.each(refusals)('keeps the %s message until ten seconds have passed', async reason => {
  const s = await withRefusal(reason)
  await time(noticeLifetime - s.elapsed - 1)
  expectNotice(s.text, 'the message is still visible one millisecond before ten seconds')
  await time(1)
  expect(screen.queryByTestId(noticeId), 'the message is gone at ten seconds').toBeNull()
  await time(1)
  expect(screen.queryByTestId(noticeId), 'the message stays gone').toBeNull()
})

it.each(refusals)('clears the %s message on the next click that reaches the page', async reason => {
  const s = await withRefusal(reason)
  expectNotice(s.text, 'the message starts visible')
  const before = reliable().length
  clickPicture(s.frame)
  expectOneClick(s.tab, before)
  expect(screen.queryByTestId(noticeId), 'the next successful click clears it').toBeNull()
})

it.each(refusals)('keeps the %s message when a click cannot land on the picture', async reason => {
  const s = await withRefusal(reason)
  const before = reliable().length
  // The same panel becomes wider than its picture; x = 0 is in its side bar, not on the page.
  vi.mocked(s.frame.getBoundingClientRect).mockReturnValue(new DOMRect(0, 0, size.width * 2, size.height))
  clickPicture(s.frame, 0, point.y)
  expect(reliable().slice(before), 'a click outside the picture is not sent').toEqual([])
  expectNotice(s.text, 'a click not sent to the page cannot clear the message')
})

it.each(refusals)('shows one connection notice for ten seconds after the next click fails to send with the %s message visible', async reason => {
  const s = await withRefusal(reason)
  await time(9_500 - s.elapsed) // The original notice is half a second from expiry.
  const before = reliable().length
  const reject = vi.spyOn(Peer.inputs.at(-1)!.reliable, 'send').mockImplementationOnce(() => {
    throw new DOMException('The input connection cannot send.', 'OperationError')
  })
  clickPicture(s.frame)
  expect(reject.mock.calls.map(([bytes]) => decodeBrowserInput(bytes).kind), 'the native connection refused the actual press').toEqual(['mouse_down'])
  expect(reliable().slice(before), 'the failed press and its release are not delivered').toEqual([])
  expectNotice(browserNotice, 'the failed send replaces any prior wording with one connection notice')
  await time(noticeLifetime - 1)
  expectNotice(browserNotice, 'the connection notice is visible one millisecond before ten seconds from the failed send')
  await time(1)
  expect(screen.queryByTestId(noticeId), 'the connection notice expires ten seconds from the failed send').toBeNull()
})

it.each(tabCommands.flatMap(command => (['click', 'key'] as const).map(gesture => ({ ...command, gesture }))))(
  'shows the new-tab message for a refused $gesture while waiting for $control, before any answer',
  async ({ action, control, id, gesture }) => {
    const s = await openPanel()
    fireEvent.click(screen.getByRole('button', { name: control }))
    expect(tabActions(s.socket)).toEqual([[action, id]])
    expect(screen.queryByTestId(noticeId), 'starting a command is not an input refusal').toBeNull()
    if (gesture === 'click') clickPicture(s.frame)
    else pressKey(s.frame)
    expectNoPageInput(s.socket)
    expectNotice(tabNotice, 'an own tab command is in flight and its first picture has not arrived')
  },
)

it.each(tabCommands)('still shows the new-tab message after $control is answered but before the first new picture', async ({ action, control, id }) => {
  const s = await openPanel()
  fireEvent.click(screen.getByRole('button', { name: control }))
  expect(tabActions(s.socket)).toEqual([[action, id]])
  const next = action === 'open' ? tabFixture(tabId.c, { title: 'Page C' }) : tabB
  const tabs = action === 'open' ? [tabA, tabB, next] : action === 'close' ? [tabB] : [tabA, tabB]
  announceTabs(s.socket, tabs.indexOf(next), tabs)
  acknowledge(s.socket, commands(s.socket)[0], 2)
  announcePicture(s.socket, 2, next.id)
  expect(screen.getByRole('button', { name: next.title })).toHaveAttribute('aria-pressed', 'true')
  pressKey(s.frame)
  expectNoPageInput(s.socket)
  expectNotice(tabNotice, 'the tab is known but its picture has not been presented')
})

it('shows the browser-did-not-respond message for a key refused while a same-tab page change waits for its picture', async () => {
  const s = await openPanel()
  fireEvent.click(screen.getByRole('button', { name: 'Refresh page' }))
  expect(s.socket.ofType('browser_input').map(f => [f.kind, f.tab_id])).toEqual([['reload', tabId.a]])
  announcePicture(s.socket, 2, tabId.a) // New page boundary, but no new picture or command acknowledgement yet.
  pressKey(s.frame)
  expect(reliable(), 'the key is not sent to the changing page').toEqual([])
  expectNotice(browserNotice, 'there was no tab command')
})

it('shows the browser-did-not-respond message for a key refused while waiting for a resized picture', async () => {
  const s = await openPanel()
  const before = s.socket.ofType('browser_viewport').length
  vi.mocked(s.frame.getBoundingClientRect).mockReturnValue(new DOMRect(0, 0, resized.width, resized.height))
  fireEvent(window, new Event('resize'))
  await time(viewportSettle)
  expect(s.socket.ofType('browser_viewport').slice(before)).toEqual([expect.objectContaining(resized)])
  announcePicture(s.socket, 2, tabId.a, resized) // New size announced, but not shown or acknowledged.
  pressKey(s.frame)
  expectNoPageInput(s.socket)
  expectNotice(browserNotice, 'waiting for a new size is not a tab change')
})

it('shows the browser-did-not-respond message for a key refused after the input connection drops', async () => {
  const s = await openPanel()
  act(() => Peer.inputs.at(-1)!.reliable.close())
  pressKey(s.frame)
  expectNoPageInput(s.socket)
  expectNotice(browserNotice, 'the input connection is down, not changing tabs')
})

it('shows the new-tab message for a refused key before the first picture of a switch from elsewhere', async () => {
  const s = await openPanel()
  announceTabs(s.socket, 1)
  await time(afterTabChange)
  pressKey(s.frame)
  expect(tabActions(s.socket), 'the tab changed without a command from this panel').toEqual([])
  expectNoPageInput(s.socket)
  expectNotice(tabNotice, 'a tab change still counts when it was started elsewhere')
})

const openingNotice = 'Connecting to the live browser…'

function expectOnlyOpeningNotice(gesture: string) {
  expect.soft(screen.queryByText(openingNotice), `${gesture}: the opening message stays visible`).toBeVisible()
  expect.soft(screen.queryAllByTestId(noticeId).map(line => line.textContent),
    `${gesture}: neither lost-input message appears before the first picture`).toEqual([])
}

it('keeps the opening message after a click or key before the first picture', async () => {
  const clickView = render(<BrowserLiveView sessionId={sessionId} agentId="a1" />)
  const click = await attach(Socket.instances[0], false, 1)
  expect(click.panel, 'fixture: clicks have a ready input channel but no picture').toHaveAttribute('data-input-state', 'ready')
  expect(screen.getByText(openingNotice)).toBeVisible()
  clickPicture(click.frame)
  expectNoPageInput(click.socket)
  expectOnlyOpeningNotice('click in the empty panel')
  clickView.unmount()

  // Use a fresh panel so a stray click notice cannot make the key assertion fail.
  render(<BrowserLiveView sessionId={sessionId} agentId="a1" />)
  const socket = Socket.instances[1]
  act(() => socket.onopen?.())
  socket.publish({ type: 'browser_status', state: 'attached' })
  announceTabs(socket, 0)
  socket.publish({ type: 'browser_webrtc_state', available: true })
  await time(1)
  expect(socket.ofType('browser_input_offer'), 'fixture: input is still awaiting its first answer').toHaveLength(1)
  const mediaOffers = socket.ofType('browser_webrtc_offer')
  expect(mediaOffers, 'fixture: the panel has requested video').toHaveLength(1)
  socket.publish({ type: 'browser_webrtc_answer', sdp: 'video answer', offer_id: mediaOffers[0].offer_id,
    capture_id: captureId, capture_generation: 1 })
  await time()
  if (!Peer.media) throw new Error('Fixture: no native media receiver')
  Peer.media.presentStream() // Mount the frame without delivering any picture.
  const frame = screen.getByTestId('browser-live-frame')
  expect(frame.closest('[data-input-mode="dedicated"]')).toHaveAttribute('data-input-state', 'connecting')
  expect(screen.getByText(openingNotice)).toBeVisible()
  pressKey(frame)
  expectNoPageInput(socket)
  expectOnlyOpeningNotice('key while the first input connection is opening')
})

it('keeps the opening message after a click when the command connection drops before the first picture', async () => {
  const s = await openPanel(false)
  expect(screen.getByText(openingNotice)).toBeVisible()
  s.socket.disconnect()
  expect(screen.getByText(openingNotice), 'fixture: the panel is still opening after disconnection').toBeVisible()
  clickPicture(s.frame)
  expectNoPageInput(s.socket)
  expectOnlyOpeningNotice('click after the command connection drops')
})

it('shows the browser-did-not-respond message when a shown picture’s page size is still unknown', async () => {
  const s = await openPanel(false)
  const video = screen.getByTestId<HTMLVideoElement>('browser-live-video')
  Object.defineProperties(video, {
    videoWidth: { value: size.width, configurable: true },
    videoHeight: { value: size.height, configurable: true },
  })
  fireEvent.loadedMetadata(video)
  // The compositor can show the pixels before the gateway gives the page size used to map clicks.
  const firstPictureMarker = 100
  s.socket.publish({ type: 'browser_video_health', session_id: sessionId, state: 'recovered', capture_id: captureId,
    capture_generation: 1, rtp_timestamp: firstPictureMarker, tab_id: tabId.a })
  act(() => emitBrowserFrame(video, { rtpTimestamp: firstPictureMarker, expectedDisplayTime: performance.now() }))
  expect(video, 'fixture: the browser has presented the picture').toBeVisible()
  expect(screen.queryByText(openingNotice), 'fixture: the first-picture wait is over').not.toBeInTheDocument()
  expect(screen.queryByTestId(noticeId), 'fixture: nothing has been refused yet').toBeNull()
  clickPicture(video)
  expectNoPageInput(s.socket)
  expectNotice(browserNotice, 'a click cannot be mapped onto the page without its size')
})

async function reattach(activeIndex: 1 | null) {
  await time(1_000) // Same signaling reconnect window as the existing reconnect test.
  expect(Socket.instances, 'fixture: signaling opened a replacement socket').toHaveLength(2)
  return attach(Socket.instances[1], false, 2, activeIndex)
}

it('uses the browser-did-not-respond message while the command connection is down during a tab change', async () => {
  const s = await openPanel()
  announceTabs(s.socket, 1)
  expect(tabButton('Page B'), 'fixture: the list moved to B without showing B').toHaveAttribute('aria-pressed', 'true')
  s.socket.disconnect()
  expect(screen.queryByTestId(noticeId), 'a disconnect alone does not report a lost gesture').toBeNull()
  clickPicture(screen.getByTestId('browser-live-frame'))
  expectNoPageInput(s.socket)
  expectNotice(browserNotice, 'a gesture while signaling is down uses the connection wording')
})

it.each([
  { gesture: 'click', send: clickPicture },
  { gesture: 'key', send: pressKey },
])('refuses a $gesture with the new-tab message after reconnect until B is shown', async ({ send }) => {
  const s = await openPanel()
  announceTabs(s.socket, 1)
  expect(tabButton('Page B'), 'fixture: B is active before the disconnect').toHaveAttribute('aria-pressed', 'true')
  s.socket.disconnect()
  const recovered = await reattach(1)
  expect(tabButton('Page B'), 'fixture: the new attachment lists B first, with no picture of B').toHaveAttribute('aria-pressed', 'true')
  expect(recovered.panel, 'fixture: the replacement input channel is ready').toHaveAttribute('data-input-state', 'ready')
  expect(screen.queryByTestId(noticeId), 'nothing has been refused yet').toBeNull()
  send(recovered.frame)
  expectNoPageInput(recovered.socket)
  expect(s.socket.ofType('browser_input'), 'the old socket receives no page input either').toEqual([])
  const notices = screen.queryAllByTestId(noticeId)
  expect.soft(notices.map(line => line.textContent), 'B still needs its first picture after reattachment').toEqual([tabNotice])
  expect.soft(notices[0], 'the new-tab notice is visible').toBeVisible()

  picture(recovered.socket, 2, tabId.b)
  await time(afterTabChange)
  expectNoPageInput(recovered.socket)
  clickPicture(recovered.frame)
  expectOneClick(tabId.b)
})

it.each(tabCommands.slice(1))('uses the new-tab message for a click after $control before the first reconnect list', async ({ action, control, id }) => {
  const s = await openPanel()
  s.socket.disconnect()
  const recovered = await reattach(null)
  expect(tabButton('Page A'), 'fixture: the prior list is still displayed').toHaveAttribute('aria-pressed', 'true')
  fireEvent.click(screen.getByRole('button', { name: control }))
  expect(tabActions(recovered.socket), 'the tab command is sent before the reconnect list or a reply').toEqual([[action, id]])
  clickPicture(recovered.frame)
  expectNoPageInput(recovered.socket)
  expectNotice(tabNotice, 'an unanswered open or close is a tab change even before the list arrives')
})

it('sends a front-tab tap when the first reconnect list repeats the old tabs before an open reply', async () => {
  const s = await openPanel()
  s.socket.disconnect()
  const recovered = await reattach(null)
  fireEvent.click(screen.getByRole('button', { name: 'Open new tab' }))
  expect(tabActions(recovered.socket), 'fixture: an open went out before any list on this attachment').toEqual([['open', undefined]])
  announceTabs(recovered.socket, 0)
  expect(tabButton('Page A'), 'fixture: reconnect repeats the old list before the open is answered').toHaveAttribute('aria-pressed', 'true')
  // Present A so missing pixels cannot independently make a front-tab tap go through.
  picture(recovered.socket, 2, tabId.a)
  await time(afterTabChange)
  tapTab('Page A')
  expect(tabActions(recovered.socket), 'the repeated list is not a reply to the open and must not make the tap a no-op').toEqual([
    ['open', undefined], ['switch', tabId.a],
  ])
})

function failNextNativeInput() {
  return vi.spyOn(Peer.inputs.at(-1)!.reliable, 'send').mockImplementationOnce(() => {
    throw new DOMException('The input connection cannot send.', 'OperationError')
  })
}

it('keeps one notice for ten seconds from a second loss when a click fails at 9.5 seconds', async () => {
  const s = await withRefusal('browser did not respond')
  const before = reliable().length
  const lateLoss = 9_500 // F4: the original notice would otherwise expire in half a second.
  await time(lateLoss)
  expectNotice(browserNotice, 'the original notice is still visible before the second loss')
  const reject = failNextNativeInput()
  clickPicture(s.frame)
  expect(reject.mock.calls.map(([bytes]) => decodeBrowserInput(bytes).kind), 'the second press reaches and fails at native send').toEqual(['mouse_down'])
  expect(reliable().slice(before), 'the second click is not sent').toEqual([])
  expectNotice(browserNotice, 'the second loss leaves one visible line')
  await time(noticeLifetime - 1)
  expectNotice(browserNotice, 'the line is still visible one millisecond before ten seconds from the second loss')
  await time(1)
  expect(screen.queryByTestId(noticeId), 'the line expires ten seconds after the second loss').toBeNull()
})

const textPiece = 'two words'

function enterRemoteText(source: 'typed' | 'pasted', value = textPiece) {
  const sink = screen.getByRole('textbox', { name: 'Remote browser text input' })
  act(() => sink.focus())
  if (source === 'typed') fireEvent.input(sink, { target: { value }, inputType: 'insertText', data: value })
  else fireEvent.paste(sink, { clipboardData: { getData: (type: string) => type === 'text/plain' ? value : '' } })
}

async function recoverInput(s: View) {
  const releases = s.socket.ofType('browser_control').filter(f => f.action === 'release')
  expect(releases, 'fixture: the failed channel requests one retirement').toHaveLength(1)
  acknowledge(s.socket, releases[0], 1)
  await time(1_000) // Same automatic retry window as the refused-switch test.
  const offers = s.socket.ofType('browser_input_offer')
  expect(offers, 'fixture: a replacement input offer is sent').toHaveLength(2)
  answerInput(s.socket, offers[1])
  await time(1_000) // Also give delayed work time to reach the fresh input path.
  expect(s.panel, 'fixture: the replacement input channel is ready').toHaveAttribute('data-input-state', 'ready')
}

const failedInputCases = [
  { source: 'key', send: pressKey, packet: ['key_down', tabId.a, 'a', 'KeyA', 65, 'a'] },
  { source: 'typed text', send: () => enterRemoteText('typed'), packet: ['text', tabId.a, undefined, undefined, undefined, textPiece] },
  { source: 'pasted text', send: () => enterRemoteText('pasted'), packet: ['text', tabId.a, undefined, undefined, undefined, textPiece] },
]

it.each(failedInputCases)('reports one failed $source and never replays it when input reconnects', async ({ send, packet }) => {
  const s = await openPanel()
  const reject = failNextNativeInput()
  send(s.frame)
  await time()
  expect(reject.mock.calls.map(([bytes]) => {
    const { kind, tab_id, key, code, key_code, text } = decodeBrowserInput(bytes)
    return [kind, tab_id, key, code, key_code, text]
  }), 'one full gesture or piece of text is rejected by native send, not split into letters').toEqual([packet])
  expectNoPageInput(s.socket)
  const lines = screen.queryAllByTestId(noticeId)
  expect.soft(lines.map(line => line.textContent), 'one exact notice appears for the actual native send failure').toEqual([browserNotice])
  if (lines.length === 1) expect.soft(lines[0], 'the single notice is visible').toBeVisible()
  await recoverInput(s)
  expectNoPageInput(s.socket)
  clickPicture(s.frame)
  expectOneClick(tabId.a)
})

it('keeps one notice across a series of lost keys without replaying any of them on recovery', async () => {
  const s = await openPanel()
  const reject = failNextNativeInput()
  pressKey(s.frame)
  expect(reject.mock.calls.map(([bytes]) => decodeBrowserInput(bytes).key), 'the first key fails at native send').toEqual(['a'])
  for (const [key, code, keyCode] of [['b', 'KeyB', 66], ['c', 'KeyC', 67]] as const) {
    pressKey(s.frame, key, code, keyCode)
    expectNotice(browserNotice, `the lost ${key} key leaves exactly one visible notice`)
    expectNoPageInput(s.socket)
  }
  await recoverInput(s)
  expectNoPageInput(s.socket)
})

it('shows no lost-input notice for paste before this panel has shown a picture', async () => {
  const s = await openPanel(false)
  act(() => Peer.inputs.at(-1)!.reliable.close())
  expect(s.panel, 'fixture: paste is attempted with input unavailable').toHaveAttribute('data-input-state', 'failed')
  enterRemoteText('pasted')
  await time()
  expectNoPageInput(s.socket)
  expectOnlyOpeningNotice('paste while no picture has ever been shown')
})

it('keeps one notice for ten seconds from a new key loss at 9.5 seconds', async () => {
  const s = await withRefusal('browser did not respond')
  const before = reliable().length
  await time(9_500) // F4: half a second before the original notice expires.
  expectNotice(browserNotice, 'the first loss is still visible before the failed key')
  const reject = failNextNativeInput()
  pressKey(s.frame)
  expect(reject.mock.calls.map(([bytes]) => {
    const { kind, key } = decodeBrowserInput(bytes)
    return [kind, key]
  }), 'the key down is attempted and fails at native send').toEqual([['key_down', 'a']])
  expect(reliable().slice(before), 'neither the key nor its release reaches the page').toEqual([])
  expectNotice(browserNotice, 'the new loss leaves exactly one visible line')
  await time(noticeLifetime - 1)
  expectNotice(browserNotice, 'the line is still visible just before ten seconds from the key loss')
  await time(1)
  expect(screen.queryByTestId(noticeId), 'the line expires ten seconds from the key loss').toBeNull()
})

it.each([
  { key: 'Shift', code: 'ShiftLeft', keyCode: 16, flag: 'shiftKey' },
  { key: 'Control', code: 'ControlLeft', keyCode: 17, flag: 'ctrlKey' },
  { key: 'Alt', code: 'AltLeft', keyCode: 18, flag: 'altKey' },
  { key: 'Meta', code: 'MetaLeft', keyCode: 91, flag: 'metaKey' },
])('does not show a notice when $key alone fails at native send', async ({ key, code, keyCode, flag }) => {
  const s = await openPanel()
  const reject = failNextNativeInput()
  fireEvent.keyDown(s.frame, { key, code, keyCode, [flag]: true })
  expect(reject.mock.calls.map(([bytes]) => {
    const pkt = decodeBrowserInput(bytes)
    return [pkt.kind, pkt.key, pkt.code]
  }), 'the native send fails on the modifier press itself').toEqual([['key_down', key, code]])
  expectNoPageInput(s.socket)
  expect(screen.queryAllByTestId(noticeId), 'a modifier alone does not show a loss notice').toEqual([])
})

it('does not show a notice when only the release of a delivered key fails', async () => {
  const s = await openPanel()
  const key = { key: 'a', code: 'KeyA', keyCode: 65 }
  fireEvent.keyDown(s.frame, key)
  expect(reliable().map(pkt => [pkt.kind, pkt.key]), 'fixture: the press itself was delivered').toEqual([['key_down', 'a']])
  const reject = failNextNativeInput()
  fireEvent.keyUp(s.frame, key)
  expect(reject.mock.calls.map(([bytes]) => {
    const pkt = decodeBrowserInput(bytes)
    return [pkt.kind, pkt.key, pkt.code]
  }), 'the attempted release, not the press, fails').toEqual([['key_up', 'a', 'KeyA']])
  expect(reliable().map(pkt => [pkt.kind, pkt.key]), 'only the press reaches the page').toEqual([['key_down', 'a']])
  expect(screen.queryAllByTestId(noticeId), 'a key release alone does not show a loss notice').toEqual([])
})

// T1: the matching list must settle an already acknowledged switch.
it('does not send a front-tab tap after the yes, matching list, and first picture of B', async () => {
  const s = await openPanel()
  tapTab('Page B')
  const sent = [['switch', tabId.b]]
  expect(tabActions(s.socket), 'fixture: exactly one switch to B went out').toEqual(sent)
  acknowledge(s.socket, commands(s.socket)[0], 2)
  expect(tabButton('Page A'), 'fixture: the yes arrives while the list still shows A').toHaveAttribute('aria-pressed', 'true')
  announceTabs(s.socket, 1)
  picture(s.socket, 2, tabId.b)
  await time(afterTabChange)
  tapTab('Page B')
  expect(tabActions(s.socket), 'once both the yes and matching list arrive, tapping the pictured B sends nothing more').toEqual(sent)
})

// T2: a stale yes plus a visible matching list must not settle the latest command.
it.each([false, true])('keeps the return to A pending until its own yes (second reply delivered: %s)', async secondReply => {
  const s = await openPanel()
  tapTab('Page B')
  tapTab('Page A')
  const sent = [['switch', tabId.b], ['switch', tabId.a]]
  expect(tabActions(s.socket), 'fixture: B then A are sent before either answer').toEqual(sent)
  const [first, second] = commands(s.socket)
  expect(first.control_epoch, 'fixture: the two commands have different numbered replies').not.toBe(second.control_epoch)
  acknowledge(s.socket, first, 2)
  announceTabs(s.socket, 0)
  picture(s.socket, 3, tabId.a)
  await time(afterTabChange)
  expect(tabButton('Page A'), 'fixture: the picture and the list agree that A is shown').toHaveAttribute('aria-pressed', 'true')
  if (secondReply) acknowledge(s.socket, second, 3)
  tapTab('Page A')
  expect(tabActions(s.socket), 'only the return command’s own reply may make a tap on shown A a no-op')
    .toEqual(secondReply ? sent : [...sent, ['switch', tabId.a]])
})

// T3: unlike F1, no tab switch is in progress and the socket never reattaches.
it.each([
  { gesture: 'click', send: clickPicture },
  { gesture: 'key', send: pressKey },
])('shows one connection notice for a $gesture while signaling stays down', async ({ send }) => {
  const s = await openPanel()
  s.socket.disconnect()
  await time(1_000) // A replacement attempts to connect; never give it an open event or an attachment.
  expect(Socket.instances, 'fixture: the first retry has started').toHaveLength(2)
  const retry = Socket.instances[1]
  expect(retry.ofType('browser_attach'), 'fixture: the retry has not connected').toEqual([])
  expect(screen.queryByTestId(noticeId), 'no user input was refused before the gesture').toBeNull()
  send(screen.getByTestId('browser-live-frame'))
  expectNoPageInput(s.socket)
  expectNoPageInput(retry)
  expectNotice(browserNotice, 'the gesture has one exact connection-loss notice and no send')
})

// T4: start with no notice, and exercise the actual native send exception (not a closed gate).
it('shows one notice when the first click fails to send and never replays the click', async () => {
  const s = await openPanel()
  expect(screen.queryByTestId(noticeId), 'fixture: there is no prior loss to keep visible').toBeNull()
  const reject = failNextNativeInput()
  clickPicture(s.frame)
  expect(reject.mock.calls.map(([bytes]) => {
    const { kind, tab_id, x, y } = decodeBrowserInput(bytes)
    return [kind, tab_id, x, y]
  }), 'the shown page’s press reaches the native send and fails there').toEqual([['mouse_down', tabId.a, point.x, point.y]])
  expectNoPageInput(s.socket)
  const lines = screen.queryAllByTestId(noticeId)
  expect.soft(lines.map(line => line.textContent), 'the failed press creates one exact connection notice').toEqual([browserNotice])
  if (lines.length === 1) expect.soft(lines[0], 'the connection notice is visible').toBeVisible()
  await recoverInput(s)
  expectNoPageInput(s.socket)
  clickPicture(s.frame)
  expectOneClick(tabId.a)
})
