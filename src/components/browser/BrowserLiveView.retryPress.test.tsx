// Real-press behaviour of the one Retry button under "The live view isn't
// connected." (#2334): a browser sends a pointerdown to the button, the frame
// around it captures the pointer, and pointerup/click are then delivered to
// the capturing frame — so the button never sees the click. The stand-in
// below gives jsdom that browser pointer-capture behaviour, and a press on
// Retry must still start exactly one new connection attempt, send no input to
// the web page, ask for no control, and leave focus out of the picture text
// field. The controls that must keep working are checked too.
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import type { BrowserConnectionEvent, BrowserPeerIdentity } from '@/lib/browserWebRTC'
import type { BrowserLiveWsCallbacks } from '@/lib/browserLiveWs'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useChatStore, type SessionChatState } from '@/store/chat'
import { emptyHistoryFixture } from '../../../tests/chat-history-paging/empty-history'
import { confirmBrowserFrame } from '../../../tests/browser-live-picture-fixture'
import { installBrowserFrameCallbacks } from './browserFrameTestUtils'
import { RELOAD_REASON } from './browserLiveNotice'

const { mockState } = vi.hoisted(() => ({
  mockState: {
    wsInstances: [] as Array<{
      callbacks: BrowserLiveWsCallbacks | null
      connect: ReturnType<typeof vi.fn>
      sendControl: ReturnType<typeof vi.fn>
      sendInput: ReturnType<typeof vi.fn>
    }>,
    controls: [] as string[],
    dedicatedInputs: [] as Array<Record<string, unknown>>,
    socketInputs: [] as Array<Record<string, unknown>>,
    machineCallbacks: {
      onStream: null as ((stream: MediaStream, identity: BrowserPeerIdentity) => void) | null,
      onConnectionEvent: null as ((event: BrowserConnectionEvent) => void) | null,
    },
    inputOptions: null as { onState?: (state: 'ready' | 'paused' | 'failed', reason?: string) => void } | null,
  },
}))

vi.mock('@/lib/browserLiveWs', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/browserLiveWs')>()
  return {
    ...actual,
    BrowserLiveWsConnection: vi.fn().mockImplementation(
      function (_sessionId: string, _agentId: string, callbacks: BrowserLiveWsCallbacks) {
        const instance = {
          callbacks,
          connect: vi.fn(),
          detach: vi.fn(),
          close: vi.fn(),
          sendInput: vi.fn((input: Record<string, unknown>) => {
            mockState.socketInputs.push(input)
            return true
          }),
          sendControl: vi.fn((action: string) => {
            mockState.controls.push(action)
            return true
          }),
          sendViewport: vi.fn(() => true),
          sendWebRTCOffer: vi.fn(() => true),
          sendInputOffer: vi.fn(() => true),
          sendTabAction: vi.fn(() => true),
          isConnected: true,
        }
        mockState.wsInstances.push(instance)
        return instance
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
          mockState.machineCallbacks.onStream = cb
        },
        onConnectionEvent: (cb: (event: BrowserConnectionEvent) => void) => {
          mockState.machineCallbacks.onConnectionEvent = cb
        },
        onFallback: vi.fn(),
      }
    }),
  }
})

vi.mock('@/lib/browserInputWebRTC', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/browserInputWebRTC')>()
  const { dedicatedInputSessionStub } = await import('./dedicatedInputTestUtils')
  const NegotiatedInput = dedicatedInputSessionStub((input) => {
    mockState.dedicatedInputs.push(input as unknown as Record<string, unknown>)
    return true
  })
  return {
    ...actual,
    BrowserInputWebRTCSession: class extends NegotiatedInput {
      constructor(options: { onState(state: 'ready' | 'paused' | 'failed', reason?: string): void }) {
        super()
        mockState.inputOptions = options
      }
      override start() {
        super.start()
        mockState.inputOptions?.onState?.('ready')
      }
    },
  }
})

import { BrowserLiveView } from './BrowserLiveView'

installBrowserFrameCallbacks()

const P3 = "The live view isn't connected."
const CAPTURE = 'capture-test'
const SIZE = { width: 1280, height: 720 }
const REFUSAL = 'another viewer is driving — only they can release control'
const EXPLAINS = 'live browser view is disabled (tools.browser.live_view_enabled=false)'

type ModeName = 'input is allowed' | 'panel is idle' | 'agent works' | 'watch only is on'
const MODES: ModeName[] = ['input is allowed', 'panel is idle', 'agent works', 'watch only is on']
const ACTIVATIONS = ['mouse press', 'touch press', 'Enter', 'Space'] as const
type Activation = typeof ACTIVATIONS[number]
const ACTIVATION_LABEL: Record<Activation, string> = {
  'mouse press': 'a mouse press on Retry',
  'touch press': 'a touch press on Retry',
  Enter: 'Enter on the focused Retry button',
  Space: 'Space on the focused Retry button',
}

