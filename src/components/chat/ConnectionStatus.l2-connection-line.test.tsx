// ConnectionStatus.l2-connection-line.test.tsx — notifications spec §11.3
// (browser↔server loss) + VS-5/D84: both connection surfaces read the
// unreachable sentence, and the reassurance claim is gone. RED (landing 2
// UI): ChatConnectionStatusLine renders today's copy — "No internet
// connection. Your agents keep working." / "Can't reach Omnipus right now.
// Your agents keep working." — every assertion below is red until the texts
// change.
//
// Oracles come from the SPEC ONLY (docs/internal/specs/notifications-spec.md):
//   - §11.3: server unreachable → "Can't reach the server right now. This
//     page reconnects on its own when it's back." on both the banner and the
//     chat line; offline → the offline form (VOICE samples §18): "Your device
//     isn't connected to the internet. This page reconnects on its own when
//     it's back — your messages and your agents' work are kept."
//   - D84 / VS-5: the baseline sentence "Your agents keep working." is not
//     used on either surface. After reconnecting, "Up to date" shows briefly
//     (existing behaviour, kept).
//   - Round-2 R2-MAJ-013: the browser cannot tell a dropped connection from a
//     stopped gateway, so neither surface claims what the server or the
//     agents are doing.
//   - §7.5: these lines are client-only and never enter history (the store
//     half is pinned in chat.system-lines.test.ts).
//
// The app-wide banner is GREEN's new AppShell-area surface; this file pins
// the SENTENCES through the existing chat line — the banner must reuse the
// same two sentences (§11.3 pins one text per surface pair, not two).

import { describe, it, expect } from 'vitest'
import { render, screen } from '@testing-library/react'
import { ChatConnectionStatusLine } from './ConnectionStatus'

describe('§11.3/D84 — the browser↔server loss line', () => {
  it('server unreachable reads the unreachable sentence (§11.3)', () => {
    const { container } = render(<ChatConnectionStatusLine state="unreachable" />)
    expect(container.textContent).toContain("Can't reach the server right now. This page reconnects on its own when it's back.")
  })

  it('offline reads the offline form (VOICE samples §18, FE-077)', () => {
    const { container } = render(<ChatConnectionStatusLine state="offline" />)
    expect(container.textContent).toContain("Your device isn't connected to the internet. This page reconnects on its own when it's back — your messages and your agents' work are kept.")
  })

  it('neither surface claims the agents keep working — D84 removes the baseline sentence from the visible text AND every accessible name (VS-5: "not used on either surface", tooltips included)', () => {
    for (const state of ['unreachable', 'offline'] as const) {
      const { container } = render(<ChatConnectionStatusLine state={state} />)
      expect(container.textContent).not.toContain('keep working')
      expect(container.textContent).not.toContain('agents keep')
      // The sentence survives in attributes even when the visible copy is
      // fixed: tooltips and labels feed the accessible name. Sweep every
      // aria-label / title in the rendered surface.
      for (const el of Array.from(container.querySelectorAll('[aria-label], [title]'))) {
        const name = el.getAttribute('aria-label') ?? el.getAttribute('title') ?? ''
        expect(name, `${el.tagName}[${state}] accessible name`).not.toContain('keep working')
        expect(name, `${el.tagName}[${state}] accessible name`).not.toContain('agents keep')
      }
    }
  })

  it('neither surface claims what the server or the agents are doing (R2-MAJ-013)', () => {
    for (const state of ['unreachable', 'offline'] as const) {
      const { container } = render(<ChatConnectionStatusLine state={state} />)
      expect(container.textContent).not.toMatch(/\bagents?\b\s+(are|keep|still)/i)
    }
  })

  it('after reconnect, "Up to date" shows briefly (kept, §11.3)', () => {
    render(<ChatConnectionStatusLine state="back" />)
    expect(screen.getByText('Up to date')).not.toBeNull()
  })

  it('the line announces itself politely once (role status, aria-live)', () => {
    const { container } = render(<ChatConnectionStatusLine state="unreachable" />)
    const status = container.querySelector('[role="status"][aria-live="polite"]')
    expect(status).not.toBeNull()
    expect(status!.textContent).toContain("Can't reach the server right now.")
  })
})
