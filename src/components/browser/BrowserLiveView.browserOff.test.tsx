// BrowserLiveView.browserOff.test.tsx — issue #1302.
//
// With tools.browser.enabled=false the gateway refuses the live view with ONE
// browser_status{state:'error'} frame — "the browser is switched off in the
// settings (tools.browser.enabled=false)" — and closes the connection
// (pkg/gateway/browser_ws.go's config gate, commit d0a5624fe). Before the
// frontend fix the panel showed that raw operator string, wiped it again the
// moment the server's close fired, and reconnected into the same refusal five
// times before ending on an unrelated "Lost connection to the live browser
// view…" with a Retry that could only fail the same way again.
//
// The expected panel sentence is fixed by #1302: one plain sentence naming
// the setting, because the Settings page has no switch
// for tools.browser.enabled — it is edited in the server config
// (docs/browser.md). Deliberately NOT read off the implementation.
//
// Harness mirrors the sibling suites: BrowserLiveWsConnection is mocked so a
// browser_status frame can be delivered straight into the component's own
// onStatus callback. The no-reconnect half of the fix is proven where the
// policy lives — src/lib/browserLiveWs.test.ts runs the REAL
// BrowserLiveWsConnection against a mock WebSocket.

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import { act } from 'react'
import type { BrowserLiveWsCallbacks } from '@/lib/browserLiveWs'

const { callbacksRef, constructorCount, instancesRef } = vi.hoisted(() => ({
  callbacksRef: { current: null as BrowserLiveWsCallbacks | null },
  constructorCount: { current: 0 },
  instancesRef: { current: [] as Array<{ connect: (args?: unknown) => void }> },
}))

vi.mock('@/lib/browserLiveWs', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/browserLiveWs')>()
  return {
    ...actual,
    BrowserLiveWsConnection: vi.fn().mockImplementation(
      function (_sessionId: string, _agentId: string, callbacks: BrowserLiveWsCallbacks) {
        constructorCount.current++
        callbacksRef.current = callbacks
        const instance = {
          connect: vi.fn(),
          detach: vi.fn(),
          close: vi.fn(),
          sendInput: vi.fn(),
          sendControl: vi.fn(() => true),
          sendViewport: vi.fn(() => true),
          sendWebRTCOffer: vi.fn(() => true),
          sendTabAction: vi.fn(() => true),
          isConnected: true,
        }
        instancesRef.current.push(instance)
        return instance
      },
    ),
  }
})

import { BrowserLiveView } from './BrowserLiveView'

/** The verbatim refusal pkg/gateway/browser_ws.go's config gate sends before closing. */
const GATEWAY_REFUSAL = 'the browser is switched off in the settings (tools.browser.enabled=false)'
/** The one plain sentence the panel must show instead (#1302: the
 * state, the setting named because the Settings page has no switch for it,
 * and the one way forward — one sentence, the corpus's em-dash style). */
const PLAIN_SENTENCE =
  'The browser is switched off in the settings (tools.browser.enabled) — an operator can turn it back on.'

/** Delivers the browser-off refusal exactly as the gateway sends it on a
 * fresh /api/v1/browser/ws connect: open → attach → one error status frame. */
function deliverRefusal() {
  act(() => {
    callbacksRef.current?.onConnected?.()
  })
  act(() => {
    callbacksRef.current?.onStatus({ type: 'browser_status', state: 'error', message: GATEWAY_REFUSAL })
  })
}

/** Delivers the sequence an ALREADY-ATTACHED panel sees when the operator
 * switches the browser off mid-session: the connection is up and
 * the server has confirmed the attachment; the gateway then sends the same
 * refusal and closes the socket. */
function deliverAttachedThenRefusal() {
  act(() => {
    callbacksRef.current?.onConnected?.()
  })
  act(() => {
    callbacksRef.current?.onStatus({ type: 'browser_status', state: 'attached' })
  })
  act(() => {
    callbacksRef.current?.onStatus({ type: 'browser_status', state: 'error', message: GATEWAY_REFUSAL })
  })
}

beforeEach(() => {
  vi.clearAllMocks()
  callbacksRef.current = null
  constructorCount.current = 0
  instancesRef.current = []
})

