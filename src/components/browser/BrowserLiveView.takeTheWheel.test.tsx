import { tabId, tabFixture, tabButtonId, tabOperand } from '../../../tests/browser-live-tab-operand'

import { confirmBrowserFrame } from '../../../tests/browser-live-picture-fixture'
import { installBrowserFrameCallbacks } from './browserFrameTestUtils'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import { act } from 'react'
import type { BrowserLiveWsCallbacks } from '@/lib/browserLiveWs'
import { useChatStore, type SessionChatState } from '@/store/chat'
import { useUiStore } from '@/store/ui'
import { emptyHistoryFixture } from '../../../tests/chat-history-paging/empty-history'

const { mockSocketSendInput, mockSendControl, mockDedicatedSendInput, mockSendTabAction, mockSendViewport, callbacksRef, reportInputReady } = vi.hoisted(() => ({
  mockSocketSendInput: vi.fn(() => true),
  mockSendControl: vi.fn(() => true),
  mockDedicatedSendInput: vi.fn<(input: Record<string, unknown>) => boolean>(() => true),
  mockSendTabAction: vi.fn(() => true),
  // Hoisted so the layout-stability suite can assert that a drive-state
  // change pushes NO viewport (the resize-flap regression).
  mockSendViewport: vi.fn(() => true),
  callbacksRef: { current: null as BrowserLiveWsCallbacks | null },
  reportInputReady: { current: null as (() => void) | null },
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
          connect: vi.fn(),
          detach: vi.fn(),
          close: vi.fn(),
          sendInput: mockSocketSendInput,
          sendControl: mockSendControl,
          sendTabAction: mockSendTabAction,
          // Adaptive viewport (2026-07-31): BrowserLiveView's ResizeObserver
          // calls this on mount, so every connection double needs it.
          sendViewport: mockSendViewport,
          isConnected: true,
        }
      },
    ),
  }
})

vi.mock('@/lib/browserInputWebRTC', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/browserInputWebRTC')>()
  const { dedicatedInputSessionStub } = await import('./dedicatedInputTestUtils')
  return { ...actual, BrowserInputWebRTCSession: class extends dedicatedInputSessionStub(mockDedicatedSendInput) {
    constructor(options: ConstructorParameters<typeof actual.BrowserInputWebRTCSession>[0]) {
      super()
      reportInputReady.current = () => options.onState('ready')
    }
  } }
})

import { BrowserLiveView } from './BrowserLiveView'
installBrowserFrameCallbacks()

/** Stand-in MediaStream — jsdom has no real WebRTC/MediaStream. Every render
 * call below supplies it via the `mediaStream` test/override seam (see
 * BrowserLiveView.webrtcSink.test.tsx) — the JPEG screencast sink is gone
 * (ADR-047), WebRTC video is the only path. */
function fakeMediaStream(id = 'stream-1'): MediaStream {
  return { id } as unknown as MediaStream
}

/** Connects the WS and simulates the <video> sink decoding its first real
 * frame — the direct replacement for the old JPEG-era `onScreencast`
 * emission. Requires the component to be rendered with `mediaStream` so the
 * <video> element exists to fire `loadedmetadata` on. */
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

/** Emits a `browser_tabs` frame so the tab strip renders (ADR-041 D4) —
 * mirrors BrowserLiveView.tabStrip.test.tsx's own helper, needed here for
 * the UAT-fix tab-chip-while-streaming coverage below. */
function emitTabs(activeIndex: number, tabs: ReturnType<typeof tabFixture>[]) {
  act(() => {
    callbacksRef.current?.onTabs?.({
      type: 'browser_tabs',
      session_id: 's1',
      active_index: activeIndex,
      tabs,
    })
  })
}

/** Stubs the frame container's layout rect to a clean 1:1 box so
 * mapClientToDevice never short-circuits to null (jsdom reports all-zero
 * rects by default) — same technique used across the BrowserLiveView suite. */
function stubFrameRect() {
  const container = screen.getByTestId('browser-live-frame')
  vi.spyOn(container, 'getBoundingClientRect').mockReturnValue({
    left: 0, top: 0, width: 1280, height: 720, right: 1280, bottom: 720, x: 0, y: 0,
    toJSON() { return {} },
  } as DOMRect)
  return container
}

/** Marks session `s1` as mid-turn (agent working) in the REAL chat store —
 * this is the exact signal BrowserLiveView reads (`sessionsById[sessionId].isStreaming`).
 * Wrapped in `act()` since this mutates a store BrowserLiveView is already
 * subscribed to post-render — without it, React Testing Library's assertions
 * can run before the resulting re-render flushes. */
