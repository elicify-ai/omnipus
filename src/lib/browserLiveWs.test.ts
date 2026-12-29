import { tabFixture, tabId, tabOperand } from '../../tests/browser-live-tab-operand'
/**
 * browserLiveWs.test.ts — BrowserLiveWsConnection tests (ADR-038 D1/D5, ADR-044,
 * ADR-047).
 *
 * Covers: connect → browser_attach handshake (auth rides the same-origin
 * omnipus-session HttpOnly cookie — no client-sent auth frame, no JS-readable
 * token per ADR-044), frame parse/dispatch (browser_status / browser_tabs /
 * browser_webrtc_answer / browser_webrtc_state / error — NOT
 * browser_screencast, the JPEG-fallback wire frame this socket no longer
 * handles at all, see ADR-047), sendInput/sendControl/detach wire shapes,
 * a close-code 1008 forcing the sign-out with no error message (FR-084,
 * signed-in-browsers-spec line 553) and no reconnect, and bounded reconnect
 * on unexpected close.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { BrowserControlFrame } from '@/lib/api/generated/ws-schemas'
import {
  BrowserLiveWsConnection,
  parseBrowserFrame,
  getBrowserFrameDropCount,
  translateBrowserErrorMessage,
  isBrowserDisabledStatus,
} from './browserLiveWs'

// ── Mock WebSocket ─────────────────────────────────────────────────────────────

let lastWsInstance: {
  onopen: (() => void) | null
  onmessage: ((ev: { data: string }) => void) | null
  onclose: ((ev: { code: number; reason: string }) => void) | null
  onerror: (() => void) | null
  send: ReturnType<typeof vi.fn>
  close: ReturnType<typeof vi.fn>
  readyState: number
}

const MockWebSocket = vi.fn(function () {
  // Returning an object explicitly from a constructor function makes `new
  // MockWebSocket()` yield THIS object instead of the implicit `this` —
  // avoids aliasing `this` to a local variable (no-this-alias) while still
  // giving the test a handle on the instance the app code just created.
  const instance = {
    onopen: null as (() => void) | null,
    onmessage: null as ((ev: { data: string }) => void) | null,
    onclose: null as ((ev: { code: number; reason: string }) => void) | null,
    onerror: null as (() => void) | null,
    send: vi.fn(),
    close: vi.fn(),
    readyState: 1, // OPEN
  }
  lastWsInstance = instance
  return instance
}) as unknown as typeof WebSocket & {
  OPEN: number
  CLOSED: number
  mockClear: () => void
  mock: { calls: unknown[][] }
}

MockWebSocket.OPEN = 1
MockWebSocket.CLOSED = 3

function makeCallbacks() {
  return {
    onStatus: vi.fn(),
    onTabs: vi.fn(),
    onWebRTCAnswer: vi.fn(),
    onWebRTCState: vi.fn(),
    onVideoHealth: vi.fn(),
    onError: vi.fn(),
    onConnected: vi.fn(),
    onDisconnected: vi.fn(),
  }
}

function openSocket() {
  lastWsInstance.onopen?.()
}

function sentFrames(): unknown[] {
  return lastWsInstance.send.mock.calls.map((call) => JSON.parse(call[0] as string) as unknown)
}

beforeEach(() => {
  MockWebSocket.mockClear()
  vi.stubGlobal('WebSocket', MockWebSocket)
  // No storage stubs: post-ADR-044 the client reads no token from
  // session/localStorage — auth rides the omnipus-session cookie on the
  // WS handshake, so the connection never touches web storage.
  vi.useFakeTimers()
})

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe('BrowserLiveWsConnection — connect handshake', () => {
  it('sends only browser_attach on open (cookie auth — no client-sent auth frame)', () => {
    const conn = new BrowserLiveWsConnection('sess-1', 'agent-1', makeCallbacks())
    conn.connect()
    openSocket()

    const frames = sentFrames()
    expect(frames).toEqual([
      { type: 'browser_attach', session_id: 'sess-1', agent_id: 'agent-1', input_mode: 'dedicated' },
    ])
  })

  it('calls onConnected after the handshake is sent', () => {
    const callbacks = makeCallbacks()
    const conn = new BrowserLiveWsConnection('sess-1', 'agent-1', callbacks)
    conn.connect()
    openSocket()
    expect(callbacks.onConnected).toHaveBeenCalledTimes(1)
  })

  it('attaches without error even with no JS token present (auth rides the omnipus-session cookie)', () => {
    // ADR-044: the client no longer reads or sends any token — the browser
    // attaches the same-origin HttpOnly cookie on the handshake automatically.
    // Missing web storage must therefore NOT block the attach.
    const callbacks = makeCallbacks()
    const conn = new BrowserLiveWsConnection('sess-1', 'agent-1', callbacks)
    conn.connect()
    openSocket()

    expect(sentFrames()).toEqual([
      { type: 'browser_attach', session_id: 'sess-1', agent_id: 'agent-1', input_mode: 'dedicated' },
    ])
    expect(callbacks.onError).not.toHaveBeenCalled()
    expect(lastWsInstance.close).not.toHaveBeenCalled()
  })
})

describe('BrowserLiveWsConnection — inbound frame dispatch', () => {
  // ADR-047 — the JPEG screencast fallback was removed outright: this socket
  // no longer recognizes browser_screencast at all, even a well-formed one —
  // it is dropped exactly like any other frame type this socket doesn't
  // understand (see the "chat-only frame type" coverage further down and the
  // parseBrowserFrame describe block below).
  it('drops a browser_screencast frame — no longer a recognized type on this socket', () => {
    const callbacks = makeCallbacks()
    const conn = new BrowserLiveWsConnection('sess-1', 'agent-1', callbacks)
    conn.connect()
    openSocket()

    const frame = {
      type: 'browser_screencast',
      session_id: 'sess-1',
      seq: 1,
      data: 'base64jpeg',
      width: 1280,
      height: 720,
    }
    lastWsInstance.onmessage?.({ data: JSON.stringify(frame) })

    expect(callbacks.onStatus).not.toHaveBeenCalled()
    expect(callbacks.onTabs).not.toHaveBeenCalled()
  })

  it('routes a browser_status frame to onStatus', () => {
    const callbacks = makeCallbacks()
    const conn = new BrowserLiveWsConnection('sess-1', 'agent-1', callbacks)
    conn.connect()
    openSocket()

    const frame = { type: 'browser_status', state: 'attached', watch_only: true }
    lastWsInstance.onmessage?.({ data: JSON.stringify(frame) })

    expect(callbacks.onStatus).toHaveBeenCalledWith(frame)
  })

  it('routes a server error frame to onError with its message', () => {
    const callbacks = makeCallbacks()
    const conn = new BrowserLiveWsConnection('sess-1', 'agent-1', callbacks)
    conn.connect()
    openSocket()
    callbacks.onError.mockClear() // clear any handshake-path calls

    lastWsInstance.onmessage?.({ data: JSON.stringify({ type: 'error', message: 'session not found' }) })

    expect(callbacks.onError).toHaveBeenCalledWith('session not found')
  })

  // D5 fix ("Site 2"): this was an UNCONDITIONAL raw pass-through of the
  // server ErrorFrame.message (protocol-internal Go strings), unlike Site 1
  // (BrowserLiveView's onStatus), which already translated known cases.
  // Dispatching a synthetic error frame here must now route through the
  // same translation as browser_status error frames.
  it('D5: translates a protocol-internal ErrorFrame message before calling onError, instead of passing it through raw', () => {
    const callbacks = makeCallbacks()
    const conn = new BrowserLiveWsConnection('sess-1', 'agent-1', callbacks)
    conn.connect()
    openSocket()
    callbacks.onError.mockClear()

    lastWsInstance.onmessage?.({
      data: JSON.stringify({ type: 'error', message: 'browser_control: attach before requesting control' }),
    })

    expect(callbacks.onError).toHaveBeenCalledWith("The live browser isn't connected. Reopen the panel.")
    expect(callbacks.onError).not.toHaveBeenCalledWith(
      expect.stringContaining('browser_control:'),
    )
  })

  it('drops a malformed frame silently (no callback fires)', () => {
    const callbacks = makeCallbacks()
    const conn = new BrowserLiveWsConnection('sess-1', 'agent-1', callbacks)
    conn.connect()
    openSocket()
    callbacks.onError.mockClear()

    lastWsInstance.onmessage?.({ data: 'not json' })
    lastWsInstance.onmessage?.({ data: JSON.stringify({ type: 'browser_status' /* missing required state */ }) })

    expect(callbacks.onStatus).not.toHaveBeenCalled()
    expect(callbacks.onError).not.toHaveBeenCalled()
  })

  it('routes a browser_tabs frame to onTabs', () => {
    const callbacks = makeCallbacks()
    const conn = new BrowserLiveWsConnection('sess-1', 'agent-1', callbacks)
    conn.connect()
    openSocket()

    const frame = {
      type: 'browser_tabs',
      session_id: 'sess-1',
      active_index: 1,
      tabs: [
        tabFixture(tabId.a, { title: 'First tab', url: 'https://example.com', active: false }),
        tabFixture(tabId.b, { title: 'Second tab', url: 'https://example.org', active: true }),
      ],
    }
    lastWsInstance.onmessage?.({ data: JSON.stringify(frame) })

    expect(callbacks.onTabs).toHaveBeenCalledWith(frame)
    expect(callbacks.onStatus).not.toHaveBeenCalled()
  })

  it('routes a browser_webrtc_answer frame to onWebRTCAnswer', () => {
    const callbacks = makeCallbacks()
    const conn = new BrowserLiveWsConnection('sess-1', 'agent-1', callbacks)
    conn.connect()
    openSocket()

    const frame = { type: 'browser_webrtc_answer', session_id: 'sess-1', sdp: 'v=0...' }
    lastWsInstance.onmessage?.({ data: JSON.stringify(frame) })

    expect(callbacks.onWebRTCAnswer).toHaveBeenCalledWith(frame)
    expect(callbacks.onWebRTCState).not.toHaveBeenCalled()
  })

  it('routes a browser_webrtc_state frame to onWebRTCState', () => {
    const callbacks = makeCallbacks()
    const conn = new BrowserLiveWsConnection('sess-1', 'agent-1', callbacks)
    conn.connect()
    openSocket()

    const frame = { type: 'browser_webrtc_state', available: true, active: true }
    lastWsInstance.onmessage?.({ data: JSON.stringify(frame) })

    expect(callbacks.onWebRTCState).toHaveBeenCalledWith(frame)
    expect(callbacks.onWebRTCAnswer).not.toHaveBeenCalled()
  })

  it('routes a browser_webrtc_state{available:false, reason} frame to onWebRTCState verbatim', () => {
    const callbacks = makeCallbacks()
    const conn = new BrowserLiveWsConnection('sess-1', 'agent-1', callbacks)
    conn.connect()
    openSocket()

    const frame = { type: 'browser_webrtc_state', available: false, reason: 'lite_build' }
    lastWsInstance.onmessage?.({ data: JSON.stringify(frame) })

    expect(callbacks.onWebRTCState).toHaveBeenCalledWith(frame)
  })

  it('drops a chat-only frame type (e.g. done) — not relevant to this socket', () => {
    const callbacks = makeCallbacks()
    const conn = new BrowserLiveWsConnection('sess-1', 'agent-1', callbacks)
    conn.connect()
    openSocket()

    lastWsInstance.onmessage?.({ data: JSON.stringify({ type: 'done', session_id: 'sess-1' }) })

    expect(callbacks.onStatus).not.toHaveBeenCalled()
  })
})