describe('BrowserLiveView — the browser is switched off in the settings (#1302)', () => {
  it('shows the one plain sentence naming the setting, not the raw refusal', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" />)
    deliverRefusal()

    expect(screen.getByText(PLAIN_SENTENCE)).toBeInTheDocument()
  })

  it('never shows the gateway\'s raw operator string with the =false suffix', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" />)
    deliverRefusal()

    expect(screen.queryByText(GATEWAY_REFUSAL)).not.toBeInTheDocument()
    expect(screen.queryByText(/tools\.browser\.enabled=false/)).not.toBeInTheDocument()
  })

  // The server closes the connection right after the refusal frame. The
  // sentence must survive that close — it describes a setting state, not a
  // transient transport drop, and it is the only honest thing the panel has
  // to say. Before the fix, onDisconnected wiped statusIsError and the panel
  // fell back to "Connecting to the live browser…" while it re-refused.
  it('keeps the sentence after the server closes the connection', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" />)
    deliverRefusal()
    act(() => {
      callbacksRef.current?.onDisconnected?.()
    })

    expect(screen.getByText(PLAIN_SENTENCE)).toBeInTheDocument()
    expect(screen.queryByText(/Connecting to the live browser/)).not.toBeInTheDocument()
  })

  // The manual Retry stays usable — once the operator has flipped
  // tools.browser.enabled back on, Retry starts a genuinely fresh attempt
  // (new connection) instead of only clearing text.
  it('offers Retry; clicking it clears the sentence and opens a fresh connection', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" />)
    deliverRefusal()
    expect(screen.getByText(PLAIN_SENTENCE)).toBeInTheDocument()
    expect(screen.getByTestId('browser-live-retry')).toBeInTheDocument()

    const attemptsBefore = constructorCount.current
    fireEvent.click(screen.getByTestId('browser-live-retry'))

    expect(screen.queryByText(PLAIN_SENTENCE)).not.toBeInTheDocument()
    expect(constructorCount.current).toBe(attemptsBefore + 1)
  })

  // The refusal also arrives on an ALREADY-ATTACHED
  // panel — the gateway sends the same frame and closes the socket. The panel
  // must land in the same off state as a fresh connection would (sentence
  // survives the close), and Retry must open a completely fresh connection
  // whose attach round-trip starts again — never a new video offer on the
  // old, refused attachment.
  it('an attached panel shows the sentence after the refusal and close; Retry opens a fresh connection with a new attach', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" />)
    deliverAttachedThenRefusal()
    act(() => {
      callbacksRef.current?.onDisconnected?.()
    })

    expect(screen.getByText(PLAIN_SENTENCE)).toBeInTheDocument()
    expect(screen.queryByText(/Connecting to the live browser/)).not.toBeInTheDocument()

    const attemptsBefore = constructorCount.current
    fireEvent.click(screen.getByTestId('browser-live-retry'))

    expect(screen.queryByText(PLAIN_SENTENCE)).not.toBeInTheDocument()
    expect(constructorCount.current).toBe(attemptsBefore + 1)
    // The fresh connection actually starts its attach handshake — not just a
    // constructed object sitting idle.
    expect(instancesRef.current.at(-1)?.connect).toHaveBeenCalled()
  })

  // A hazard the retry path must close: Retry clicked while the connection
  // is still up (before the server's close lands). connectedRef and
  // browserAttachedRef are both still true at that moment, so Retry's old
  // logic took the media-only branch — another video offer over the OLD
  // connection and its refused attachment — and no new connection was ever
  // opened. The refusal must retire the attachment the moment it arrives, so
  // Retry can only ever take the fresh-connection branch.
  it('Retry clicked before the server close still opens a fresh connection — never a new video offer on the old attachment', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" />)
    deliverAttachedThenRefusal()

    expect(screen.getByText(PLAIN_SENTENCE)).toBeInTheDocument()
    const attemptsBefore = constructorCount.current
    fireEvent.click(screen.getByTestId('browser-live-retry'))

    expect(constructorCount.current).toBe(attemptsBefore + 1)
    expect(instancesRef.current.at(-1)?.connect).toHaveBeenCalled()
  })

  // The state is announced, like the panel's other error surfaces.
  // The sentence must sit INSIDE a status region: the empty-state body exists
  // from mount with the connecting spinner, so the content swap to the
  // sentence happens inside a live region and is announced politely. (Not
  // getByRole('status'): the screen is deliberately NOT unique in that role —
  // every catalogued Button renders its own sr-only status region,
  // button.tsx::ActionAnnouncement — so the assertion scopes to the notice's
  // own ancestor region instead.)
  it('announces the state through a status region', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" />)
    deliverRefusal()

    const notice = screen.getByText(PLAIN_SENTENCE)
    expect(notice.closest('[role="status"]')).not.toBeNull()
  })

  // Preservation pin for #1302 — green before and after by nature: every
  // OTHER browser_status error keeps today's exact behaviour. The sibling
  // live-view gate's message names a DIFFERENT switch and must render
  // verbatim with none of the browser-off treatment.
  it('leaves every other browser_status error exactly as it was', () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" />)
    act(() => {
      callbacksRef.current?.onConnected?.()
    })
    act(() => {
      callbacksRef.current?.onStatus({
        type: 'browser_status',
        state: 'error',
        message: 'live browser view is disabled (tools.browser.live_view_enabled=false)',
      })
    })

    expect(
      screen.getByText('live browser view is disabled (tools.browser.live_view_enabled=false)'),
    ).toBeInTheDocument()
    expect(screen.queryByText(PLAIN_SENTENCE)).not.toBeInTheDocument()
  })
})
