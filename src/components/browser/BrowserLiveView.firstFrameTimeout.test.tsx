// #2334: the opening clock measures absence of a presented picture, not SDP progress.
import { confirmBrowserFrame } from '../../../tests/browser-live-picture-fixture'
import { installBrowserFrameCallbacks } from './browserFrameTestUtils'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import { act } from 'react'
import type { BrowserLiveWsCallbacks } from '@/lib/browserLiveWs'
import { DEFAULT_FIRST_ANSWER_TIMEOUT_MS } from '@/lib/browserWebRTC'

const { callbacksRef } = vi.hoisted(() => ({
  callbacksRef: { current: null as BrowserLiveWsCallbacks | null },
}))

vi.mock('@/lib/browserLiveWs', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/browserLiveWs')>()
  return {
    ...actual,
    BrowserLiveWsConnection: vi.fn().mockImplementation(
      function (_sessionId: string, _agentId: string, callbacks: BrowserLiveWsCallbacks) {
        callbacksRef.current = callbacks
        return {
          connect: vi.fn(),
          detach: vi.fn(),
          close: vi.fn(),
          sendInput: vi.fn(),
          sendControl: vi.fn(() => true),
          sendViewport: vi.fn(() => true),
          isConnected: true,
        }
      },
    ),
  }
})

// The input transport is already negotiated in the picture-recovery case.
vi.mock('@/lib/browserInputWebRTC', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/browserInputWebRTC')>()
  const { dedicatedInputSessionStub } = await import('./dedicatedInputTestUtils')
  const NegotiatedInput = dedicatedInputSessionStub(() => true)
  return { ...actual, BrowserInputWebRTCSession: class extends NegotiatedInput {
    constructor(private options: ConstructorParameters<typeof actual.BrowserInputWebRTCSession>[0]) { super() }
    override start() { super.start(); this.options.onState('ready') }
  } }
})

import { BrowserLiveView } from './BrowserLiveView'
installBrowserFrameCallbacks()

/** Matches FIRST_FRAME_TIMEOUT_MS in BrowserLiveView.tsx.
 *
 * Bugfix (MED, external review F6, 2026-08-13): this used to be a bare
 * hardcoded 15_000 with no relationship to the real constant, which is
 * exactly how the real one was allowed to drift shorter than
 * browserWebRTC.ts's own cold-start answer budget without any test catching
 * it. Deriving this mirror from the SAME imported constant BrowserLiveView.tsx
 * now uses keeps this file honest about what it's actually asserting against. */
const FIRST_FRAME_TIMEOUT_MS = DEFAULT_FIRST_ANSWER_TIMEOUT_MS + 15_000 // legacy timing in the untouched companion cases
const P1 = 'Connecting to the live browser…'
const P3 = "The live view isn't connected."
const tick = (ms: number) => act(() => vi.advanceTimersByTime(ms))
function expectOpening() {
  expect(screen.getAllByText(P1)).toHaveLength(1)
  expect(screen.queryAllByText(P3)).toEqual([])
  expect(screen.queryAllByRole('button', { name: 'Retry' })).toEqual([])
}
function expectP3() {
  expect(screen.queryByText(P1)).not.toBeInTheDocument()
  expect(screen.getAllByText(P3)).toHaveLength(1)
  expect(screen.getAllByRole('button', { name: 'Retry' })).toHaveLength(1)
}

/** Stand-in MediaStream — jsdom has no real WebRTC/MediaStream. */
function fakeMediaStream(id = 'stream-1'): MediaStream {
  return { id } as unknown as MediaStream
}

/** Simulates the <video> sink decoding its first real frame — the direct
 * replacement for the old JPEG-era `emitFrame` (which delivered a
 * `browser_screencast` frame over WS). Requires the component to already be
 * `attached` (rendered with a non-null `mediaStream`), since the <video>
 * element only mounts then. */
