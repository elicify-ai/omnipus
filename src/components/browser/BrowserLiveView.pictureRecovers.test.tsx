// #2334: while the picture is missing the last picture stays, dimmed after
// 2 s; 15 s after the first sign of trouble the panel shows
// "The live view isn't connected." with one Retry. Both go once picture and
// input work again. Dimming follows the picture only, never an input-only
// problem (src/components/browser/CLAUDE.md).
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import type { BrowserConnectionEvent, BrowserPeerIdentity } from '@/lib/browserWebRTC'
import type { BrowserLiveWsCallbacks } from '@/lib/browserLiveWs'
import { afterEach, beforeEach, describe, expect, it, vi, type MockInstance } from 'vitest'
import { confirmBrowserFrame } from '../../../tests/browser-live-picture-fixture'
import { emitBrowserFrame, installBrowserFrameCallbacks } from './browserFrameTestUtils'

const { callbacksRef, machineCallbacksRef, inputStateCallback } = vi.hoisted(() => ({
  callbacksRef: { current: null as BrowserLiveWsCallbacks | null },
  machineCallbacksRef: {
    current: {
      onStream: null as ((stream: MediaStream, identity: BrowserPeerIdentity) => void) | null,
      onConnectionEvent: null as ((event: BrowserConnectionEvent) => void) | null,
    },
  },
  inputStateCallback: { current: null as ((state: 'ready' | 'paused' | 'failed', reason?: string) => void) | null },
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
          sendInput: vi.fn(() => true),
          sendControl: vi.fn(() => true),
          sendViewport: vi.fn(() => true),
          sendWebRTCOffer: vi.fn(() => true),
          sendInputOffer: vi.fn(() => true),
          sendTabAction: vi.fn(() => true),
          isConnected: true,
        }
      },
    ),
  }
})

vi.mock('@/lib/browserWebRTC', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/browserWebRTC')>()
  return {
    ...actual,
    BrowserWebRTCSession: vi.fn().mockImplementation(function () {
      return {
        start: vi.fn(),
        stop: vi.fn(),
        applyAnswer: vi.fn(),
        applyState: vi.fn(),
        setICEServers: vi.fn(),
        sendInput: vi.fn(() => true),
        get state() { return 'idle' },
        get retryAttempts() { return 0 },
        get hasConnectedOnce() { return false },
        onStream: (cb: (stream: MediaStream, identity: BrowserPeerIdentity) => void) => {
          machineCallbacksRef.current.onStream = cb
        },
        onConnectionEvent: (cb: (event: BrowserConnectionEvent) => void) => {
          machineCallbacksRef.current.onConnectionEvent = cb
        },
        onFallback: vi.fn(),
      }
    }),
  }
})

vi.mock('@/lib/browserInputWebRTC', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/browserInputWebRTC')>()
  const { dedicatedInputSessionStub } = await import('./dedicatedInputTestUtils')
  const NegotiatedInput = dedicatedInputSessionStub(() => true)
  return {
    ...actual,
    BrowserInputWebRTCSession: class extends NegotiatedInput {
      constructor(options: { onState(state: 'ready' | 'paused' | 'failed', reason?: string): void }) {
        super()
        inputStateCallback.current = (state, reason) => {
          this.state = state
          options.onState(state, reason)
        }
      }
      override start() {
        super.start()
        inputStateCallback.current?.('ready')
      }
    },
  }
})

import { BrowserLiveView } from './BrowserLiveView'

installBrowserFrameCallbacks()

const P3 = "The live view isn't connected."
const capture = 'capture-test'
const size = { width: 1280, height: 720 }

function fakeMediaStream(id: string): MediaStream {
  return { id, getVideoTracks: () => [] } as unknown as MediaStream
}

const tick = (ms: number) => act(() => { vi.advanceTimersByTime(ms) })

