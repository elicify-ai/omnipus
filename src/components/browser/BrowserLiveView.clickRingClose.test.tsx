// #2334: click feedback expires independently and cannot outlive the live view.
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { useState } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { CLICK_RING_LIFETIME_MS } from '@/components/ui/click-ring'
import type { BrowserLiveWsCallbacks } from '@/lib/browserLiveWs'
import { BrowserLiveView } from './BrowserLiveView'
import { confirmBrowserFrame } from '../../../tests/browser-live-picture-fixture'
import { installBrowserFrameCallbacks } from './browserFrameTestUtils'

const wsCallbacksRef = vi.hoisted(() => ({ current: null as BrowserLiveWsCallbacks | null }))

// Same transport boundary as BrowserLiveView.webrtcInputRouting.test.tsx:
// leave frame authorization, pointer handling, and click feedback real.
vi.mock('@/lib/browserInputWebRTC', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/browserInputWebRTC')>()
  const { dedicatedInputSessionStub } = await import('./dedicatedInputTestUtils')
  const NegotiatedInput = dedicatedInputSessionStub(vi.fn(() => true))
  return {
    ...actual,
    BrowserInputWebRTCSession: class extends NegotiatedInput {
      constructor(private options: ConstructorParameters<typeof actual.BrowserInputWebRTCSession>[0]) { super() }
      override start() { super.start(); this.options.onState('ready') }
    },
  }
})

vi.mock('@/lib/browserLiveWs', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/browserLiveWs')>()
  return {
    ...actual,
    BrowserLiveWsConnection: vi.fn().mockImplementation(
      function (_sessionId: string, _agentId: string, callbacks: BrowserLiveWsCallbacks) {
        wsCallbacksRef.current = callbacks
        return {
          connect: vi.fn(), detach: vi.fn(), close: vi.fn(), isConnected: true,
          sendInput: vi.fn(() => true), sendControl: vi.fn(() => true),
          sendTabAction: vi.fn(() => true), sendViewport: vi.fn(() => true),
          sendWebRTCOffer: vi.fn(() => true),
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
        state: 'idle', hasConnectedOnce: false, retryAttempts: 0,
        start: vi.fn(), applyAnswer: vi.fn(), applyState: vi.fn(), stop: vi.fn(),
        sendInput: vi.fn(() => true), onStream: vi.fn(), onInputChannelOpen: vi.fn(),
        onInputChannelClose: vi.fn(), onConnectionEvent: vi.fn(), onFallback: vi.fn(),
      }
    }),
  }
})

installBrowserFrameCallbacks()

beforeEach(() => {
  wsCallbacksRef.current = null
  vi.useFakeTimers()
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  vi.useRealTimers()
})

const mediaStream = { id: 'stream-1' } as unknown as MediaStream
const frameWidth = 1280
const frameHeight = 720
// A nonzero frame origin distinguishes the clicked spot from page coordinates.
const frameLeft = 20
const frameTop = 30
const firstPoint = { x: 40, y: 50 }
const secondPoint = { x: 80, y: 90 }

function ClosableLiveView() {
  const [open, setOpen] = useState(true)
  return open ? <BrowserLiveView sessionId="s1" agentId="a1" mediaStream={mediaStream} onClose={() => setOpen(false)} /> : null
}

function openLiveView(view = <ClosableLiveView />) {
  const { unmount } = render(view)
  act(() => {
    wsCallbacksRef.current?.onConnected?.()
    wsCallbacksRef.current?.onStatus?.({ type: 'browser_status', state: 'attached' })
  })
  const video = screen.getByTestId('browser-live-video') as HTMLVideoElement
  Object.defineProperties(video, {
    videoWidth: { value: frameWidth, configurable: true },
    videoHeight: { value: frameHeight, configurable: true },
  })
  confirmBrowserFrame(wsCallbacksRef.current, video)
  const frame = screen.getByTestId('browser-live-frame')
  vi.spyOn(frame, 'getBoundingClientRect').mockReturnValue(new DOMRect(frameLeft, frameTop, frameWidth, frameHeight))
  return { frame, unmount }
}

function clickFrame(frame: HTMLElement, { x, y }: typeof firstPoint) {
  const point = { clientX: frameLeft + x, clientY: frameTop + y }
  fireEvent.pointerDown(frame, point)
  fireEvent.pointerUp(frame, point)
}

function expectRings(frame: HTMLElement, phase: string, ...points: Array<typeof firstPoint>) {
  // The actual ring is decorative and has no accessible role.
  const rings = [...frame.querySelectorAll<HTMLElement>('[data-click-ring]')]
  expect(rings.map(({ style }) => `${style.left}:${style.top}`).sort(), phase)
    .toEqual(points.map(({ x, y }) => `${x}px:${y}px`).sort())
  for (const ring of rings) expect(ring, phase).toBeVisible()
}

function tick(ms: number) {
  act(() => { vi.advanceTimersByTime(ms) })
}

