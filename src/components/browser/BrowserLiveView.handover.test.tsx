import { tabId, tabFixture, tabButtonId, tabOperand } from '../../../tests/browser-live-tab-operand'
import { confirmBrowserFrame } from '../../../tests/browser-live-picture-fixture'
import { installBrowserFrameCallbacks } from './browserFrameTestUtils'
// BrowserLiveView.handover.test.tsx — ADR-085 (BROWSER-FR-001, FR-053–FR-059)
// regression coverage for the "take the wheel never ends the agent's turn"
// rebuild. Wave B5 (joint delivery plan §3). Mocks BrowserLiveWsConnection
// the same way the sibling BrowserLiveView test files do; drives the REAL
// useChatStore (not mocked) via setState/spyOn, matching
// BrowserLiveView.takeTheWheel.test.tsx.
//
// What this file is NOT: a re-test of everything takeTheWheel.test.tsx
// already covers (click-to-drive at idle, the chip/glow-border states, the
// Escape/hand-back-hint/layout-stability suites). It carries specifically
// the FOUR regression guards the joint delivery plan's test matrix names for
// this rebuild (FR-053/FR-054 post-gesture continuation, FR-054 priority,
// FR-055 no auto-release, FR-057 no clearing across a turn boundary), the
// FR-001 paired negative+positive assertion, the FR-031b unsolicited-release
// handling, the FR-056 coverage case, and the FR-053 structural assertion.

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import { act } from 'react'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import type { BrowserLiveWsCallbacks } from '@/lib/browserLiveWs'
import { useChatStore, type SessionChatState } from '@/store/chat'
import { useUiStore } from '@/store/ui'
import { emptyHistoryFixture } from '../../../tests/chat-history-paging/empty-history'

const { mockSocketSendInput, mockSendControl, mockSendInput, mockSendTabAction, mockSendViewport, callbacksRef } = vi.hoisted(() => ({
  mockSendControl: vi.fn(() => true),
  mockSendInput: vi.fn<(input: Record<string, unknown>) => boolean>(() => true),
  mockSocketSendInput: vi.fn(() => true),
  mockSendTabAction: vi.fn(() => true),
  mockSendViewport: vi.fn(() => true),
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
          sendInput: mockSocketSendInput,
          sendControl: mockSendControl,
          sendTabAction: mockSendTabAction,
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
  return { ...actual, BrowserInputWebRTCSession: dedicatedInputSessionStub(mockSendInput) }
})

import { BrowserLiveView } from './BrowserLiveView'
installBrowserFrameCallbacks()

function fakeMediaStream(id = 'stream-1'): MediaStream {
  return { id } as unknown as MediaStream
}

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

function stubFrameRect() {
  const container = screen.getByTestId('browser-live-frame')
  vi.spyOn(container, 'getBoundingClientRect').mockReturnValue({
    left: 0, top: 0, width: 1280, height: 720, right: 1280, bottom: 720, x: 0, y: 0,
    toJSON() { return {} },
  } as DOMRect)
  return container
}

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

/** Confirms the take: drives the mock ws's 'controlling' ack, the same way
 * a real server round-trip would. */
const initialChatState = useChatStore.getState()

beforeEach(() => {
  vi.clearAllMocks()
  callbacksRef.current = null
  useChatStore.setState({ sessionsById: {} }, false)
  useUiStore.setState({ toasts: [] })
})

afterEach(() => {
  vi.restoreAllMocks()
  // Harmless when a test never switched to fake timers; required for the
  // one test below that does (the wheel/pointermove flush is paced by a
  // real setTimeout — see MOVE_FLUSH_MS — so leaving fake timers on would
  // hang every later test's own real timers, e.g. FIRST_FRAME_TIMEOUT_MS).
  vi.useRealTimers()
  useChatStore.setState(initialChatState, true)
})

// ── BROWSER-FR-001 ──────────────────────────────────────────────────────────
describe('BrowserLiveView — taking the wheel never touches the agent turn (BROWSER-FR-001)', () => {
  it('sends the first page click once without cancelling the active chat', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    setAgentWorking('s1', true)
    const cancelSpy = vi.spyOn(useChatStore.getState(), 'cancelStream')

    fireEvent.pointerDown(stubFrameRect(), { clientX: 20, clientY: 20 })

    expect(cancelSpy).not.toHaveBeenCalled()
    expect(mockSendControl).not.toHaveBeenCalled()
    expect(mockSendInput).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ kind: 'mouse_down', x: 20, y: 20 }))
  })
})