function fakeMediaStream(id: string): MediaStream {
  return { id, getVideoTracks: () => [] } as unknown as MediaStream
}

const tick = (ms: number) => act(() => { vi.advanceTimersByTime(ms) })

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

function latestWs() {
  const ws = mockState.wsInstances.at(-1)
  if (!ws?.callbacks) throw new Error('no live ws connection')
  return ws
}

function currentVideo(): HTMLVideoElement {
  const video = screen.getByTestId('browser-live-video') as HTMLVideoElement
  Object.defineProperties(video, {
    videoWidth: { value: SIZE.width, configurable: true },
    videoHeight: { value: SIZE.height, configurable: true },
  })
  return video
}

function stubFrameRect(frame: Element) {
  vi.spyOn(frame, 'getBoundingClientRect').mockReturnValue({
    left: 0, top: 0, width: SIZE.width, height: SIZE.height,
    right: SIZE.width, bottom: SIZE.height, x: 0, y: 0,
    toJSON() { return {} },
  } as DOMRect)
}

function setMode(mode: ModeName) {
  if (mode === 'agent works') setAgentWorking('s1', true)
  const permission = mode === 'watch only is on' ? { watch_only: true }
    : mode === 'input is allowed' ? { watch_only: false } : {}
  act(() => latestWs().callbacks?.onStatus?.({ type: 'browser_status', state: 'attached', ...permission }))
}

/** The panel attached, with a current picture and ready input, past the
 *  opening clock. Optionally a kept status error has been delivered. */
function openReady(options: { mode?: ModeName; statusError?: { message: string }; canAnnotate?: boolean } = {}) {
  render(<BrowserLiveView sessionId="s1" agentId="a1" canAnnotate={options.canAnnotate} />)
  const ws = mockState.wsInstances[0]
  if (!ws?.callbacks) throw new Error('live ws connection was not created')
  act(() => ws.callbacks?.onConnected?.())
  act(() => ws.callbacks?.onWebRTCState?.({ type: 'browser_webrtc_state', available: true, active: false }))
  act(() => mockState.machineCallbacks.onStream!(fakeMediaStream('stream-1'), {
    captureId: CAPTURE, generation: 1, offerId: 1,
  }))
  const video = currentVideo()
  fireEvent.loadedMetadata(video)
  confirmBrowserFrame(ws.callbacks, video)
  setMode(options.mode ?? 'panel is idle')
  const statusError = options.statusError
  if (statusError) {
    act(() => ws.callbacks?.onStatus?.({
      type: 'browser_status',
      state: 'error',
      message: statusError.message,
    }))
  }
  const frame = screen.getByTestId('browser-live-frame')
  stubFrameRect(frame)
  expect(screen.getByTestId('browser-live-frame').closest('[data-input-mode]')).toHaveAttribute('data-input-state', 'ready')
  tick(16_000)
  expect(screen.queryAllByText(P3), 'no connection message while healthy').toEqual([])
  return { video, frame, ws }
}

function losePicture() {
  act(() => mockState.machineCallbacks.onConnectionEvent?.({ kind: 'unsteady' }))
}

/** Ready panel with the picture lost long enough for P3 and its Retry. */
function openReadyToNotice(mode: ModeName = 'panel is idle', options: { canAnnotate?: boolean } = {}) {
  const ready = openReady({ mode, ...options })
  losePicture()
  tick(15_100)
  expect(screen.getAllByText(P3), 'one connection message after 15 seconds').toHaveLength(1)
  expect(screen.getAllByRole('button', { name: 'Retry' }), 'one Retry').toHaveLength(1)
  const retry = screen.getByTestId('browser-live-retry-overlay') as HTMLElement
  expect(ready.video, 'the previously presented picture is still visible').toBeVisible()
  expect(ready.frame.closest('[data-input-mode]')).toHaveAttribute('data-input-state', 'ready')
  expect(screen.getByRole('textbox', { name: 'Address bar' }).hasAttribute('disabled')).toBe(mode === 'watch only is on')
  if (mode === 'agent works') expect(screen.getByTestId('browser-live-status-chip')).toHaveTextContent(/is browsing/)
  return { ...ready, retry }
}

/** The press did something: one new attempt since `before`, and it was started. */
function expectOneNewAttempt(before: number) {
  expect(mockState.wsInstances.length, 'exactly one new connection attempt').toBe(before + 1)
  expect(mockState.wsInstances.at(-1)!.connect, 'the new connection is started').toHaveBeenCalledTimes(1)
}