describe('BrowserLiveWsConnection — outbound sends', () => {
  it.each(['mouse_move', 'mouse_down', 'mouse_up', 'key_down', 'key_up', 'text', 'wheel'] as const)('refuses %s on the signaling socket even without input options', (kind) => {
    const conn = new BrowserLiveWsConnection('sess-1', 'agent-1', makeCallbacks())
    conn.connect()
    openSocket()
    lastWsInstance.send.mockClear()
    expect(conn.sendInput({ ...tabOperand(tabId.a), kind, x: 100, y: 50, text: 'a', modifiers: 0 })).toBe(false)
    expect(sentFrames()).toEqual([])
    conn.close()
  })

  it('rejects the retired browser_control action take but still accepts release in the wire schema', () => {
    const release = { type: 'browser_control', action: 'release' }
    expect(BrowserControlFrame.parse(release)).toEqual(release)
    expect(BrowserControlFrame.safeParse({ ...release, action: 'take' }).error?.issues).toEqual([
      expect.objectContaining({ code: 'invalid_literal', path: ['action'], expected: 'release', received: 'take' }),
    ])
  })

  it('sendControl("release") sends a browser_control frame with action:release', () => {
    const conn = new BrowserLiveWsConnection('sess-1', 'agent-1', makeCallbacks())
    conn.connect()
    openSocket()
    lastWsInstance.send.mockClear()

    conn.sendControl('release')

    expect(sentFrames()).toEqual([{ type: 'browser_control', action: 'release' }])
  })

  it('sendTabAction("switch", tabId) sends a browser_tab_action frame with action:switch and the tab ID', () => {
    const conn = new BrowserLiveWsConnection('sess-1', 'agent-1', makeCallbacks())
    conn.connect()
    openSocket()
    lastWsInstance.send.mockClear()

    conn.sendTabAction('switch', tabId.c)

    expect(sentFrames()).toEqual([
      { type: 'browser_tab_action', session_id: 'sess-1', agent_id: 'agent-1', action: 'switch', ...tabOperand(tabId.c) },
    ])
  })

  it('sendTabAction("close", tabId) sends a browser_tab_action frame with action:close and the tab ID', () => {
    const conn = new BrowserLiveWsConnection('sess-1', 'agent-1', makeCallbacks())
    conn.connect()
    openSocket()
    lastWsInstance.send.mockClear()

    conn.sendTabAction('close', tabId.a)

    expect(sentFrames()).toEqual([
      { type: 'browser_tab_action', session_id: 'sess-1', agent_id: 'agent-1', action: 'close', ...tabOperand(tabId.a) },
    ])
  })

  it('sendTabAction("open") sends a browser_tab_action frame with action:open and no tab ID', () => {
    const conn = new BrowserLiveWsConnection('sess-1', 'agent-1', makeCallbacks())
    conn.connect()
    openSocket()
    lastWsInstance.send.mockClear()

    conn.sendTabAction('open')

    expect(sentFrames()).toEqual([
      { type: 'browser_tab_action', session_id: 'sess-1', agent_id: 'agent-1', action: 'open' },
    ])
  })

  it('sendWebRTCOffer sends a browser_webrtc_offer frame carrying session_id/agent_id/sdp', () => {
    const conn = new BrowserLiveWsConnection('sess-1', 'agent-1', makeCallbacks())
    conn.connect()
    openSocket()
    lastWsInstance.send.mockClear()

    conn.sendWebRTCOffer({ sdp: 'v=0...', offer_id: 1 })

    expect(sentFrames()).toEqual([
      { type: 'browser_webrtc_offer', session_id: 'sess-1', agent_id: 'agent-1', sdp: 'v=0...', offer_id: 1 },
    ])
  })

  it('sends exact capture and offer identities for a fresh viewer', () => {
    const conn = new BrowserLiveWsConnection('s1', 'a1', makeCallbacks())
    conn.connect()
    openSocket()
    conn.sendWebRTCOffer({ sdp: 'offer', offer_id: 2, capture_id: 'capture-a', capture_generation: 3 })
    expect(JSON.parse(lastWsInstance!.send.mock.calls.at(-1)![0])).toEqual({
      type: 'browser_webrtc_offer', session_id: 's1', agent_id: 'a1', sdp: 'offer',
      offer_id: 2, capture_id: 'capture-a', capture_generation: 3,
    })
    conn.close()
  })

  it('sendWebRTCOffer is a no-op (returns false) when the socket is not open', () => {
    const conn = new BrowserLiveWsConnection('sess-1', 'agent-1', makeCallbacks())
    conn.connect()
    lastWsInstance.readyState = 3 // CLOSED
    expect(conn.sendWebRTCOffer({ sdp: 'v=0...', offer_id: 1 })).toBe(false)
  })

  it('detach() sends a browser_detach frame carrying the session id', () => {
    const conn = new BrowserLiveWsConnection('sess-1', 'agent-1', makeCallbacks())
    conn.connect()
    openSocket()
    lastWsInstance.send.mockClear()

    conn.detach()

    expect(sentFrames()).toEqual([{ type: 'browser_detach', session_id: 'sess-1' }])
  })

  it('sendInput is a no-op (returns false) when the socket is not open', () => {
    const conn = new BrowserLiveWsConnection('sess-1', 'agent-1', makeCallbacks())
    conn.connect()
    // Never opened — readyState defaults away from OPEN once we flip it below.
    lastWsInstance.readyState = 3 // CLOSED
    const result = conn.sendInput({ ...tabOperand(tabId.a), kind: 'mouse_move', x: 0, y: 0 })
    expect(result).toBe(false)
  })
})

