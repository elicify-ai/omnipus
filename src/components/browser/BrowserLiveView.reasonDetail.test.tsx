// #2334: video failure details remain diagnostic-only; the panel keeps the last picture.
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import { act } from 'react'
import type { BrowserPeerIdentity } from '@/lib/browserWebRTC'
import type { BrowserLiveWsCallbacks } from '@/lib/browserLiveWs'

const { callbacksRef, streamRef } = vi.hoisted(() => ({
  streamRef: { current: null as ((stream: MediaStream, identity: BrowserPeerIdentity) => void) | null },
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

// Drive a stream at the peer callback rather than a prop override: the latter
// would hide any failure handler that really discarded the negotiated stream.
vi.mock('@/lib/browserWebRTC', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/browserWebRTC')>()
  return { ...actual, BrowserWebRTCSession: vi.fn().mockImplementation(function () {
    return {
      state: 'idle', onStream: (cb: NonNullable<typeof streamRef.current>) => { streamRef.current = cb },
      onConnectionEvent: vi.fn(), applyState: vi.fn(), stop: vi.fn(),
    }
  }) }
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
import { installBrowserFrameCallbacks } from './browserFrameTestUtils'
installBrowserFrameCallbacks()

/** The verbatim cause an operator hit on UAT. */
const REAL_CAUSE =
  'capture session: create encoder target: browser: timed out after 20s waiting for the browser to attach the tab (target may be unresponsive)'

/** Delivers a browser_webrtc_state failure frame exactly as the gateway
 * sends one from handleWebRTCOffer's Start-failure branch. */
function deliverFailure(detail?: string) {
  act(() => {
    callbacksRef.current?.onConnected?.()
  })
  act(() => {
    callbacksRef.current?.onWebRTCState({
      type: 'browser_webrtc_state',
      session_id: 's1',
      available: false,
      reason: 'error',
      ...(detail === undefined ? {} : { reason_detail: detail }),
    })
  })
}

const P3 = "The live view isn't connected."
const tick = (ms: number) => act(() => vi.advanceTimersByTime(ms))
function expectP3AtDeadline(ms = 15_000) {
  tick(ms - 1)
  expect(screen.queryAllByText(P3)).toEqual([])
  expect(screen.queryAllByRole('button', { name: 'Retry' })).toEqual([])
  tick(1)
  expect(screen.getAllByText(P3)).toHaveLength(1)
  expect(screen.getAllByRole('button', { name: 'Retry' })).toHaveLength(1)
}

beforeEach(() => { vi.clearAllMocks(); vi.useFakeTimers(); callbacksRef.current = null; streamRef.current = null })
afterEach(() => { vi.restoreAllMocks(); vi.useRealTimers() })

describe('BrowserLiveView — video failure details are diagnostic-only', () => {
  it('logs the gateway’s exact cause and does not display it', () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    render(<BrowserLiveView sessionId="s1" agentId="a1" />)
    deliverFailure(REAL_CAUSE)
    expect(warn.mock.calls.filter(args => args.includes(REAL_CAUSE))).toHaveLength(1)
    expectP3AtDeadline()
    expect(screen.queryByText(/timed out after 20s waiting for the browser to attach the tab/i)).not.toBeInTheDocument()
  })

  it('replaces the video category with the one timed notice and Retry', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" />)
    deliverFailure(REAL_CAUSE)
    expectP3AtDeadline()
    expect(screen.queryByText(/reported an error starting video/i)).not.toBeInTheDocument()
  })

  it('keeps the same last picture, dims it at 2 seconds and then shows only P3', () => {
    const stream = { id: 'supplied-video' } as MediaStream
    render(<BrowserLiveView sessionId="s1" agentId="a1" />)
    act(() => {
      callbacksRef.current?.onConnected?.()
      callbacksRef.current?.onWebRTCState?.({ type: 'browser_webrtc_state', available: true, active: false })
      streamRef.current!(stream, { captureId: 'capture-test', generation: 1, offerId: 1 })
    })
    const video = screen.getByTestId('browser-live-video') as HTMLVideoElement
    Object.defineProperty(video, 'videoWidth', { configurable: true, value: 1280 })
    Object.defineProperty(video, 'videoHeight', { configurable: true, value: 720 })
    fireEvent.loadedMetadata(video)
    confirmBrowserFrame(callbacksRef.current, video)
    expect(screen.queryByTestId('browser-live-waiting-overlay')).not.toBeInTheDocument()
    tick(16_000)
    expect(screen.queryAllByText(P3)).toEqual([])
    deliverFailure(REAL_CAUSE)
    tick(1_999)
    expect(video).not.toHaveAttribute('data-dimmed')
    tick(1)
    expect(screen.getAllByTestId('browser-live-video')).toEqual([video])
    expect(video.srcObject).toBe(stream)
    expect(video).toHaveAttribute('data-dimmed', 'true')
    expectP3AtDeadline(13_000)
    expect(screen.getAllByTestId('browser-live-video')).toEqual([video])
  })

  it('logs the error category and invents no gateway cause when it was omitted', () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    render(<BrowserLiveView sessionId="s1" agentId="a1" />)
    deliverFailure()
    const calls = warn.mock.calls.filter(args => args.includes('error'))
    expect(calls).toHaveLength(1)
    expect(calls.flat().join(' ')).not.toMatch(/reported cause:|timed out after 20s/i)
    expectP3AtDeadline()
    expect(screen.queryByText(/reported an error starting video|reported cause:/i)).not.toBeInTheDocument()
  })
})
