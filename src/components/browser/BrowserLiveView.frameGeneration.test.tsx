import { firstBrowserTabs, tabId, tabOperand } from '../../../tests/browser-live-tab-operand'
import { describe, expect, it, vi, beforeEach } from 'vitest'
import { Profiler } from 'react'
import { act, fireEvent, render, screen } from '@testing-library/react'
import { useUiStore } from '@/store/ui'
import type { BrowserInputFrame } from '@/lib/api/generated/asyncapi-types'
import type { BrowserLiveWsCallbacks } from '@/lib/browserLiveWs'
import type { BrowserPeerIdentity } from '@/lib/browserWebRTC'
import { installBrowserFrameCallbacks, emitBrowserFrame } from './browserFrameTestUtils'

const { callbacksRef, sendInput, inputSends, streamRef } = vi.hoisted(() => ({
  callbacksRef: { current: null as BrowserLiveWsCallbacks | null },
  sendInput: vi.fn<(input: Omit<BrowserInputFrame, 'type'>) => boolean>(() => true),
  inputSends: [] as Array<ReturnType<typeof vi.fn<(input: Omit<BrowserInputFrame, 'type'>) => boolean>>>,
  streamRef: { current: null as ((stream: MediaStream, identity: BrowserPeerIdentity) => void) | null },
}))
vi.mock('@/lib/browserInputWebRTC', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/browserInputWebRTC')>()
  const { dedicatedInputSessionStub } = await import('./dedicatedInputTestUtils')
  return { ...actual, BrowserInputWebRTCSession: vi.fn().mockImplementation(function () {
    const sender = vi.fn((input: Omit<BrowserInputFrame, 'type'>) => sendInput(input))
    inputSends.push(sender)
    const Connection = dedicatedInputSessionStub(sender)
    return new Connection()
  }) }
})
vi.mock('@/lib/browserWebRTC', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/browserWebRTC')>()
  return { ...actual, BrowserWebRTCSession: vi.fn().mockImplementation(function () {
    return {
      onStream: (cb: NonNullable<typeof streamRef.current>) => { streamRef.current = cb },
      onConnectionEvent: vi.fn(), start: vi.fn(), stop: vi.fn(),
    }
  }) }
})

vi.mock('@/lib/browserLiveWs', async importOriginal => ({
  ...await importOriginal<typeof import('@/lib/browserLiveWs')>(),
  BrowserLiveWsConnection: vi.fn().mockImplementation(function (_session: string, _agent: string, callbacks: BrowserLiveWsCallbacks) {
    callbacksRef.current = callbacks
    return { connect: vi.fn(), close: vi.fn(), detach: vi.fn(), sendInput: vi.fn(() => true), sendControl: vi.fn(() => true), sendTabAction: vi.fn(() => true), sendViewport: vi.fn(() => true), sendWebRTCOffer: vi.fn(() => true) }
  }),
}))
import { BrowserLiveView } from './BrowserLiveView'
installBrowserFrameCallbacks()
beforeEach(() => {
  sendInput.mockClear()
  inputSends.length = 0
  streamRef.current = null
  useUiStore.setState({ toasts: [] })
})

function connect(onRender: () => void = () => {}) {
  render(<Profiler id="browser" onRender={onRender}><BrowserLiveView sessionId="s1" agentId="a1" mediaStream={{ id: 'peer-stream' } as MediaStream} /></Profiler>)
  act(() => {
    callbacksRef.current!.onConnected?.()
    callbacksRef.current!.onStatus({ type: 'browser_status', state: 'attached' })
    callbacksRef.current!.onTabs(firstBrowserTabs())
  })
  const video = screen.getByTestId('browser-live-video') as HTMLVideoElement
  Object.defineProperty(video, 'videoWidth', { configurable: true, value: 1280 })
  Object.defineProperty(video, 'videoHeight', { configurable: true, value: 720 })
  fireEvent.loadedMetadata(video)
  return video
}
function health(captureId: string, generation: number, marker?: number, cssWidth = 1280, cssHeight = 720) {
  act(() => callbacksRef.current!.onVideoHealth({
    type: 'browser_video_health', session_id: 's1', state: marker === undefined ? 'transitioning' : 'recovered',
    ...tabOperand(tabId.a), capture_id: captureId, capture_generation: generation, css_width: cssWidth, css_height: cssHeight, ...(marker === undefined ? {} : { rtp_timestamp: marker }),
  }))
}
function key() {
  const frame = screen.getByTestId('browser-live-frame')
  fireEvent.keyDown(frame, { key: 'a', code: 'KeyA', keyCode: 65 })
  fireEvent.keyUp(frame, { key: 'a', code: 'KeyA', keyCode: 65 })
}

