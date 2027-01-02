import { firstBrowserTabs, tabId, tabOperand } from '../../../tests/browser-live-tab-operand'
// Signaling callbacks and the independent dedicated input path.
//
// Mocks BOTH `@/lib/browserLiveWs` (same technique as
// BrowserLiveView.webrtcSink.test.tsx / .takeTheWheel.test.tsx) AND
// `@/lib/browserWebRTC` (the state machine is unit-tested on its own in
// browserWebRTC.test.ts — here we only need a thin double that records calls
// and lets the test fire its registered callbacks). This isolates exactly
// what THIS component is responsible for: wiring browser_webrtc_state/answer
// frames into the media machine, and routing gestures to the input peer.
// BrowserLiveView.recovery.test.tsx composes the real media session as well.

import { confirmBrowserFrame } from '../../../tests/browser-live-picture-fixture'
import { installBrowserFrameCallbacks, emitBrowserFrame } from './browserFrameTestUtils'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import { act } from 'react'
import type { BrowserConnectionEvent, BrowserPeerIdentity } from '@/lib/browserWebRTC'
import type { BrowserLiveWsCallbacks } from '@/lib/browserLiveWs'
import { useUiStore } from '@/store/ui'

const {
  mockSendInput,
  mockInputStart,
  mockSocketSendInput,
  mockSendControl,
  mockSendTabAction,
  mockSendWebRTCOffer,
  wsCallbacksRef,
  mockMachineSendInput,
  machineRetryAttemptsRef,
  mockMachineStart,
  mockMachineApplyAnswer,
  mockMachineApplyState,
  mockMachineStop,
  machineCallbacksRef,
  machineHasConnectedOnceRef,
  machineStateRef,
} = vi.hoisted(() => ({
  mockInputStart: vi.fn(),
  mockSocketSendInput: vi.fn<(input: Record<string, unknown>) => boolean>(() => true),
  mockSendInput: vi.fn<(input: Record<string, unknown>) => boolean>(() => true),
  mockSendControl: vi.fn(() => true),
  mockSendTabAction: vi.fn(() => true),
  mockSendWebRTCOffer: vi.fn(() => true),
  wsCallbacksRef: { current: null as BrowserLiveWsCallbacks | null },
  mockMachineSendInput: vi.fn((_json: string) => {
    void _json // present only to give the mock the real call-argument type it's asserted against below
    return true
  }),
  mockMachineStart: vi.fn(),
  mockMachineApplyAnswer: vi.fn(),
  mockMachineApplyState: vi.fn(),
  mockMachineStop: vi.fn(),
  machineCallbacksRef: {
    current: {
      onStream: null as ((s: MediaStream, identity: BrowserPeerIdentity) => void) | null,
      onInputChannelOpen: null as (() => void) | null,
      onInputChannelClose: null as (() => void) | null,
      onFallback: null as ((r: string) => void) | null,
      onConnectionEvent: null as ((event: BrowserConnectionEvent) => void) | null,
    },
  },
  machineRetryAttemptsRef: { current: 0 },
  // fix-wave (MED): backs the mocked machine's `hasConnectedOnce` getter —
  // BrowserLiveView.tsx reads this to decide whether an 'answer-timeout'
  // fallback is a cold-start false positive (never connected, stay quiet)
  // or a genuine degradation (connected before, warn). Defaults false
  // (cold start) — individual tests flip it true to exercise the
  // already-connected path. Reset in beforeEach below.
  machineHasConnectedOnceRef: { current: false },
  // F1 fix coverage (external review, 2026-08-13): backs the mocked
  // machine's `state` getter — BrowserLiveView.tsx's `onWebRTCState` handler
  // now reads this directly to cover the gap `applyState` deliberately
  // leaves uncovered (a capability-gate `available:false` arriving while the
  // real machine is still `idle`, before `start()` has ever run). Defaults
  // to 'idle', matching a freshly-constructed real BrowserWebRTCSession.
  // Individual tests override it to exercise the offering/connected/fallback
  // branches. Reset in beforeEach below.
  machineStateRef: { current: 'idle' as 'idle' | 'offering' | 'connected' | 'fallback' },
}))

// D5: importOriginal so the real translateBrowserErrorMessage (now imported
// by BrowserLiveView for the D5 fix) stays live under this mock — only
// BrowserLiveWsConnection itself is replaced.
vi.mock('@/lib/browserInputWebRTC', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/browserInputWebRTC')>()
  const { dedicatedInputSessionStub } = await import('./dedicatedInputTestUtils')
  const NegotiatedInput = dedicatedInputSessionStub(mockSendInput)
  return { ...actual, BrowserInputWebRTCSession: class extends NegotiatedInput {
    constructor(private options: ConstructorParameters<typeof actual.BrowserInputWebRTCSession>[0]) { super() }
    override start() { super.start(); mockInputStart(); this.options.onState('ready') }
  } }
})

vi.mock('@/lib/browserLiveWs', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/browserLiveWs')>()
  return {
    ...actual,
    BrowserLiveWsConnection: vi.fn().mockImplementation(
      function (_sessionId: string, _agentId: string, callbacks: BrowserLiveWsCallbacks) {
        wsCallbacksRef.current = callbacks
        return {
          connect: vi.fn(),
          detach: vi.fn(),
          close: vi.fn(),
          sendInput: mockSocketSendInput,
          sendControl: mockSendControl,
          sendTabAction: mockSendTabAction,
          // Adaptive viewport (2026-07-31): BrowserLiveView's ResizeObserver
          // calls this on mount, so every connection double needs it.
          sendViewport: vi.fn(() => true),
          sendWebRTCOffer: mockSendWebRTCOffer,
          isConnected: true,
        }
      },
    ),
  }
})

// importOriginal so the real translateWebRTCFallbackReason (used by
// BrowserLiveView to turn a fallback reason into the honest, actionable
// message it displays) stays live under this mock — only BrowserWebRTCSession
// itself is replaced.
vi.mock('@/lib/browserWebRTC', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/browserWebRTC')>()
  return {
  ...actual,
  BrowserWebRTCSession: vi.fn().mockImplementation(function () {
    return {
      start: mockMachineStart,
      applyAnswer: mockMachineApplyAnswer,
      applyState: mockMachineApplyState,
      stop: mockMachineStop,
      sendInput: mockMachineSendInput,
      get hasConnectedOnce() {
        return machineHasConnectedOnceRef.current
      },
      get state() {
        return machineStateRef.current
      },
      // Cold-start toast suppression now also requires this to be 0 (i.e.
      // the FIRST attempt). Suppressing every retry meant a total WebRTC
      // failure produced no user-facing explanation at all. 0 keeps this
      // double on the first-attempt path these tests exercise.
      get retryAttempts() {
        return machineRetryAttemptsRef.current
      },
      onStream: (cb: (s: MediaStream, identity: BrowserPeerIdentity) => void) => {
        machineCallbacksRef.current.onStream = cb
      },
      onInputChannelOpen: (cb: () => void) => {
        machineCallbacksRef.current.onInputChannelOpen = cb
      },
      onInputChannelClose: (cb: () => void) => {
        machineCallbacksRef.current.onInputChannelClose = cb
      },
      onConnectionEvent: (cb: (event: BrowserConnectionEvent) => void) => {
        machineCallbacksRef.current.onConnectionEvent = cb
      },
      onFallback: (cb: (r: string) => void) => {
        machineCallbacksRef.current.onFallback = cb
      },
    }
  }),
  }
})

import { BrowserLiveView } from './BrowserLiveView'
installBrowserFrameCallbacks()

/** Stand-in MediaStream — jsdom has no real WebRTC/MediaStream (see
 * BrowserLiveView.webrtcSink.test.tsx's own note). */