// ── Browser pointer capture stand-in ────────────────────────────────────────
// In a browser, setPointerCapture makes every later pointer event of that
// pointer target the capturing element; pointerup and the following click go
// there, and the implicit release fires lostpointercapture. jsdom has neither
// the method nor that retargeting, so this stand-in implements both.
type ProtoMethod = { name: string; descriptor: PropertyDescriptor | undefined }
let pointerCapture = new Map<number, Element>()
let savedMethods: ProtoMethod[] = []

function installPointerCaptureStandIn() {
  pointerCapture = new Map()
  savedMethods = []
  const methods: Array<[string, (this: Element, pointerId: number) => void | boolean]> = [
    ['setPointerCapture', function (this: Element, pointerId: number) { pointerCapture.set(pointerId, this) }],
    ['releasePointerCapture', function (this: Element, pointerId: number) {
      if (pointerCapture.get(pointerId) === this) pointerCapture.delete(pointerId)
    }],
    ['hasPointerCapture', function (this: Element, pointerId: number) {
      return pointerCapture.get(pointerId) === this
    }],
  ]
  for (const [name, value] of methods) {
    savedMethods.push({ name, descriptor: Object.getOwnPropertyDescriptor(Element.prototype, name) })
    Object.defineProperty(Element.prototype, name, { configurable: true, writable: true, value })
  }
}

function restorePointerCaptureStandIn() {
  for (const { name, descriptor } of savedMethods) {
    if (descriptor) Object.defineProperty(Element.prototype, name, descriptor)
    else Reflect.deleteProperty(Element.prototype, name)
  }
  savedMethods = []
  pointerCapture = new Map()
}

function pointerEvent(type: string, pointerId: number, pointerType: 'mouse' | 'touch', clientX = 10, clientY = 10): MouseEvent {
  const event = new MouseEvent(type, {
    bubbles: true, cancelable: true, clientX, clientY, button: 0,
    buttons: type === 'pointerdown' ? 1 : 0,
  })
  Object.defineProperties(event, {
    pointerId: { value: pointerId },
    pointerType: { value: pointerType },
    isPrimary: { value: true },
  })
  return event
}

/** One real press in a browser: pointerdown on the target, pointerup and
 *  click retargeted to the element that captured the pointer (if any), with
 *  lostpointercapture on the implicit release. */
function pressPointer(target: HTMLElement, pointerType: 'mouse' | 'touch') {
  const pointerId = pointerType === 'touch' ? 7 : 1
  const clientX = 10
  const clientY = 10
  const dispatch = (element: Element, event: Event) => act(() => { element.dispatchEvent(event) })
  dispatch(target, pointerEvent('pointerdown', pointerId, pointerType, clientX, clientY))
  const captured = pointerCapture.get(pointerId) ?? target
  dispatch(captured, pointerEvent('pointerup', pointerId, pointerType, clientX, clientY))
  if (pointerCapture.get(pointerId) === captured) {
    pointerCapture.delete(pointerId)
    dispatch(captured, pointerEvent('lostpointercapture', pointerId, pointerType, clientX, clientY))
  }
  dispatch(captured, new MouseEvent('click', { bubbles: true, cancelable: true, clientX, clientY, button: 0, detail: 1 }))
}

/** jsdom does not perform a key's native button activation; send the click
 *  the browser would send only when the key events were not prevented. */
function activateKey(control: HTMLElement, key: 'Enter' | 'Space') {
  control.focus()
  if (key === 'Enter') {
    const down = fireEvent.keyDown(control, { key: 'Enter', code: 'Enter' })
    if (down) fireEvent.click(control, { detail: 0 })
    fireEvent.keyUp(control, { key: 'Enter', code: 'Enter' })
  } else {
    const down = fireEvent.keyDown(control, { key: ' ', code: 'Space' })
    const up = fireEvent.keyUp(control, { key: ' ', code: 'Space' })
    if (down && up) fireEvent.click(control, { detail: 0 })
  }
}

function activateRetry(retry: HTMLElement, activation: Activation) {
  if (activation === 'mouse press') pressPointer(retry, 'mouse')
  else if (activation === 'touch press') pressPointer(retry, 'touch')
  else activateKey(retry, activation)
}

const initialChatState = useChatStore.getState()

beforeEach(() => {
  vi.useFakeTimers()
  vi.clearAllMocks()
  installPointerCaptureStandIn()
  mockState.wsInstances.length = 0
  mockState.controls.length = 0
  mockState.dedicatedInputs.length = 0
  mockState.socketInputs.length = 0
  mockState.machineCallbacks.onStream = null
  mockState.machineCallbacks.onConnectionEvent = null
  mockState.inputOptions = null
  useChatStore.setState({ sessionsById: {} }, false)
})

afterEach(() => {
  cleanup()
  restorePointerCaptureStandIn()
  vi.restoreAllMocks()
  vi.useRealTimers()
  useChatStore.setState(initialChatState, true)
})