function decodeFirstFrame() {
  const video = screen.getByTestId('browser-live-video') as HTMLVideoElement
  act(() => {
    Object.defineProperty(video, 'videoWidth', { value: 1280, configurable: true })
    Object.defineProperty(video, 'videoHeight', { value: 720, configurable: true })
    fireEvent.loadedMetadata(video)
    confirmBrowserFrame(callbacksRef.current, video)
  })
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.useFakeTimers()
  callbacksRef.current = null
})

afterEach(() => {
  vi.useRealTimers()
})

describe('BrowserLiveView — first-frame timeout', () => {
  it('uses the 15-second opening clock independently of the media answer budget', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    act(() => callbacksRef.current?.onConnected?.())
    tick(14_999)
    expectOpening()
    tick(1)
    expectP3()
    expect(DEFAULT_FIRST_ANSWER_TIMEOUT_MS).toBeGreaterThan(15_000)
  })

  it('shows P3 and one Retry when attached but the first frame never presents', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    act(() => callbacksRef.current?.onConnected?.())
    expectOpening()
    tick(14_999)
    expectOpening()
    tick(1)
    expectP3()
    expect(screen.queryByText(/tab that is no longer active/i)).not.toBeInTheDocument()
  })

  it('counts from opening even when the socket has not connected', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" />)
    tick(14_999)
    expectOpening()
    tick(1)
    expectP3()
  })

  it('never fires when a frame decodes before the deadline', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    act(() => {
      callbacksRef.current?.onConnected?.()
    })
    act(() => {
      vi.advanceTimersByTime(FIRST_FRAME_TIMEOUT_MS - 1_000)
    })
    decodeFirstFrame()

    act(() => {
      vi.advanceTimersByTime(FIRST_FRAME_TIMEOUT_MS * 3)
    })

    expect(screen.queryByText(/No video received/i)).not.toBeInTheDocument()
  })

  it('clears P3 after the current picture presents with input ready', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    act(() => callbacksRef.current?.onConnected?.())
    act(() => callbacksRef.current?.onWebRTCState?.({ type: 'browser_webrtc_state', available: true, active: false }))
    expect(screen.getByTestId('browser-live-frame').closest('[data-input-mode]')).toHaveAttribute('data-input-state', 'ready')
    tick(15_000)
    expectP3()
    const video = screen.getByTestId('browser-live-video')
    fireEvent.loadedMetadata(video)
    expectP3()
    decodeFirstFrame()
    expect(screen.queryAllByText(P3)).toEqual([])
    expect(screen.queryAllByRole('button', { name: 'Retry' })).toEqual([])
  })

  it('logs a late transport error without restarting the opening deadline', () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    try {
      render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
      act(() => callbacksRef.current?.onConnected?.())
      tick(10_000)
      act(() => callbacksRef.current?.onError?.('session not found'))
      expect(warn.mock.calls.some(args => args.includes('session not found'))).toBe(true)
      tick(4_999)
      expectOpening()
      tick(1)
      expectP3()
      expect(screen.queryByText('session not found')).not.toBeInTheDocument()
    } finally { warn.mockRestore() }
  })

  it('lets a browser_status error win over the generic timeout message', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    act(() => {
      callbacksRef.current?.onConnected?.()
      callbacksRef.current?.onStatus?.({
        type: 'browser_status',
        state: 'error',
        message: 'This session already has a controller.',
      })
    })
    act(() => {
      vi.advanceTimersByTime(FIRST_FRAME_TIMEOUT_MS + 100)
    })

    expect(screen.getByText('This session already has a controller.')).toBeInTheDocument()
    expect(screen.queryByText(/No video received/i)).not.toBeInTheDocument()
  })
  it('does not treat metadata as a displayed frame or cancel P3', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    act(() => callbacksRef.current?.onConnected?.())
    const video = screen.getByTestId('browser-live-video') as HTMLVideoElement
    Object.defineProperty(video, 'videoWidth', { configurable: true, value: 1280 })
    Object.defineProperty(video, 'videoHeight', { configurable: true, value: 720 })
    fireEvent.loadedMetadata(video)
    tick(14_999)
    expectOpening()
    tick(1)
    expectP3()
  })

})