function fakeMediaStream(id = 'stream-1'): MediaStream {
  return { id } as unknown as MediaStream
}

function connectAndFrame() {
  act(() => {
    wsCallbacksRef.current?.onConnected?.()
    wsCallbacksRef.current?.onStatus?.({ type: 'browser_status', state: 'attached' })
  })
  const video = screen.queryByTestId('browser-live-video') as HTMLVideoElement | null
  if (video) confirmBrowserFrame(wsCallbacksRef.current, video)
  else act(() => wsCallbacksRef.current?.onTabs(firstBrowserTabs()))
}

function stubFrameRect() {
  const container = screen.getByTestId('browser-live-frame')
  vi.spyOn(container, 'getBoundingClientRect').mockReturnValue({
    left: 0, top: 0, width: 1280, height: 720, right: 1280, bottom: 720, x: 0, y: 0,
    toJSON() { return {} },
  } as DOMRect)
  return container
}

function stubVideoDims() {
  const video = screen.getByTestId('browser-live-video') as HTMLVideoElement
  Object.defineProperty(video, 'videoWidth', { value: 1280, configurable: true })
  Object.defineProperty(video, 'videoHeight', { value: 720, configurable: true })
  return video
}

beforeEach(() => {
  vi.clearAllMocks()
  wsCallbacksRef.current = null
  machineCallbacksRef.current = { onStream: null, onInputChannelOpen: null, onInputChannelClose: null, onFallback: null, onConnectionEvent: null }
  machineHasConnectedOnceRef.current = false
  machineStateRef.current = 'idle'
  useUiStore.setState({ toasts: [] })
})

afterEach(() => {
  expect(mockSocketSendInput.mock.calls.filter(([input]) => !['navigate', 'navigate_back', 'reload'].includes(String(input.kind)))).toEqual([])
})

/** Complete an initial gesture and control-status update, then record only
 * the subsequent gesture. Control status does not gate shared input. */
function ackDriving(container: HTMLElement) {
  fireEvent.pointerDown(container, { clientX: 10, clientY: 10 })
  fireEvent.pointerUp(container, { clientX: 10, clientY: 10 })
  mockMachineSendInput.mockClear()
  mockSendInput.mockClear()
  mockSendControl.mockClear()
}

describe('BrowserLiveView — input routing: dedicated input during media connection changes', () => {
  it('native composition commits Unicode once and keeps candidate keys local', async () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame(); const container = stubFrameRect(); stubVideoDims(); ackDriving(container)
    const sink = screen.getByRole('textbox', { name: 'Remote browser text input' })
    act(() => sink.focus())
    fireEvent.compositionStart(sink)
    fireEvent.input(sink, { target: { value: 'に' }, data: 'に', isComposing: true, inputType: 'insertCompositionText' })
    fireEvent.keyDown(sink, { key: 'ArrowDown', code: 'ArrowDown', keyCode: 40, isComposing: true })
    fireEvent.keyDown(sink, { key: 'Enter', code: 'Enter', keyCode: 13, isComposing: true })
    expect(mockSendInput).not.toHaveBeenCalled()
    fireEvent.compositionEnd(sink, { data: '日本é🙂' })
    fireEvent.input(sink, { target: { value: '日本é🙂' }, data: '日本é🙂', inputType: 'insertFromComposition' })
    await act(async () => { await Promise.resolve() })
    expect(mockSendInput.mock.calls.map(([input]) => input)).toEqual([{ kind: 'text', ...tabOperand(tabId.a), text: '日本é🙂', modifiers: 0 }])
    fireEvent.compositionStart(sink)
    fireEvent.compositionEnd(sink, { data: '日本é🙂' })
    await act(async () => { await Promise.resolve() })
    expect(mockSendInput).toHaveBeenCalledTimes(2)
  })

  it('native text insertion and paste preserve combining marks and newlines without physical paste duplication', async () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame(); const container = stubFrameRect(); stubVideoDims(); ackDriving(container)
    const sink = screen.getByRole('textbox', { name: 'Remote browser text input' })
    act(() => sink.focus())
    fireEvent.input(sink, { target: { value: '🙂e\u0301' }, data: '🙂e\u0301', inputType: 'insertText' })
    await act(async () => { await Promise.resolve() })
    fireEvent.keyDown(sink, { key: 'v', code: 'KeyV', keyCode: 86, ctrlKey: true })
    fireEvent.paste(sink, { clipboardData: { getData: () => '日本\nمرحبا🙂' } })
    fireEvent.keyUp(sink, { key: 'v', code: 'KeyV', keyCode: 86, ctrlKey: true })
    await act(async () => { await Promise.resolve() })
    fireEvent.input(sink, { target: { value: '後🙂' }, data: '後🙂', inputType: 'insertText' })
    await act(async () => { await Promise.resolve() })
    expect(mockSendInput.mock.calls.map(([input]) => input)).toEqual([
      { kind: 'text', ...tabOperand(tabId.a), text: '🙂e\u0301', modifiers: 0 },
      { kind: 'text', ...tabOperand(tabId.a), text: '日本\nمرحبا🙂', modifiers: 0 },
      { kind: 'text', ...tabOperand(tabId.a), text: '後🙂', modifiers: 0 },
    ])
  })

  it('dead-key native text and idle insertion after pointer capture loss stay usable', async () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame(); const container = stubFrameRect(); stubVideoDims(); ackDriving(container)
    const sink = screen.getByRole('textbox', { name: 'Remote browser text input' })
    act(() => sink.focus())
    fireEvent.lostPointerCapture(container)
    fireEvent.input(sink, { target: { value: '🙂' }, inputType: 'insertText' })
    await act(async () => { await Promise.resolve() })
    fireEvent.keyDown(sink, { key: 'Dead', code: 'Quote', keyCode: 222 })
    fireEvent.keyDown(sink, { key: 'é', code: 'KeyE', keyCode: 69 })
    fireEvent.input(sink, { target: { value: 'é' }, data: 'é', inputType: 'insertText' })
    fireEvent.keyUp(sink, { key: 'é', code: 'KeyE', keyCode: 69 })
    await act(async () => { await Promise.resolve() })
    expect(mockSendInput.mock.calls.map(([input]) => input)).toEqual([
      { kind: 'text', ...tabOperand(tabId.a), text: '🙂', modifiers: 0 },
      { kind: 'text', ...tabOperand(tabId.a), text: 'é', modifiers: 0 },
    ])
  })

  it('paste cancels an active candidate and permits the next native insertion after its terminal event', async () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame(); const container = stubFrameRect(); stubVideoDims(); ackDriving(container)
    const sink = screen.getByRole('textbox', { name: 'Remote browser text input' })
    act(() => sink.focus())
    fireEvent.compositionStart(sink)
    fireEvent.input(sink, { target: { value: '候補' }, isComposing: true, inputType: 'insertCompositionText' })
    fireEvent.paste(sink, { clipboardData: { getData: () => 'pasted' } })
    fireEvent.compositionEnd(sink, { data: '候補' })
    fireEvent.input(sink, { target: { value: '候補' }, inputType: 'insertFromComposition' })
    await act(async () => { await Promise.resolve() })
    fireEvent.input(sink, { target: { value: '🙂' }, inputType: 'insertText' })
    await act(async () => { await Promise.resolve() })
    expect(mockSendInput.mock.calls.map(([input]) => input.text)).toEqual(['pasted', '🙂'])
    expect(mockSendInput.mock.calls.every(([input]) => input.kind === 'text')).toBe(true)
  })

  it('navigation cancels candidate text and refuses its late terminal events', async () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame(); const container = stubFrameRect(); stubVideoDims(); ackDriving(container)
    const sink = screen.getByRole('textbox', { name: 'Remote browser text input' })
    act(() => sink.focus())
    fireEvent.compositionStart(sink)
    fireEvent.input(sink, { target: { value: 'discard' }, isComposing: true, inputType: 'insertCompositionText' })
    fireEvent.click(screen.getByRole('button', { name: 'Refresh page' }))
    fireEvent.compositionEnd(sink, { data: 'discard' })
    fireEvent.input(sink, { target: { value: 'discard' }, inputType: 'insertFromComposition' })
    await act(async () => { await Promise.resolve() })
    expect(mockSendInput).not.toHaveBeenCalled()
    expect(mockSocketSendInput).toHaveBeenCalledExactlyOnceWith({ kind: 'reload', ...tabOperand(tabId.a) })
  })

  it('oversized native paste refuses the complete action without partial insertion', async () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame(); const container = stubFrameRect(); stubVideoDims(); ackDriving(container)
    const sink = screen.getByRole('textbox', { name: 'Remote browser text input' })
    act(() => sink.focus())
    fireEvent.paste(sink, { clipboardData: { getData: () => '🙂'.repeat(8193) } })
    await act(async () => { await Promise.resolve() })
    expect(mockSendInput).not.toHaveBeenCalled()
    expect(useUiStore.getState().toasts.at(-1)?.message).toContain('8,192')
  })

  it.each(['disconnect', 'frame change'])('native commit is fenced by disconnect, not by picture change (%s)', async (change) => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame(); const container = stubFrameRect(); stubVideoDims(); ackDriving(container)
    const sink = screen.getByRole('textbox', { name: 'Remote browser text input' })
    act(() => sink.focus())
    fireEvent.compositionStart(sink)
    fireEvent.compositionEnd(sink, { data: 'discard' })
    act(() => {
      if (change === 'disconnect') wsCallbacksRef.current?.onDisconnected?.()
      else wsCallbacksRef.current?.onVideoHealth({ type: 'browser_video_health', session_id: 's1', state: 'transitioning', ...tabOperand(tabId.a), capture_id: 'capture-test', capture_generation: 2 })
    })
    await act(async () => { await Promise.resolve() })
    expect(mockSendInput.mock.calls).toEqual(change === 'disconnect' ? [] : [[{ kind: 'text', ...tabOperand(tabId.a), text: 'discard', modifiers: 0 }]])
  })

  it('composition cancellation on true blur cannot commit late text or release driving on IME Escape', async () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame(); const container = stubFrameRect(); stubVideoDims(); ackDriving(container)
    const sink = screen.getByRole('textbox', { name: 'Remote browser text input' })
    act(() => sink.focus())
    fireEvent.compositionStart(sink)
    fireEvent.keyDown(sink, { key: 'Escape', code: 'Escape', keyCode: 27, isComposing: true })
    expect(mockSendControl).not.toHaveBeenCalled()
    fireEvent.compositionEnd(sink, { data: 'discard' })
    act(() => screen.getByRole('textbox', { name: 'Address bar' }).focus())
    await act(async () => { await Promise.resolve() })
    expect(mockSendInput).not.toHaveBeenCalled()
  })
  it.each([
    { key: 'a', code: 'KeyA', keyCode: 65, platform: 'Linux x86_64', altKey: false, modifiers: 0 },
    { key: ' ', code: 'Space', keyCode: 32, platform: 'Linux x86_64', altKey: false, modifiers: 0 },
    { key: '@', code: 'KeyL', keyCode: 76, platform: 'MacIntel', altKey: true, modifiers: 1 },
  ])('physical $code carries printable text and both key transitions on $platform', ({ key, code, keyCode, platform, altKey, modifiers }) => {
    const platformSpy = vi.spyOn(navigator, 'platform', 'get').mockReturnValue(platform)
    try {
      render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
      connectAndFrame()
      const container = stubFrameRect()
      stubVideoDims()
      ackDriving(container)
      fireEvent.keyDown(container, { key, code, keyCode, altKey })
      fireEvent.keyUp(container, { key, code, keyCode, altKey })
      expect(mockSendInput.mock.calls.map(([input]) => input)).toEqual([
        { kind: 'key_down', ...tabOperand(tabId.a), key, code, key_code: keyCode, text: key, modifiers },
        { kind: 'key_up', ...tabOperand(tabId.a), key, code, key_code: keyCode, modifiers },
      ])
      expect(mockMachineSendInput).not.toHaveBeenCalled()
      fireEvent.blur(window)
      expect(mockSendInput).toHaveBeenCalledTimes(2)
    } finally { platformSpy.mockRestore() }
  })
  // US-1.4 and US-4.1: cleanup must survive media loss and navigation must
  // remain available without a presented frame. The component and gate are
  // real; only the socket and media boundary are controlled by this fixture.
  registerTransportDuringMediaChangeTests()
})

