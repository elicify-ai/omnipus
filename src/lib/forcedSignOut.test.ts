/**
 * forcedSignOut.test.ts — Settings #1519 lane C, signed-in browsers #1096.
 *
 * Test Implementation Order row 27: "An ended browser goes straight to
 * sign-in and says what was not sent; The live-browser client alone goes to
 * sign-in on 1008" — FR-097, FR-104, with `ws.ts` driven ALONE for the
 * 1008-versus-1006 pair (the live-browser client's own 1008 rows live in
 * browserLiveWs.test.ts; this file covers the chat client), the #1146
 * notice-count sentences, the storage-denied crossings, and the
 * only-counts-cross-the-redirect rule.
 *
 * Oracles (spec, never code):
 *   - The #1146 example table: the exact notice sentences per unsent state,
 *     "may not have been sent" for unconfirmed delivery, never "not sent".
 *   - FR-097: the neutral text for BOTH reasons; the old texts ("possibly
 *     because you signed in elsewhere", "Please") are removed.
 *   - FR-104: only counts (numbers) cross the redirect — never message
 *     text; memory carries the notice when session storage is denied; a
 *     reload by hand without storage loses it (the documented limit), and
 *     the return place rides the existing captureLoginReturn path.
 *   - FR-105's guard: while a manual Sign out is in flight, a 1008 close
 *     does not start forceLogout's own notice.
 *
 * Mock boundary: the REAL authLogout and REAL ws.ts; only WebSocket is
 * stubbed (the SocketEdge pattern of ws.stop-shown1534.test.ts) and each
 * test re-imports both modules fresh, because authLogout's slots
 * (notice, pending flags, debounce) are module-level state — a fresh
 * import is the "fresh page" the redirect model assumes.
 *
 * RED today: authLogout has no forcedSignOutNotice / registerUnsentCounter /
 * LOGIN_NOTICE_KEY / consumeLoginNotice / setManualSignOutInFlight — each
 * row fails at its own gate naming FR-097/FR-104/FR-105. ws.ts already
 * routes 1008 to forceLogout on this base (spec: "the chat client already
 * routes 1008 to forceLogout"), so those rows' red is the MISSING notice,
 * not a missing redirect.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { useChatStore } from '@/store/chat'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'

// ── Fresh-module import (see header: module-level slots) ────────────────────
async function freshAuth() {
  return import('@/lib/authLogout')
}

// ── WebSocket stub (ws.stop-shown1534.test.ts's SocketEdge pattern) ─────────
class SocketEdge {
  static instances: SocketEdge[] = []
  static OPEN = 1
  static CLOSED = 3
  readyState = SocketEdge.OPEN
  onopen: ((event: Event) => void) | null = null
  onmessage: ((event: MessageEvent) => void) | null = null
  onclose: ((event: CloseEvent) => void) | null = null
  onerror: ((event: Event) => void) | null = null
  sent: unknown[] = []
  constructor() {
    SocketEdge.instances.push(this)
  }
  send(raw: string) {
    this.sent.push(JSON.parse(raw))
  }
  close() {
    this.readyState = SocketEdge.CLOSED
  }
}

beforeEach(() => {
  vi.resetModules()
  SocketEdge.instances = []
  useChatStore.setState(useChatStore.getInitialState(), true)
  useSessionStore.setState(useSessionStore.getInitialState(), true)
  useConnectionStore.setState(useConnectionStore.getInitialState(), true)
  // A notice an earlier row's forceLogout wrote into the real session
  // storage must not leak into this row's fresh module (the DOC-009 row's
  // post-reload consume would otherwise find a stale notice).
  window.sessionStorage.clear()
  vi.stubGlobal('Worker', undefined) // the inline parser path, no worker
  vi.stubGlobal('WebSocket', SocketEdge)
  window.location.hash = ''
})

afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

/** Opens one chat socket through the real ws.ts and closes it with `code`. */
async function closedChatSocket(code: number, reason: string) {
  const { WsConnection } = await import('./ws')
  const connection = new WsConnection({
    onFrames: vi.fn(),
    onConnected: vi.fn(),
    onDisconnected: vi.fn(),
    onError: vi.fn(),
  })
  connection.connect()
  expect(SocketEdge.instances).toHaveLength(1)
  const socket = SocketEdge.instances[0]
  socket.onopen?.(new Event('open'))
  socket.onclose?.({ code, reason } as CloseEvent)
  return { connection, sockets: SocketEdge.instances }
}

// ── ws.ts alone: 1008 versus 1006 ───────────────────────────────────────────