describe('BrowserLiveView — a real press on Retry starts one new connection attempt (#2334)', () => {
  for (const mode of MODES) {
    for (const activation of ACTIVATIONS) {
      it(`starts exactly one new connection attempt on ${ACTIVATION_LABEL[activation]} while the ${mode}`, () => {
        const { retry } = openReadyToNotice(mode)
        const before = mockState.wsInstances.length
        expect(before, 'one opening connection attempt').toBe(1)
        act(() => { activateRetry(retry, activation) })
        expect(mockState.wsInstances.length, 'exactly one new connection attempt').toBe(before + 1)
        expect(mockState.wsInstances.at(-1)!.connect, 'the new connection is started').toHaveBeenCalledTimes(1)
        tick(2_000)
        expect(mockState.wsInstances.length, 'still exactly one new connection attempt').toBe(before + 1)
      })
    }
  }
})

describe('BrowserLiveView — a press on Retry sends no input and asks for no control (#2334)', () => {
  for (const mode of MODES) {
    for (const pointerType of ['mouse', 'touch'] as const) {
      it(`a ${pointerType} press on Retry sends no input, takes no control, and leaves focus out of the picture text field while the ${mode}`, () => {
        const { retry } = openReadyToNotice(mode)
        const before = mockState.wsInstances.length
        act(() => { pressPointer(retry, pointerType) })
        expect(mockState.dedicatedInputs, 'no input sent to the web page').toEqual([])
        expect(mockState.socketInputs, 'no input sent over the socket').toEqual([])
        expect(mockState.controls.filter((action) => action === 'take'), 'does not take control').toEqual([])
        expect(document.activeElement?.getAttribute('aria-label'), 'focus stays out of the picture text field')
          .not.toBe('Remote browser text input')
        expectOneNewAttempt(before)
      })
    }
  }

  for (const key of ['Enter', 'Space'] as const) {
    it(`a ${key} press on the focused Retry sends no input, takes no control, and leaves focus out of the picture text field`, () => {
      const { retry } = openReadyToNotice('panel is idle')
      const before = mockState.wsInstances.length
      act(() => { activateKey(retry, key) })
      expect(mockState.dedicatedInputs, 'no input sent to the web page').toEqual([])
      expect(mockState.socketInputs, 'no input sent over the socket').toEqual([])
      expect(mockState.controls.filter((action) => action === 'take'), 'does not take control').toEqual([])
      expect(document.activeElement?.getAttribute('aria-label'), 'focus stays out of the picture text field')
        .not.toBe('Remote browser text input')
      expectOneNewAttempt(before)
    })
  }
})