function registerTransportDuringMediaChangeTests() {
  it('allows Back while the current video frame is unavailable', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" />)
    connectAndFrame()
    fireEvent.click(screen.getByRole('button', { name: 'Go back' }))
    expect(mockSocketSendInput.mock.calls).toEqual([[{ kind: 'navigate_back', ...tabOperand(tabId.a) }]])
  })

  it.each([
    { key: 'Control', code: 'ControlLeft', keyCode: 17, flag: 'ctrlKey', modifiers: 2 },
    { key: 'Meta', code: 'MetaLeft', keyCode: 91, flag: 'metaKey', modifiers: 4 },
  ])('releases shortcut A when $key is released first', ({ key, code, keyCode, flag, modifiers }) => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    const container = stubFrameRect()
    stubVideoDims()
    ackDriving(container)
    fireEvent.keyDown(container, { key, code, keyCode, [flag]: true })
    fireEvent.keyDown(container, { key: 'a', code: 'KeyA', keyCode: 65, [flag]: true })
    fireEvent.keyUp(container, { key, code, keyCode })
    fireEvent.keyUp(container, { key: 'a', code: 'KeyA', keyCode: 65 })
    expect(mockSendInput.mock.calls.map(([input]) => input)).toEqual([
      { kind: 'key_down', ...tabOperand(tabId.a), key, code, key_code: keyCode, modifiers },
      { kind: 'key_down', ...tabOperand(tabId.a), key: 'a', code: 'KeyA', key_code: 65, modifiers },
      { kind: 'key_up', ...tabOperand(tabId.a), key, code, key_code: keyCode, modifiers: 0 },
      { kind: 'key_up', ...tabOperand(tabId.a), key: 'a', code: 'KeyA', key_code: 65, modifiers: 0 },
    ])
    fireEvent.blur(window)
    expect(mockSendInput).toHaveBeenCalledTimes(4)
  })

  it('sends actual key and button releases over the surviving input peer during video loss', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    const container = stubFrameRect()
    stubVideoDims()
    ackDriving(container)
    fireEvent.keyDown(container, { key: 'Shift', code: 'ShiftLeft', keyCode: 16, shiftKey: true })
    fireEvent.pointerDown(container, { clientX: 10, clientY: 10 })
    mockSendInput.mockClear()
    mediaDrop('ice-failed', 'network_lost')
    fireEvent.keyUp(container, { key: 'Shift', code: 'ShiftLeft', keyCode: 16 })
    fireEvent.pointerUp(container, { clientX: 10, clientY: 10 })
    const releases = [
      [{ kind: 'key_up', ...tabOperand(tabId.a), key: 'Shift', code: 'ShiftLeft', key_code: 16, modifiers: 0 }],
      [{ kind: 'mouse_up', ...tabOperand(tabId.a), x: 10, y: 10, button: 'left', modifiers: 0, capture_width: 1280, capture_height: 720 }],
    ]
    expect(mockSendInput.mock.calls).toEqual(releases)
    fireEvent.blur(window)
    expect(mockSendInput.mock.calls).toEqual(releases)
    expect(mockMachineSendInput).not.toHaveBeenCalled()
  })

  it('pointer input uses the dedicated peer before the media data channel opens', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    // Never fire onInputChannelOpen — the DC never reports open.
    const container = stubFrameRect()
    stubVideoDims()
    ackDriving(container)

    fireEvent.pointerDown(container, { clientX: 10, clientY: 10 })

    expect(mockMachineSendInput).not.toHaveBeenCalled()
    expect(mockSendInput).toHaveBeenCalledWith(expect.objectContaining({ kind: 'mouse_down' }))
  })

  it('mouse input stays on the dedicated peer after the media data channel opens', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    act(() => machineCallbacksRef.current.onInputChannelOpen?.())
    const container = stubFrameRect()
    stubVideoDims()
    ackDriving(container)

    fireEvent.pointerDown(container, { clientX: 10, clientY: 10 })

    expect(mockMachineSendInput).not.toHaveBeenCalled()
    expect(mockSendInput).toHaveBeenCalledTimes(1)
    const payload = mockSendInput.mock.calls[0][0]
    expect(payload).toEqual(expect.objectContaining({ kind: 'mouse_down', x: 10, y: 10 }))
  })

  it('keyboard input stays on the dedicated peer after the media data channel opens', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    act(() => machineCallbacksRef.current.onInputChannelOpen?.())
    const container = stubFrameRect()
    stubVideoDims()
    // Take the wheel first (idle → you-driving) via an implicit-drive click.
    ackDriving(container)

    fireEvent.keyDown(container, { key: 'a' })

    expect(mockMachineSendInput).not.toHaveBeenCalled()
    expect(mockSendInput).toHaveBeenCalledTimes(1)
    const payload = mockSendInput.mock.calls[0][0]
    expect(payload).toEqual(expect.objectContaining({ kind: 'key_down', key: 'a', code: '', key_code: 0, text: 'a' }))
  })

  it('a failing unused media data channel does not duplicate dedicated input', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    act(() => machineCallbacksRef.current.onInputChannelOpen?.())
    const container = stubFrameRect()
    stubVideoDims()
    ackDriving(container)
    mockMachineSendInput.mockReturnValueOnce(false)

    fireEvent.pointerDown(container, { clientX: 10, clientY: 10 })

    expect(mockSendInput).toHaveBeenCalledTimes(1)
    expect(mockSendInput).toHaveBeenCalledWith(expect.objectContaining({ kind: 'mouse_down' }))
  })

  it('closing the media data channel does not change dedicated input transport', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    act(() => machineCallbacksRef.current.onInputChannelOpen?.())
    act(() => machineCallbacksRef.current.onInputChannelClose?.())
    const container = stubFrameRect()
    stubVideoDims()
    ackDriving(container)

    fireEvent.pointerDown(container, { clientX: 10, clientY: 10 })

    expect(mockMachineSendInput).not.toHaveBeenCalled()
    expect(mockSendInput).toHaveBeenCalledWith(expect.objectContaining({ kind: 'mouse_down' }))
  })

  it('initial and later gestures stay on dedicated input without an implicit control change', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    act(() => machineCallbacksRef.current.onInputChannelOpen?.())
    const container = stubFrameRect()
    stubVideoDims()

    // Gesture 1 uses the dedicated peer without taking control.
    fireEvent.pointerDown(container, { clientX: 10, clientY: 10 })
    fireEvent.pointerUp(container, { clientX: 12, clientY: 12 })
    expect(mockSendControl).not.toHaveBeenCalledWith('take')
    expect(mockMachineSendInput).not.toHaveBeenCalled()
    expect(mockSendInput).toHaveBeenCalledWith(expect.objectContaining({ kind: 'mouse_down' }))
    expect(mockSendInput).toHaveBeenCalledWith(expect.objectContaining({ kind: 'mouse_up' }))

    // A presentation status update does not change the gesture route.
    act(() => wsCallbacksRef.current?.onStatus?.({ type: 'browser_status', state: 'attached' }))
    mockMachineSendInput.mockClear()
    mockSendInput.mockClear()
    fireEvent.pointerDown(container, { clientX: 20, clientY: 20 })
    expect(mockMachineSendInput).not.toHaveBeenCalled()
    expect(mockSendInput).toHaveBeenCalledTimes(1)
    expect(mockSendInput.mock.calls[0][0]).toEqual(
      expect.objectContaining({ kind: 'mouse_down' }),
    )
  })
}