function setAgentWorking(sessionId: string, isStreaming: boolean) {
  act(() => {
    useChatStore.setState((state) => {
      const existing = state.sessionsById[sessionId]
      const bucket: SessionChatState = existing
        ? { ...existing, isStreaming }
        : {
            ...emptyHistoryFixture(),
            messagesById: {},
            messageOrder: [],
            trimmedCount: 0,
            toolCalls: {},
            toolCallOrder: [],
            textAtToolCallStart: {},
            isStreaming,
            isReplaying: false,
            replayCompletedForSession: null,
            sessionTokens: 0,
            sessionCost: 0,
            rateLimitEvent: null,
            lastUserMessageAt: null,
            cancelStage: null,
            lastReceivedEventTime: null,
          }
      return { sessionsById: { ...state.sessionsById, [sessionId]: bucket } }
    })
  })
}

const initialChatState = useChatStore.getState()

beforeEach(() => {
  vi.clearAllMocks()
  mockSendControl.mockReset().mockReturnValue(true)
  mockDedicatedSendInput.mockReset().mockReturnValue(true)
  callbacksRef.current = null
  reportInputReady.current = null
  // Reset the real chat store's per-session buckets between tests so a
  // prior test's isStreaming:true doesn't leak into the next one.
  useChatStore.setState({ sessionsById: {} }, false)
  useUiStore.setState({ toasts: [] })
})

afterEach(() => {
  vi.restoreAllMocks()
  useChatStore.setState(initialChatState, true)
})

describe('BrowserLiveView — click-to-drive (ADR-040 D2, agent idle)', () => {
  it('dispatches the first pointerdown through dedicated input without claiming ownership', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    const container = stubFrameRect()

    fireEvent.pointerDown(container, { clientX: 20, clientY: 20 })

    expect(mockSendControl).not.toHaveBeenCalledWith('take')
    expect(mockDedicatedSendInput).toHaveBeenCalledWith(expect.objectContaining({ kind: 'mouse_down', x: 20, y: 20 }))
  })

  it('sends the matching pointerup without a control frame', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    const container = stubFrameRect()

    fireEvent.pointerDown(container, { clientX: 20, clientY: 20 })
    mockSendControl.mockClear()
    fireEvent.pointerUp(container, { clientX: 20, clientY: 20 })

    expect(mockSendControl).not.toHaveBeenCalled()
    expect(mockDedicatedSendInput).toHaveBeenCalledWith(expect.objectContaining({ kind: 'mouse_up' }))
  })

  it('sends a rapid second pointerdown without a control frame', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    const container = stubFrameRect()

    fireEvent.pointerDown(container, { clientX: 20, clientY: 20 })
    fireEvent.pointerUp(container, { clientX: 20, clientY: 20 })
    mockSendControl.mockClear()
    mockDedicatedSendInput.mockClear()
    // No browser_status('controlling') ack has arrived yet — the mock ws
    // never emits one on its own — so this is exactly the in-flight window
    // pendingTakeRef guards against.
    fireEvent.pointerDown(container, { clientX: 25, clientY: 25 })

    expect(mockSendControl).not.toHaveBeenCalled()
    expect(mockDedicatedSendInput).toHaveBeenCalledWith(expect.objectContaining({ kind: 'mouse_down', x: 25, y: 25 }))
  })

  it('sends the second click once after attachment refresh without a control frame', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    const container = stubFrameRect()

    fireEvent.pointerDown(container, { clientX: 20, clientY: 20 })
    fireEvent.pointerUp(container, { clientX: 20, clientY: 20 })
    act(() => {
      callbacksRef.current?.onStatus?.({ type: 'browser_status', state: 'attached' })
      callbacksRef.current?.onStatus?.({ type: 'browser_status', state: 'attached' })
    })
    mockSendControl.mockClear()
    mockDedicatedSendInput.mockClear()

    fireEvent.pointerDown(container, { clientX: 30, clientY: 30 })
    expect(mockDedicatedSendInput).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ kind: 'mouse_down', x: 30, y: 30 }))
    expect(mockSendControl).not.toHaveBeenCalled()
  })

})