describe('BrowserLiveView — controls that keep working beside Retry (#2334)', () => {
  it('a press on the dimmed picture beside the Retry button still goes to the page', () => {
    const { frame, video } = openReadyToNotice('panel is idle')
    expect(video, 'the lost picture is dimmed').toHaveAttribute('data-dimmed', 'true')
    const dispatch = (event: Event) => act(() => { frame.dispatchEvent(event) })
    dispatch(pointerEvent('pointerdown', 1, 'mouse', 100, 100))
    dispatch(pointerEvent('pointerup', 1, 'mouse', 100, 100))
    expect(mockState.dedicatedInputs).toEqual(expect.arrayContaining([
      expect.objectContaining({ kind: 'mouse_down', x: 100, y: 100 }),
      expect.objectContaining({ kind: 'mouse_up', x: 100, y: 100 }),
    ]))
  })

  it('Escape with the focus on Retry stays on the local Retry button without page input', () => {
    const { retry } = openReadyToNotice('input is allowed')
    retry.focus()
    expect(document.activeElement).toBe(retry)
    fireEvent.keyDown(retry, { key: 'Escape', code: 'Escape', keyCode: 27 })
    expect(mockState.controls, 'Escape sends no control frame').toEqual([])
    expect(mockState.dedicatedInputs, 'Escape does not reach the page from Retry').toEqual([])
    expect(document.activeElement, 'focus remains on Retry').toBe(retry)
    expect(mockState.wsInstances.length, 'Escape does not start a new connection attempt').toBe(1)
  })

  it.each([
    { watchOnly: false, destination: 'the address bar' },
    { watchOnly: true, destination: 'the first enabled header button' },
  ])('F6 from Retry focuses $destination without sending a control frame', ({ watchOnly }) => {
    const { frame, retry } = openReadyToNotice('input is allowed', { canAnnotate: true })
    const heldKey = { key: 'ArrowLeft', code: 'ArrowLeft', keyCode: 37 }
    act(() => { frame.dispatchEvent(pointerEvent('pointerdown', 1, 'mouse', 100, 100)) })
    fireEvent.keyDown(frame, heldKey)
    act(() => { retry.focus() })
    expect(retry, 'F6 starts on the Retry button').toHaveFocus()

    const presses = [
      expect.objectContaining({ kind: 'mouse_down', x: 100, y: 100 }),
      expect.objectContaining({ kind: 'key_down', key: 'ArrowLeft', code: 'ArrowLeft' }),
    ]
    expect(mockState.dedicatedInputs, 'both presses are still held on Retry').toEqual(presses)

    const address = screen.getByRole('textbox', { name: 'Address bar' })
    let focusAfterF6 = address
    if (watchOnly) {
      // Becoming watch-only releases the held inputs; F6 must not release them again.
      setMode('watch only is on')
      expect(address).toBeDisabled()
      expect(screen.getByRole('button', { name: 'Go back' })).toBeDisabled()
      focusAfterF6 = screen.getByRole('button', { name: 'Annotate a region' })
      expect(focusAfterF6).toBeEnabled()
      expect(screen.getByRole('button', { name: 'Unmute audio' })).toBeEnabled()
    } else {
      expect(address).toBeEnabled()
    }

    const f6 = { key: 'F6', code: 'F6', keyCode: 117 }
    fireEvent.keyDown(retry, f6)
    expect(focusAfterF6, 'F6 moves focus out of the picture').toHaveFocus()
    fireEvent.keyUp(focusAfterF6, f6)
    expect(mockState.dedicatedInputs, 'each held press is released once and F6 does not reach the page').toEqual([
      ...presses,
      expect.objectContaining({ kind: 'mouse_up', x: 100, y: 100 }),
      expect.objectContaining({ kind: 'key_up', key: 'ArrowLeft', code: 'ArrowLeft' }),
    ])
    expect(mockState.socketInputs, 'F6 sends no socket input').toEqual([])
    expect(mockState.controls, 'F6 sends no control frame').toEqual([])
  })

  it('a held key is released when Retry is pressed', () => {
    const { frame, retry } = openReadyToNotice('input is allowed')
    fireEvent.keyDown(frame, { key: 'ArrowLeft', code: 'ArrowLeft', keyCode: 37 })
    expect(mockState.dedicatedInputs).toEqual(expect.arrayContaining([
      expect.objectContaining({ kind: 'key_down', key: 'ArrowLeft', code: 'ArrowLeft' }),
    ]))
    act(() => { pressPointer(retry, 'mouse') })
    const releases = mockState.dedicatedInputs.filter((input) => input.kind === 'key_up' && input.key === 'ArrowLeft')
    expect(releases, 'the held key is released once').toHaveLength(1)
    expect(releases[0]).toMatchObject({ kind: 'key_up', key: 'ArrowLeft', code: 'ArrowLeft' })
  })

  it('a key held in the page is released once on the Tab that leaves for Retry, and nothing more is sent from Retry', () => {
    const { frame, retry } = openReadyToNotice('input is allowed')
    act(() => { frame.focus() })
    const textField = screen.getByLabelText('Remote browser text input')
    expect(document.activeElement, 'the picture takes the typing').toBe(textField)
    const key = { key: 'ArrowLeft', code: 'ArrowLeft', keyCode: 37 }
    const releases = () => mockState.dedicatedInputs.filter((input) => input.kind === 'key_up' && input.key === 'ArrowLeft')
    fireEvent.keyDown(textField, key)
    expect(mockState.dedicatedInputs).toEqual(expect.arrayContaining([
      expect.objectContaining({ kind: 'key_down', key: 'ArrowLeft', code: 'ArrowLeft' }),
    ]))
    expect(releases(), 'the key is still held').toEqual([])
    const tab = { key: 'Tab', code: 'Tab', keyCode: 9 }
    const tabNotCancelled = fireEvent.keyDown(textField, tab)
    expect(releases(), 'released once on the Tab press').toHaveLength(1)
    expect(mockState.dedicatedInputs.filter((input) => input.key === 'Tab'), 'the Tab is not sent to the page').toEqual([])
    expect(tabNotCancelled, 'the browser may move the focus on Tab').toBe(true)
    const sent = mockState.dedicatedInputs.length
    // jsdom does not move the focus on Tab itself, so do what the browser does.
    act(() => { retry.focus() })
    expect(document.activeElement, 'the focus is on Retry').toBe(retry)
    fireEvent.keyUp(retry, tab)
    fireEvent.keyUp(retry, key)
    expect(mockState.dedicatedInputs, 'the focus move and the key-ups on Retry send nothing more').toHaveLength(sent)
    expect(mockState.socketInputs, 'nothing over the socket').toEqual([])
  })
})