describe('BrowserLiveView — control/navigate/tab-action always ride WS, even in video mode with the DC open (WebRTC build W2-B)', () => {
  it('the omnibox submit (navigate) never touches the data channel', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    act(() => machineCallbacksRef.current.onInputChannelOpen?.())

    const addressInput = screen.getByRole('textbox', { name: /address bar/i })
    fireEvent.change(addressInput, { target: { value: 'example.com' } })
    const form = addressInput.closest('form')
    expect(form).not.toBeNull()
    fireEvent.submit(form!)

    expect(mockMachineSendInput).not.toHaveBeenCalled()
    expect(mockSocketSendInput).toHaveBeenCalledWith(expect.objectContaining({ kind: 'navigate', url: 'https://example.com' }))
    expect(mockSendInput).not.toHaveBeenCalled()
  })

  it('Refresh uses the ordered socket', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    act(() => machineCallbacksRef.current.onInputChannelOpen?.())

    fireEvent.click(screen.getByRole('button', { name: /refresh page/i }))

    expect(mockMachineSendInput).not.toHaveBeenCalled()
    expect(mockSocketSendInput).toHaveBeenCalledWith(expect.objectContaining({ kind: 'reload' }))
    expect(mockSendInput).not.toHaveBeenCalled()
  })

  it('the initial pointer press uses dedicated input without an implicit control hint', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    act(() => machineCallbacksRef.current.onInputChannelOpen?.())
    const container = stubFrameRect()
    stubVideoDims()

    // The first press does not introduce a control barrier.
    fireEvent.pointerDown(container, { clientX: 10, clientY: 10 })

    expect(mockSendControl).not.toHaveBeenCalledWith('take')
    expect(mockMachineSendInput).not.toHaveBeenCalled()
    expect(mockSendInput).toHaveBeenCalledWith(expect.objectContaining({ kind: 'mouse_down' }))
  })
})