describe('BrowserLiveView — watch-only while the agent is working (ADR-040 D2)', () => {
  // UAT fix (two-click take-over bug): a click on the frame while the agent
  // is working USED to be a hard no-op (see the old `if (mode ===
  // 'agent-working') return` in handlePointerDown) — the user had to already
  // know about the separate "Take over" button. It now takes the wheel in
  // ONE action, exactly like the omnibox/Take-over/tab-chip paths.
  it('a frame click while the agent is working preserves the agent response, uses dedicated input and dispatches the SAME pointerdown as input (ONE click)', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    setAgentWorking('s1', true)
    const cancelSpy = vi.spyOn(useChatStore.getState(), 'cancelStream').mockImplementation(() => true)
    const container = stubFrameRect()

    fireEvent.pointerDown(container, { clientX: 20, clientY: 20 })

    expect(cancelSpy).not.toHaveBeenCalled()
    expect(mockSendControl).not.toHaveBeenCalledWith('take')
    expect(mockDedicatedSendInput).toHaveBeenCalledWith(expect.objectContaining({ kind: 'mouse_down', x: 20, y: 20 }))
    // control:take must still be sent before the input dispatch, exactly
    // like the idle click-to-drive path.
  })

  it('continues dispatching pointerup for the SAME gesture that took the wheel from agent-working', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    setAgentWorking('s1', true)
    vi.spyOn(useChatStore.getState(), 'cancelStream').mockImplementation(() => true)
    const container = stubFrameRect()

    fireEvent.pointerDown(container, { clientX: 20, clientY: 20 })
    mockSendControl.mockClear()
    mockDedicatedSendInput.mockClear()
    fireEvent.pointerUp(container, { clientX: 25, clientY: 25 })

    // No second control:take for the tail of the SAME gesture (mirrors the
    // idle click-to-drive coverage above).
    expect(mockSendControl).not.toHaveBeenCalled()
    expect(mockDedicatedSendInput).toHaveBeenCalledWith(expect.objectContaining({ kind: 'mouse_up' }))
  })

  it('a plain keyboard press (no prior click/take) works during agent activity without acquiring a control lock', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    setAgentWorking('s1', true)
    const container = screen.getByTestId('browser-live-frame')

    fireEvent.keyDown(container, { key: 'a', code: 'KeyA', keyCode: 65 })
    fireEvent.keyUp(container, { key: 'a', code: 'KeyA', keyCode: 65 })

    expect(mockDedicatedSendInput.mock.calls.map(([input]) => input)).toEqual([
      { kind: 'key_down', ...tabOperand(tabId.a), key: 'a', code: 'KeyA', key_code: 65, text: 'a', modifiers: 0 },
      { kind: 'key_up', ...tabOperand(tabId.a), key: 'a', code: 'KeyA', key_code: 65, modifiers: 0 },
    ])
  })

  // Reviewer finding coverage: the wheel listener now consults the same
  // driveMode gate as pointer/keyboard — this proves it's actually wired,
  // AND that agent-working wins even with a stale "controlling" status still
  // set (the exact ordering bug the driveMode refactor fixed: the cursor
  // ternary used to check isControlling before agentWorking).
  it('delivers wheel input during chat after the normal coalescing interval', async () => {
    vi.useFakeTimers()
    try {
      render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
      connectAndFrame()
      const container = stubFrameRect()
      act(() => {
        callbacksRef.current?.onStatus?.({ type: 'browser_status', state: 'attached' })
      })
      setAgentWorking('s1', true)
      mockDedicatedSendInput.mockClear()

      fireEvent.wheel(container, { deltaX: 0, deltaY: 120 })

      await act(async () => { await vi.advanceTimersByTimeAsync(30) })
      expect(mockDedicatedSendInput).toHaveBeenCalledWith(expect.objectContaining({ kind: 'wheel', delta_y: 120 }))
    } finally {
      vi.useRealTimers()
    }
  })

  it('keeps the active-agent picture interactive without a takeover button', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    setAgentWorking('s1', true)

    expect(screen.queryByRole('button', { name: /take over/i })).not.toBeInTheDocument()
    fireEvent.pointerDown(stubFrameRect(), { clientX: 20, clientY: 20 })
    expect(mockDedicatedSendInput).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ kind: 'mouse_down' }))
    expect(screen.getByTestId('browser-live-frame')).toHaveStyle({ cursor: 'default' })
  })

  it('retains human control if the user was already driving when the agent starts working', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    act(() => {
      callbacksRef.current?.onStatus?.({ type: 'browser_status', state: 'attached' })
    })
    mockSendControl.mockClear()

    setAgentWorking('s1', true)

    expect(mockSendControl).not.toHaveBeenCalledWith('release')
  })

  it('does NOT show the Take over button, nor block input, for a DIFFERENT session\'s isStreaming', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    // A different session (e.g. the globally-active chat session) streaming
    // must not affect THIS panel's pinned (s1, a1) — see the component's own
    // doc comment on why this reads sessionsById[sessionId] directly.
    setAgentWorking('some-other-session', true)

    expect(screen.queryByRole('button', { name: /take over/i })).not.toBeInTheDocument()
    const container = stubFrameRect()
    fireEvent.pointerDown(container, { clientX: 20, clientY: 20 })
    expect(mockSendControl).not.toHaveBeenCalledWith('take')
  })
})