describe('BrowserLiveWsConnection — close / reconnect', () => {
  it('close() marks the close intentional and does not schedule a reconnect', () => {
    const callbacks = makeCallbacks()
    const conn = new BrowserLiveWsConnection('sess-1', 'agent-1', callbacks)
    conn.connect()
    openSocket()

    conn.close()
    expect(lastWsInstance.close).toHaveBeenCalledWith(1000, 'panel closed')

    // Simulate the browser firing onclose after conn.close() nulled `this.ws` —
    // reconnection must not be scheduled since intentionalClose is true.
    const wsInstanceCountBefore = MockWebSocket.mock.calls.length
    lastWsInstance.onclose?.({ code: 1000, reason: 'panel closed' })
    vi.advanceTimersByTime(30_000)
    expect(MockWebSocket.mock.calls.length).toBe(wsInstanceCountBefore)
  })

  it('code 1008 (auth rejected) forces the sign-out with no error message (FR-084)', () => {
    window.location.hash = '#/workspaces/ws-1'
    const callbacks = makeCallbacks()
    const conn = new BrowserLiveWsConnection('sess-1', 'agent-1', callbacks)
    conn.connect()
    openSocket()
    callbacks.onError.mockClear()

    const wsInstanceCountBefore = MockWebSocket.mock.calls.length
    lastWsInstance.onclose?.({ code: 1008, reason: 'unauthorized' })

    // FR-084 (spec line 553, scenario line 646): a 1008 close signs this
    // browser out — the auth-refusal error frame's text never renders and
    // the socket does not reconnect.
    expect(callbacks.onError).not.toHaveBeenCalled()
    expect(window.location.hash).toBe('#/login')
    vi.advanceTimersByTime(30_000)
    expect(MockWebSocket.mock.calls.length).toBe(wsInstanceCountBefore)
  })

  it('an unexpected close (e.g. 1006) schedules a bounded reconnect that re-sends the handshake', () => {
    const callbacks = makeCallbacks()
    const conn = new BrowserLiveWsConnection('sess-1', 'agent-1', callbacks)
    conn.connect()
    openSocket()

    const wsInstanceCountBefore = MockWebSocket.mock.calls.length
    lastWsInstance.onclose?.({ code: 1006, reason: 'abnormal' })
    expect(callbacks.onDisconnected).toHaveBeenCalledTimes(1)

    vi.advanceTimersByTime(1000) // first backoff delay
    expect(MockWebSocket.mock.calls.length).toBe(wsInstanceCountBefore + 1)

    // New socket re-runs the browser_attach handshake (cookie auth — no auth frame).
    lastWsInstance.send.mockClear()
    openSocket()
    expect(sentFrames()).toEqual([
      { type: 'browser_attach', session_id: 'sess-1', agent_id: 'agent-1', input_mode: 'dedicated' },
    ])
  })

  it('gives up after the max reconnect attempts and reports a final error', () => {
    const callbacks = makeCallbacks()
    const conn = new BrowserLiveWsConnection('sess-1', 'agent-1', callbacks)
    conn.connect()
    openSocket()

    // Fail 5 times in a row (MAX_RECONNECT_ATTEMPTS) without ever reopening.
    for (let i = 0; i < 5; i++) {
      lastWsInstance.onclose?.({ code: 1006, reason: 'abnormal' })
      vi.advanceTimersByTime(10_000) // exceeds the capped backoff delay
    }
    callbacks.onError.mockClear()

    // 6th close — attempts exhausted, no further reconnect scheduled.
    const wsInstanceCountBefore = MockWebSocket.mock.calls.length
    lastWsInstance.onclose?.({ code: 1006, reason: 'abnormal' })

    expect(callbacks.onError).toHaveBeenCalledWith(expect.stringContaining('Close and reopen the panel'))
    vi.advanceTimersByTime(30_000)
    expect(MockWebSocket.mock.calls.length).toBe(wsInstanceCountBefore)
  })
})