// Confirmed page geometry lets the client send CSS pixels directly, including
// when the encoder changes its resolution between input events.
describe('BrowserLiveView — confirmed CSS coordinates on input', () => {
  it('mouse_down sends confirmed CSS pixels without server rescaling', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    act(() => machineCallbacksRef.current.onInputChannelOpen?.())
    const container = stubFrameRect()
    stubVideoDims() // videoWidth/videoHeight 1280/720
    ackDriving(container)

    fireEvent.pointerDown(container, { clientX: 10, clientY: 10 })

    expect(mockMachineSendInput).not.toHaveBeenCalled()
    expect(mockSendInput).toHaveBeenCalledTimes(1)
    const payload = mockSendInput.mock.calls[0][0]
    // capture_width/height name the CSS space x/y were mapped into — without
    // them the gateway dispatches raw capture coordinates (2026-09-07 regression).
    expect(payload).toEqual(
      { kind: 'mouse_down', ...tabOperand(tabId.a), x: 10, y: 10, button: 'left', modifiers: 0, capture_width: 1280, capture_height: 720 },
    )
  })

  it('mouse_down never dispatches at all before the video reports real dimensions (no fallback sink to carry the click)', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    const container = stubFrameRect()
    // Deliberately do not call stubVideoDims() — videoWidth/videoHeight stay 0.

    fireEvent.pointerDown(container, { clientX: 10, clientY: 10 })

    expect(mockMachineSendInput).not.toHaveBeenCalled()
    expect(mockSendInput).not.toHaveBeenCalled()
  })

  // Wheel deltas accumulate, while its CSS position is fixed at event time.
  it('video mode: wheel frames send confirmed CSS pixels', async () => {
    vi.useFakeTimers()
    try {
      render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
      connectAndFrame()
      act(() => machineCallbacksRef.current.onInputChannelOpen?.())
      const container = stubFrameRect()
      stubVideoDims()
      ackDriving(container)
      mockMachineSendInput.mockClear()

      fireEvent.wheel(container, { deltaX: 0, deltaY: 120, clientX: 10, clientY: 10 })
      await vi.advanceTimersByTimeAsync(60)

      const wheels = mockSendInput.mock.calls
        .map((c) => c[0] as Record<string, unknown>)
        .filter((p) => p.kind === 'wheel')
      expect(wheels).toHaveLength(1)
      expect(wheels[0]).toEqual(
        { kind: 'wheel', ...tabOperand(tabId.a), x: 10, y: 10, delta_x: 0, delta_y: 120, modifiers: 0, capture_width: 1280, capture_height: 720 },
      )
    } finally {
      vi.useRealTimers()
    }
  })

  // The point of coalescing: a burst becomes ONE send whose deltas sum, so
  // pacing costs resolution in time but never scroll distance. An un-paced
  // wheel stream (a trackpad emits at display refresh rate) was overrunning the
  // server's per-second input budget on its own, and the click that followed
  // the scroll was the event that got dropped.
  it('video mode: a wheel burst coalesces into one frame with summed deltas', async () => {
    vi.useFakeTimers()
    try {
      render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
      connectAndFrame()
      act(() => machineCallbacksRef.current.onInputChannelOpen?.())
      const container = stubFrameRect()
      stubVideoDims()
      ackDriving(container)
      mockMachineSendInput.mockClear()

      for (let i = 0; i < 10; i++) {
        fireEvent.wheel(container, { deltaX: 2, deltaY: 12, clientX: 10, clientY: 10 })
      }
      await vi.advanceTimersByTimeAsync(60)

      const wheels = mockSendInput.mock.calls
        .map((c) => c[0] as Record<string, unknown>)
        .filter((p) => p.kind === 'wheel')
      expect(wheels).toHaveLength(1)
      expect(wheels[0].delta_y).toBe(120)
      expect(wheels[0].delta_x).toBe(20)
    } finally {
      vi.useRealTimers()
    }
  })

  it.each([
    ['modifier', { clientX: 10, clientY: 10, ctrlKey: true }, { x: 10, y: 10, modifiers: 2 }],
    ['x position', { clientX: 30, clientY: 10 }, { x: 30, y: 10, modifiers: 0 }],
    ['y position', { clientX: 10, clientY: 20 }, { x: 10, y: 20, modifiers: 0 }],
  ])('video mode: wheel preserves each %s boundary', async (_name, secondEvent, secondPoint) => {
    vi.useFakeTimers()
    try {
      render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
      connectAndFrame()
      const container = stubFrameRect()
      stubVideoDims()
      ackDriving(container)
      mockSendInput.mockClear()
      fireEvent.wheel(container, { deltaX: 0, deltaY: 100, clientX: 10, clientY: 10 })
      fireEvent.wheel(container, { deltaX: 0, deltaY: 1, ...secondEvent })
      await vi.advanceTimersByTimeAsync(60)
      const wheels = mockSendInput.mock.calls.map(c => c[0]).filter(p => p.kind === 'wheel')
      expect(wheels).toEqual([
        { kind: 'wheel', ...tabOperand(tabId.a), x: 10, y: 10, modifiers: 0, delta_x: 0, delta_y: 100, capture_width: 1280, capture_height: 720 },
        { kind: 'wheel', ...tabOperand(tabId.a), ...secondPoint, delta_x: 0, delta_y: 1, capture_width: 1280, capture_height: 720 },
      ])
    } finally {
      vi.useRealTimers()
    }
  })

  it('video mode: key_down frames never carry capture_width/capture_height (no x/y to correct)', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
    connectAndFrame()
    act(() => machineCallbacksRef.current.onInputChannelOpen?.())
    const container = stubFrameRect()
    stubVideoDims()
    ackDriving(container)

    // A non-printable key (length > 1) takes the `key_down` branch, not the
    // one-shot `text` insert isPrintableKey routes single characters to.
    fireEvent.keyDown(container, { key: 'Tab' })

    expect(mockSendInput).toHaveBeenCalledTimes(1)
    const payload = mockSendInput.mock.calls[0][0] as Record<string, unknown>
    expect(payload.kind).toBe('key_down')
    expect(payload).not.toHaveProperty('capture_width')
    expect(payload).not.toHaveProperty('capture_height')
  })

  // A later encoder resize must not reinterpret an already mapped CSS point.
  it('video mode: a coalesced mouse_move preserves CSS coordinates computed before the video sink resized', () => {
    // Local, not restoreAllMocks — this file's `vi.fn(() => true)` doubles
    // (mockSendInput et al.) are shared module-level state across every test
    // in this file; restoreAllMocks would strip their default implementation
    // and break every test that runs after this one.
    const visibilitySpy = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden')
    vi.useFakeTimers()
    try {
      render(<BrowserLiveView sessionId="s1" agentId="a1" mediaStream={fakeMediaStream()} />)
      connectAndFrame()
      act(() => machineCallbacksRef.current.onInputChannelOpen?.())
      const container = stubFrameRect()
      const video = stubVideoDims()
      ackDriving(container)

      act(() => {
        fireEvent.pointerMove(container, { clientX: 10, clientY: 10 })
      })
      // The encoder rebuilds the stream mid-gesture (Fault 2/3) — the live
      // element now reports a different intrinsic size before the coalesced
      // flush fires.
      Object.defineProperty(video, 'videoWidth', { value: 320, configurable: true })
      Object.defineProperty(video, 'videoHeight', { value: 160, configurable: true })

      act(() => {
        vi.runAllTimers()
      })

      expect(mockSendInput).toHaveBeenCalledTimes(1)
      const payload = mockSendInput.mock.calls[0][0]
      // Dims still describe the event-time css space (1280x720), not the
      // rebuilt stream's 320x160 — carried, never re-derived at flush.
      expect(payload).toEqual(
        { kind: 'mouse_move', ...tabOperand(tabId.a), x: 10, y: 10, modifiers: 0, capture_width: 1280, capture_height: 720 },
      )
    } finally {
      vi.useRealTimers()
      visibilitySpy.mockRestore()
    }
  })
})