// Bugfix (MED, external review F5, 2026-08-13): the interactive container
// (and its pointerdown handler) mounts the instant a WebRTC stream ATTACHES,
// well before its first real frame ever decodes — the black "Waiting for the
// first frame…" overlay covering it is pointer-events-none specifically so a
// click still reaches the handler once real pixels ARE showing. Before this
// fix, clicking that still-black box while the agent was mid-turn called
// takeWheelIfNeeded unconditionally, which pauses the agent (cancelStream)
// and grabs the control lock for a click that could never have landed on the
// page at all.
describe('BrowserLiveView — waiting-overlay click before the first frame decodes (external review F5)', () => {
  it('does NOT pause the agent or take the lock for a click before the video has decoded a real frame (agent working)', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    // Deliberately NOT calling connectAndFrame()'s loadedmetadata step:
    // `attached` is true (mediaStream set, so the container/overlay mount)
    // but `videoReady` stays false — exactly the "Waiting for the first
    // frame…" window this finding is about.
    act(() => {
      callbacksRef.current?.onConnected?.()
    })
    setAgentWorking('s1', true)
    const cancelSpy = vi.spyOn(useChatStore.getState(), 'cancelStream').mockImplementation(() => true)
    const container = screen.getByTestId('browser-live-frame')
    expect(screen.getByTestId('browser-live-waiting-overlay')).toBeInTheDocument()

    fireEvent.pointerDown(container, { clientX: 20, clientY: 20 })

    expect(cancelSpy).not.toHaveBeenCalled()
    expect(mockSendControl).not.toHaveBeenCalledWith('take')
    expect(mockDedicatedSendInput).not.toHaveBeenCalled()
  })

  it('does NOT implicitly acquire the lock for a click before the video has decoded a real frame (agent idle)', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    act(() => {
      callbacksRef.current?.onConnected?.()
    })
    const container = screen.getByTestId('browser-live-frame')

    fireEvent.pointerDown(container, { clientX: 20, clientY: 20 })

    expect(mockSendControl).not.toHaveBeenCalled()
    expect(mockDedicatedSendInput).not.toHaveBeenCalled()
  })

  it('still preserves the agent response and dispatches input in ONE click once the frame HAS decoded (no regression)', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    setAgentWorking('s1', true)
    const cancelSpy = vi.spyOn(useChatStore.getState(), 'cancelStream').mockImplementation(() => true)
    const container = stubFrameRect()

    fireEvent.pointerDown(container, { clientX: 20, clientY: 20 })

    expect(cancelSpy).not.toHaveBeenCalled()
    expect(mockSendControl).not.toHaveBeenCalledWith('take')
    expect(mockDedicatedSendInput).toHaveBeenCalledWith(expect.objectContaining({ kind: 'mouse_down', x: 20, y: 20 }))
  })
})

describe('BrowserLiveView — direct clicks and no Take over button', () => {
  it('sends a first click without cancelling either active chat', () => {
    render(<BrowserLiveView sessionId="s2" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    setAgentWorking('s1', true)
    setAgentWorking('s2', true)
    const cancel = vi.spyOn(useChatStore.getState(), 'cancelStream')
    fireEvent.pointerDown(stubFrameRect(), { clientX: 20, clientY: 20 })
    expect(mockDedicatedSendInput).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ kind: 'mouse_down' }))
    expect(mockSendControl).not.toHaveBeenCalled()
    expect(cancel).not.toHaveBeenCalled()
    expect(useChatStore.getState().sessionsById.s1.isStreaming).toBe(true)
    expect(useChatStore.getState().sessionsById.s2.isStreaming).toBe(true)
  })

  it('does not show a Take over button while disconnected', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    setAgentWorking('s1', true)
    // Never connected in this test — the button still renders (agent-working
    // is independent of the live-view transport) but must be disabled.
    expect(screen.queryByRole('button', { name: /take over/i })).not.toBeInTheDocument()
  })

  it('does not show a Take over button while the agent is idle', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    expect(screen.queryByRole('button', { name: /take over/i })).not.toBeInTheDocument()
  })

  it('shows agent activity without disabling the first local click', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    act(() => {
      callbacksRef.current?.onStatus?.({ type: 'browser_status', state: 'attached' })
    })
    setAgentWorking('s1', true)
    expect(screen.getByTestId('browser-live-status-chip')).toHaveTextContent(/is browsing/)
    fireEvent.pointerDown(stubFrameRect(), { clientX: 20, clientY: 20 })
    expect(mockDedicatedSendInput).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ kind: 'mouse_down' }))
  })
})