/** Read the video from the page fresh at every checkpoint, never a stored node. */
function currentVideo(): HTMLVideoElement {
  const video = screen.getByTestId('browser-live-video') as HTMLVideoElement
  Object.defineProperties(video, {
    videoWidth: { value: size.width, configurable: true },
    videoHeight: { value: size.height, configurable: true },
  })
  return video
}

function currentPanel(): Element | null {
  return currentVideo().closest('[data-input-mode]')
}

function expectNotDimmed() {
  const video = currentVideo()
  expect(video, 'the picture is not dimmed').not.toHaveAttribute('data-dimmed')
}

function expectDimmed() {
  const video = currentVideo()
  expect(video, 'the last picture is dimmed').toHaveAttribute('data-dimmed', 'true')
}

function expectNoMessage() {
  expect(screen.queryAllByText(P3), 'no connection message').toEqual([])
  expect(screen.queryAllByRole('button', { name: 'Retry' }), 'no Retry').toEqual([])
}

function expectMessage() {
  expect(screen.getAllByText(P3), 'one connection message').toHaveLength(1)
  expect(screen.getAllByRole('button', { name: 'Retry' }), 'one Retry').toHaveLength(1)
}

function connectionEvent(event: BrowserConnectionEvent) {
  machineCallbacksRef.current.onConnectionEvent?.(event)
}

let warnSpy: MockInstance
let allowedWarnings: string[] = []

/** Let only the named, expected console warnings through for this test;
 *  every other warning makes the test fail in afterEach. */
function allowWarnings(...prefixes: string[]) {
  allowedWarnings = prefixes
}

/** A panel with a presented picture and working input, past the opening
 *  deadline so later checks measure only the interruption. */
function readyPanel(): void {
  render(<BrowserLiveView sessionId="s1" agentId="a1" />)
  act(() => callbacksRef.current?.onConnected?.())
  act(() => callbacksRef.current?.onWebRTCState?.({ type: 'browser_webrtc_state', available: true, active: false }))
  act(() => machineCallbacksRef.current.onStream!(fakeMediaStream('stream-1'), {
    captureId: capture, generation: 1, offerId: 1,
  }))
  const video = currentVideo()
  fireEvent.loadedMetadata(video)
  confirmBrowserFrame(callbacksRef.current, video)
  expect(currentPanel()).toHaveAttribute('data-input-state', 'ready')
  tick(16_000)
  expectNoMessage()
  expectNotDimmed()
}

beforeEach(() => {
  vi.useFakeTimers()
  warnSpy = vi.spyOn(console, 'warn')
  allowedWarnings = []
  callbacksRef.current = null
  machineCallbacksRef.current = { onStream: null, onConnectionEvent: null }
  inputStateCallback.current = null
})

afterEach(() => {
  const lines = warnSpy.mock.calls.map((call) => call.map(String).join(' '))
  const unexpected = lines.filter((line) => !allowedWarnings.some((prefix) => line.startsWith(prefix)))
  cleanup()
  vi.restoreAllMocks()
  vi.useRealTimers()
  expect(unexpected, `unexpected console warnings:\n${unexpected.join('\n')}`).toEqual([])
})