describe('BrowserLiveView — WebRTC signaling wiring (WebRTC build W2-B)', () => {
  it('calls machine.start on browser_webrtc_state{available:true}, and the sendOffer callback it receives sends the SDP over WS as browser_webrtc_offer', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" />)
    connectAndFrame()

    act(() => {
      wsCallbacksRef.current?.onWebRTCState?.({ type: 'browser_webrtc_state', available: true })
    })

    expect(mockMachineApplyState).toHaveBeenCalledWith({ type: 'browser_webrtc_state', available: true })
    expect(mockMachineStart).toHaveBeenCalledTimes(1)
    const sendOfferFn = mockMachineStart.mock.calls[0][0] as (sdp: string) => void
    sendOfferFn('fake-sdp')
    expect(mockSendWebRTCOffer).toHaveBeenCalledWith('fake-sdp')
  })

  it('fix-wave B (MED): the sendOffer callback propagates sendWebRTCOffer\'s boolean return — true on success, false on failure — so browserWebRTC.ts can fall back immediately instead of waiting out the answer timeout', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" />)
    connectAndFrame()

    act(() => {
      wsCallbacksRef.current?.onWebRTCState?.({ type: 'browser_webrtc_state', available: true })
    })

    const sendOfferFn = mockMachineStart.mock.calls[0][0] as (sdp: string) => boolean

    expect(sendOfferFn('sdp-ok')).toBe(true) // mockSendWebRTCOffer defaults to () => true

    mockSendWebRTCOffer.mockReturnValueOnce(false)
    expect(sendOfferFn('sdp-fails')).toBe(false)
  })

  it('does not call machine.start on browser_webrtc_state{available:false} — applyState alone handles that', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" />)
    connectAndFrame()

    act(() => {
      wsCallbacksRef.current?.onWebRTCState?.({ type: 'browser_webrtc_state', available: false, reason: 'lite_build' })
    })

    expect(mockMachineApplyState).toHaveBeenCalledWith({ type: 'browser_webrtc_state', available: false, reason: 'lite_build' })
    expect(mockMachineStart).not.toHaveBeenCalled()
  })

  // Bugfix (HIGH, external review F1, 2026-08-13): `applyState` (mocked
  // above) is documented to react ONLY while the real machine is
  // offering/connected — a capability-gate `available:false` arriving at
  // ATTACH time, before `start()` has ever run, left the machine `idle` and
  // the whole handler a no-op: no error ever surfaced, and the panel
  // silently sat on "Connecting…" until an unrelated timeout eventually fired
  // a wrong "stale tab" message. See BrowserLiveView.tsx's `onWebRTCState`
  // doc comment for the full trace.
  it('logs the disabled reason from the real idle available:false path and shows only timed P3', () => {
    withNoticeClock(() => {
      const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
      render(<BrowserLiveView sessionId="s1" agentId="a1" />)
      connectAndFrame()
      expect(mockMachineStart.mock.calls).toEqual([])
      act(() => wsCallbacksRef.current?.onWebRTCState?.({ type: 'browser_webrtc_state', available: false, reason: 'disabled' }))
      expect(warn.mock.calls.filter(args => args.includes('disabled'))).toHaveLength(1)
      expect(screen.queryByText(/turned off for this installation/i)).not.toBeInTheDocument()
      noticeDeadline()
    })
  })

  it("does NOT double-report when the machine is already offering/connected — applyState's own fallback already covers that case", () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" />)
    connectAndFrame()
    machineStateRef.current = 'connected'

    act(() => {
      wsCallbacksRef.current?.onWebRTCState?.({ type: 'browser_webrtc_state', available: false, reason: 'error' })
    })

    // applyState (mocked here, so it does not itself call onFallback) is the
    // sole responsible party while offering/connected; this proves the new
    // idle-covering branch does not ALSO fire and duplicate/race whatever
    // applyState's real onFallback would independently report.
    expect(screen.queryByText(/reported an error starting video/i)).not.toBeInTheDocument()
  })

  it('forwards browser_webrtc_answer.sdp to machine.applyAnswer', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" />)
    connectAndFrame()

    act(() => {
      wsCallbacksRef.current?.onWebRTCAnswer?.({ type: 'browser_webrtc_answer', sdp: 'answer-sdp' })
    })

    expect(mockMachineApplyAnswer).toHaveBeenCalledWith({ type: 'browser_webrtc_answer', sdp: 'answer-sdp' })
  })

  it('renders the <video> sink once the machine reports a stream via onStream (no mediaStream prop override)', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" />)
    connectAndFrame()
    // Not attached yet — no second sink to fall back to while waiting.
    expect(screen.queryByTestId('browser-live-video')).not.toBeInTheDocument()
    expect(screen.queryByTestId('browser-live-frame')).not.toBeInTheDocument()

    act(() => machineCallbacksRef.current.onStream?.(fakeMediaStream(), { captureId: 'capture-test', generation: 1, offerId: 1 }))

    expect(screen.getByTestId('browser-live-video')).toBeInTheDocument()
  })

  it('retains the last video and routes exact clicks during media-only failure', () => {
    withNoticeClock(() => {
      render(<BrowserLiveView sessionId="s1" agentId="a1" />)
      const { video, stream } = presentedPeer()
      const container = stubFrameRect()
      ackDriving(container)
      mediaDrop('ice-failed', 'network_lost')
      fireEvent.pointerDown(container, { clientX: 40, clientY: 50 })
      fireEvent.pointerUp(container, { clientX: 40, clientY: 50 })
      expect(mockSendInput.mock.calls).toEqual([
        [{ kind: 'mouse_down', ...tabOperand(tabId.a), button: 'left', x: 40, y: 50, modifiers: 0, capture_width: 1280, capture_height: 720 }],
        [{ kind: 'mouse_up', ...tabOperand(tabId.a), button: 'left', x: 40, y: 50, modifiers: 0, capture_width: 1280, capture_height: 720 }],
      ])
      expect(mockMachineSendInput).not.toHaveBeenCalled()
      noticeTick(1_999)
      expect(video).not.toHaveAttribute('data-dimmed')
      noticeTick(1)
      expect(video).toHaveAttribute('data-dimmed', 'true')
      expect(screen.getAllByTestId('browser-live-video')).toEqual([video])
      expect(video.srcObject).toBe(stream)
      noticeDeadline(13_000)
      expect(screen.queryByText(/ice-failed/i)).not.toBeInTheDocument()
    })
  })

  it('on socket disconnect stops the media machine but keeps its last picture and starts the clock', () => {
    withNoticeClock(() => {
      render(<BrowserLiveView sessionId="s1" agentId="a1" />)
      const { video, stream } = presentedPeer()
      act(() => wsCallbacksRef.current?.onDisconnected?.())
      expect(mockMachineStop.mock.calls).toEqual([[]])
      noticeTick(2_000)
      expect(screen.getAllByTestId('browser-live-video')).toEqual([video])
      expect(video.srcObject).toBe(stream)
      expect(video).toHaveAttribute('data-dimmed', 'true')
      noticeDeadline(13_000)
    })
  })
})

const P3 = "The live view isn't connected."
function noticeTick(ms: number) { act(() => vi.advanceTimersByTime(ms)) }
function withNoticeClock(body: () => void) {
  vi.useFakeTimers()
  try { body() } finally { vi.restoreAllMocks(); vi.useRealTimers() }
}
function noticeDeadline(remaining = 15_000) {
  noticeTick(remaining - 1)
  expect(screen.queryAllByText(P3)).toEqual([])
  expect(screen.queryAllByRole('button', { name: 'Retry' })).toEqual([])
  noticeTick(1)
  expect(screen.getAllByText(P3)).toHaveLength(1)
  expect(screen.getAllByRole('button', { name: 'Retry' })).toHaveLength(1)
}
function mediaDrop(reason: string, cause: Extract<BrowserConnectionEvent, { kind: 'dropped' }>['cause'] = 'other') {
  act(() => machineCallbacksRef.current.onConnectionEvent!({ kind: 'dropped', reason, cause, retrying: true }))
}
function mediaAvailable(active: boolean) {
  act(() => wsCallbacksRef.current!.onWebRTCState!({ type: 'browser_webrtc_state', available: true, active }))
}
function presentedPeer() {
  connectAndFrame()
  mediaAvailable(false)
  const stream = fakeMediaStream()
  act(() => machineCallbacksRef.current.onStream!(stream, { captureId: 'capture-test', generation: 1, offerId: 1 }))
  const video = stubVideoDims()
  fireEvent.loadedMetadata(video)
  confirmBrowserFrame(wsCallbacksRef.current, video)
  expect(screen.queryByTestId('browser-live-waiting-overlay')).not.toBeInTheDocument()
  noticeTick(16_000) // The next P3 originates in the failure, not the opening.
  expect(screen.queryAllByText(P3)).toEqual([])
  return { video, stream }
}

