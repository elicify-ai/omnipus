// Exercise the real panel's connection indicators, errors and permission
// changes. Test doubles sit at the socket and dedicated input transport.

import { confirmBrowserFrame } from '../../../tests/browser-live-picture-fixture'
import { installBrowserFrameCallbacks } from './browserFrameTestUtils'
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import { act } from 'react'
import type { BrowserLiveWsCallbacks } from '@/lib/browserLiveWs'
import { useChatStore } from '@/store/chat'
import { emptySessionState } from '@/store/chat/session'

const { mockSocketSendInput, mockSendControl, mockDedicatedSendInput, mockConnect, mockDetach, mockClose, callbacksRef } = vi.hoisted(() => ({
  // Returns `true` by default (mirrors a successful send on an OPEN socket) —
  // see BrowserLiveView.takeTheWheel.test.tsx's identical hoisted mock for
  // why this matters (the auto-release effect now reacts to a falsy return).
  mockSocketSendInput: vi.fn(() => true),
  mockSendControl: vi.fn(() => true),
  mockDedicatedSendInput: vi.fn(() => true),
  mockConnect: vi.fn(),
  mockDetach: vi.fn(),
  mockClose: vi.fn(),
  callbacksRef: { current: null as BrowserLiveWsCallbacks | null },
}))

// D5: importOriginal so the real translateBrowserErrorMessage (now imported
// by BrowserLiveView for the D5 fix) stays live under this mock — only
// BrowserLiveWsConnection itself is replaced.
vi.mock('@/lib/browserLiveWs', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/browserLiveWs')>()
  return {
    ...actual,
    BrowserLiveWsConnection: vi.fn().mockImplementation(
      function (_sessionId: string, _agentId: string, callbacks: BrowserLiveWsCallbacks) {
        callbacksRef.current = callbacks
        return {
          connect: mockConnect,
          detach: mockDetach,
          close: mockClose,
          sendInput: mockSocketSendInput,
          sendControl: mockSendControl,
          sendViewport: vi.fn(() => true),
          isConnected: true,
        }
      },
    ),
  }
})

vi.mock('@/lib/browserInputWebRTC', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/browserInputWebRTC')>()
  const { dedicatedInputSessionStub } = await import('./dedicatedInputTestUtils')
  return { ...actual, BrowserInputWebRTCSession: dedicatedInputSessionStub(mockDedicatedSendInput) }
})

import { BrowserLiveView } from './BrowserLiveView'
installBrowserFrameCallbacks()

/** Stand-in MediaStream — jsdom has no real WebRTC/MediaStream. */
function fakeMediaStream(id = 'stream-1'): MediaStream {
  return { id } as unknown as MediaStream
}

/** Stubs the frame container's layout rect to a clean 1:1 box so
 * mapClientToDevice never short-circuits to null (jsdom reports all-zero
 * rects by default) — same technique as the mouseMoveThrottle test suite. */
function stubFrameRect() {
  const container = screen.getByTestId('browser-live-frame')
  vi.spyOn(container, 'getBoundingClientRect').mockReturnValue({
    left: 0, top: 0, width: 1280, height: 720, right: 1280, bottom: 720, x: 0, y: 0,
    toJSON() { return {} },
  } as DOMRect)
  return container
}

/** Connects the WS AND simulates the <video> sink decoding its first real
 * frame (requires the component to be rendered with a `mediaStream` prop so
 * the <video> element exists to fire `loadedmetadata` on) — the direct
 * replacement for the old JPEG-era `onScreencast` emission. */
function connectAndFrame() {
  act(() => {
    callbacksRef.current?.onConnected?.()
    callbacksRef.current?.onStatus?.({ type: 'browser_status', state: 'attached' })
  })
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
  callbacksRef.current = null
})