describe('BrowserLiveView — the picture recovers after unsteady (#2334)', () => {
  it('does not dim and shows no message when unsteady and a new picture arrive in one update with input ready', () => {
    readyPanel()
    // The connection report and the new picture are one update for React.
    act(() => {
      connectionEvent({ kind: 'unsteady' })
      emitBrowserFrame(currentVideo(), { rtpTimestamp: 100, expectedDisplayTime: performance.now() })
    })
    tick(3_000)
    expectNotDimmed()
    expectNoMessage()
    tick(17_000)
    expectNotDimmed()
    expectNoMessage()
  })

  it('does not dim when unsteady and a new picture arrive in one update while input is down, and shows the message at 15 seconds', () => {
    readyPanel()
    allowWarnings('[browser-live] input connection dropped:')
    act(() => {
      inputStateCallback.current?.('failed', 'connection lost')
      connectionEvent({ kind: 'unsteady' })
      emitBrowserFrame(currentVideo(), { rtpTimestamp: 100, expectedDisplayTime: performance.now() })
    })
    expect(currentPanel()).toHaveAttribute('data-input-state', 'failed')
    tick(3_000)
    expectNotDimmed()
    expectNoMessage()
    tick(11_900) // 14.9 s after the first sign
    expectNotDimmed()
    expectNoMessage()
    tick(200) // 15.1 s after the first sign
    expectNotDimmed()
    expectMessage()
  })

  it('dims at 2 seconds and shows the message at 15 seconds when unsteady arrives without a new picture', () => {
    readyPanel()
    act(() => connectionEvent({ kind: 'unsteady' }))
    tick(1_900)
    expectNotDimmed()
    expectNoMessage()
    tick(200) // 2.1 s
    expectDimmed()
    tick(12_800) // 14.9 s
    expectDimmed()
    expectNoMessage()
    tick(200) // 15.1 s
    expectDimmed()
    expectMessage()
  })

  it('clears dimming and the message at once when a new picture arrives after an unsteady episode', () => {
    readyPanel()
    act(() => connectionEvent({ kind: 'unsteady' }))
    tick(2_100)
    expectDimmed()
    tick(13_000) // 15.1 s
    expectMessage()
    act(() => emitBrowserFrame(currentVideo(), { rtpTimestamp: 100, expectedDisplayTime: performance.now() }))
    expectNotDimmed()
    expectNoMessage()
    tick(20_000)
    expectNotDimmed()
    expectNoMessage()
  })

  it('ends dimming at once when a current picture arrives after the picture dimmed while input is still down, and keeps the 15 second clock for the notice', () => {
    readyPanel()
    allowWarnings('[browser-live] input connection dropped:')
    act(() => {
      inputStateCallback.current?.('failed', 'connection lost')
      connectionEvent({ kind: 'unsteady' })
    })
    expect(currentPanel()).toHaveAttribute('data-input-state', 'failed')
    tick(2_100)
    expectDimmed()
    // A current picture arrives while input is still down: dimming ends at once.
    act(() => emitBrowserFrame(currentVideo(), { rtpTimestamp: 100, expectedDisplayTime: performance.now() }))
    expectNotDimmed()
    expectNoMessage()
    tick(12_800) // 14.9 s after the first sign: the notice keeps its own clock
    expectNotDimmed()
    expectNoMessage()
    tick(200) // 15.1 s after the first sign
    expectNotDimmed()
    expectMessage()
    tick(20_000)
    expectNotDimmed()
    expectMessage()
  })

  it('dims while dropped and clears once a new connection shows a picture', () => {
    readyPanel()
    allowWarnings('[browser-live] video connection dropped:', '[browser-live] WebRTC failed:')
    act(() => connectionEvent({ kind: 'dropped', reason: 'ice-failed', cause: 'network_lost', retrying: true }))
    tick(1_900)
    expectNotDimmed()
    expectNoMessage()
    tick(200) // 2.1 s
    expectDimmed()
    act(() => machineCallbacksRef.current.onStream!(fakeMediaStream('stream-2'), {
      captureId: capture, generation: 1, offerId: 1,
    }))
    const current = currentVideo()
    expect(current, 'the video element is on the page').toBeInTheDocument()
    confirmBrowserFrame(callbacksRef.current, current)
    expectNotDimmed()
    expectNoMessage()
    tick(20_000)
    expectNotDimmed()
    expectNoMessage()
  })

  it('does not dim after two unsteady events each followed by a new picture in one update', () => {
    readyPanel()
    const pair = () => act(() => {
      connectionEvent({ kind: 'unsteady' })
      emitBrowserFrame(currentVideo(), { rtpTimestamp: 100, expectedDisplayTime: performance.now() })
    })
    pair()
    tick(1_000)
    pair()
    tick(2_000) // 3 s after the first pair
    expectNotDimmed()
    expectNoMessage()
  })
})
