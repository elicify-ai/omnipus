import { firstBrowserTabs, tabId, tabOperand } from '../../../tests/browser-live-tab-operand'
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { decodeBrowserInput } from '@/lib/browserInputCodec'
import type {
  BrowserInputAnswerFrame,
  BrowserInputControlAckFrame,
  BrowserStatusFrame,
  BrowserTabsFrame,
  BrowserVideoHealthFrame,
  BrowserWebRTCStateFrame,
} from '@/lib/api/generated/asyncapi-types'
import { emitBrowserFrame, installBrowserFrameCallbacks } from './browserFrameTestUtils'

vi.mock('@/lib/browserWebRTC', async (original) => ({
  ...await original<typeof import('@/lib/browserWebRTC')>(),
  BrowserWebRTCSession: class {
    state = 'idle'
    onStream() {} onFallback() {} onConnectionEvent() {} setICEServers() {} applyState() {} start() {} stop() {}
    applyAnswer() { return false }
  },
}))
import { BrowserLiveView } from './BrowserLiveView'

class Socket {
  static OPEN = 1
  static instances: Socket[] = []
  readyState = Socket.OPEN
  bufferedAmount = 0
  sent: Record<string, unknown>[] = []
  onopen?: () => void
  onmessage?: (event: { data: string }) => void
  constructor() { Socket.instances.push(this) }
  send(data: string) { this.sent.push(JSON.parse(data)) }
  close() { this.readyState = 3 }
  receive(frame: BrowserStatusFrame | BrowserTabsFrame | BrowserInputAnswerFrame | BrowserInputControlAckFrame | BrowserVideoHealthFrame | BrowserWebRTCStateFrame) {
    act(() => this.onmessage?.({ data: JSON.stringify(frame) }))
  }
}

class Channel {
  readyState = 'open'
  bufferedAmount = 0
  sent: ReturnType<typeof decodeBrowserInput>[] = []
  send(bytes: Uint8Array) { this.sent.push(decodeBrowserInput(bytes)) }
  close() { this.readyState = 'closed' }
}

class Peer {
  static instances: Peer[] = []
  iceGatheringState = 'complete'
  connectionState = 'connected'
  localDescription = { sdp: 'v=0\r\na=candidate:1 1 udp 2122260223 192.0.2.1 5000 typ host\r\n' }
  reliable = new Channel()
  hover = new Channel()
  constructor() { Peer.instances.push(this) }
  createDataChannel(label: string) { return label === 'input-reliable' ? this.reliable : this.hover }
  async createOffer() { return { type: 'offer', sdp: this.localDescription.sdp } }
  async setLocalDescription() {}
  async setRemoteDescription() {}
  close() { this.connectionState = 'closed' }
}

const session = 's1'
const capture = 'a'.repeat(64)
const size = { width: 1280, height: 720 }
const panelSize = { width: 960, height: 540 }
const refusal = 'Another viewer is driving this browser, so the shared tab keeps their window size. ' +
  'The picture will fit your panel once they release control.'
const disconnected = "The live view isn't connected."
const retry = { name: /^Retry$/ }

installBrowserFrameCallbacks()
beforeEach(() => {
  vi.useFakeTimers()
  Socket.instances = []
  Peer.instances = []
  vi.stubGlobal('WebSocket', Socket)
  vi.stubGlobal('RTCPeerConnection', Peer)
  vi.stubGlobal('ResizeObserver', undefined)
  vi.stubGlobal('devicePixelRatio', 1)
  if (!globalThis.PointerEvent) vi.stubGlobal('PointerEvent', MouseEvent)
})
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

async function advance(ms: number) {
  await act(async () => { await vi.advanceTimersByTimeAsync(ms) })
}