// ── #1302 — the browser-off refusal is terminal ─────────────────────────────
// With tools.browser.enabled=false the gateway refuses the live view with ONE
// browser_status{state:'error'} frame naming the switch, then closes
// (pkg/gateway/browser_ws.go's config gate). Reconnecting into that refusal is
// futile: each attempt is refused identically, so the panel used to cycle
// connect → refuse → close five times before giving up with an unrelated
// "Lost connection…" message.
//
// The refusal is recognised by isBrowserDisabledStatus — ONE frame-aware
// classifier shared by this connection and BrowserLiveView, so the two can
// never disagree about what the same frame means. It requires ALL of: state
// 'error', no operation_only flag set (a scoped operation never asserts browser
// death), and the message
// EXACTLY equal to the gateway's refusal. Exact equality — never a substring —
// is what keeps the setting text inside unrelated diagnostic text (an echoed
// invalid URL) from latching the connection into
// intentional-close mode and silently disabling every later reconnect.
describe('browser-off refusal — #1302 (tools.browser.enabled=false)', () => {
  /** The exact message pkg/gateway/browser_ws.go's config gate sends before closing. */
  const BROWSER_OFF_MESSAGE = 'the browser is switched off in the settings (tools.browser.enabled=false)'
  /** The real producer shape of that hazard: pkg/tools/browser/manager.go's
   * ValidateURL wraps the SUBMITTED address into its error, so a malformed
   * URL carrying the setting text as query text reaches the client verbatim. */
  const INVALID_URL_ECHO =
    'browser: invalid URL "https://%zz/?tools.browser.enabled=false": invalid character "z" in host name'

  describe('isBrowserDisabledStatus — the one frame-aware classifier', () => {
    it('recognises the real refusal: state error, unscoped, message exactly equal', () => {
      expect(isBrowserDisabledStatus({ type: 'browser_status', state: 'error', message: BROWSER_OFF_MESSAGE })).toBe(true)
    })

    it('does NOT recognise an operation_only error — the contract says a failed command never asserts browser death', () => {
      expect(
        isBrowserDisabledStatus({ type: 'browser_status', state: 'error', message: BROWSER_OFF_MESSAGE, operation_only: true }),
      ).toBe(false)
    })

    it('does NOT recognise a message that merely CONTAINS the refusal text — exact equality only', () => {
      expect(isBrowserDisabledStatus({ type: 'browser_status', state: 'error', message: INVALID_URL_ECHO })).toBe(false)
    })

    // Boundary cases carried over from the previous matcher's tests: empty
    // text and the bare key without its value are not the refusal, and a
    // classifier that ever said otherwise would wrongly latch the connection
    // into intentional-close mode.
    it.each(['', 'tools.browser.enabled='])(
      'does NOT treat a non-refusal value (%j) as the refusal',
      (message) => {
        expect(isBrowserDisabledStatus({ type: 'browser_status', state: 'error', message })).toBe(false)
      },
    )

    it('does NOT recognise a non-error state or a missing message', () => {
      expect(isBrowserDisabledStatus({ type: 'browser_status', state: 'idle', message: BROWSER_OFF_MESSAGE })).toBe(false)
      expect(isBrowserDisabledStatus({ type: 'browser_status', state: 'error' })).toBe(false)
    })

    it('does NOT recognise other, unrelated error messages — no loose-word matching', () => {
      // The sibling live-view gate names a DIFFERENT switch (live_view_enabled);
      // it must keep today's untouched behaviour, as must every operator-worded
      // sessionErrorStatus() message and every navigate failure.
      expect(
        isBrowserDisabledStatus({ type: 'browser_status', state: 'error', message: 'live browser view is disabled (tools.browser.live_view_enabled=false)' }),
      ).toBe(false)
      expect(isBrowserDisabledStatus({ type: 'browser_status', state: 'error', message: 'browser tools are not registered for agent "a1"' })).toBe(false)
      expect(isBrowserDisabledStatus({ type: 'browser_status', state: 'error', message: 'the browser for agent "a1" could not be resolved' })).toBe(false)
      expect(
        isBrowserDisabledStatus({
          type: 'browser_status',
          state: 'error',
          message: 'browser input failed: browser live: navigate blocked: ... SSRF: blocked cloud metadata endpoint 169.254.169.254',
        }),
      ).toBe(false)
    })
  })

  it('leaves the refusal text unchanged through translateBrowserErrorMessage (the panel supplies its own sentence)', () => {
    expect(translateBrowserErrorMessage(BROWSER_OFF_MESSAGE)).toBe(BROWSER_OFF_MESSAGE)
  })

  it('does not reconnect after the browser-off refusal frame and the server close', () => {
    const callbacks = makeCallbacks()
    const conn = new BrowserLiveWsConnection('sess-1', 'agent-1', callbacks)
    conn.connect()
    openSocket()

    lastWsInstance.onmessage?.({ data: JSON.stringify({ type: 'browser_status', state: 'error', message: BROWSER_OFF_MESSAGE }) })
    expect(callbacks.onStatus).toHaveBeenCalledTimes(1)

    const wsInstanceCountBefore = MockWebSocket.mock.calls.length
    lastWsInstance.onclose?.({ code: 1006, reason: 'abnormal' })
    expect(callbacks.onDisconnected).toHaveBeenCalledTimes(1)

    // The refusal is terminal — reconnecting would just be refused again.
    vi.advanceTimersByTime(30_000)
    expect(MockWebSocket.mock.calls.length).toBe(wsInstanceCountBefore)
    conn.close()
  })

  // The exact collision: an operation_only navigate
  // failure whose message QUOTES the setting text inside the echoed address.
  // The old substring matcher latched intentionalClose here, so an unrelated
  // socket drop afterwards silently lost its reconnect. The frame is scoped —
  // the contract says a failed command never asserts browser death — so the
  // connection must behave exactly as if the error had never carried the text.
  it('reconnects after an operation_only error quoting the setting text inside an address, then an abnormal close', () => {
    const callbacks = makeCallbacks()
    const conn = new BrowserLiveWsConnection('sess-1', 'agent-1', callbacks)
    conn.connect()
    openSocket()

    lastWsInstance.onmessage?.({
      data: JSON.stringify({ type: 'browser_status', state: 'error', message: INVALID_URL_ECHO, operation_only: true }),
    })
    expect(callbacks.onStatus).toHaveBeenCalledTimes(1)

    lastWsInstance.onclose?.({ code: 1006, reason: 'abnormal' })
    const wsInstanceCountBefore = MockWebSocket.mock.calls.length
    vi.advanceTimersByTime(1000)
    expect(MockWebSocket.mock.calls.length).toBe(wsInstanceCountBefore + 1)
    conn.close()
  })

  // A retired control_only frame is rejected before lifecycle classification.
  it('drops a retired control_only error carrying the refusal text and still reconnects on an abnormal close', () => {
    const callbacks = makeCallbacks()
    const conn = new BrowserLiveWsConnection('sess-1', 'agent-1', callbacks)
    conn.connect()
    openSocket()

    lastWsInstance.onmessage?.({
      data: JSON.stringify({ type: 'browser_status', state: 'error', message: BROWSER_OFF_MESSAGE, control_only: true }),
    })
    expect(callbacks.onStatus).not.toHaveBeenCalled()

    lastWsInstance.onclose?.({ code: 1006, reason: 'abnormal' })
    const wsInstanceCountBefore = MockWebSocket.mock.calls.length
    vi.advanceTimersByTime(1000)
    expect(MockWebSocket.mock.calls.length).toBe(wsInstanceCountBefore + 1)
    conn.close()
  })

  // No scoping flags at all, but the message only CONTAINS the
  // refusal text (the echoed address again). The old matcher matched this —
  // exact equality is what kills the false positive.
  it('reconnects after an unscoped error that merely contains the setting text, then an abnormal close', () => {
    const callbacks = makeCallbacks()
    const conn = new BrowserLiveWsConnection('sess-1', 'agent-1', callbacks)
    conn.connect()
    openSocket()

    lastWsInstance.onmessage?.({ data: JSON.stringify({ type: 'browser_status', state: 'error', message: INVALID_URL_ECHO }) })
    expect(callbacks.onStatus).toHaveBeenCalledTimes(1)

    lastWsInstance.onclose?.({ code: 1006, reason: 'abnormal' })
    const wsInstanceCountBefore = MockWebSocket.mock.calls.length
    vi.advanceTimersByTime(1000)
    expect(MockWebSocket.mock.calls.length).toBe(wsInstanceCountBefore + 1)
    conn.close()
  })

  it('still reconnects after an ordinary browser_status error frame — other errors keep today\'s behaviour', () => {
    const callbacks = makeCallbacks()
    const conn = new BrowserLiveWsConnection('sess-1', 'agent-1', callbacks)
    conn.connect()
    openSocket()

    // The sibling live-view gate's message must NOT stop the reconnect
    // schedule — #1302 changes only the browser-off refusal.
    lastWsInstance.onmessage?.({
      data: JSON.stringify({
        type: 'browser_status',
        state: 'error',
        message: 'live browser view is disabled (tools.browser.live_view_enabled=false)',
      }),
    })
    lastWsInstance.onclose?.({ code: 1006, reason: 'abnormal' })

    const wsInstanceCountBefore = MockWebSocket.mock.calls.length
    vi.advanceTimersByTime(1000)
    expect(MockWebSocket.mock.calls.length).toBe(wsInstanceCountBefore + 1)
    conn.close()
  })
})