describe('BrowserLiveView — media failure reasons and the unified notice', () => {
  const cases = [
    ['ice-failed', 'network_lost'], ['ice-disconnected-timeout', 'network_lost'],
    ['offer-send-failed', 'other'], ['stream-stopped', 'server_closed'],
    ['error', 'other'], ['unavailable', 'other'],
  ] as const
  it.each(cases)('logs reason "%s" and shows a persistent actionable P3 only at the deadline', (reason, cause) => {
    withNoticeClock(() => {
      const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
      render(<BrowserLiveView sessionId="s1" agentId="a1" />)
      connectAndFrame()
      if (reason === 'ice-disconnected-timeout') {
        act(() => machineCallbacksRef.current.onConnectionEvent!({ kind: 'unsteady' }))
        noticeTick(1_000)
      }
      mediaDrop(reason, cause)
      expect(warn.mock.calls.filter(args => args.includes(reason))).toHaveLength(1)
      expect(useUiStore.getState().toasts).toHaveLength(0)
      noticeDeadline(reason === 'ice-disconnected-timeout' ? 14_000 : 15_000)
      expect(screen.queryByText(new RegExp(reason))).not.toBeInTheDocument()
      expect(useUiStore.getState().toasts).toHaveLength(0)
    })
  })

  it.each(['disabled', 'not_capable', 'lite_build'] as const)('logs capability reason "%s" and offers only timed P3, not separate wording', (reason) => {
    withNoticeClock(() => {
      const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
      render(<BrowserLiveView sessionId="s1" agentId="a1" />)
      connectAndFrame()
      act(() => wsCallbacksRef.current!.onWebRTCState!({ type: 'browser_webrtc_state', available: false, reason }))
      expect(warn.mock.calls.filter(args => args.includes(reason))).toHaveLength(1)
      expect(screen.queryByTestId('browser-live-video')).not.toBeInTheDocument()
      noticeDeadline()
      expect(screen.queryByText(/turned off for this installation|lite build|not capable/i)).not.toBeInTheDocument()
    })
  })

  it('keeps the last picture and emits only generic P3 for a capability refusal', () => {
    withNoticeClock(() => {
      const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
      render(<BrowserLiveView sessionId="s1" agentId="a1" />)
      const { video, stream } = presentedPeer()
      act(() => wsCallbacksRef.current!.onWebRTCState!({ type: 'browser_webrtc_state', available: false, reason: 'lite_build' }))
      expect(warn.mock.calls.filter(args => args.includes('lite_build'))).toHaveLength(1)
      noticeTick(2_000)
      expect(screen.getAllByTestId('browser-live-video')).toEqual([video])
      expect(video.srcObject).toBe(stream)
      expect(video).toHaveAttribute('data-dimmed', 'true')
      noticeDeadline(13_000)
      expect(screen.queryByText(/lite build/i)).not.toBeInTheDocument()
    })
  })

  it('uses the same P3 for distinct failures while logging distinct reasons', () => {
    withNoticeClock(() => {
      const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
      render(<BrowserLiveView sessionId="s1" agentId="a1" />)
      connectAndFrame()
      mediaDrop('disabled')
      mediaDrop('ice-failed', 'network_lost')
      expect(warn.mock.calls.filter(args => args.includes('disabled'))).toHaveLength(1)
      expect(warn.mock.calls.filter(args => args.includes('ice-failed'))).toHaveLength(1)
      noticeDeadline()
      expect(screen.queryByText(/turned off for this installation|ice-failed/i)).not.toBeInTheDocument()
    })
  })

  it('Retry resets the P3 clock and starts both connections after a media failure', () => {
    withNoticeClock(() => {
      render(<BrowserLiveView sessionId="s1" agentId="a1" />)
      connectAndFrame()
      mediaAvailable(true)
      act(() => wsCallbacksRef.current!.onStatus({ type: 'browser_status', state: 'attached' }))
      mediaDrop('ice-failed', 'network_lost')
      noticeDeadline()
      const oldCallbacks = wsCallbacksRef.current
      mockMachineStop.mockClear(); mockMachineStart.mockClear(); mockInputStart.mockClear()
      fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
      expect(wsCallbacksRef.current).not.toBe(oldCallbacks)
      expect(screen.getAllByText('Connecting to the live browser…')).toHaveLength(1)
      connectAndFrame()
      mediaAvailable(true)
      expect(mockMachineStop.mock.calls).toEqual([[]])
      expect(mockMachineStart.mock.calls).toEqual([[expect.any(Function)]])
      expect(mockInputStart.mock.calls).toEqual([[]])
      noticeDeadline()
    })
  })

  it('Retry after no first picture stops the stale peer before a fresh media and input start', () => {
    withNoticeClock(() => {
      render(<BrowserLiveView sessionId="s1" agentId="a1" />)
      connectAndFrame()
      mediaAvailable(true)
      act(() => machineCallbacksRef.current.onStream!(fakeMediaStream(), { captureId: 'capture-test', generation: 1, offerId: 1 }))
      // Neither loadedmetadata nor a compositor frame is delivered.
      noticeDeadline()
      mockMachineStop.mockClear(); mockMachineStart.mockClear(); mockInputStart.mockClear()
      fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
      expect(screen.getAllByText('Connecting to the live browser…')).toHaveLength(1)
      expect(screen.queryAllByText(P3)).toEqual([])
      connectAndFrame()
      mediaAvailable(true)
      expect(mockMachineStop.mock.calls).toEqual([[]])
      expect(mockMachineStart.mock.calls).toEqual([[expect.any(Function)]])
      expect(mockInputStart.mock.calls).toEqual([[]])
      expect(mockMachineStop.mock.invocationCallOrder[0]).toBeLessThan(mockMachineStart.mock.invocationCallOrder[0])
    })
  })
})