// ── BROWSER-FR-053 structural assertion ─────────────────────────────────────
describe('BrowserLiveView — BROWSER-FR-053 structural assertion', () => {
  it('does not contain agentPausedByUser anywhere', () => {
    const here = fileURLToPath(import.meta.url)
    const componentPath = here.replace(/BrowserLiveView\.handover\.test\.tsx$/, 'BrowserLiveView.tsx')
    const source = readFileSync(componentPath, 'utf8')

    expect(source).not.toMatch(/agentPausedByUser/)
    expect(source).not.toMatch(/agentPausedByUserRef/)
    expect(source).not.toMatch(/setAgentPausedByUser/)
    expect(source).not.toMatch(/effectiveAgentWorking/)
  })
})

// ── BROWSER-FR-053/FR-054 — the headline regression ─────────────────────────
describe('BrowserLiveView — the operator keeps sending input after the first click (BROWSER-FR-053/FR-054)', () => {
  it('keeps dispatching keyboard, wheel and pointermove AFTER the first pointerup, while the agent is still working', async () => {
    vi.useFakeTimers()
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    const container = stubFrameRect()

    // The first dedicated click occurs while the agent is idle.
    fireEvent.pointerDown(container, { clientX: 20, clientY: 20 })
    fireEvent.pointerUp(container, { clientX: 20, clientY: 20 })

    // A NEW agent turn starts while the operator still holds the wheel —
    // the exact scenario the deleted auto-release effect used to fight.
    setAgentWorking('s1', true)
    mockSendInput.mockClear()

    // Keyboard dispatches synchronously (handleKeyDown calls dispatchInput
    // directly — no pacer involved).
    fireEvent.keyDown(container, { key: 'a', code: 'KeyA', keyCode: 65 })
    expect(mockSendInput).toHaveBeenCalledWith(expect.objectContaining({ kind: 'key_down', key: 'a', code: 'KeyA', text: 'a' }))

    // Wheel and pointermove are coalesced onto a single MOVE_FLUSH_MS timer
    // (scheduleInputFlush) — switch to fake timers to observe the flush.
    mockSendInput.mockClear()
    fireEvent.wheel(container, { deltaX: 0, deltaY: 120 })
    await act(async () => { await vi.advanceTimersByTimeAsync(30) })
    expect(mockSendInput).toHaveBeenCalledWith(expect.objectContaining({ kind: 'wheel' }))

    mockSendInput.mockClear()
    fireEvent.pointerMove(container, { clientX: 30, clientY: 30 })
    await act(async () => { await vi.advanceTimersByTimeAsync(30) })
    expect(mockSendInput).toHaveBeenCalledWith(expect.objectContaining({ kind: 'mouse_move' }))
  })
})

// ── BROWSER-FR-054 — priority for the chip and the cursor ──────────────────
describe('BrowserLiveView — operator-holds-wheel outranks agent-working for the chip and the cursor (BROWSER-FR-054)', () => {
  it('keeps honest agent activity, a usable cursor, and immediate input during a chat turn', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    const frame = stubFrameRect()
    setAgentWorking('s1', true)
    expect(screen.getByTestId('browser-live-status-chip')).toHaveTextContent(/is browsing/)
    expect(screen.getByTestId('browser-live-glow')).toHaveAttribute('data-visual-state', 'agent-working')
    expect(frame).toHaveStyle({ cursor: 'default' })
    expect(screen.queryByRole('button', { name: /take over/i })).not.toBeInTheDocument()
    fireEvent.pointerDown(frame, { clientX: 20, clientY: 20 })
    expect(mockSendInput).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ kind: 'mouse_down' }))
  })
})

// ── BROWSER-FR-055 — no auto-release ────────────────────────────────────────
describe('BrowserLiveView — the wheel is not handed back the instant the take lands (BROWSER-FR-055)', () => {
  it('does not send an unsolicited release or interrupt presses during agent activity', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    setAgentWorking('s1', true)
    const frame = stubFrameRect()
    fireEvent.pointerDown(frame, { clientX: 20, clientY: 20 })
    act(() => callbacksRef.current?.onStatus({ type: 'browser_status', state: 'attached' }))
    expect(mockSendInput.mock.calls.map(([f]) => f.kind)).toEqual(['mouse_down'])
    expect(mockSendControl).not.toHaveBeenCalled()
    expect(screen.getByTestId('browser-live-status-chip')).toHaveTextContent(/is browsing/)
    fireEvent.pointerUp(frame, { clientX: 20, clientY: 20 })
    expect(mockSendInput.mock.calls.map(([f]) => f.kind)).toEqual(['mouse_down', 'mouse_up'])
  })
})