describe('parseBrowserFrame', () => {
  // ADR-047 — even a well-formed browser_screencast payload (the JPEG
  // fallback's wire frame) is dropped: this socket no longer treats it as a
  // recognized type at all.
  it('drops a well-formed browser_screencast payload — not a recognized type on this socket', () => {
    const payload = {
      type: 'browser_screencast',
      session_id: 's1',
      seq: 0,
      data: 'abc',
      width: 100,
      height: 100,
    }
    expect(parseBrowserFrame(JSON.stringify(payload))).toBeNull()
  })

  it('accepts a valid browser_tabs payload', () => {
    const payload = {
      type: 'browser_tabs',
      active_index: 0,
      tabs: [tabFixture(tabId.a, { title: 'A tab', url: 'https://example.com', active: true })],
    }
    expect(parseBrowserFrame(JSON.stringify(payload))).toEqual(payload)
  })

  it('rejects a non-JSON string', () => {
    expect(parseBrowserFrame('{not json')).toBeNull()
  })

  it('rejects a browser_status payload with an out-of-enum state value', () => {
    expect(parseBrowserFrame(JSON.stringify({ type: 'browser_status', state: 'not_a_real_state' }))).toBeNull()
  })

  it.each(['controlling', 'released'])('rejects the retired browser_status state %s', (state) => {
    expect(parseBrowserFrame(JSON.stringify({ type: 'browser_status', state }))).toBeNull()
  })

  it.each([
    ['controller', 'previous viewer'],
    ['controlled_by_other', true],
    ['control_only', true],
  ] as const)('rejects the retired browser_status field %s on an otherwise valid frame', (field, value) => {
    const attached = { type: 'browser_status', state: 'attached', watch_only: true }
    expect(parseBrowserFrame(JSON.stringify(attached))).toEqual(attached)
    expect(parseBrowserFrame(JSON.stringify({ ...attached, [field]: value }))).toBeNull()
  })

  it('rejects a client-direction frame type (browser_input) — this socket never receives one', () => {
    expect(
      parseBrowserFrame(JSON.stringify({ type: 'browser_input', kind: 'mouse_move', modifiers: 0 })),
    ).toBeNull()
  })

  it('rejects a client-direction frame type (browser_webrtc_offer) — this socket only sends that one, never receives it', () => {
    expect(
      parseBrowserFrame(JSON.stringify({ type: 'browser_webrtc_offer', agent_id: 'a1', session_id: 's1', sdp: 'v=0...' })),
    ).toBeNull()
  })

  it('accepts a valid browser_webrtc_answer payload', () => {
    const payload = { type: 'browser_webrtc_answer', session_id: 's1', sdp: 'v=0...' }
    expect(parseBrowserFrame(JSON.stringify(payload))).toEqual(payload)
  })

  it('rejects a browser_webrtc_answer payload missing the required sdp field', () => {
    expect(parseBrowserFrame(JSON.stringify({ type: 'browser_webrtc_answer', session_id: 's1' }))).toBeNull()
  })

  it('accepts a valid browser_webrtc_state payload (available:true with active)', () => {
    const payload = { type: 'browser_webrtc_state', available: true, active: true }
    expect(parseBrowserFrame(JSON.stringify(payload))).toEqual(payload)
  })

  it('accepts a valid browser_webrtc_state payload (available:false with a reason)', () => {
    const payload = { type: 'browser_webrtc_state', available: false, reason: 'not_capable' }
    expect(parseBrowserFrame(JSON.stringify(payload))).toEqual(payload)
  })

  it('rejects a browser_webrtc_state payload missing the required available field', () => {
    expect(parseBrowserFrame(JSON.stringify({ type: 'browser_webrtc_state', reason: 'error' }))).toBeNull()
  })

  it('rejects a browser_webrtc_state payload with an out-of-enum reason value', () => {
    expect(
      parseBrowserFrame(JSON.stringify({ type: 'browser_webrtc_state', available: false, reason: 'not_a_real_reason' })),
    ).toBeNull()
  })

  it('rejects the retired has_audio field on a browser_webrtc_state frame', () => {
    const active = { type: 'browser_webrtc_state', available: true, active: true }
    expect(parseBrowserFrame(JSON.stringify(active))).toEqual(active)
    expect(parseBrowserFrame(JSON.stringify({ ...active, has_audio: true }))).toBeNull()
  })

  it('rejects a browser_webrtc_state payload with an unknown extra property (schema is .strict())', () => {
    expect(
      parseBrowserFrame(JSON.stringify({ type: 'browser_webrtc_state', available: true, bogus: 'nope' })),
    ).toBeNull()
  })
})

