/**
 * forcedSignOut.test.ts — signed-in-browsers-spec.md, RED.
 *
 * Test Plan order 27 (FR-097, FR-104; rider #1146; the "1008 versus 1006 in
 * both socket clients" unit row; "forced sign-out notice and return place").
 *
 * Oracles (spec, never code):
 *   - FR-097: the old texts "You've been signed out — this session ended,
 *     possibly because you signed in elsewhere." and "Your session expired.
 *     Please sign in again." are REMOVED; both forced-logout reasons use the
 *     neutral text, which with nothing unsent is exactly "You were signed
 *     out of this browser. Sign in to continue."
 *   - FR-104: forceLogout remembers the current in-app location through the
 *     existing -loginReturn capture/consume pair (no second mechanism), and
 *     keeps working when session storage is unavailable (memory only).
 *   - FR-084/R2-MAJ-002: the live-browser socket client sends 1008 to
 *     forceLogout like the chat client already does, without painting the
 *     preceding error frame as a failure; an abnormal 1006 close keeps the
 *     bounded reconnect (never signs out).
 *
 * RED on release: the texts are the old ones, forceLogout captures no
 * return place, and browserLiveWs answers 1008 with an error message
 * instead of the sign-in screen — every failure names its FR.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import {
  LOGOUT_REASON_MESSAGE,
  endManualSignOut,
  forceLogout,
  consumeLogoutReason,
  manualSignOutTicket,
} from './authLogout'
import { BrowserLiveWsConnection } from './browserLiveWs'
import { consumeLoginReturn, safeAppPath } from '@/routes/-loginReturn'

// ── Mock WebSocket (the browserLiveWs.test.ts pattern, local to this file) ──

let lastWsInstance: {
  onopen: (() => void) | null
  onmessage: ((ev: { data: string }) => void) | null
  onclose: ((ev: { code: number; reason: string }) => void) | null
  onerror: (() => void) | null
  send: ReturnType<typeof vi.fn>
  close: ReturnType<typeof vi.fn>
  readyState: number
}

// The uncast constructor keeps the vi.fn type (for .mock.calls assertions);
// MockWebSocket is the WebSocket-shaped handle the connection under test
// receives through the global stub.
const wsCtor = vi.fn(function () {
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
})
const MockWebSocket = wsCtor as unknown as typeof WebSocket & { OPEN: number; CLOSED: number }

MockWebSocket.OPEN = 1
MockWebSocket.CLOSED = 3

function liveCallbacks() {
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

beforeEach(() => {
  vi.useFakeTimers()
  vi.stubGlobal('WebSocket', MockWebSocket)
  window.sessionStorage.clear()
  window.location.hash = ''
})

afterEach(() => {
  // forceLogout's 2-second debounce flag reset (authLogout.ts) so the next
  // test starts a fresh cycle; fake timers make that instant.
  vi.advanceTimersByTime(2_000)
  // The one-count-per-sign-out state is reset the way the sign-in gate does
  // it when it lets the person back in (endManualSignOut with the current
  // ticket), so the next test's forced sign-out counts and stores its own
  // notice again — setup only, no assertion changes.
  endManualSignOut(manualSignOutTicket())
  vi.useRealTimers()
  vi.unstubAllGlobals()
  // Restore spies: the storage-denied row's
  // spy sits on Storage.prototype.setItem and discriminates (throws only for
  // the sessionStorage receiver), but a spy left installed would still stand
  // between every later row and the real Storage — restore it.
  vi.restoreAllMocks()
})

// ── The neutral notice (FR-097) ─────────────────────────────────────────────

describe('FR-097 — the forced sign-out notice is neutral, the old texts are gone', () => {
  it('both reasons use exactly the neutral base text', () => {
    const neutral = 'You were signed out of this browser. Sign in to continue.'
    expect(LOGOUT_REASON_MESSAGE.elsewhere).toBe(neutral)
    expect(LOGOUT_REASON_MESSAGE.expired).toBe(neutral)
  })

  it('the old texts are removed', () => {
    for (const text of Object.values(LOGOUT_REASON_MESSAGE)) {
      expect(text).not.toContain('signed in elsewhere')
      expect(text).not.toContain('Your session expired')
      expect(text).not.toContain("You've been signed out")
      expect(text).not.toContain('session ended')
    }
  })
})

// ── The return place (FR-104) ───────────────────────────────────────────────

describe('FR-104 — forceLogout remembers the in-app location through -loginReturn', () => {
  it('forceLogout captures the current app path; consumeLoginReturn returns it once', () => {
    window.location.hash = '#/workspaces/ws-1/agents/self'
    forceLogout('elsewhere')
    const returned = consumeLoginReturn()
    expect(returned, 'FR-104: the return place must be captured (same-origin app path only)').toBe(
      '/workspaces/ws-1/agents/self',
    )
    expect(consumeLoginReturn()).toBeNull()
  })

  it('the reason is still stashed one-shot for the login screen', () => {
    forceLogout('expired')
    expect(consumeLogoutReason()).toBe('expired')
    expect(consumeLogoutReason()).toBeNull()
  })

  it('storage denied: forceLogout still redirects and leaves no throw (memory only)', () => {
    // Setup: an instance spy on window.sessionStorage misses a direct
    // sessionStorage.setItem (a full-file run hit "expected [Function] to
    // throw an error" at the proof below), so spy on Storage.prototype.setItem,
    // throw only when the
    // receiver IS the sessionStorage object (where forceLogout's writes live
    // — storeItem/takeItem in authLogout.ts, captureLoginReturn in
    // -loginReturn.ts), and hand every other receiver to the original so
    // localStorage stays live (blocking it makes setUsername at
    // src/store/auth.ts:58 throw UNHANDLED). The proof is doubled: a
    // sessionStorage write must throw AND a localStorage write
    // must still land — R2, the proof is weakened nowhere.
    const originalSetItem = Storage.prototype.setItem
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(function (this: Storage, key: string, value: string) {
      if (this === window.sessionStorage) {
        throw new DOMException('denied', 'SecurityError')
      }
      return originalSetItem.call(this, key, value)
    })
    expect(() => window.sessionStorage.setItem('storage-denied-proof', 'v')).toThrow('denied')
    window.localStorage.setItem('storage-denied-proof', 'kept')
    expect(window.localStorage.getItem('storage-denied-proof')).toBe('kept')
    expect(() => forceLogout('elsewhere')).not.toThrow()
    expect(window.location.hash).toBe('#/login')
  })

  it('safeAppPath keeps refusing off-app targets (the existing rule, unchanged)', () => {
    // "Refusing" is the committed shape: an off-app target never becomes the
    // return place — safeAppPath falls back to '/' (validatedAppPath ?? '/').
    expect(safeAppPath('https://evil.example.test/')).toBe('/')
    expect(safeAppPath('/workspaces/ws-1')).toBe('/workspaces/ws-1')
  })
})

// ── 1008 versus 1006 in the live-browser socket client ──────────────────────

describe('FR-084 — the live-browser socket client sends 1008 to forceLogout', () => {
  function connect(): { conn: BrowserLiveWsConnection; callbacks: ReturnType<typeof liveCallbacks> } {
    const callbacks = liveCallbacks()
    const conn = new BrowserLiveWsConnection('sess-1', 'agent-1', callbacks)
    conn.connect()
    lastWsInstance.onopen?.()
    return { conn, callbacks }
  }

  it('a 1008 close goes to the sign-in screen with no error page in between', () => {
    window.location.hash = '#/workspaces/ws-1'
    const { callbacks } = connect()
    lastWsInstance.onclose?.({ code: 1008, reason: 'policy violation' })
    expect(window.location.hash).toBe('#/login')
    // R2-MAJ-002: no failure message paints on the way out.
    expect(callbacks.onError).not.toHaveBeenCalled()
  })

  it('a 1006 close keeps the bounded reconnect and never signs out', () => {
    const { callbacks } = connect()
    const socketsBefore = wsCtor.mock.calls.length
    lastWsInstance.onclose?.({ code: 1006, reason: '' })
    expect(window.location.hash).not.toBe('#/login')
    expect(callbacks.onError).not.toHaveBeenCalledWith(expect.stringContaining('Authentication failed'))
    vi.advanceTimersByTime(30_000)
    expect(wsCtor.mock.calls.length).toBeGreaterThan(socketsBefore)
  })
})