// ── BROWSER-FR-057 — cleared only on a named release, never on agentWorking ─
describe('BrowserLiveView — a wheel held across the end of one turn survives the start of the next (BROWSER-FR-057)', () => {
  it('keeps the original pressed gesture when a second agent turn starts', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    const container = stubFrameRect()
    fireEvent.pointerDown(container, { clientX: 20, clientY: 20 })

    setAgentWorking('s1', true)
    setAgentWorking('s1', false)
    setAgentWorking('s1', true)

    // Neither transition may have sent a release frame — a release, once
    // this bug is reintroduced, fires on the SECOND turn's first render
    // (see the deleted effect's own former doc comment for the exact
    // mechanism this guards against).
    expect(mockSendControl).not.toHaveBeenCalledWith('release')
    expect(mockSendInput.mock.calls.map(([f]) => f.kind)).toEqual(['mouse_down'])
    fireEvent.pointerUp(container, { clientX: 20, clientY: 20 })
    expect(mockSendInput.mock.calls.map(([f]) => f.kind)).toEqual(['mouse_down', 'mouse_up'])
  })

  it('releases on annotation and keeps subsequent local annotation presses off the page', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" canAnnotate mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    const frame = stubFrameRect()
    fireEvent.pointerDown(frame, { clientX: 20, clientY: 20 })
    expect(mockSendInput.mock.calls.map(([f]) => f.kind)).toEqual(['mouse_down'])
    fireEvent.click(screen.getByRole('button', { name: /annotate a region/i }))
    expect(mockSendInput.mock.calls.map(([f]) => f.kind)).toEqual(['mouse_down', 'mouse_up'])
    fireEvent.pointerUp(frame, { clientX: 20, clientY: 20 })
    expect(mockSendInput.mock.calls.map(([f]) => f.kind)).toEqual(['mouse_down', 'mouse_up'])
    expect(mockSendControl).not.toHaveBeenCalled()
  })

  it('keeps the next dedicated click after an unsolicited attachment refresh', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    const frame = stubFrameRect()
    fireEvent.pointerDown(frame, { clientX: 20, clientY: 20 })
    fireEvent.pointerUp(frame, { clientX: 20, clientY: 20 })
    expect(mockSendInput.mock.calls.map(([f]) => f.kind)).toEqual(['mouse_down', 'mouse_up'])
    act(() => callbacksRef.current?.onStatus({ type: 'browser_status', state: 'attached' }))
    const checkpoint = mockSendInput.mock.calls.length
    fireEvent.pointerDown(frame, { clientX: 25, clientY: 25 })
    expect(mockSendInput.mock.calls.slice(checkpoint)).toEqual([[expect.objectContaining({ kind: 'mouse_down', x: 25, y: 25 })]])
    expect(mockSocketSendInput).not.toHaveBeenCalled()
    expect(mockSendControl).not.toHaveBeenCalled()
  })
})

// ── BROWSER-FR-056 — coverage, not a regression guard ───────────────────────
describe('BrowserLiveView — one action dispatches from every entry point without cancelling chat (BROWSER-FR-056, coverage)', () => {
  it('dispatches one gesture, navigation and tab switch without a prior ownership command', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    setAgentWorking('s1', true)
    const cancelSpy = vi.spyOn(useChatStore.getState(), 'cancelStream')
    emitTabs(0, [
      tabFixture(tabId.a, { title: 'Tab A', url: 'https://a.example.com' }),
      tabFixture(tabId.b, { title: 'Tab B', url: 'https://b.example.com' }),
    ])
    const frame = stubFrameRect()
    fireEvent.pointerDown(frame, { clientX: 20, clientY: 20 })
    fireEvent.pointerUp(frame, { clientX: 20, clientY: 20 })
    expect(mockSendInput.mock.calls.map(([f]) => f.kind)).toEqual(['mouse_down', 'mouse_up'])
    const address = screen.getByRole('textbox', { name: 'Address bar' })
    fireEvent.change(address, { target: { value: 'example.com' } })
    fireEvent.submit(address.closest('form')!)
    expect(mockSocketSendInput).toHaveBeenCalledExactlyOnceWith({ kind: 'navigate', ...tabOperand(tabId.a), url: 'https://example.com' })
    fireEvent.click(screen.getByTestId(tabButtonId(tabId.b)))
    expect(mockSendTabAction).toHaveBeenCalledExactlyOnceWith('switch', tabId.b)
    expect(mockSendControl).not.toHaveBeenCalled()
    expect(cancelSpy).not.toHaveBeenCalled()
  })
})