describe('BrowserLiveView — the second viewer refusal and an explaining error (#2334)', () => {
  it('shows the lost-picture message first with one Retry after 15 seconds for the second viewer, and Retry starts one new connection without asking for control', () => {
    openReady({ statusError: { message: REFUSAL } })
    expect(screen.getByText(REFUSAL), 'the refusal is shown while the picture works').toBeVisible()
    losePicture()
    tick(14_900)
    expect(screen.queryAllByText(P3), 'no lost-picture message at 14.9 seconds').toEqual([])
    expect(screen.getByText(REFUSAL), 'the refusal is still shown at 14.9 seconds').toBeVisible()
    tick(200)
    const p3 = screen.queryAllByText(P3)
    expect(p3, 'one lost-picture message at 15.1 seconds').toHaveLength(1)
    const refusal = screen.getByText(REFUSAL)
    expect(refusal, 'the refusal may stand as well').toBeVisible()
    expect(
      p3[0].compareDocumentPosition(refusal) & Node.DOCUMENT_POSITION_FOLLOWING,
      'the lost-picture message comes first, before the refusal',
    ).toBeTruthy()
    expect(screen.getAllByRole('button', { name: 'Retry' }), 'exactly one Retry').toHaveLength(1)
    const retry = screen.getByTestId('browser-live-retry-overlay') as HTMLElement
    const before = mockState.wsInstances.length
    act(() => { pressPointer(retry, 'mouse') })
    expect(mockState.wsInstances.length, 'pressing Retry starts exactly one new connection attempt').toBe(before + 1)
    expect(mockState.wsInstances.at(-1)!.connect, 'the new connection is started').toHaveBeenCalledTimes(1)
    expect(mockState.controls.filter((action) => action === 'take'), 'does not ask for control').toEqual([])
  })

  it('keeps an error that explains why there is no picture in front when the picture is lost', () => {
    openReady({ statusError: { message: EXPLAINS } })
    expect(screen.getByText(EXPLAINS), 'the explaining error is shown while the picture works').toBeVisible()
    losePicture()
    tick(14_900)
    expect(screen.getByText(EXPLAINS), 'the explaining error stays shown at 14.9 seconds').toBeVisible()
    expect(screen.queryAllByText(P3), 'no lost-picture message at 14.9 seconds').toEqual([])
    tick(200)
    expect(screen.getAllByText(EXPLAINS), 'the explaining error is shown once at 15.1 seconds').toHaveLength(1)
    expect(screen.getByText(EXPLAINS), 'the explaining error stays visible at 15.1 seconds').toBeVisible()
    expect(screen.queryAllByText(P3), 'the explaining error keeps the lost-picture message out').toEqual([])
    expect(screen.queryAllByRole('button', { name: 'Retry' }), 'no Retry beside the explaining error').toEqual([])
  })
})

// ── Keyboard: leaving Retry with Tab ────────────────────────────────────────
// jsdom has no Tab order, so only what it can prove is checked here: a Tab or
// Shift+Tab on the focused Retry is left to the browser (not cancelled, so the
// focus can move) and nothing is sent to the web page. The focus walk itself is
// checked in a real browser (tests/browser-acceptance/retry-press.spec.ts).
const TAB = { key: 'Tab', code: 'Tab', keyCode: 9 } as const

describe('BrowserLiveView — Tab on the Retry button stays with the person (#2334)', () => {
  for (const shiftKey of [false, true]) {
    const label = shiftKey ? 'Shift+Tab' : 'Tab'
    it(`${label} on the focused Retry is not cancelled and sends nothing to the web page`, () => {
      const { retry } = openReadyToNotice('input is allowed')
      act(() => { retry.focus() })
      expect(document.activeElement, 'Retry has the focus').toBe(retry)
      const notCancelled = fireEvent.keyDown(retry, { ...TAB, shiftKey })
      fireEvent.keyUp(retry, { ...TAB, shiftKey })
      expect(mockState.dedicatedInputs, 'no key sent to the web page').toEqual([])
      expect(mockState.socketInputs, 'no key sent over the socket').toEqual([])
      expect(notCancelled, `the browser may move the focus on ${label}`).toBe(true)
    })
  }

  it('Tab typed into the picture still goes to the page as key down and key up while no Retry is shown', () => {
    const { frame } = openReady({ mode: 'input is allowed' })
    expect(screen.queryByRole('button', { name: 'Retry' }), 'no Retry').toBeNull()
    act(() => { frame.focus() })
    const textField = screen.getByLabelText('Remote browser text input')
    expect(document.activeElement, 'the picture takes the typing').toBe(textField)
    const notCancelled = fireEvent.keyDown(textField, TAB)
    fireEvent.keyUp(textField, TAB)
    expect(notCancelled, 'the panel keeps the Tab for the page').toBe(false)
    expect(mockState.dedicatedInputs.filter((input) => input.key === 'Tab').map((input) => input.kind))
      .toEqual(['key_down', 'key_up'])
  })
})