const keyPair = [
  [{ kind: 'key_down', ...tabOperand(tabId.a), key: 'a', code: 'KeyA', key_code: 65, text: 'a', modifiers: 0 }],
  [{ kind: 'key_up', ...tabOperand(tabId.a), key: 'a', code: 'KeyA', key_code: 65, modifiers: 0 }],
]
function expectNextKeyPair() {
  const previous = [...sendInput.mock.calls]
  key()
  expect(sendInput.mock.calls).toEqual([...previous, ...keyPair])
}
function advance(ms: number) { act(() => vi.advanceTimersByTime(ms)) }
function frameAt(video: HTMLVideoElement, rtpTimestamp: number, expectedDisplayTime = performance.now()) {
  act(() => emitBrowserFrame(video, { rtpTimestamp, expectedDisplayTime }))
}
function expectOpeningPicture() { expect(screen.getByTestId('browser-live-waiting-overlay')).toBeInTheDocument() }
function presentFirst(video: HTMLVideoElement) {
  health('capture-a', 1, 100)
  advance(10)
  frameAt(video, 100)
  expect(screen.queryByTestId('browser-live-waiting-overlay')).not.toBeInTheDocument()
}
function lostPicture(capture_id?: string) {
  act(() => callbacksRef.current!.onVideoHealth({
    type: 'browser_video_health', session_id: 's1', state: 'lost',
    ...(capture_id === undefined ? {} : { capture_id, capture_generation: 1, ...tabOperand(tabId.a) }),
  }))
}
const moveAt = (x: number, y: number) => [{ kind: 'mouse_move', ...tabOperand(tabId.a), x, y, modifiers: 0, capture_width: 1280, capture_height: 720 }]