describe('BrowserLiveView fresh viewer fallback for missing received timestamps', () => {
  function boundary(generation: number, rtpTimestamp: number) {
    act(() => wsCallbacksRef.current!.onVideoHealth({ type: 'browser_video_health', session_id: 's1', state: 'recovered', ...tabOperand(tabId.a), capture_id: 'capture-test', capture_generation: generation, rtp_timestamp: rtpTimestamp }))
  }
  function incoming(offerId: number, generation = 1) {
    const stream = fakeMediaStream(`peer-${offerId}`)
    act(() => machineCallbacksRef.current.onStream?.(stream, { captureId: 'capture-test', generation, offerId }))
    return screen.getByTestId('browser-live-video') as HTMLVideoElement
  }
  function presentWithoutRtp(video: HTMLVideoElement) {
    act(() => emitBrowserFrame(video, { expectedDisplayTime: performance.now() - 1 }))
  }
  function typeA() { fireEvent.keyDown(screen.getByTestId('browser-live-frame'), { key: 'a' }) }
  const a = [{ kind: 'key_down', ...tabOperand(tabId.a), key: 'a', code: '', key_code: 0, text: 'a', modifiers: 0 }]
  function freshKeys() {
    const prior = [...mockSendInput.mock.calls]
    typeA()
    expect(mockSendInput.mock.calls).toEqual([...prior, a])
  }

  it('restarts for a replacement capture even before the old peer publishes a stream', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" />)
    connectAndFrame()
    boundary(1, 100)
    mockMachineStart.mockClear()
    act(() => wsCallbacksRef.current!.onVideoHealth({ type: 'browser_video_health', session_id: 's1', state: 'recovered', ...tabOperand(tabId.a), capture_id: 'capture-replacement', capture_generation: 1, rtp_timestamp: 200 }))
    expect(mockMachineStart.mock.calls).toEqual([[expect.any(Function)]]) // Q10: no capture pin
    expect(mockMachineStop).toHaveBeenCalledTimes(1)
  })

  it('adopts the current offer answer on a different capture without another media start', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" />)
    connectAndFrame(); mediaAvailable(true)
    boundary(1, 100)
    const answer = { type: 'browser_webrtc_answer', sdp: 'current-answer', offer_id: 1, capture_id: 'capture-never-observed', capture_generation: 1 } as const
    mockMachineApplyAnswer.mockReturnValueOnce(true)
    act(() => wsCallbacksRef.current!.onWebRTCAnswer!(answer))
    expect(mockMachineApplyAnswer.mock.calls).toEqual([[answer]])
    expect(mockMachineStart.mock.calls).toEqual([[expect.any(Function)]])
    const stream = fakeMediaStream('capture-never-observed')
    act(() => machineCallbacksRef.current.onStream!(stream, { captureId: answer.capture_id, generation: 1, offerId: 1 }))
    expect((screen.getByTestId('browser-live-video') as HTMLVideoElement).srcObject).toBe(stream)
  })

  it('adopts the current answer before a committed boundary without a second offer', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" />)
    connectAndFrame(); mediaAvailable(true)
    act(() => wsCallbacksRef.current!.onVideoHealth({ type: 'browser_video_health', session_id: 's1', state: 'transitioning', ...tabOperand(tabId.a), capture_id: 'capture-test', capture_generation: 1 }))
    const answer = { type: 'browser_webrtc_answer', sdp: 'current-answer', offer_id: 1, capture_id: 'capture-never-observed', capture_generation: 1 } as const
    mockMachineApplyAnswer.mockReturnValueOnce(true)
    act(() => wsCallbacksRef.current!.onWebRTCAnswer!(answer))
    expect(mockMachineApplyAnswer.mock.calls).toEqual([[answer]])
    const stream = fakeMediaStream('changed-capture')
    act(() => machineCallbacksRef.current.onStream!(stream, { captureId: answer.capture_id, generation: 1, offerId: 1 }))
    expect((screen.getByTestId('browser-live-video') as HTMLVideoElement).srcObject).toBe(stream)
    expect(screen.getByTestId('browser-live-waiting-overlay')).toBeInTheDocument()
    act(() => wsCallbacksRef.current!.onVideoHealth({ type: 'browser_video_health', session_id: 's1', state: 'recovered', ...tabOperand(tabId.a), capture_id: answer.capture_id, capture_generation: 1, rtp_timestamp: 101 }))
    expect(mockMachineStart.mock.calls).toEqual([[expect.any(Function)]])
  })

  it('requires a fresh media peer for timestamp-free pictures while the input peer keeps working', () => {
    withNoticeClock(() => {
      render(<BrowserLiveView sessionId="s1" agentId="a1" />)
      connectAndFrame(); mediaAvailable(false); noticeTick(10)
      const original = incoming(1)
      boundary(1, 100)
      presentWithoutRtp(original)
      freshKeys()
      expect(mockMachineStop.mock.calls).toEqual([[]])
      expect(mockMachineStart.mock.calls).toEqual([[expect.any(Function)]])
      noticeTick(2_000)
      expect(original).toHaveAttribute('data-dimmed', 'true')
      const fresh = incoming(2)
      freshKeys()
      expect(fresh).toHaveAttribute('data-dimmed', 'true')
      presentWithoutRtp(fresh)
      expect(fresh).not.toHaveAttribute('data-dimmed')
      freshKeys()
      expect(mockMachineStart.mock.calls).toEqual([[expect.any(Function)]])
    })
  })

  it('requires new picture proof after a same-generation marker changes, without holding input', () => {
    withNoticeClock(() => {
      render(<BrowserLiveView sessionId="s1" agentId="a1" />)
      connectAndFrame(); mediaAvailable(false); noticeTick(10)
      const original = incoming(1)
      boundary(1, 100)
      presentWithoutRtp(original)
      const firstFresh = incoming(2)
      presentWithoutRtp(firstFresh)
      expect(firstFresh).not.toHaveAttribute('data-dimmed')
      mockMachineStart.mockClear()
      boundary(1, 200)
      freshKeys()
      expect(mockMachineStart.mock.calls).toEqual([[expect.any(Function)]])
      noticeTick(2_000)
      expect(firstFresh).toHaveAttribute('data-dimmed', 'true')
      const secondFresh = incoming(3)
      presentWithoutRtp(secondFresh)
      expect(secondFresh).not.toHaveAttribute('data-dimmed')
      freshKeys()
    })
  })

  // The satisfied fresh-viewer requirement must not linger. requiresFreshViewerRef
  // used to stay true forever after one needs-fresh-viewer, so every recovered
  // boundary with a new rtp_timestamp rebuilt the media peer via
  // requestFreshViewerRef — one stop()/start() cycle per recovery event, each
  // re-locking input and leaving a dead stream bound mid-renegotiation. Once
  // the demanded fresh viewer has been authorized, a later boundary that the
  // CURRENT stream can prove by RTP timestamp must keep that stream: no
  // rebuild, input stays dispatchable. (Timestamp-free streams re-arm the
  // requirement on their own — the previous test pins that path.)
  it('keeps the satisfied fresh viewer for a later boundary its own RTP timestamps prove', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" />)
    connectAndFrame()
    const original = incoming(1)
    boundary(1, 100)
    presentWithoutRtp(original)
    expect(mockMachineStop).toHaveBeenCalledTimes(1)
    expect(mockMachineStart).toHaveBeenCalledTimes(1)
    const fresh = incoming(2)
    presentWithoutRtp(fresh)
    typeA()
    expect(mockSendInput.mock.calls).toEqual([[{ kind: 'key_down', ...tabOperand(tabId.a), key: 'a', code: '', key_code: 0, text: 'a', modifiers: 0 }]])
    mockSendInput.mockClear()
    // The fresh viewer now carries real RTP timestamps: a newer boundary on
    // the same generation is provable in place, without another peer.
    act(() => emitBrowserFrame(fresh, { rtpTimestamp: 150, expectedDisplayTime: performance.now() - 1 }))
    boundary(1, 200)
    act(() => emitBrowserFrame(fresh, { rtpTimestamp: 200, expectedDisplayTime: performance.now() - 1 }))
    typeA()
    expect(mockSendInput.mock.calls).toEqual([[{ kind: 'key_down', ...tabOperand(tabId.a), key: 'a', code: '', key_code: 0, text: 'a', modifiers: 0 }]])
    expect(mockMachineStop).toHaveBeenCalledTimes(1)
    expect(mockMachineStart).toHaveBeenCalledTimes(1)
  })

  it('does not let an old fallback peer prove a newer generation while input stays open', () => {
    withNoticeClock(() => {
      render(<BrowserLiveView sessionId="s1" agentId="a1" />)
      connectAndFrame(); mediaAvailable(false); noticeTick(10)
      const original = incoming(1)
      boundary(1, 100)
      presentWithoutRtp(original)
      act(() => wsCallbacksRef.current!.onVideoHealth({ type: 'browser_video_health', session_id: 's1', state: 'transitioning', ...tabOperand(tabId.a), capture_id: 'capture-test', capture_generation: 2 }))
      const old = incoming(2, 1)
      mockMachineStart.mockClear()
      boundary(2, 200)
      presentWithoutRtp(old)
      noticeTick(2_000)
      expect(old).toHaveAttribute('data-dimmed', 'true')
      freshKeys()
      expect(mockMachineStart.mock.calls).toEqual([[expect.any(Function)]])
      const current = incoming(3, 2)
      presentWithoutRtp(current)
      expect(current).not.toHaveAttribute('data-dimmed')
      freshKeys()
    })
  })
})