describe('BrowserLiveView — control handover while the agent keeps working', () => {


  it('dispatches a first click during agent work without a grant or second click', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    setAgentWorking('s1', true)
    vi.spyOn(useChatStore.getState(), 'cancelStream').mockImplementation(() => true)
    const container = stubFrameRect()

    act(() => {
      callbacksRef.current?.onStatus?.({ type: 'browser_status', state: 'attached' })
    })

    fireEvent.pointerDown(container, { clientX: 30, clientY: 30 })

    expect(mockSendControl).not.toHaveBeenCalled()
    expect(mockDedicatedSendInput).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ kind: 'mouse_down', x: 30, y: 30 }))
  })

  it('sends one tab switch without cancelling chat or asking for ownership', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    emitTabs(0, [
      tabFixture(tabId.a, { title: 'Tab A', url: 'https://a.example.com' }),
      tabFixture(tabId.b, { title: 'Tab B', url: 'https://b.example.com' }),
    ])
    setAgentWorking('s1', true)
    const cancelSpy = vi.spyOn(useChatStore.getState(), 'cancelStream').mockImplementation(() => true)

    fireEvent.click(screen.getByTestId(tabButtonId(tabId.b)))

    expect(cancelSpy).not.toHaveBeenCalled()
    expect(mockSendControl).not.toHaveBeenCalled()
    expect(mockSendTabAction).toHaveBeenCalledExactlyOnceWith('switch', tabId.b)
    expect(screen.getByTestId('browser-live-status-chip')).toHaveTextContent(/is browsing/)
  })

  it('does not send release after a tab-chip click while the agent continues working', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    emitTabs(0, [tabFixture(tabId.a, { title: 'Only tab', url: 'https://example.com' })])
    setAgentWorking('s1', true)
    vi.spyOn(useChatStore.getState(), 'cancelStream').mockImplementation(() => true)

    fireEvent.click(screen.getByTestId(tabButtonId(tabId.a)))
    expect(mockSendControl).not.toHaveBeenCalled()
    mockSendControl.mockClear()
    act(() => {
      callbacksRef.current?.onStatus?.({ type: 'browser_status', state: 'attached' })
    })

    expect(mockSendControl).not.toHaveBeenCalledWith('release')
  })

  it('keeps sending pointer input across chat turns without cancelling the agent', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    const frame = stubFrameRect()
    const cancel = vi.spyOn(useChatStore.getState(), 'cancelStream')
    setAgentWorking('s1', true)
    fireEvent.pointerDown(frame, { clientX: 20, clientY: 20 })
    fireEvent.pointerUp(frame, { clientX: 20, clientY: 20 })
    setAgentWorking('s1', false)
    setAgentWorking('s1', true)
    fireEvent.pointerDown(frame, { clientX: 30, clientY: 30 })
    expect(mockDedicatedSendInput.mock.calls.map(([f]) => f.kind)).toEqual(['mouse_down', 'mouse_up', 'mouse_down'])
    expect(mockSendControl).not.toHaveBeenCalledWith('release')
    expect(cancel).not.toHaveBeenCalled()
  })
})

describe('BrowserLiveView — control state resilience during chat and send failure', () => {
  it('does not attempt an unsolicited release even when control sending would fail', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    act(() => {
      callbacksRef.current?.onStatus?.({ type: 'browser_status', state: 'attached' })
    })
    mockSendControl.mockReturnValueOnce(false)

    setAgentWorking('s1', true)

    expect(mockSendControl).not.toHaveBeenCalledWith('release')
    expect(screen.getByTestId('browser-live-status-chip')).toHaveTextContent(/is browsing/)
    expect(useUiStore.getState().toasts.some((t) => /could not confirm pausing/i.test(t.message))).toBe(false)
  })

  it('does not surface an unsolicited pause failure during chat', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    act(() => {
      callbacksRef.current?.onStatus?.({ type: 'browser_status', state: 'attached' })
    })

    setAgentWorking('s1', true)

    expect(mockSendControl).not.toHaveBeenCalledWith('release')
    expect(useUiStore.getState().toasts.some((t) => /could not confirm pausing/i.test(t.message))).toBe(false)
  })

  it('dedicated clicks do not depend on a successful ownership request', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    const container = stubFrameRect()
    act(() => reportInputReady.current?.())
    mockSendControl.mockReturnValueOnce(false)

    fireEvent.pointerDown(container, { clientX: 20, clientY: 20 })

    expect(screen.getByTestId('browser-live-video')).toBeVisible()
    expect(container.closest('[data-input-mode]')).toHaveAttribute('data-input-state', 'ready')
    expect(mockDedicatedSendInput).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ kind: 'mouse_down' }))
    expect(useUiStore.getState().toasts.some((t) => /could not confirm taking control/i.test(t.message))).toBe(false)
    expect(mockSendControl).not.toHaveBeenCalledWith('take')
  })

  it('a new dedicated gesture remains available without an ownership request', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    const container = stubFrameRect()
    mockSendControl.mockReturnValueOnce(false)

    fireEvent.pointerDown(container, { clientX: 20, clientY: 20 })
    fireEvent.pointerUp(container, { clientX: 20, clientY: 20 })
    mockSendControl.mockClear()
    mockDedicatedSendInput.mockClear()

    fireEvent.pointerDown(container, { clientX: 30, clientY: 30 })
    expect(mockDedicatedSendInput).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ kind: 'mouse_down', x: 30, y: 30 }))
    expect(mockSendControl).not.toHaveBeenCalled()
  })

  it('does not depend on unavailable ownership transport or cancel the response', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    setAgentWorking('s1', true)
    const cancel = vi.spyOn(useChatStore.getState(), 'cancelStream')
    mockSendControl.mockReturnValueOnce(false)
    fireEvent.pointerDown(stubFrameRect(), { clientX: 20, clientY: 20 })
    expect(mockDedicatedSendInput).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ kind: 'mouse_down' }))
    expect(useUiStore.getState().toasts.some(t => /could not confirm taking control/i.test(t.message))).toBe(false)
    expect(mockSendControl).not.toHaveBeenCalled()
    expect(cancel).not.toHaveBeenCalled()
  })

  it('does not surface an ownership failure toast for a dedicated click', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    const container = stubFrameRect()

    fireEvent.pointerDown(container, { clientX: 20, clientY: 20 })

    expect(useUiStore.getState().toasts.some((t) => /could not confirm taking control/i.test(t.message))).toBe(false)
  })
})