// ── Second viewer before any picture ────────────────────────────────────────
/** Opened and connected, with no video stream and so no picture yet. */
function openWithoutPicture() {
  render(<BrowserLiveView sessionId="s1" agentId="a1" />)
  const ws = mockState.wsInstances[0]
  if (!ws?.callbacks) throw new Error('live ws connection was not created')
  act(() => ws.callbacks?.onConnected?.())
  act(() => ws.callbacks?.onWebRTCState?.({ type: 'browser_webrtc_state', available: true, active: false }))
  expect(screen.queryByTestId('browser-live-video'), 'no stream is attached').toBeNull()
  return { ws }
}

function refuseSecondViewer() {
  act(() => latestWs().callbacks?.onStatus?.({
    type: 'browser_status', state: 'error', message: REFUSAL,
  }))
}

function expectRefusalAndLostMessageOnce() {
  const refusal = screen.queryAllByText(REFUSAL)
  const lost = screen.queryAllByText(P3)
  expect(refusal, 'the refusal, exactly once').toHaveLength(1)
  expect(lost, 'the not-connected message, exactly once').toHaveLength(1)
  expect(refusal[0]).toBeVisible()
  expect(lost[0]).toBeVisible()
  expect(screen.getAllByRole('button', { name: 'Retry' }), 'exactly one Retry').toHaveLength(1)
}

describe('BrowserLiveView — second viewer before the first picture (#2334)', () => {
  it('shows the refusal and, 15 seconds after opening, the not-connected message when the refusal arrived first', () => {
    openWithoutPicture()
    refuseSecondViewer()
    tick(14_900)
    expect(screen.queryAllByText(P3), 'no not-connected message at 14.9 seconds').toEqual([])
    expect(screen.getByText(REFUSAL)).toBeVisible()
    tick(200)
    expectRefusalAndLostMessageOnce()
  })

  it('shows both when the refusal arrives after the not-connected message', () => {
    openWithoutPicture()
    tick(15_100)
    expect(screen.queryAllByText(P3), 'the not-connected message 15 seconds after opening').toHaveLength(1)
    refuseSecondViewer()
    expectRefusalAndLostMessageOnce()
  })
})

const OPENING_NOTICE = 'Connecting to the live browser…'
const WAITING_OVERLAY = 'browser-live-waiting-overlay'

function attachStreamBeforeFirstPicture() {
  const onStream = mockState.machineCallbacks.onStream
  if (!onStream) throw new Error('no live video stream callback')
  act(() => onStream(fakeMediaStream('stream-1'), { captureId: CAPTURE, generation: 1, offerId: 1 }))
  const video = currentVideo()
  fireEvent.loadedMetadata(video)
  return video
}

function expectRefusalInLineBelow(anchor: HTMLElement, stage: string) {
  const refusal = screen.getByText(REFUSAL)
  expect(refusal, `${stage}: the one refusal is visible`).toBeVisible()
  expect(screen.getByRole('alert'), `${stage}: the refusal is in the status line`).toContainElement(refusal)
  expect(anchor, `${stage}: the refusal is not inside the main display`).not.toContainElement(refusal)
  expect(
    anchor.compareDocumentPosition(refusal) & Node.DOCUMENT_POSITION_FOLLOWING,
    `${stage}: the status line follows the main display`,
  ).toBe(Node.DOCUMENT_POSITION_FOLLOWING)
}

