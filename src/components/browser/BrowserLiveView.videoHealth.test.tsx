// #2334 S8h: a gateway feed failure starts the one picture clock.
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, act, fireEvent } from '@testing-library/react'
import type { BrowserLiveWsCallbacks } from '@/lib/browserLiveWs'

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
          sendWebRTCOffer: vi.fn(() => true),
          sendTabAction: vi.fn(() => true),
          isConnected: true,
        }
      },
    ),
  }
})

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
import { confirmBrowserFrame } from '../../../tests/browser-live-picture-fixture'
import { installBrowserFrameCallbacks, emitBrowserFrame } from './browserFrameTestUtils'
installBrowserFrameCallbacks()

const P3 = "The live view isn't connected."
const tick = (ms: number) => act(() => vi.advanceTimersByTime(ms))
function readyPicture() {
  render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={{ id: 'media' } as MediaStream} />)
  act(() => {
    callbacksRef.current?.onConnected?.()
    callbacksRef.current?.onWebRTCState?.({ type: 'browser_webrtc_state', available: true, active: false })
  })
  const video = screen.getByTestId('browser-live-video') as HTMLVideoElement
  Object.defineProperty(video, 'videoWidth', { configurable: true, value: 1280 })
  Object.defineProperty(video, 'videoHeight', { configurable: true, value: 720 })
  fireEvent.loadedMetadata(video)
  confirmBrowserFrame(callbacksRef.current, video)
  expect(screen.queryByTestId('browser-live-waiting-overlay')).not.toBeInTheDocument()
  expect(video.closest('[data-input-mode]')).toHaveAttribute('data-input-state', 'ready')
  tick(16_000) // The next P3 must be from the interruption, not the opening.
  expect(screen.queryAllByText(P3)).toEqual([])
  return video
}

type Health = Parameters<BrowserLiveWsCallbacks['onVideoHealth']>[0]
function health(fields: Omit<Health, 'type' | 'session_id'>) {
  act(() => callbacksRef.current!.onVideoHealth({ type: 'browser_video_health', session_id: 's1', ...fields }))
}
function noP3() {
  expect(screen.queryAllByText(P3)).toEqual([])
  expect(screen.queryAllByRole('button', { name: 'Retry' })).toEqual([])
}
function p3() {
  expect(screen.getAllByText(P3)).toHaveLength(1)
  expect(screen.getAllByRole('button', { name: 'Retry' })).toHaveLength(1)
}

beforeEach(() => { vi.clearAllMocks(); vi.useFakeTimers(); callbacksRef.current = null })
afterEach(() => { vi.restoreAllMocks(); vi.useRealTimers() })

describe('BrowserLiveView — gateway video loss starts the recovery clock', () => {
  it('keeps the last picture and dims at 2 seconds from the gateway loss', () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    const video = readyPicture()
    const detail = 'the live browser video feed stopped — reconnecting automatically'
    health({ state: 'lost', attempt: 1, max_attempts: 3, detail })
    expect(warn.mock.calls.filter(([, text]) => String(text).includes(detail))).toHaveLength(1)
    noP3()
    tick(1_999)
    expect(video).not.toHaveAttribute('data-dimmed')
    tick(1)
    expect(screen.getAllByTestId('browser-live-video')).toEqual([video])
    expect(video).toHaveAttribute('data-dimmed', 'true')
    tick(12_999)
    noP3()
    tick(1)
    p3()
    expect(screen.queryByText(/video stopped\. Reconnecting|Reported cause:/i)).not.toBeInTheDocument()
  })

  it('logs the bounded attempt without replacing or resetting the first clock', () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    readyPicture()
    health({ state: 'lost', attempt: 1, max_attempts: 3 })
    tick(8_000)
    health({ state: 'recovering', attempt: 2, max_attempts: 3 })
    expect(warn.mock.calls.filter(([, text]) => String(text).includes('attempt 2 of 3'))).toHaveLength(1)
    expect(screen.queryByText(/attempt 2 of 3/i)).not.toBeInTheDocument()
    tick(6_999)
    noP3()
    tick(1)
    p3()
  })

  it('logs exhaustion and still waits for the original P3 deadline', () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    readyPicture()
    health({ state: 'lost', attempt: 1, max_attempts: 3 })
    tick(5_000)
    const detail = 'the capture encoder is not producing frames'
    health({ state: 'unrecoverable', attempt: 3, max_attempts: 3, detail })
    expect(warn.mock.calls.filter(([, text]) => String(text).includes(detail) && String(text).includes('after 3 attempts'))).toHaveLength(1)
    tick(9_999)
    noP3()
    tick(1)
    p3()
    expect(screen.queryByText(/could not restart|capture encoder is not producing frames/i)).not.toBeInTheDocument()
    const oldCallbacks = callbacksRef.current
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    expect(callbacksRef.current).not.toBe(oldCallbacks)
    noP3()
  })

  it('keeps P3 until a new current picture presents after recovery', () => {
    const video = readyPicture()
    health({ state: 'lost' })
    tick(15_000)
    p3()
    expect(video).toHaveAttribute('data-dimmed', 'true')
    health({ state: 'recovered', capture_id: 'capture-test', capture_generation: 1, rtp_timestamp: 101 })
    p3()
    expect(video).toHaveAttribute('data-dimmed', 'true')
    act(() => emitBrowserFrame(video, { rtpTimestamp: 100, expectedDisplayTime: performance.now() }))
    p3()
    expect(video).toHaveAttribute('data-dimmed', 'true')
    act(() => emitBrowserFrame(video, { rtpTimestamp: 101, expectedDisplayTime: performance.now() }))
    noP3()
    expect(video).not.toHaveAttribute('data-dimmed')
  })
})