describe('BrowserLiveView — annotate mid-gesture resets take/implicit refs (ADR-040 D2/D3)', () => {
  // Reviewer finding: entering annotate mode WHILE a click-to-drive gesture's
  // take is still in flight (unacked) must fully abandon it — a take ack
  // that lands LATE, after annotate mode is already active, must not resume
  // driving out from under it.
  it('a late attachment update does not interrupt annotation or forward page input', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} canAnnotate />)
    connectAndFrame()
    const container = stubFrameRect()

    // Gesture starts, implicitly takes the wheel — ack not landed yet.
    fireEvent.pointerDown(container, { clientX: 20, clientY: 20 })
    expect(mockSendControl).not.toHaveBeenCalledWith('take')

    // Mid-gesture (before the ack, before pointerup), the user switches to
    // annotate mode.
    fireEvent.click(screen.getByRole('button', { name: /annotate a region/i }))
    mockDedicatedSendInput.mockClear()

    // The take ack arrives late, AFTER annotate mode is already active.
    act(() => {
      callbacksRef.current?.onStatus?.({ type: 'browser_status', state: 'attached' })
    })

    // Cursor and glow must still reflect annotating, not driving.
    expect(container).toHaveStyle({ cursor: 'crosshair' })
    expect(screen.getByTestId('browser-live-glow')).toHaveAttribute('data-visual-state', 'annotating')

    // A subsequent pointer move must never dispatch remote drive input (it
    // draws a local annotate selection box instead, gated on
    // annotateDraggingRef which a stale gesture never set).
    fireEvent.pointerMove(container, { clientX: 40, clientY: 40 })
    expect(mockDedicatedSendInput).not.toHaveBeenCalled()
  })
})

describe('BrowserLiveView — D6 driving-state chip + glow border', () => {
  it('shows "{agent} is browsing…" using the resolved agent display name when the agent is working', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    setAgentWorking('s1', true)
    // No agents query cache populated — falls back to the generic 'Agent' name.
    expect(screen.getByTestId('browser-live-status-chip')).toHaveTextContent('Agent is browsing…')
  })

  it('reflects agent-working in the glow border data-visual-state', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    setAgentWorking('s1', true)
    expect(screen.getByTestId('browser-live-glow')).toHaveAttribute('data-visual-state', 'agent-working')
  })


  it('reflects idle in the glow border data-visual-state by default', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    expect(screen.getByTestId('browser-live-glow')).toHaveAttribute('data-visual-state', 'idle')
  })

  it('is aria-hidden (decorative) and never intercepts pointer events', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    const glow = screen.getByTestId('browser-live-glow')
    expect(glow).toHaveAttribute('aria-hidden', 'true')
    expect(glow.className).toContain('pointer-events-none')
  })

  // `motion-safe:` is the sole reduced-motion mechanism (GLOW_BORDER_CLASSES'
  // doc comment) — assert the class is actually present for the pulsing
  // states and absent for the non-pulsing ones, rather than just checking
  // `data-visual-state` (which says nothing about the pulse itself).
  // ADR-040 D6 (revised): the border is a calm 1px solid line — gold for
  // you-driving, neutral for ambient states. The pulse is reserved for ERROR
  // only (Von Restorff + cry-wolf avoidance: pulsing every non-idle state
  // trains the user to ignore the signal). agent-working/you-driving must NOT
  // pulse.
  it('does NOT pulse the border while agent-working (pulse is error-only)', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    setAgentWorking('s1', true)
    expect(screen.getByTestId('browser-live-glow').className).not.toContain('motion-safe:animate-pulse')
  })

  it('does NOT pulse the border while you-driving (pulse is error-only)', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    act(() => {
      callbacksRef.current?.onStatus?.({ type: 'browser_status', state: 'attached' })
    })
    expect(screen.getByTestId('browser-live-glow').className).not.toContain('motion-safe:animate-pulse')
  })

  it('the glow overlay is borderless (frame removed) but tracks visual state', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    act(() => {
      callbacksRef.current?.onStatus?.({ type: 'browser_status', state: 'error', message: 'boom' })
    })
    const glow = screen.getByTestId('browser-live-glow')
    expect(glow).toHaveAttribute('data-visual-state', 'error')
    // No border/pulse classes — the visible frame is removed per operator direction.
    expect(glow.className).not.toContain('border')
    expect(glow.className).not.toContain('animate-pulse')
  })

  it('does NOT apply motion-safe:animate-pulse to the glow border while idle', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    expect(screen.getByTestId('browser-live-glow').className).not.toContain('motion-safe:animate-pulse')
  })


  it('shows no ownership chip or animated ownership dot while idle', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    expect(screen.queryByTestId('browser-live-status-chip')).not.toBeInTheDocument()
  })
})

