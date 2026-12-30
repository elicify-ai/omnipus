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

const notConnected = "The live view isn't connected."
const advanceRetryClock = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms) })

it.each(['/', '/?browserInput=websocket', '/?browserInput=dedicated'])('requires dedicated input at %s without fallback; automatic recovery preserves media', async (url) => {
  window.history.replaceState({}, '', url)
  const s = await connected()
  const originalMedia = s.video.srcObject
  fireEvent.keyDown(s.frame, { key: 'a', code: 'KeyA', keyCode: 65 })
  fireEvent.keyUp(s.frame, { key: 'a', code: 'KeyA', keyCode: 65 })
  expect(s.peer.channels['input-reliable'].send.mock.calls.map(([data]) => decodeBrowserInput(data))).toEqual([{
    type: 'browser_input', kind: 'key_down', ...tabOperand(tabId.a), key: 'a', code: 'KeyA', key_code: 65, text: 'a', modifiers: 0,
    input_epoch: 1, control_epoch: 0, reliable_seq: 1, gesture_barrier: 1,
  }, {
    type: 'browser_input', kind: 'key_up', ...tabOperand(tabId.a), key: 'a', code: 'KeyA', key_code: 65, modifiers: 0,
    input_epoch: 1, control_epoch: 0, reliable_seq: 2, gesture_barrier: 2,
  }])
  expect(s.socket.frames.filter(f => f.type === 'browser_input' || f.type === 'browser_control')).toEqual([])
  vi.useFakeTimers()
  try {
    act(() => s.peer.close())
    expect(screen.queryByTestId('browser-input-error')).not.toBeInTheDocument()
    expect(screen.queryAllByText(notConnected)).toHaveLength(0)
    fireEvent.keyDown(s.frame, { key: 'b' })
    expect(s.peer.channels['input-reliable'].send).toHaveBeenCalledTimes(2)
    expect(s.video.srcObject).toBe(originalMedia)
    expect(s.socket.frames.filter(f => f.type === 'browser_control')).toEqual([{ type: 'browser_control', action: 'release', input_epoch: 1, control_epoch: 1 }])
    act(() => s.socket.receive({ type: 'browser_input_control_ack', session_id: 's1', input_epoch: 1, control_epoch: 1, ok: true, capture_id: capture, capture_generation: 1 }))
    expect(screen.queryByRole('button', { name: 'Retry input' })).not.toBeInTheDocument()
    await advanceRetryClock(999)
    expect(s.socket.frames.filter(f => f.type === 'browser_input_offer')).toHaveLength(1)
    await advanceRetryClock(1)
    expect(s.socket.frames.filter(f => f.type === 'browser_input_offer')).toHaveLength(2)
    await act(async () => s.socket.receive({ type: 'browser_input_answer', session_id: 's1', input_epoch: 2, offer_id: 2, control_epoch: 1, sdp: 'answer2' }))
    expect(document.querySelector('[data-input-mode="dedicated"]')).toHaveAttribute('data-input-state', 'ready')
    expect(s.video.srcObject).toBe(originalMedia)
    expect(s.socket.frames.filter(f => f.type === 'browser_input')).toEqual([])
  } finally { vi.useRealTimers() }
})