describe('BrowserLiveView displayed capture identity', () => {
  // #2334 B1/M3: input admission no longer waits for media; picture proof is separate.
  it('sends exact keys before the boundary and only shows the picture on presentation', () => {
    const video = connect()
    expectOpeningPicture()
    expectNextKeyPair()
    health('capture-a', 1, 100)
    expectOpeningPicture()
    expectNextKeyPair()
    frameAt(video, 100)
    expect(screen.queryByTestId('browser-live-waiting-overlay')).not.toBeInTheDocument()
    expectNextKeyPair()
  })

  it('keeps sending keys in a same-size transition but does not recover the picture on an old frame', () => {
    vi.useFakeTimers()
    try {
      const video = connect()
      presentFirst(video)
      health('capture-a', 2)
      expectNextKeyPair()
      health('capture-a', 2, 200)
      frameAt(video, 199)
      expectNextKeyPair()
      advance(2_000) // #2334 S8n: last picture dims if current picture not proven.
      expect(video).toHaveAttribute('data-dimmed', 'true')
      frameAt(video, 200)
      expect(video).not.toHaveAttribute('data-dimmed')
      expectNextKeyPair()
    } finally { vi.useRealTimers() }
  })

  it('does not prove a replacement capture using its predecessor’s already presented frame', () => {
    vi.useFakeTimers()
    try {
      const video = connect()
      presentFirst(video)
      health('capture-b', 1, 100)
      expectNextKeyPair()
      advance(2_000)
      expect(video).toHaveAttribute('data-dimmed', 'true')
    } finally { vi.useRealTimers() }
  })

  it('sends input before the compositor deadline while picture proof waits for presentation', () => {
    vi.useFakeTimers()
    try {
      const video = connect()
      health('capture-a', 1, 0)
      frameAt(video, 0, performance.now() + 50)
      expectOpeningPicture()
      expectNextKeyPair()
      advance(49)
      expectOpeningPicture()
      expectNextKeyPair()
      advance(1)
      expect(screen.queryByTestId('browser-live-waiting-overlay')).not.toBeInTheDocument()
      expectNextKeyPair()
    } finally { vi.useRealTimers() }
  })

  // #2334 B1/B2/M3: same-size recovery does not erase pending coordinates;
  // only newer unpressed movement may replace a waiting sample.
  it.each([false, true])('preserves queued moves across a same-size new picture (coalesces=%s)', (coalesces) => {
    vi.useFakeTimers()
    try {
      const video = connect()
      presentFirst(video)
      const frame = screen.getByTestId('browser-live-frame')
      vi.spyOn(frame, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, 1280, 720))
      const move = (p: number) => fireEvent.pointerMove(frame, { clientX: p, clientY: p })
      move(100)
      expect(sendInput.mock.calls).toEqual([])
      health('capture-a', 2, 200)
      frameAt(video, 200)
      if (!coalesces) {
        advance(60) // allow the already-pending move timer to fire
        expect(sendInput.mock.calls).toEqual([moveAt(100, 100)])
      }
      move(200)
      expect(sendInput.mock.calls).toEqual(coalesces ? [] : [moveAt(100, 100)])
      advance(60)
      const expected = coalesces ? [moveAt(200, 200)] : [moveAt(100, 100), moveAt(200, 200)]
      expect(sendInput.mock.calls).toEqual(expected)
      advance(60)
      expect(sendInput.mock.calls).toEqual(expected)
    } finally { vi.useRealTimers() }
  })

  it('does not rerender the React view for already authorized frames', () => {
    const onRender = vi.fn()
    const video = connect(onRender)
    health('capture-a', 1, 100)
    act(() => emitBrowserFrame(video, { rtpTimestamp: 100, expectedDisplayTime: performance.now() - 1 }))
    onRender.mockClear()
    act(() => emitBrowserFrame(video, { rtpTimestamp: 101, expectedDisplayTime: performance.now() - 1 }))
    expect(onRender.mock.calls).toEqual([])
  })

  it('keeps sending keys through an identity-free loss but only undims on current presentation', () => {
    vi.useFakeTimers()
    try {
      const video = connect()
      presentFirst(video)
      lostPicture()
      expectNextKeyPair()
      advance(2_000)
      expect(video).toHaveAttribute('data-dimmed', 'true')
      health('capture-a', 1, 101)
      expect(video).toHaveAttribute('data-dimmed', 'true')
      expectNextKeyPair()
      frameAt(video, 101)
      expect(video).not.toHaveAttribute('data-dimmed')
      expectNextKeyPair()
    } finally { vi.useRealTimers() }
  })

  it('keeps sending keys during feed loss but only the recovered boundary and current picture undim it', () => {
    vi.useFakeTimers()
    try {
      const video = connect()
      presentFirst(video)
      lostPicture('capture-a')
      expectNextKeyPair()
      advance(2_000)
      frameAt(video, 199)
      expect(video).toHaveAttribute('data-dimmed', 'true')
      expectNextKeyPair()
      health('capture-a', 1, 200)
      expect(video).toHaveAttribute('data-dimmed', 'true')
      expectNextKeyPair()
      frameAt(video, 200)
      expect(video).not.toHaveAttribute('data-dimmed')
      expectNextKeyPair()
    } finally { vi.useRealTimers() }
  })

  it('does not lock input or display a retired warning on a browser without frame callbacks', () => {
    Reflect.deleteProperty(HTMLVideoElement.prototype, 'requestVideoFrameCallback')
    connect()
    health('capture-a', 1, 100)
    expectNextKeyPair()
    expect(screen.queryByText('Browser input is unavailable because this browser cannot confirm displayed video frames.')).not.toBeInTheDocument()
  })

  it('does not fabricate a first presentation timestamp, but still sends exact keys', () => {
    vi.useFakeTimers()
    try {
      const video = connect()
      health('capture-a', 1, 100)
      act(() => emitBrowserFrame(video, { rtpTimestamp: 100 }))
      expectNextKeyPair()
      advance(2_000)
      expectOpeningPicture()
      expect(screen.queryByText('Browser input is unavailable because this browser cannot confirm displayed video frames.')).not.toBeInTheDocument()
    } finally { vi.useRealTimers() }
  })

  it('never counts the previous session picture as proof of the newly mounted session', () => {
    // A real session switch negotiates its own peer. Do not force the previous
    // MediaStream into the replacement session via the mediaStream test prop.
    const view = render(<BrowserLiveView sessionId="s1" agentId="a1" />)
    act(() => {
      callbacksRef.current!.onConnected?.()
      callbacksRef.current!.onStatus({ type: 'browser_status', state: 'attached' })
      callbacksRef.current!.onTabs(firstBrowserTabs('s1'))
      streamRef.current!({ id: 's1-video' } as MediaStream, { captureId: 'capture-a', generation: 1, offerId: 1 })
    })
    const video = screen.getByTestId('browser-live-video') as HTMLVideoElement
    health('capture-a', 1, 100)
    frameAt(video, 100)
    expect(screen.queryByTestId('browser-live-waiting-overlay')).not.toBeInTheDocument()
    const oldSocket = callbacksRef.current
    view.rerender(<BrowserLiveView sessionId="s2" agentId="a1" />)
    expect(callbacksRef.current).not.toBe(oldSocket)
    expect(screen.queryByTestId('browser-live-video')).not.toBeInTheDocument()
    expect(screen.getAllByText('Connecting to the live browser…')).toHaveLength(1)
    act(() => {
      callbacksRef.current!.onConnected?.()
      callbacksRef.current!.onStatus({ type: 'browser_status', state: 'attached' })
      callbacksRef.current!.onTabs(firstBrowserTabs('s2'))
      streamRef.current!({ id: 's2-video' } as MediaStream, { captureId: 'capture-b', generation: 1, offerId: 1 })
    })
    expectOpeningPicture()
    expectNextKeyPair()
    expect(inputSends).toHaveLength(2)
    expect(inputSends[0].mock.calls).toEqual([])
    expect(inputSends[1].mock.calls).toEqual(keyPair)
  })

  it('ignores both padding layers, sends CSS pixels, and releases a held pointer at its actual outside point', () => {
    const video = connect()
    Object.defineProperty(video, 'videoWidth', { configurable: true, value: 800 })
    Object.defineProperty(video, 'videoHeight', { configurable: true, value: 400 })
    const container = screen.getByTestId('browser-live-frame')
    vi.spyOn(container, 'getBoundingClientRect').mockReturnValue({ left: 100, top: 50, width: 800, height: 600, right: 900, bottom: 650, x: 100, y: 50, toJSON: () => ({}) })
    health('capture-a', 1, 100, 600, 400)
    act(() => emitBrowserFrame(video, { rtpTimestamp: 100, expectedDisplayTime: performance.now() - 1 }))
    fireEvent.pointerDown(container, { clientX: 150, clientY: 350, button: 0 })
    fireEvent.pointerUp(container, { clientX: 150, clientY: 350, button: 0 })
    expect(sendInput.mock.calls).toEqual([])
    fireEvent.pointerDown(container, { clientX: 500, clientY: 350, button: 0 })
    fireEvent.pointerUp(container, { clientX: 150, clientY: 350, button: 0 })
    expect(sendInput.mock.calls).toEqual([
      [{ kind: 'mouse_down', ...tabOperand(tabId.a), x: 300, y: 200, button: 'left', modifiers: 0, capture_width: 600, capture_height: 400 }],
      [{ kind: 'mouse_up', ...tabOperand(tabId.a), x: -50, y: 200, button: 'left', modifiers: 0, capture_width: 600, capture_height: 400 }],
    ])
  })

  it('requires confirmed CSS geometry for pointer input while allowing proven keyboard input', () => {
    const video = connect()
    const container = screen.getByTestId('browser-live-frame')
    vi.spyOn(container, 'getBoundingClientRect').mockReturnValue({ left: 0, top: 0, width: 1280, height: 720, right: 1280, bottom: 720, x: 0, y: 0, toJSON: () => ({}) })
    act(() => callbacksRef.current!.onVideoHealth({ type: 'browser_video_health', session_id: 's1', state: 'recovered', ...tabOperand(tabId.a), capture_id: 'capture-a', capture_generation: 1, rtp_timestamp: 100 }))
    act(() => emitBrowserFrame(video, { rtpTimestamp: 100, expectedDisplayTime: performance.now() - 1 }))
    fireEvent.pointerDown(container, { clientX: 100, clientY: 100, button: 0 })
    expect(sendInput.mock.calls).toEqual([])
    key()
    expect(sendInput.mock.calls).toEqual([
      [{ kind: 'key_down', ...tabOperand(tabId.a), key: 'a', code: 'KeyA', key_code: 65, text: 'a', modifiers: 0 }],
      [{ kind: 'key_up', ...tabOperand(tabId.a), key: 'a', code: 'KeyA', key_code: 65, modifiers: 0 }],
    ])
  })

  it('surfaces an operation-only failure without altering the healthy picture or input authorization', () => {
    const video = connect()
    health('capture-a', 1, 100)
    act(() => emitBrowserFrame(video, { rtpTimestamp: 100, expectedDisplayTime: performance.now() - 1 }))
    act(() => callbacksRef.current!.onStatus({ type: 'browser_status', state: 'error', operation_only: true, message: 'The page changed before this input arrived.' }))
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(useUiStore.getState().toasts.map(toast => toast.message)).toEqual(['The page changed before this input arrived.'])
    key()
    expect(sendInput.mock.calls).toEqual([
      [{ kind: 'key_down', ...tabOperand(tabId.a), key: 'a', code: 'KeyA', key_code: 65, text: 'a', modifiers: 0 }],
      [{ kind: 'key_up', ...tabOperand(tabId.a), key: 'a', code: 'KeyA', key_code: 65, modifiers: 0 }],
    ])
  })

})