describe('parseBrowserFrame — drop counter (LOW, fix-wave B, Constraint #8)', () => {
  // The counter is module-level (persists for the life of the module), so
  // every assertion here checks the DELTA across one `parseBrowserFrame`
  // call rather than an absolute value — order-independent regardless of
  // what ran earlier in this file.
  it('increments on a payload that fails zod schema validation', () => {
    const before = getBrowserFrameDropCount()

    parseBrowserFrame(JSON.stringify({ type: 'browser_webrtc_state', reason: 'error' /* missing required available */ }))

    expect(getBrowserFrameDropCount()).toBe(before + 1)
  })

  it('does NOT increment for a non-JSON string — that fails before zod ever runs', () => {
    const before = getBrowserFrameDropCount()

    parseBrowserFrame('{not json')

    expect(getBrowserFrameDropCount()).toBe(before)
  })

  it('does NOT increment for a valid, accepted frame', () => {
    const before = getBrowserFrameDropCount()

    parseBrowserFrame(JSON.stringify({ type: 'browser_status', state: 'idle' }))

    expect(getBrowserFrameDropCount()).toBe(before)
  })

  it('does NOT increment for a schema-valid but irrelevant (chat-only) frame type — that is an intentional filter, not a validation failure', () => {
    const before = getBrowserFrameDropCount()

    parseBrowserFrame(JSON.stringify({ type: 'done', session_id: 'sess-1' }))

    expect(getBrowserFrameDropCount()).toBe(before)
  })
})