describe('BrowserLiveView — connection lifecycle chip (ADR-040 D6)', () => {
  it('starts in the "Connecting…" chip state', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" />)
    expect(screen.getByTestId('browser-live-status-chip')).toHaveTextContent('Connecting…')
  })

  it('logs a raw socket error and shows only P3 at the interruption deadline', () => {
    vi.useFakeTimers()
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    try {
      render(<BrowserLiveView sessionId="s1" agentId="a1" />)
      act(() => callbacksRef.current?.onConnected?.())
      act(() => callbacksRef.current?.onError?.('session not found'))
      expect(warn.mock.calls.some(args => args.includes('session not found'))).toBe(true)
      act(() => vi.advanceTimersByTime(14_999)) // #2334 P3, first sign from socket.
      expect(screen.queryAllByText("The live view isn't connected.")).toEqual([])
      expect(screen.queryAllByRole('button', { name: 'Retry' })).toEqual([])
      act(() => vi.advanceTimersByTime(1))
      expect(screen.getAllByText("The live view isn't connected.")).toHaveLength(1)
      expect(screen.getAllByRole('button', { name: 'Retry' })).toHaveLength(1)
      expect(screen.queryByText('session not found')).not.toBeInTheDocument()
      expect(screen.queryByText(/^Error$/)).not.toBeInTheDocument()
    } finally { warn.mockRestore(); vi.useRealTimers() }
  })

  // Reviewer finding: browser_status.message was discarded (only f.state was kept),
  // so a terminal browser_status{state:'error', message:...} — already-controlled,
  // take-control-disabled, no-manager-for-agent, live-view-disabled, malformed
  // control — left the user stuck on the "Connecting…" spinner forever, with no
  // video ever going to attach to break out of the `!attached` branch.
  it('surfaces a browser_status error message before any video attaches, stopping the connecting spinner', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" />)
    act(() => {
      callbacksRef.current?.onConnected?.()
      callbacksRef.current?.onStatus?.({
        type: 'browser_status',
        state: 'error',
        message: 'This session already has a controller.',
      })
    })

    expect(screen.getByTestId('browser-live-status-chip')).toHaveTextContent('Error')
    expect(screen.getByText('This session already has a controller.')).toBeInTheDocument()
    expect(screen.queryByText('Connecting to the live browser…')).not.toBeInTheDocument()
    expect(screen.queryByText('Waiting for the first frame…')).not.toBeInTheDocument()
  })

  it('surfaces a browser_status error message in the persistent strip once the video is attached and ready', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    act(() => {
      callbacksRef.current?.onStatus?.({
        type: 'browser_status',
        state: 'error',
        message: 'Live view is disabled for this agent.',
      })
    })

    expect(screen.getByTestId('browser-live-status-chip')).toHaveTextContent('Error')
    expect(screen.getByRole('alert')).toHaveTextContent('Live view is disabled for this agent.')
  })

  // Reviewer finding: onDisconnected only cleared `connected`, leaving statusState
  // (and therefore isControlling/controllingRef) at 'controlling' — the chip kept
  // claiming "You're driving" and pointer/keyboard handlers kept attempting
  // sendInput (silently dropped by the transport) for the whole reconnect window.
  it('stops accepting input when the socket disconnects after an active attachment', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    expect(screen.getByTestId('browser-live-video')).toBeVisible()

    act(() => {
      callbacksRef.current?.onDisconnected?.()
    })

    // A real disconnect must visibly report reconnecting.
    expect(screen.getByTestId('browser-live-status-chip')).toHaveTextContent('Reconnecting…')
    // The synthetic cursor overlay is control-gated too — it must clear.
    expect(screen.queryByTestId('synthetic-cursor')).not.toBeInTheDocument()

    // Pointer/keyboard handlers must no-op while disconnected, not silently
    // attempt (and drop) a send — click-to-drive must not fire against a
    // dead transport either (ADR-040 D2 addition: connectedRef guard).
    mockDedicatedSendInput.mockClear()
    mockSendControl.mockClear()
    const container = stubFrameRect()
    fireEvent.pointerMove(container, { clientX: 20, clientY: 20 })
    fireEvent.pointerDown(container, { clientX: 20, clientY: 20 })
    fireEvent.pointerUp(container, { clientX: 20, clientY: 20 })
    fireEvent.keyDown(container, { key: 'a' })
    fireEvent.keyUp(container, { key: 'a' })
    expect(mockDedicatedSendInput).not.toHaveBeenCalled()
    expect(mockSendControl).not.toHaveBeenCalled()
  })

  // Reviewer finding: onStatus overwrote statusState with EVERY frame,
  // including the routine `error` state a blocked `navigate` produces —
  // that flipped isControlling to false (URL bar/cursor vanish) even though
  // the server never actually released control. A per-request error must
  // surface without dropping the "You're driving" state.
  it('keeps input available and shows the error when a status error arrives', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    expect(screen.queryByText(/you.re driving|click to drive/i)).not.toBeInTheDocument()

    act(() => {
      callbacksRef.current?.onStatus?.({
        type: 'browser_status',
        state: 'error',
        message: 'Navigation blocked: target resolves to a private address.',
      })
    })

    // The error is shown without inventing a driver state.
    expect(screen.queryByText(/you.re driving|click to drive/i)).not.toBeInTheDocument()
    // But the error itself is still surfaced.
    expect(screen.getByRole('alert')).toHaveTextContent('Navigation blocked: target resolves to a private address.')

    // Page gestures are still available after this status error.
    mockDedicatedSendInput.mockClear()
    const container = stubFrameRect()
    fireEvent.pointerDown(container, { clientX: 20, clientY: 20 })
    expect(mockDedicatedSendInput).toHaveBeenCalledWith(expect.objectContaining({ kind: 'mouse_down' }))
  })

  // Reviewer finding F1(a): a `control_only` frame's SOLE purpose is to
  // broadcast a control-ownership change to OTHER viewers of the session —
  // it arrives as state:'idle' with no message. Treating it like any other
  // status frame used to WIPE a real, still-valid error banner shown on
  // this viewer.
  it('does not clear a pre-set error banner when an operation-only error arrives', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    act(() => {
      callbacksRef.current?.onStatus?.({
        type: 'browser_status',
        state: 'error',
        message: 'Navigation blocked: target resolves to a private address.',
      })
    })
    expect(screen.getByRole('alert')).toHaveTextContent('Navigation blocked: target resolves to a private address.')

    act(() => {
      callbacksRef.current?.onStatus?.({
        type: 'browser_status',
        state: 'error',
        operation_only: true,
        message: 'A separate request failed.',
      })
    })

    // A one-operation error must not replace the persistent status.
    expect(screen.getByRole('alert')).toHaveTextContent('Navigation blocked: target resolves to a private address.')
    expect(screen.getByTestId('browser-live-status-chip')).toHaveTextContent('Error')
  })

  // Reviewer finding F1(b): a tab-death/error frame omits
  // `controlled_by_other` entirely (it's not a control-ownership frame) —
  // resetting it to false via `?? false` wrongly re-enabled click-to-drive
  // while another viewer was still actually driving.
  it('keeps watch-only permission when an error omits permission', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    act(() => callbacksRef.current?.onStatus({ type: 'browser_status', state: 'attached', watch_only: true }))
    const address = screen.getByRole('textbox', { name: 'Address bar' })
    expect(address).toBeDisabled()
    act(() => callbacksRef.current?.onStatus({ type: 'browser_status', state: 'error', message: 'browser session terminated unexpectedly' }))
    expect(screen.getByRole('alert')).toHaveTextContent('browser session terminated unexpectedly')
    expect(address).toBeDisabled()
    fireEvent.pointerDown(stubFrameRect(), { clientX: 20, clientY: 20 })
    expect(mockDedicatedSendInput).not.toHaveBeenCalled()
    act(() => callbacksRef.current?.onStatus({ type: 'browser_status', state: 'attached' }))
    expect(address).toBeEnabled()
  })

  it('calls detach() then close() on unmount so the backend engine can ref-count down', () => {
    const { unmount } = render(<BrowserLiveView sessionId="s1" agentId="a1" />)
    unmount()
    expect(mockDetach).toHaveBeenCalledTimes(1)
    expect(mockClose).toHaveBeenCalledTimes(1)
  })

  it('renders the Pop out / Close buttons only when the corresponding callback prop is provided', () => {
    const { rerender } = render(<BrowserLiveView sessionId="s1" agentId="a1" />)
    expect(screen.queryByRole('button', { name: /pop out/i })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /close live browser panel/i })).not.toBeInTheDocument()

    rerender(<BrowserLiveView sessionId="s1" agentId="a1" onPopOut={vi.fn()} onClose={vi.fn()} />)
    expect(screen.getByRole('button', { name: /pop out/i })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /close live browser panel/i })).toBeInTheDocument()
  })

  // ADR-040 D1: the old explicit Take control / Release control toggle and
  // the Hand-to-agent button are both gone entirely.
  it('shows no takeover or hand-back affordance in any panel state', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} canAnnotate />)
    function expectNoOwnership() {
      expect(screen.queryByRole('button', { name: /take (over|control)|release control|hand (back|to agent)|stop driving/i })).not.toBeInTheDocument()
      expect(screen.queryByText(/click to drive|you.re driving|also viewing|hand (back|to agent)|stop driving|take over/i)).not.toBeInTheDocument()
      expect(screen.queryByTestId('browser-live-handback-hint')).not.toBeInTheDocument()
    }
    expectNoOwnership()
    connectAndFrame()
    expect(screen.queryByTestId('browser-live-status-chip')).not.toBeInTheDocument()
    expectNoOwnership()
    const { sessionsById } = useChatStore.getState()
    act(() => useChatStore.setState({ sessionsById: {
      ...sessionsById, s1: { ...emptySessionState(), isStreaming: true },
    } }))
    try {
      expect(screen.getByTestId('browser-live-status-chip')).toHaveTextContent(/is browsing/)
      expectNoOwnership()
    } finally {
      act(() => useChatStore.setState({ sessionsById }))
    }
    act(() => callbacksRef.current?.onStatus({ type: 'browser_status', state: 'attached', watch_only: true }))
    expectNoOwnership()
    act(() => callbacksRef.current?.onStatus({ type: 'browser_status', state: 'error', message: 'A navigation failed.' }))
    expect(screen.getByRole('alert')).toHaveTextContent('A navigation failed.')
    expectNoOwnership()
    act(() => callbacksRef.current?.onStatus({ type: 'browser_status', state: 'attached' }))
    fireEvent.click(screen.getByRole('button', { name: 'Annotate a region' }))
    expect(screen.getByRole('button', { name: 'Exit annotate mode' })).toBeInTheDocument()
    expectNoOwnership()
    act(() => callbacksRef.current?.onDisconnected?.())
    expectNoOwnership()
  })
})

// The ADR-040 D1/D4 Pin toggle was retired 2026-07-16 (operator direction):
// the panel is ALWAYS docked when open, so there is no overlay layout to
// pin/unpin between and the view renders no pin control at all. These
// negative guards keep it retired.
describe('BrowserLiveView — Pin toggle retired (always-docked)', () => {
  it('never renders a pin/unpin button', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" onPopOut={vi.fn()} onClose={vi.fn()} />)
    expect(screen.queryByRole('button', { name: /pin live browser panel/i })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /unpin live browser panel/i })).not.toBeInTheDocument()
  })

  it('renders Pop out purely on onPopOut presence (the fullscreen escape from the docked panel)', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" onPopOut={vi.fn()} />)
    expect(screen.getByRole('button', { name: /pop out/i })).toBeInTheDocument()
  })
})