describe('The chat client (ws.ts) alone — 1008 versus 1006 (FR-084, FR-097)', () => {
  it('a 1008 close goes straight to the sign-in screen with the counts notice', async () => {
    const auth = await freshAuth()
    expect(
      typeof auth.registerUnsentCounter,
      'BLOCKED RED (FR-097): registerUnsentCounter not implemented on this base',
    ).toBe('function')
    auth.registerUnsentCounter(() => ({ notKept: 2, mayNotSent: 1 }))

    await closedChatSocket(1008, 'policy violation')

    expect(window.location.hash, 'straight to the sign-in screen, no error page in between').toBe(
      '#/login',
    )
    expect(
      auth.consumeLoginNotice(),
      'FR-097/FR-104: the notice with the counts crosses the redirect',
    ).toBe(
      'You were signed out of this browser. 2 messages you had not sent were not kept. ' +
        '1 message may not have been sent; check the chat before sending it again. Sign in to continue.',
    )
  })

  it('a 1006 close reconnects and never signs the person out', async () => {
    const auth = await freshAuth()
    vi.useFakeTimers()
    try {
      await closedChatSocket(1006, 'abnormal closure')
      // #823: a transport drop reconnects (first fast-phase backoff is 1 s);
      // it never reaches forceLogout.
      vi.advanceTimersByTime(1_000)
      expect(SocketEdge.instances.length, 'a reconnect socket was opened').toBeGreaterThan(1)
      expect(window.location.hash, 'no sign-in redirect for a transport drop').toBe('')
      expect(
        auth.consumeLoginNotice(),
        'a 1006 transport drop must not produce a sign-out notice',
      ).toBeNull()
    } finally {
      vi.useRealTimers()
    }
  })

  it('while a manual Sign out is in flight, a 1008 close does not steal the notice (FR-105)', async () => {
    const auth = await freshAuth()
    expect(
      typeof auth.setManualSignOutInFlight,
      'BLOCKED RED (FR-105): setManualSignOutInFlight not implemented on this base',
    ).toBe('function')
    auth.registerUnsentCounter(() => ({ notKept: 1, mayNotSent: 0 }))
    auth.setManualSignOutInFlight(true)
    try {
      await closedChatSocket(1008, 'policy violation')
      expect(
        window.location.hash,
        'forceLogout must stand down: the manual flow decides the notice and redirects itself',
      ).toBe('')
      expect(auth.consumeLoginNotice(), 'no forced notice is recorded').toBeNull()
    } finally {
      auth.setManualSignOutInFlight(false)
    }
  })
})

// ── The notice counts (#1146 example table, FR-097) ─────────────────────────

describe('forcedSignOutNotice — the #1146 example sentences', () => {
  const cases: Array<{ name: string; notKept: number; mayNotSent: number; want: string }> = [
    {
      name: 'nothing unsent',
      notKept: 0,
      mayNotSent: 0,
      want: 'You were signed out of this browser. Sign in to continue.',
    },
    {
      name: 'typed text in the composer',
      notKept: 1,
      mayNotSent: 0,
      want: 'You were signed out of this browser. 1 message you had not sent was not kept. Sign in to continue.',
    },
    {
      name: 'one queued and one failed message',
      notKept: 2,
      mayNotSent: 0,
      want: 'You were signed out of this browser. 2 messages you had not sent were not kept. Sign in to continue.',
    },
    {
      name: 'one message sent but not yet confirmed',
      notKept: 0,
      mayNotSent: 1,
      want: 'You were signed out of this browser. 1 message may not have been sent; check the chat before sending it again. Sign in to continue.',
    },
    {
      name: 'typed text and one unconfirmed message',
      notKept: 1,
      mayNotSent: 1,
      want: 'You were signed out of this browser. 1 message you had not sent was not kept. 1 message may not have been sent; check the chat before sending it again. Sign in to continue.',
    },
    {
      name: 'plurals on both counts',
      notKept: 3,
      mayNotSent: 2,
      want: 'You were signed out of this browser. 3 messages you had not sent were not kept. 2 messages may not have been sent; check the chat before sending them again. Sign in to continue.',
    },
  ]

  for (const c of cases) {
    it(c.name, async () => {
      const auth = await freshAuth()
      expect(
        typeof auth.forcedSignOutNotice,
        'BLOCKED RED (FR-097): forcedSignOutNotice not implemented on this base',
      ).toBe('function')
      expect(auth.forcedSignOutNotice({ notKept: c.notKept, mayNotSent: c.mayNotSent })).toBe(c.want)
    })
  }

  it('an unconfirmed message is never labelled "not sent" and no cause is guessed (FR-097)', async () => {
    const auth = await freshAuth()
    expect(typeof auth.forcedSignOutNotice, 'BLOCKED RED (FR-097)').toBe('function')
    const text = auth.forcedSignOutNotice({ notKept: 1, mayNotSent: 4 })
    expect(text).toContain('may not have been sent')
    // The unknown-delivery sentence must not read as a certainty ("4 messages not sent").
    expect(text).not.toMatch(/4 messages[^.]*\bnot sent\b/)
    // Neither the notice nor either reason guesses a cause or says "Please".
    expect(text).not.toContain('possibly because you signed in elsewhere')
    expect(text).not.toContain('Please')
    expect(auth.LOGOUT_REASON_MESSAGE.elsewhere).toBe(auth.LOGOUT_REASON_MESSAGE.expired)
    expect(auth.LOGOUT_REASON_MESSAGE.elsewhere).toBe(
      'You were signed out of this browser. Sign in to continue.',
    )
  })
})

// ── Only counts cross; storage denied (FR-104, DOC-009 limit) ───────────────