// D5 fix — the 9-message closed set of protocol-internal errorStatus(...)/
// ErrorFrame strings from pkg/gateway/browser_ws.go's readLoop/handleAttach/
// handleControl/handleTabAction (RCA line refs: :526, :586, :590, :861,
// :867, :907, :940, :946, :991), shared by BOTH D5 leak sites (BrowserLiveView's
// onStatus AND this module's onmessage). Exercises translateBrowserErrorMessage
// directly — the exhaustive per-message coverage the component-level tests
// (BrowserLiveView.annotateAndBar.test.tsx) don't attempt.
describe('translateBrowserErrorMessage — D5 protocol-internal closed set', () => {
  it.each([
    // readLoop inbound-schema gate (:526) — dynamic (%s, %s).
    ['frame schema validation failed (BrowserControlFrame): modifiers must be 0-15'],
    // readLoop unknown-type / non-JSON ErrorFrame-only cases (D5 Site 2).
    ['invalid frame: not JSON'],
    ['unknown frame type "bogus_frame"'],
    // handleAttach (:586, :590).
    ['browser_attach: invalid frame'],
    ['browser_attach: agent_id and session_id are required'],
    // handleControl (:867, :907) — :861 covered by its own dedicated test below.
    ['browser_control: invalid frame'],
    ['browser_control: unknown action "bogus"'],
    // handleTabAction (:946, :991) — :940 covered by its own dedicated test below.
    ['browser_tab_action: invalid frame'],
    ['browser_tab_action: unknown action "bogus"'],
  ])('maps %s to a human, non-jargon message', (raw) => {
    const translated = translateBrowserErrorMessage(raw)
    expect(translated).not.toBe(raw)
    expect(translated).not.toMatch(/^(frame schema validation failed|invalid frame|unknown frame type|browser_attach:|browser_control:|browser_tab_action:)/)
  })

  it('maps the attach-before-release browser_control error to connection guidance without takeover wording', () => {
    expect(translateBrowserErrorMessage('browser_control: attach before requesting control')).toBe(
      "The live browser isn't connected. Reopen the panel.",
    )
  })

  it('maps browser_tab_action: attach before managing tabs (:940) to its own tailored copy', () => {
    expect(translateBrowserErrorMessage('browser_tab_action: attach before managing tabs')).toBe(
      'Reconnect to the live browser before managing tabs.',
    )
  })

  it('leaves already-readable sessionErrorStatus() copy unchanged (not in the jargon set)', () => {
    // These are hand-written, human-readable strings from browser_ws.go's
    // sessionErrorStatus() calls — deliberately NOT translated (see the
    // function's doc comment).
    expect(translateBrowserErrorMessage('browser tools are not registered for agent "a1"')).toBe(
      'browser tools are not registered for agent "a1"',
    )
    expect(translateBrowserErrorMessage('the browser for agent "a1" could not be resolved')).toBe(
      'the browser for agent "a1" could not be resolved',
    )
    expect(translateBrowserErrorMessage('no browser manager for agent "a1" (browser tools may not be registered for this agent)')).toBe(
      'no browser manager for agent "a1" (browser tools may not be registered for this agent)',
    )
  })

  it('leaves the SOURCE-fixed auth-handshake copy unchanged (already human-readable, not Go jargon)', () => {
    const authMsg = 'Your session expired — reload the page to reconnect.'
    expect(translateBrowserErrorMessage(authMsg)).toBe(authMsg)
  })

  it('passes an unrecognized raw string through unchanged', () => {
    expect(translateBrowserErrorMessage('completely unrelated message')).toBe('completely unrelated message')
  })
})

