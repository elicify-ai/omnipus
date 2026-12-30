import { firstBrowserTabs, tabId, tabOperand } from '../../../tests/browser-live-tab-operand'
import { decodeBrowserInput } from '@/lib/browserInputCodec'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { installBrowserFrameCallbacks, emitBrowserFrame } from './browserFrameTestUtils'
import { serverReport } from '../../../tests/browser-input-v2-packet-fixture'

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
  readyState = 1; bufferedAmount = 0
  onopen?: () => void
  onmessage?: (event: { data: string }) => void
  onclose?: (event: { code: number }) => void
  frames: Record<string, unknown>[] = []
  constructor() { Socket.instances.push(this) }
  send(data: string) { this.frames.push(JSON.parse(data)) }
  close() { this.readyState = 3 }
  receive(frame: unknown) { this.onmessage?.({ data: JSON.stringify(frame) }) }
}
class Peer {
  static instances: Peer[] = []
  iceGatheringState = 'complete'; connectionState = 'new'
  localDescription = { sdp: 'v=0\r\na=candidate:1 1 udp 2122260223 192.0.2.1 5000 typ host\r\n' }
  channels: Record<string, { readyState: string; bufferedAmount: number; send: ReturnType<typeof vi.fn>; close: () => void; onmessage?: (event: MessageEvent) => void }> = {}
  onconnectionstatechange?: () => void
  constructor() { Peer.instances.push(this) }
  createDataChannel(label: string) { return this.channels[label] = { readyState: 'open', bufferedAmount: 0, send: vi.fn(), close() {} } }
  async createOffer() { return { type: 'offer', sdp: 'offer' } }
  async setLocalDescription() {} async setRemoteDescription() {}
  close() { this.connectionState = 'closed'; this.onconnectionstatechange?.() }
}
installBrowserFrameCallbacks()
beforeEach(() => {
  window.history.replaceState({}, '', '/?browserInput=dedicated')
  Socket.instances = []; Peer.instances = []
  vi.stubGlobal('WebSocket', Socket); vi.stubGlobal('RTCPeerConnection', Peer)
})
afterEach(() => { vi.unstubAllGlobals(); window.history.replaceState({}, '', '/') })
const capture = 'a'.repeat(64)
function health(socket: Socket, generation: number, marker?: number) {
  socket.receive({ type: 'browser_video_health', session_id: 's1', state: marker === undefined ? 'transitioning' : 'recovered', ...tabOperand(tabId.a), capture_id: capture, capture_generation: generation, css_width: 1280, css_height: 720, ...(marker === undefined ? {} : { rtp_timestamp: marker }) })
}
async function connected() {
  render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={{ id: 'unchanged-media' } as MediaStream} />)
  const socket = Socket.instances[0]
  act(() => socket.onopen?.())
  act(() => socket.receive({ type: 'browser_status', state: 'attached' }))
  act(() => socket.receive(firstBrowserTabs()))
  const video = screen.getByTestId('browser-live-video') as HTMLVideoElement
  Object.defineProperty(video, 'videoWidth', { configurable: true, value: 1280 })
  Object.defineProperty(video, 'videoHeight', { configurable: true, value: 720 })
  fireEvent.loadedMetadata(video)
  act(() => {
    health(socket, 1, 100)
    emitBrowserFrame(video, { rtpTimestamp: 100, expectedDisplayTime: performance.now() - 1 })
    socket.receive({ type: 'browser_webrtc_state', available: true })
  })
  await waitFor(() => expect(socket.frames.filter(f => f.type === 'browser_input_offer')).toHaveLength(1))
  act(() => socket.receive({ type: 'browser_input_answer', session_id: 's1', input_epoch: 1, offer_id: 1, control_epoch: 0, sdp: 'answer' }))
  await waitFor(() => expect(document.querySelector('[data-input-state="ready"]')).not.toBeNull())
  return { socket, video, peer: Peer.instances[0], frame: screen.getByTestId('browser-live-frame') }
}

// #2334 P2/M1/M2: a later cumulative finish is not a success for a drop.
it('keeps the dropped-input notice and sends nothing when a later finish passes it', async () => {
  const { socket, peer, frame } = await connected()
  const ordered = peer.channels['input-reliable']
  const hover = peer.channels['input-hover']
  const loss = "The browser didn't respond. Your last clicks and keys were not carried out."
  const { input_epoch, control_epoch } = socket.frames.find(f => f.type === 'browser_input_offer')!
  const wireEpoch = { input_epoch: Number(input_epoch), control_epoch: Number(control_epoch) }
  fireEvent.keyDown(frame, { key: 'ArrowLeft', code: 'ArrowLeft', keyCode: 37 })
  fireEvent.keyUp(frame, { key: 'ArrowLeft', code: 'ArrowLeft', keyCode: 37 })
  expect(ordered.send.mock.calls.map(([bytes]) => {
    const input = decodeBrowserInput(bytes)
    return [input.kind, input.control_epoch, input.reliable_seq]
  }), 'two original sends in the same round, one to drop and a higher one to finish').toEqual([
    ['key_down', wireEpoch.control_epoch, 1], ['key_up', wireEpoch.control_epoch, 2],
  ])
  expect(screen.queryAllByText(loss), 'no drop notice before M2').toHaveLength(0)

  const allSends = () => ({
    ordered: ordered.send.mock.calls.map(([bytes]) => Array.from(bytes)),
    hover: hover.send.mock.calls.map(([bytes]) => Array.from(bytes)),
    wire: [...socket.frames],
  })
  const initialSends = allSends()
  const dropped = serverReport({ type: 'browser_input_dropped', ...wireEpoch, through_seq: 1, lost_unstarted: true })
  act(() => ordered.onmessage?.(new MessageEvent('message', { data: dropped })))
  expect(screen.getAllByText(loss), 'M2 shows exactly one notice').toHaveLength(1)
  expect(allSends(), 'M2 does not replay input or send a replacement command').toEqual(initialSends)

  const finished = serverReport({ type: 'browser_input_finished', ...wireEpoch, finished_through_seq: 2 })
  // No clock advance or new gesture: nothing may clear P2 before observing it.
  await act(async () => { ordered.onmessage?.(new MessageEvent('message', { data: finished })) })
  expect(screen.queryAllByText(loss), 'later M1 through 2 does not erase the drop at sequence 1').toHaveLength(1)
  expect(allSends(), 'later M1 does not replay on the ordered, hover or signaling path').toEqual(initialSends)
  expect(Peer.instances, 'later M1 does not replace the connection').toEqual([peer])
})