describe('The notice crosses the redirect as counts only (FR-104)', () => {
  it('session storage holds numbers only — never message text', async () => {
    const auth = await freshAuth()
    expect(typeof auth.forceLogout, 'instrument: forceLogout exists').toBe('function')
    auth.registerUnsentCounter(() => ({ notKept: 2, mayNotSent: 1 }))
    window.location.hash = '#/chat/x'
    auth.forceLogout()

    const raw = window.sessionStorage.getItem(auth.LOGIN_NOTICE_KEY)
    expect(raw, 'BLOCKED RED (FR-104): LOGIN_NOTICE_KEY not implemented on this base').toBeTruthy()
    const stored = JSON.parse(raw as string) as Record<string, unknown>
    expect(Object.keys(stored).sort()).toEqual(['kind', 'mayNotSent', 'notKept'])
    expect(stored.kind).toBe('forced')
    expect(stored.notKept).toBe(2)
    expect(stored.mayNotSent).toBe(1)
    // The location rides the existing captureLoginReturn path (FR-104: no second mechanism).
    const { consumeLoginReturn } = await import('@/routes/-loginReturn')
    expect(consumeLoginReturn()).toBe('/chat/x')
  })

  it('storage denied: the memory slot still delivers the counts across the redirect', async () => {
    const auth = await freshAuth()
    const deny = () => {
      throw new DOMException('denied', 'SecurityError')
    }
    const broken = {
      getItem: deny,
      setItem: deny,
      removeItem: deny,
      clear: deny,
      key: () => null,
      length: 0,
    }
    const real = window.sessionStorage
    vi.stubGlobal('sessionStorage', broken)
    Object.defineProperty(window, 'sessionStorage', { configurable: true, value: broken })
    try {
      auth.registerUnsentCounter(() => ({ notKept: 1, mayNotSent: 1 }))
      window.location.hash = '#/settings?tab=signin'
      auth.forceLogout()
      expect(window.location.hash).toBe('#/login')
      expect(
        auth.consumeLoginNotice(),
        'FR-104: without storage the memory slot carries the notice',
      ).toBe(
        'You were signed out of this browser. 1 message you had not sent was not kept. ' +
          '1 message may not have been sent; check the chat before sending it again. Sign in to continue.',
      )
    } finally {
      Object.defineProperty(window, 'sessionStorage', { configurable: true, value: real })
      vi.unstubAllGlobals()
    }
  })

  it('storage denied and a reload by hand before signing in: no notice, home page (DOC-009 limit)', async () => {
    // The whole first half runs with storage DENIED: the notice lives in the
    // memory slot only, is shown once on the sign-in screen, and a reload by
    // hand before signing in loses it (FR-104, DOC-009 — the one documented
    // limit; the spec row says the notice "was already shown once before the
    // reload").
    const deny = () => {
      throw new DOMException('denied', 'SecurityError')
    }
    const broken = { getItem: deny, setItem: deny, removeItem: deny, clear: deny, key: () => null, length: 0 }
    const real = window.sessionStorage
    Object.defineProperty(window, 'sessionStorage', { configurable: true, value: broken })
    try {
      const auth = await freshAuth()
      auth.registerUnsentCounter(() => ({ notKept: 1, mayNotSent: 0 }))
      window.location.hash = '#/chat/x'
      auth.forceLogout()
      expect(
        auth.consumeLoginNotice(),
        'without storage the memory slot still shows the notice once',
      ).toBe(
        'You were signed out of this browser. 1 message you had not sent was not kept. Sign in to continue.',
      )
    } finally {
      Object.defineProperty(window, 'sessionStorage', { configurable: true, value: real })
    }
    // The person reloads by hand before signing in: a fresh module registry is
    // the fresh page; without storage nothing survived it.
    vi.resetModules()
    const reloaded = await freshAuth()
    expect(reloaded.consumeLoginNotice(), 'nothing survives a reload without storage').toBeNull()
  })

  it('with storage available, the notice survives one reload by hand (FR-104 session storage)', async () => {
    const auth = await freshAuth()
    auth.registerUnsentCounter(() => ({ notKept: 1, mayNotSent: 0 }))
    window.location.hash = '#/chat/x'
    auth.forceLogout()
    // Reload by hand BEFORE any read: the fresh module finds the notice in
    // session storage — the "where available, in session storage" half of
    // FR-104 — and shows it there.
    vi.resetModules()
    const reloaded = await freshAuth()
    expect(
      reloaded.consumeLoginNotice(),
      'session storage carries the notice across the reload',
    ).toBe(
      'You were signed out of this browser. 1 message you had not sent was not kept. Sign in to continue.',
    )
    expect(reloaded.consumeLoginNotice(), 'and it is still one-shot there').toBeNull()
  })

  it('the notice is consumed once — a second visit shows none', async () => {
    const auth = await freshAuth()
    auth.registerUnsentCounter(() => ({ notKept: 0, mayNotSent: 0 }))
    auth.forceLogout()
    expect(auth.consumeLoginNotice()).toBe('You were signed out of this browser. Sign in to continue.')
    expect(auth.consumeLoginNotice(), 'one-shot: no notice on the next visit').toBeNull()
  })
})