// Input must stay bounded locally. No replay is safe for non-idempotent clicks
// or text after a congested connection has accepted earlier events.
describe('browser input backpressure', () => {
  it.each([65535, 65536, 65537])('bounds queued input at 64 KiB (buffer=%i)', (bufferedAmount) => {
    const conn = new BrowserLiveWsConnection('s1', 'a1', makeCallbacks())
    conn.connect()
    openSocket()
    Object.defineProperty(lastWsInstance, 'bufferedAmount', { value: bufferedAmount })
    lastWsInstance.send.mockClear()
    const sent = conn.sendInput({ ...tabOperand(tabId.a), kind: 'navigate', url: 'https://example.com' })
    expect(sent).toBe(bufferedAmount < 65536)
    expect(sentFrames()).toEqual(bufferedAmount < 65536 ? [{ type: 'browser_input', kind: 'navigate', ...tabOperand(tabId.a), url: 'https://example.com' }] : [])
    expect(lastWsInstance.close.mock.calls).toEqual(bufferedAmount < 65536 ? [] : [[4008, 'input_backpressure']])
    conn.close()
  })
})

describe('dedicated input attachment', () => {
  it('selects one route and fences every ordered control before sending it', () => {
    let epoch = 0
    const beforeControl = vi.fn(() => ({ input_epoch: 3, control_epoch: ++epoch }))
    const conn = new BrowserLiveWsConnection('s', 'a', makeCallbacks(), { beforeControl })
    conn.connect(); openSocket()
    expect(sentFrames()).toEqual([{ type: 'browser_attach', session_id: 's', agent_id: 'a', input_mode: 'dedicated' }])
    expect(conn.sendInput({ ...tabOperand(tabId.a), kind: 'text', text: 'no fallback' })).toBe(false)
    conn.sendControl('release'); conn.sendTabAction('open'); conn.sendViewport(800, 600, 1); conn.sendInput({ ...tabOperand(tabId.a), kind: 'navigate', url: 'https://example.com' })
    expect(sentFrames().slice(1)).toEqual([
      { type: 'browser_control', action: 'release', input_epoch: 3, control_epoch: 1 },
      { type: 'browser_tab_action', session_id: 's', agent_id: 'a', action: 'open', input_epoch: 3, control_epoch: 2 },
      { type: 'browser_viewport', session_id: 's', agent_id: 'a', width: 800, height: 600, device_scale_factor: 1, input_epoch: 3, control_epoch: 3 },
      { type: 'browser_input', kind: 'navigate', ...tabOperand(tabId.a), url: 'https://example.com', input_epoch: 3, control_epoch: 4 },
    ])
    conn.close()
  })
  it('routes separately validated input answers and acknowledgments', () => {
    const callbacks = { ...makeCallbacks(), onInputAnswer: vi.fn(), onInputControlAck: vi.fn() }
    const conn = new BrowserLiveWsConnection('s', 'a', callbacks)
    conn.connect(); openSocket()
    const answer = { type: 'browser_input_answer', session_id: 's', offer_id: 1, input_epoch: 1, control_epoch: 0, sdp: 'answer' }
    const ack = { type: 'browser_input_control_ack', session_id: 's', input_epoch: 1, control_epoch: 1, ok: true }
    for (const frame of [answer, ack, { ...answer, input_epoch: -1 }]) lastWsInstance.onmessage?.({ data: JSON.stringify(frame) })
    expect(callbacks.onInputAnswer.mock.calls).toEqual([[answer]])
    expect(callbacks.onInputControlAck.mock.calls).toEqual([[ack]])
    expect(callbacks.onWebRTCAnswer).not.toHaveBeenCalled()
    conn.close()
  })
})

it.each([true, false])('sends Stop loading only after control admission (allowed=%s)', allowed => {
  const beforeControl = vi.fn(() => allowed ? { input_epoch: 7, control_epoch: 12 } : null)
  const conn = new BrowserLiveWsConnection('s', 'a', makeCallbacks(), { beforeControl })
  conn.connect(); openSocket(); lastWsInstance.send.mockClear()
  expect(conn.sendInput({ ...tabOperand(tabId.a), kind: 'stop_loading' })).toBe(allowed)
  expect(beforeControl).toHaveBeenCalledTimes(1)
  expect(sentFrames()).toEqual(allowed ? [{ type: 'browser_input', kind: 'stop_loading', ...tabOperand(tabId.a), input_epoch: 7, control_epoch: 12 }] : [])
  conn.close()
})