it('waits for the exact Back acknowledgment but not the new picture', async () => {
  const s = await connected()
  fireEvent.click(screen.getByRole('button', { name: 'Go back' }))
  expect(s.socket.frames.at(-1)).toEqual({ type: 'browser_input', kind: 'navigate_back', ...tabOperand(tabId.a), input_epoch: 1, control_epoch: 1 })
  fireEvent.keyDown(s.frame, { key: 'a', code: 'KeyA', keyCode: 65 })
  fireEvent.keyUp(s.frame, { key: 'a', code: 'KeyA', keyCode: 65 })
  expect(s.peer.channels['input-reliable'].send).not.toHaveBeenCalled()
  // This Back command starts epoch 1. An ACK from the previous
  // epoch must not reopen input on the previous page.
  act(() => s.socket.receive({ type: 'browser_input_control_ack', session_id: 's1', input_epoch: 1, control_epoch: 0, ok: true, capture_id: capture, capture_generation: 1 }))
  fireEvent.keyDown(s.frame, { key: 'b', code: 'KeyB', keyCode: 66 })
  expect(s.peer.channels['input-reliable'].send).not.toHaveBeenCalled()
  act(() => s.socket.receive({ type: 'browser_input_control_ack', session_id: 's1', input_epoch: 1, control_epoch: 1, ok: true, capture_id: capture, capture_generation: 2 }))
  fireEvent.keyDown(s.frame, { key: 'a', code: 'KeyA', keyCode: 65 })
  fireEvent.keyUp(s.frame, { key: 'a', code: 'KeyA', keyCode: 65 })
  // #2334 B1/Q5/M3: the ACK admits input before the new picture; the
  // ordered identities remain and neither picture field travels with input.
  const ordered = () => s.peer.channels['input-reliable'].send.mock.calls.map(([data]) => {
    const frame = decodeBrowserInput(data)
    return [frame.kind, frame.control_epoch, frame.reliable_seq, Object.hasOwn(frame, 'capture_generation'), Object.hasOwn(frame, 'capture_id')]
  })
  const beforePicture = [['key_down', 1, 1, false, false], ['key_up', 1, 2, false, false]]
  expect(ordered()).toEqual(beforePicture)
  act(() => { health(s.socket, 2, 200); emitBrowserFrame(s.video, { rtpTimestamp: 200, expectedDisplayTime: performance.now() - 1 }) })
  fireEvent.keyDown(s.frame, { key: 'a', code: 'KeyA', keyCode: 65 })
  fireEvent.keyUp(s.frame, { key: 'a', code: 'KeyA', keyCode: 65 })
  expect(ordered()).toEqual([...beforePicture, ['key_down', 1, 3, false, false], ['key_up', 1, 4, false, false]])
})


it('queues automatic retry behind failed-input retirement without replacing media or its socket', async () => {
  const s = await connected(), originalMedia = s.video.srcObject
  vi.useFakeTimers()
  try {
    fireEvent.keyDown(s.frame, { key: 'ArrowLeft', code: 'ArrowLeft' })
    act(() => s.peer.close())
    expect(s.socket.frames.at(-1)).toEqual({ type: 'browser_control', action: 'release', input_epoch: 1, control_epoch: 1 })
    expect(screen.queryByRole('button', { name: 'Retry input' })).not.toBeInTheDocument()
    await advanceRetryClock(1_000)
    expect(Socket.instances).toHaveLength(1)
    expect(s.socket.frames.filter(f => f.type === 'browser_input_offer')).toHaveLength(1)
    expect(screen.queryByTestId('browser-input-error')).not.toBeInTheDocument()
    await act(async () => s.socket.receive({ type: 'browser_input_control_ack', session_id: 's1', input_epoch: 1, control_epoch: 1, ok: true, capture_id: capture, capture_generation: 1 }))
    expect(s.socket.frames.filter(f => f.type === 'browser_input_offer')).toHaveLength(2)
    expect(s.socket.frames.at(-1)).toMatchObject({ type: 'browser_input_offer', input_epoch: 2, control_epoch: 1 })
    expect(s.video.srcObject).toBe(originalMedia)
    expect(s.socket.frames.filter(f => f.type === 'browser_input')).toEqual([])
  } finally { vi.useRealTimers() }
})

it('uses a fresh attachment when the failed-input retirement socket cannot send', async () => {
  const s = await connected()
  vi.useFakeTimers()
  try {
    s.socket.readyState = 3
    act(() => s.peer.close())
    expect(screen.queryByTestId('browser-input-error')).not.toBeInTheDocument()
    expect(screen.queryAllByText(notConnected)).toHaveLength(0)
    await advanceRetryClock(15_000)
    expect(Socket.instances).toHaveLength(1)
    expect(screen.getAllByText(notConnected)).toHaveLength(1)
    fireEvent.click(screen.getByRole('button', { name: /^Retry$/ }))
    expect(Socket.instances).toHaveLength(2)
    expect(s.socket.frames.filter(f => f.type === 'browser_control')).toEqual([])
  } finally { vi.useRealTimers() }
})