async function openWithPendingViewport() {
  const stream = { id: 'shared-capture', getVideoTracks: () => [] } as unknown as MediaStream
  render(<BrowserLiveView sessionId={session} agentId="a1" mediaStream={stream} />)
  expect(Socket.instances).toHaveLength(1)
  const [socket] = Socket.instances
  const frame = screen.getByTestId('browser-live-frame')
  vi.spyOn(frame, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, panelSize.width, panelSize.height))
  act(() => socket.onopen?.())
  socket.receive({ type: 'browser_status', state: 'attached', session_id: session })
  socket.receive(firstBrowserTabs(session))
  socket.receive({ type: 'browser_webrtc_state', available: true })
  await advance(1)
  expect(socket.sent.filter(f => f.type === 'browser_input_offer')).toEqual([
    expect.objectContaining({ session_id: session, offer_id: 1, input_epoch: 1, control_epoch: 0 }),
  ])
  socket.receive({ type: 'browser_input_answer', session_id: session, offer_id: 1, input_epoch: 1, control_epoch: 0, sdp: 'answer' })
  await advance(1)
  const video = screen.getByTestId<HTMLVideoElement>('browser-live-video')
  const panel = video.closest('[data-input-mode="dedicated"]')
  expect(panel).toHaveAttribute('data-input-state', 'ready')
  expect(Peer.instances).toHaveLength(1)
  const [peer] = Peer.instances
  Object.defineProperties(video, {
    videoWidth: { configurable: true, value: size.width },
    videoHeight: { configurable: true, value: size.height },
  })
  fireEvent.loadedMetadata(video)
  socket.receive({ type: 'browser_video_health', session_id: session, state: 'recovered', ...tabOperand(tabId.a), capture_id: capture,
    capture_generation: 1, rtp_timestamp: 100, css_width: size.width, css_height: size.height })
  const requestNext = vi.spyOn(video, 'requestVideoFrameCallback')
  let stamp = 100
  function presentFrame() {
    const before = requestNext.mock.calls.length
    act(() => emitBrowserFrame(video, { rtpTimestamp: stamp++, expectedDisplayTime: performance.now() }))
    expect(requestNext, 'each delivered frame is consumed and the next is requested').toHaveBeenCalledTimes(before + 1)
  }
  presentFrame()
  await advance(900)
  expect(socket.sent.filter(f => f.type === 'browser_viewport')).toEqual([{
    type: 'browser_viewport', session_id: session, agent_id: 'a1', ...panelSize,
    device_scale_factor: 1, input_epoch: 1, control_epoch: 1,
  }])
  expect(panel).toHaveAttribute('data-input-state', 'switching')
  expect(video).toBeVisible()
  expect(video).not.toHaveAttribute('data-dimmed')
  expect(screen.queryByText(disconnected)).not.toBeInTheDocument()
  socket.receive({ type: 'browser_status', state: 'error', session_id: session, operation_only: true, message: refusal })
  return { socket, peer, video, panel, frame, stream, presentFrame }
}

type View = Awaited<ReturnType<typeof openWithPendingViewport>>

function reply(view: View, ok: boolean) {
  view.socket.receive({
    type: 'browser_input_control_ack', session_id: session, input_epoch: 1, control_epoch: 1, ok,
    ...(ok ? { capture_id: capture, capture_generation: 1 } : { reason: 'Browser control failed. Retry input.' }),
  })
}

async function playFor(view: View, ms: number) {
  const end = Date.now() + ms
  while (Date.now() < end) {
    await advance(Math.min(1_000, end - Date.now()))
    view.presentFrame()
  }
}

it('keeps the picture and sends a click and a word after a size refusal with a successful input acknowledgement', async () => {
  const view = await openWithPendingViewport()
  reply(view, true)
  await playFor(view, 20_000)

  expect(screen.getAllByTestId('browser-live-video')).toEqual([view.video])
  expect(view.video.srcObject).toBe(view.stream)
  expect(view.video).toBeVisible()
  expect(view.video).not.toHaveAttribute('data-dimmed')
  expect(screen.queryByText(disconnected)).not.toBeInTheDocument()
  expect(screen.queryByRole('button', retry)).not.toBeInTheDocument()
  expect(view.panel).toHaveAttribute('data-input-state', 'ready')
  expect(screen.queryByText('Also viewing')).not.toBeInTheDocument()
  expect(Peer.instances).toEqual([view.peer])

  const click = { clientX: 240, clientY: 135, pointerId: 1, pointerType: 'mouse', button: 0 }
  fireEvent.pointerDown(view.frame, { ...click, buttons: 1 })
  fireEvent.pointerUp(view.frame, { ...click, buttons: 0 })
  const sink = screen.getByRole('textbox', { name: 'Remote browser text input' })
  expect(sink).toHaveFocus()
  fireEvent.input(sink, { target: { value: 'cobalt' }, data: 'cobalt', inputType: 'insertText' })
  await act(async () => { await Promise.resolve() })
  const packets = view.peer.reliable.sent
  expect(packets.map(f => [f.kind, f.input_epoch, f.control_epoch, f.reliable_seq, f.gesture_barrier])).toEqual([
    ['mouse_down', 1, 1, 1, 1], ['mouse_up', 1, 1, 2, 2], ['text', 1, 1, 3, 2],
  ])
  expect(packets.slice(0, 2).map(f => [f.x, f.y, f.button])).toEqual([[320, 180, 'left'], [320, 180, 'left']])
  expect(packets[2].text).toBe('cobalt')
  expect(view.peer.hover.sent).toEqual([])
  expect(view.socket.sent.filter(f => f.type === 'browser_input')).toEqual([])
})

it('shows the connection message and Retry at 15 seconds after a negative input acknowledgement despite continuing frames', async () => {
  const view = await openWithPendingViewport()
  reply(view, false)
  expect(view.panel).toHaveAttribute('data-input-state', 'failed')
  await playFor(view, 14_999)
  expect(screen.queryByText(disconnected)).not.toBeInTheDocument()
  expect(screen.queryByRole('button', retry)).not.toBeInTheDocument()
  await playFor(view, 1)
  expect(screen.getAllByText(disconnected)).toHaveLength(1)
  expect(screen.getAllByRole('button', retry)).toHaveLength(1)
  expect(view.video).toBeVisible()
  expect(view.video).not.toHaveAttribute('data-dimmed')
  expect(view.video.srcObject).toBe(view.stream)
})