function watchRingTimers() {
  const schedule = globalThis.setTimeout
  type Handle = ReturnType<typeof setTimeout>
  const scheduled = new Set<Handle>()
  const fired = new Set<Handle>()
  const clears = vi.spyOn(globalThis, 'clearTimeout')
  // Count only timeouts set for the ring lifetime after the view is ready.
  // Both spies delegate to the fake clock; advancing it also exposes late callbacks.
  vi.spyOn(globalThis, 'setTimeout').mockImplementation((callback, delay, ...args) => {
    if (delay !== CLICK_RING_LIFETIME_MS) return schedule(callback, delay, ...args)
    const handle = schedule(() => {
      fired.add(handle)
      callback(...args)
    }, delay)
    scheduled.add(handle)
    return handle
  })
  return {
    pending: () => [...scheduled].filter(handle =>
      !fired.has(handle) && !clears.mock.calls.some(([cleared]) => cleared === handle)).length,
    fired,
  }
}

function closeAndCheckCleanup(clock: ReturnType<typeof watchRingTimers>) {
  const firedBeforeClose = [...clock.fired]
  fireEvent.click(screen.getByRole('button', { name: 'Close live browser panel' }))
  expect(screen.queryByTestId('browser-live-frame')).not.toBeInTheDocument()
  expect(clock.pending(), 'no ring timeout should remain armed after close').toBe(0)

  tick(CLICK_RING_LIFETIME_MS)
  expect([...clock.fired], 'no ring timeout should run during or after close').toEqual(firedBeforeClose)
  expect(clock.pending(), 'no ring timeout should be rearmed after close').toBe(0)
  expect(document.querySelector('[data-click-ring]')).not.toBeInTheDocument()
}

// A gap strictly inside the lifetime makes the two rings overlap with different deadlines.
const clickGap = Math.floor(CLICK_RING_LIFETIME_MS / 2)

describe('BrowserLiveView click rings (#2334)', () => {
  it('shows a ring at the clicked spot until its lifetime ends', () => {
    const { frame } = openLiveView()
    clickFrame(frame, firstPoint)
    expectRings(frame, 'on click', firstPoint)
    tick(CLICK_RING_LIFETIME_MS - 1)
    expectRings(frame, 'just before expiry', firstPoint)
    tick(1)
    expectRings(frame, 'at expiry')
  })

  it('cancels the visible ring timeout when the view is closed', () => {
    const { frame } = openLiveView()
    const clock = watchRingTimers()
    clickFrame(frame, firstPoint)
    expectRings(frame, 'before closing', firstPoint)
    expect(clock.pending(), 'one ring timeout must be armed before close').toBe(1)
    closeAndCheckCleanup(clock)
  })

  it('cancels the visible ring timeout on unmount without a close button', () => {
    const { frame, unmount } = openLiveView(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={mediaStream} />)
    const clock = watchRingTimers()
    clickFrame(frame, firstPoint)
    expectRings(frame, 'before unmount', firstPoint)
    expect(clock.pending(), 'one ring timeout must be armed before unmount').toBe(1)

    unmount()
    expect(screen.queryByTestId('browser-live-frame')).not.toBeInTheDocument()
    expect(clock.pending(), 'no ring timeout should remain armed after unmount').toBe(0)

    tick(CLICK_RING_LIFETIME_MS + 1)
    expect(clock.fired.size, 'no ring timeout should run during or after unmount').toBe(0)
    expect(clock.pending(), 'no ring timeout should be rearmed after unmount').toBe(0)
    expect(document.querySelector('[data-click-ring]')).not.toBeInTheDocument()
  })

  it.each([
    { scenario: 'keep open', title: 'expires each staggered click ring at its own deadline' },
    { scenario: 'close between expiries', title: 'gives staggered clicks separate lifetimes and cancels any remaining work (close between expiries)' },
    { scenario: 'close while both are visible', title: 'gives staggered clicks separate lifetimes and cancels any remaining work (close while both are visible)' },
  ] as const)(
    '$title', ({ scenario }) => {
      const { frame } = openLiveView()
      const clock = watchRingTimers()
      clickFrame(frame, firstPoint)
      expectRings(frame, 'after the first click', firstPoint)
      tick(clickGap)
      clickFrame(frame, secondPoint)
      expectRings(frame, 'after the second click', firstPoint, secondPoint)
      expect(clock.pending(), 'both ring timeouts are armed').toBe(2)
      if (scenario === 'close while both are visible') {
        closeAndCheckCleanup(clock)
        return
      }

      tick(CLICK_RING_LIFETIME_MS - clickGap - 1)
      expectRings(frame, 'just before the first expiry', firstPoint, secondPoint)
      tick(1)
      expectRings(frame, 'at the first expiry', secondPoint)
      expect(clock.pending(), 'only the later ring timeout is still armed').toBe(1)
      if (scenario === 'close between expiries') {
        closeAndCheckCleanup(clock)
        return
      }

      tick(clickGap - 1)
      expectRings(frame, 'just before the second expiry', secondPoint)
      tick(1)
      expectRings(frame, 'at the second expiry')
      expect(clock.pending(), 'neither ring timeout is still armed').toBe(0)
    },
  )
})