const droppedText = "The browser didn't respond. Your last clicks and keys were not carried out."

function expire(s: Awaited<ReturnType<typeof connected>>, lost_unstarted: boolean) {
  const channel = s.peer.channels['input-reliable']
  // #2334 M2/M4: expiry is reported on the ordered data channel, same peer.
  const bytes = serverReport({ type: 'browser_input_dropped', input_epoch: 1, control_epoch: 0, through_seq: 1, lost_unstarted })
  act(() => channel.onmessage?.(new MessageEvent('message', { data: bytes })))
}

it('shows reported unstarted loss and accepts a fresh key without resume or a new connection', async () => {
  const s = await connected()
  const media = s.video.srcObject
  fireEvent.keyDown(s.frame, { key: 'ArrowLeft', code: 'ArrowLeft', keyCode: 37 })
  const ordered = s.peer.channels['input-reliable'].send
  expect(ordered).toHaveBeenCalledTimes(1)
  expire(s, true)
  expect(screen.getAllByText(droppedText)).toHaveLength(1)
  expect(screen.queryByRole('button', { name: 'Resume input' })).not.toBeInTheDocument()
  expect(s.peer.connectionState).not.toBe('closed')
  expect(ordered).toHaveBeenCalledTimes(1)
  expect(s.socket.frames.filter(f => f.type === 'browser_control')).toEqual([])
  act(() => s.socket.receive({ type: 'browser_webrtc_state', available: true }))
  expect(screen.getAllByText(droppedText)).toHaveLength(1)
  fireEvent.keyDown(s.frame, { key: ' ', code: 'Space', keyCode: 32 })
  expect(screen.queryAllByText(droppedText)).toHaveLength(1)
  expect(ordered.mock.calls.map(([bytes]) => {
    const frame = decodeBrowserInput(bytes); return [frame.kind, frame.key, frame.control_epoch, frame.reliable_seq]
  })).toEqual([['key_down', 'ArrowLeft', 0, 1], ['key_down', ' ', 0, 2]])
  expect(document.querySelector('[data-input-mode="dedicated"]')).toHaveAttribute('data-input-state', 'ready')
  expect(document.querySelector('[data-input-mode="dedicated"]')?.getAttribute('data-input-blocked-by')).toBeNull()
  expect(Peer.instances).toHaveLength(1)
  expect(s.video.srcObject).toBe(media)
  expect(s.socket.frames.filter(f => f.type === 'browser_input')).toEqual([])
})

it.each(['focused', 'blurred', 'hidden', 'new capture', 'fresh key'])('M2 with no unstarted loss stays silent without a queue pause: %s', async scenario => {
  const s = await connected()
  const media = s.video.srcObject
  s.peer.connectionState = 'connected'
  vi.spyOn(document, 'hasFocus').mockReturnValue(true)
  const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
  const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
  try {
    const sink = screen.getByRole('textbox', { name: 'Remote browser text input' })
    act(() => sink.focus())
    fireEvent.keyDown(s.frame, { key: 'ArrowLeft', code: 'ArrowLeft', keyCode: 37 })
    expire(s, false)
    expect(screen.queryAllByText(droppedText)).toHaveLength(0)
    if (scenario === 'blurred') { fireEvent.blur(s.frame); act(() => sink.focus()) }
    if (scenario === 'hidden') { visibility.mockReturnValue('hidden'); hidden.mockReturnValue(true); fireEvent(document, new Event('visibilitychange')); visibility.mockReturnValue('visible'); hidden.mockReturnValue(false); fireEvent(document, new Event('visibilitychange')) }
    if (scenario === 'new capture') act(() => { health(s.socket, 2, 200); emitBrowserFrame(s.video, { rtpTimestamp: 200, expectedDisplayTime: performance.now() - 1 }) })
    if (scenario === 'fresh key') fireEvent.keyDown(s.frame, { key: 'a', code: 'KeyA', keyCode: 65 })
    expect(document.querySelector('[data-input-mode="dedicated"]')).toHaveAttribute('data-input-state', 'ready')
    expect(s.peer.channels['input-reliable'].send.mock.calls.map(([bytes]) => decodeBrowserInput(bytes).key)).toEqual(
      scenario === 'fresh key' ? ['ArrowLeft', 'a'] : ['ArrowLeft'],
    )
    expect(screen.queryAllByText(droppedText)).toHaveLength(0)
    expect(Peer.instances).toHaveLength(1)
    expect(s.video.srcObject).toBe(media)
    expect(s.socket.frames.filter(f => f.type === 'browser_control')).toEqual([])
  } finally { vi.restoreAllMocks() }
})