describe('BrowserLiveView — opening overlay and status line (#2334)', () => {
  it('keeps the refusal below the connecting overlay without Retry, and keeps the refusal after the first picture', () => {
    const { ws } = openWithoutPicture()
    refuseSecondViewer()
    const opening = screen.getByText(OPENING_NOTICE)
    expect(opening, 'connecting as soon as the refusal arrives').toBeVisible()
    expect(screen.queryAllByRole('button', { name: /^Retry\b/ }), 'no Retry as soon as the refusal arrives').toEqual([])
    expectRefusalInLineBelow(opening, 'when the refusal arrives')

    const video = attachStreamBeforeFirstPicture()
    const overlay = screen.getByTestId(WAITING_OVERLAY)
    expect(within(overlay).getByText(OPENING_NOTICE), 'still connecting without a presented picture').toBeVisible()
    expect(screen.queryAllByRole('button', { name: /^Retry\b/ }), 'no Retry anywhere before the first picture').toEqual([])
    expectRefusalInLineBelow(overlay, 'before the first picture')

    confirmBrowserFrame(ws.callbacks, video)

    expect(screen.queryByTestId(WAITING_OVERLAY), 'the first picture removes the overlay').not.toBeInTheDocument()
    expect(screen.queryByText(OPENING_NOTICE), 'the connecting text is gone').not.toBeInTheDocument()
    expect(video, 'the first picture is visible').toBeVisible()
    expectRefusalInLineBelow(video, 'after the first picture')
  })

  it('puts the not-connected message and the only Retry in the overlay at 15 seconds, with the refusal below', () => {
    const openingDeadlineMs = 15_000
    const refusalAtMs = 1_000
    openWithoutPicture()
    tick(refusalAtMs)
    refuseSecondViewer()
    attachStreamBeforeFirstPicture()
    tick(openingDeadlineMs - refusalAtMs - 1)
    const beforeDeadline = screen.getByTestId(WAITING_OVERLAY)
    expect(within(beforeDeadline).getByText(OPENING_NOTICE), 'still connecting just before the deadline').toBeVisible()
    expect(screen.queryAllByText(P3), 'no not-connected message before the deadline').toEqual([])
    expect(screen.queryAllByRole('button', { name: /^Retry\b/ }), 'no Retry before the deadline').toEqual([])
    tick(1)

    const overlay = screen.getByTestId(WAITING_OVERLAY)
    const message = screen.getByText(P3)
    const retry = within(overlay).getByRole('button', { name: 'Retry' })
    expect(overlay, 'the one not-connected message is in the overlay').toContainElement(message)
    expect(message, 'the not-connected message is visible').toBeVisible()
    expect(screen.getAllByRole('button', { name: /^Retry\b/ }), 'only the overlay Retry').toEqual([retry])
    expect(screen.queryByText(OPENING_NOTICE), 'no connecting text at the deadline').not.toBeInTheDocument()
    expectRefusalInLineBelow(overlay, 'at the deadline')
  })

  it('immediately replaces the connecting text with an explaining status error and one Retry in the overlay', () => {
    const { ws } = openWithoutPicture()
    attachStreamBeforeFirstPicture()
    expect(within(screen.getByTestId(WAITING_OVERLAY)).getByText(OPENING_NOTICE), 'connecting before the error').toBeVisible()

    act(() => ws.callbacks?.onStatus?.({ type: 'browser_status', state: 'error', message: EXPLAINS }))

    const overlay = screen.getByTestId(WAITING_OVERLAY)
    const message = screen.getByText(EXPLAINS)
    const retry = within(overlay).getByRole('button', { name: 'Retry' })
    expect(overlay, 'the explaining error is in the overlay without waiting for the deadline').toContainElement(message)
    expect(message, 'the error is visible immediately').toBeVisible()
    expect(screen.getAllByRole('button', { name: /^Retry\b/ }), 'only the overlay Retry').toEqual([retry])
    expect(screen.queryByText(OPENING_NOTICE), 'the error replaces the connecting text').not.toBeInTheDocument()
  })
})

describe('BrowserLiveView — status errors during opening (#2334)', () => {
  it('shows the explaining status error and one Retry in the middle before any stream attaches', () => {
    const { ws } = openWithoutPicture()
    expect(screen.getByText(OPENING_NOTICE), 'connecting before the error').toBeVisible()

    act(() => ws.callbacks?.onStatus?.({ type: 'browser_status', state: 'error', message: EXPLAINS }))

    const message = screen.getByText(EXPLAINS)
    expect(message, 'the exact error is visible without a stream').toBeVisible()
    const retry = screen.getByTestId('browser-live-retry')
    const middle = retry.closest('[role="status"]')
    expect(middle, 'the error is in the middle with Retry, not just in the line below').toContainElement(message)
    expect(screen.getAllByRole('button', { name: /^Retry\b/ }), 'exactly one Retry, in the middle').toEqual([retry])
    expect(screen.queryByText(OPENING_NOTICE), 'the connecting text is gone').not.toBeInTheDocument()
    expect(screen.queryByTestId('browser-live-video'), 'the error did not wait for a stream').not.toBeInTheDocument()
  })

  it('keeps the reload notice in the middle and puts a later refusal only in the line below', () => {
    const { ws } = openWithoutPicture()
    act(() => ws.callbacks?.onInputState?.({
      type: 'browser_input_state', session_id: 's1', input_epoch: 1, control_epoch: 0, offer_id: 1,
      state: 'failed', reason: RELOAD_REASON,
    }))
    expect(screen.getByText(RELOAD_REASON), 'reload notice before the stream attaches').toBeVisible()
    attachStreamBeforeFirstPicture()
    expect(within(screen.getByTestId(WAITING_OVERLAY)).getByText(RELOAD_REASON), 'reload notice before the refusal and the first picture').toBeVisible()

    refuseSecondViewer()

    const overlay = screen.getByTestId(WAITING_OVERLAY)
    const reload = screen.getByText(RELOAD_REASON)
    expect(overlay, 'the reload notice stays in the middle after the refusal').toContainElement(reload)
    expect(reload, 'the reload notice stays visible').toBeVisible()
    expectRefusalInLineBelow(overlay, 'while the reload notice is up')
    expect(within(overlay).queryAllByRole('button', { name: /^Retry\b/ }), 'no Retry in the reload overlay').toEqual([])
  })
})