describe('BrowserLiveView — attachment refresh with dedicated input', () => {
  it('delivers clicks across an attached refresh without inventing ownership UI', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    const frame = stubFrameRect()
    fireEvent.pointerDown(frame, { clientX: 20, clientY: 20 })
    expect(mockDedicatedSendInput).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ kind: 'mouse_down', x: 20, y: 20 }))
    fireEvent.pointerUp(frame, { clientX: 20, clientY: 20 })
    expect(screen.queryByTestId('browser-live-status-chip')).not.toBeInTheDocument()
    act(() => callbacksRef.current?.onStatus({ type: 'browser_status', state: 'attached' }))
    fireEvent.pointerDown(frame, { clientX: 30, clientY: 30 })
    expect(mockDedicatedSendInput.mock.calls.map(([f]) => f.kind)).toEqual(['mouse_down', 'mouse_up', 'mouse_down'])
    expect(mockSendControl).not.toHaveBeenCalled()
    expect(screen.queryByTestId('browser-live-status-chip')).not.toBeInTheDocument()
  })
})

describe('BrowserLiveView — Escape reaches the page and F6 exits it', () => {
  it('forwards Escape down and up once without releasing ownership', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    const frame = stubFrameRect()
    fireEvent.keyDown(frame, { key: 'Escape', code: 'Escape', keyCode: 27 })
    fireEvent.keyUp(frame, { key: 'Escape', code: 'Escape', keyCode: 27 })
    expect(mockDedicatedSendInput.mock.calls.map(([f]) => [f.kind, f.key])).toEqual([['key_down', 'Escape'], ['key_up', 'Escape']])
    fireEvent.blur(frame)
    expect(mockDedicatedSendInput).toHaveBeenCalledTimes(2)
    expect(mockSendControl).not.toHaveBeenCalled()
  })

  it('announces F6, exits to the address, and releases only what was held', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    const frame = stubFrameRect()
    expect(frame).toHaveAttribute('aria-keyshortcuts', 'F6')
    expect(frame).toHaveAccessibleDescription('Press F6 to leave the browser picture')
    fireEvent.keyDown(frame, { key: 'a', code: 'KeyA', keyCode: 65 })
    fireEvent.keyDown(frame, { key: 'F6', code: 'F6', keyCode: 117 })
    fireEvent.keyUp(frame, { key: 'F6', code: 'F6', keyCode: 117 })
    fireEvent.keyUp(frame, { key: 'a', code: 'KeyA', keyCode: 65 })
    expect(screen.getByRole('textbox', { name: 'Address bar' })).toHaveFocus()
    expect(mockDedicatedSendInput.mock.calls.map(([f]) => [f.kind, f.key])).toEqual([['key_down', 'a'], ['key_up', 'a']])
    expect(mockSendControl).not.toHaveBeenCalled()
  })


  it('still forwards every OTHER key alongside Escape instead of treating Escape as a local ownership command', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    const container = stubFrameRect()
    mockDedicatedSendInput.mockClear()

    fireEvent.keyDown(container, { key: 'Tab' })

    expect(mockDedicatedSendInput).toHaveBeenCalledWith(expect.objectContaining({ kind: 'key_down', key: 'Tab' }))
    expect(mockSendControl).not.toHaveBeenCalledWith('release')
  })

  it('does not forward Escape keyup without a matching press', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    const container = stubFrameRect()
    mockDedicatedSendInput.mockClear()

    fireEvent.keyUp(container, { key: 'Escape' })

    expect(mockDedicatedSendInput).not.toHaveBeenCalled()
  })
})

// Regression coverage for the resize flap (measured live on UAT, 2026-08-03).
//
// The hand-back hint used to be conditionally rendered, so taking or releasing
// the wheel changed the live frame's height by exactly the hint's own height
// (reproduced deterministically: 564 <-> 587px). The SPA pushes the frame box
// as the viewport, so every click-to-drive produced:
//   browser_viewport push -> OS window resize -> full capture rebuild
//        -> cached CSS viewport invalidated -> the next click could take
//           dispatchInput's unmappable path and land off-target.
//
// This is the operator-reported "mouse clicks work only sometimes". The test
// asserts the INVARIANT that prevents it: drive-state changes must never add or
// remove nodes above the frame.
describe('BrowserLiveView — layout stability across drive-state changes', () => {
  it('keeps picture layout stable across real permission and agent changes without a hint', () => {
    const { container } = render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    const frame = screen.getByTestId('browser-live-frame')
    const root = container.firstElementChild!
    const children = [...root.children]
    for (const watchOnly of [true, false]) {
      act(() => callbacksRef.current?.onStatus({ type: 'browser_status', state: 'attached', watch_only: watchOnly }))
      setAgentWorking('s1', watchOnly)
      expect(screen.getByTestId('browser-live-frame')).toBe(frame)
      expect([...root.children]).toEqual(children)
      expect(screen.queryByTestId('browser-live-handback-hint')).not.toBeInTheDocument()
    }
  })

  it('does not push a new viewport when only permission changes', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()

    mockSendViewport.mockClear()
    act(() => {
      callbacksRef.current?.onStatus?.({ type: 'browser_status', state: 'attached', watch_only: true })
    })
    act(() => {
      callbacksRef.current?.onStatus?.({ type: 'browser_status', state: 'attached', watch_only: false })
    })

    expect(mockSendViewport).not.toHaveBeenCalled()
  })
})