it('stops loading while a new picture is pending and releases held input before the control switch', async () => {
  const s = await connected()
  const ordered = () => s.peer.channels['input-reliable'].send.mock.calls.map(([data]) => {
    const frame = decodeBrowserInput(data); return [frame.kind, frame.key, frame.control_epoch, frame.reliable_seq]
  })
  fireEvent.keyDown(s.frame, { key: 'a', code: 'KeyA', keyCode: 65 })
  act(() => health(s.socket, 2))
  const stop = screen.getByRole('button', { name: 'Stop loading' })
  expect(stop).toBeEnabled()
  expect(screen.queryByText('Waiting for the current page to appear before enabling input. Use Stop loading to cancel a pending page load.')).not.toBeInTheDocument()
  expect(ordered()).toEqual([['key_down', 'a', 0, 1]])
  fireEvent.click(stop)
  expect(s.socket.frames.filter(frame => frame.type === 'browser_input')).toEqual([
    { type: 'browser_input', kind: 'stop_loading', ...tabOperand(tabId.a), input_epoch: 1, control_epoch: 1 },
  ])
  const retired = [['key_down', 'a', 0, 1], ['key_up', 'a', 0, 2]]
  expect(ordered()).toEqual(retired)
  fireEvent.keyDown(s.frame, { key: 'b', code: 'KeyB' })
  expect(ordered()).toEqual(retired)
  act(() => s.socket.receive({ type: 'browser_input_control_ack', session_id: 's1', input_epoch: 1, control_epoch: 1, ok: true, capture_id: capture, capture_generation: 3 }))
  fireEvent.keyDown(s.frame, { key: 'b', code: 'KeyB' })
  expect(ordered()).toEqual([...retired, ['key_down', 'b', 1, 1]])
  act(() => { health(s.socket, 3, 300); emitBrowserFrame(s.video, { rtpTimestamp: 300, expectedDisplayTime: performance.now() - 1 }) })
  fireEvent.keyDown(s.frame, { key: 'c', code: 'KeyC' })
  expect(ordered()).toEqual([...retired, ['key_down', 'b', 1, 1], ['key_down', 'c', 1, 2]])
})

it('disables Stop loading before the command connection opens', () => {
  render(<BrowserLiveView sessionId="s1" agentId="a1" />)
  expect(screen.getByRole('button', { name: 'Stop loading' })).toBeDisabled()
})

it('Stop loading releases a held key before retiring the current control', async () => {
  const s = await connected()
  fireEvent.keyDown(s.frame, { key: 'a', code: 'KeyA', keyCode: 65 })
  fireEvent.click(screen.getByRole('button', { name: 'Stop loading' }))
  expect(s.peer.channels['input-reliable'].send.mock.calls.map(([data]) => {
    const frame = decodeBrowserInput(data); return [frame.kind, frame.control_epoch, frame.reliable_seq]
  })).toEqual([['key_down', 0, 1], ['key_up', 0, 2]])
  expect(s.socket.frames.filter(frame => frame.type === 'browser_input')).toEqual([
    { type: 'browser_input', kind: 'stop_loading', ...tabOperand(tabId.a), input_epoch: 1, control_epoch: 1 },
  ])
})