// Shared-input contract: presentation-only control acknowledgement must never
// block ordinary input, and interacting with the browser must not cancel chat.
describe('BrowserLiveView — shared human input reliability', () => {
  it('continues clicks and keyboard input without a control acknowledgement', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    const frame = stubFrameRect()
    fireEvent.pointerDown(frame, { clientX: 20, clientY: 20 })
    fireEvent.pointerUp(frame, { clientX: 20, clientY: 20 })
    mockDedicatedSendInput.mockClear()
    fireEvent.pointerDown(frame, { clientX: 25, clientY: 25 })
    fireEvent.pointerUp(frame, { clientX: 25, clientY: 25 })
    fireEvent.keyDown(frame, { key: 'a', code: 'KeyA', keyCode: 65 })
    fireEvent.keyUp(frame, { key: 'a', code: 'KeyA', keyCode: 65 })
    expect(mockDedicatedSendInput.mock.calls.map(([input]) => input.kind)).toEqual(['mouse_down', 'mouse_up', 'key_down', 'key_up'])
  })

  it('keeps human input available during chat without cancelling the response', () => {
    setAgentWorking('s1', true)
    const cancel = vi.spyOn(useChatStore.getState(), 'cancelStream').mockImplementation(() => true)
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    const frame = stubFrameRect()
    fireEvent.pointerDown(frame, { clientX: 20, clientY: 20 })
    fireEvent.pointerUp(frame, { clientX: 20, clientY: 20 })
    fireEvent.keyDown(frame, { key: 'a', code: 'KeyA', keyCode: 65 })
    fireEvent.keyUp(frame, { key: 'a', code: 'KeyA', keyCode: 65 })
    expect(cancel).not.toHaveBeenCalled()
    expect(mockDedicatedSendInput.mock.calls.map(([input]) => input.kind)).toEqual(['mouse_down', 'mouse_up', 'key_down', 'key_up'])
  })

  it('releases held keys when focus leaves the remote browser', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    const frame = stubFrameRect()
    act(() => callbacksRef.current?.onStatus?.({ type: 'browser_status', state: 'attached' }))
    fireEvent.keyDown(frame, { key: 'Shift', code: 'ShiftLeft', keyCode: 16, shiftKey: true })
    fireEvent.blur(frame)
    expect(mockDedicatedSendInput.mock.calls.map(([input]) => input)).toEqual([
      { kind: 'key_down', ...tabOperand(tabId.a), key: 'Shift', code: 'ShiftLeft', key_code: 16, modifiers: 8 },
      { kind: 'key_up', ...tabOperand(tabId.a), key: 'Shift', code: 'ShiftLeft', key_code: 16, modifiers: 0 },
    ])
  })
})

it('does not release a key this viewer never pressed', () => {
  render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
  connectAndFrame()
  fireEvent.keyUp(stubFrameRect(), { key: 'Shift', code: 'ShiftLeft', keyCode: 16 })
  expect(mockDedicatedSendInput.mock.calls).toEqual([])
})

it('releases a held mouse button once when pointer capture is lost', () => {
  render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
  connectAndFrame()
  const frame = stubFrameRect()
  fireEvent.pointerDown(frame, { clientX: 20, clientY: 20, button: 0 })
  fireEvent.lostPointerCapture(frame)
  expect(mockDedicatedSendInput.mock.calls.map(([input]) => input.kind)).toEqual(['mouse_down', 'mouse_up'])
  fireEvent.blur(frame)
  expect(mockDedicatedSendInput.mock.calls.map(([input]) => input.kind)).toEqual(['mouse_down', 'mouse_up'])
})

it('reports failed input without trying another transport or replaying text', () => {
  render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
  connectAndFrame()
  mockDedicatedSendInput.mockReturnValueOnce(false)
  fireEvent.keyDown(stubFrameRect(), { key: 'x', code: 'KeyX' })
  const attempted = [{ kind: 'key_down', ...tabOperand(tabId.a), key: 'x', code: 'KeyX', key_code: 0, text: 'x', modifiers: 0 }]
  expect(mockDedicatedSendInput.mock.calls.map(([input]) => input)).toEqual(attempted)
  fireEvent.keyDown(stubFrameRect(), { key: 'y', code: 'KeyY' })
  expect(mockDedicatedSendInput.mock.calls.map(([input]) => input)).toEqual([...attempted, { kind: 'key_down', ...tabOperand(tabId.a), key: 'y', code: 'KeyY', key_code: 0, text: 'y', modifiers: 0 }])
  // #2334 P3/P4: a failed send is not the retired input toast, and may not be replayed.
  expect(useUiStore.getState().toasts.map(t => t.message)).toEqual([])
  expect(mockSocketSendInput).not.toHaveBeenCalled()
})
