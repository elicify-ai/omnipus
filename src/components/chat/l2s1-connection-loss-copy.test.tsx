// l2s1-connection-loss-copy.test.tsx — #1604 landing 2, STEP 1 (spec
// docs/internal/specs/notifications-spec.md §11.3 (D84, decision W1;
// R2-MAJ-013), §11.2 Browser↔server loss row, VS-5; landing-2 spec G6, FR-034).
//
// The browser↔server loss line must name the server and the page, and must
// never claim what the server or the agents are doing. D84 fixes the exact
// sentences:
//   server unreachable → "Can't reach the server right now. This page
//   reconnects on its own when it's back." (banner and chat line)
//   offline → the offline form (VOICE samples §18): "Your device isn't
//   connected to the internet. This page reconnects on its own when it's
//   back — your messages and your agents' work are kept."
//   resolved → "Up to date" shows briefly, then is removed.
// The baseline sentence "Your agents keep working." is not used on either
// surface (§13.1, VS-5, D84). Try again stays (§11.2 action column). Today
// the chat line still carries the dropped sentence on both problem states,
// so the first two tests are red until D84 lands.
import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { ChatConnectionStatusLine } from './ConnectionStatus'

const D84_UNREACHABLE = "Can't reach the server right now. This page reconnects on its own when it's back."
const D84_OFFLINE = "Your device isn't connected to the internet. This page reconnects on its own when it's back — your messages and your agents' work are kept."

describe('landing 2 connection-loss copy (§11.3 D84, VS-5)', () => {
  it('server unreachable reads the D84 sentence, not the agents-keep-working promise', () => {
    const { container } = render(<ChatConnectionStatusLine state="unreachable" />)
    expect(screen.getByText(D84_UNREACHABLE)).toBeTruthy()
    expect(container.textContent).not.toContain('keep working')
    expect(screen.getByText('Try again')).toBeTruthy()
  })

  it('offline reads the offline form, not the agents-keep-working promise', () => {
    const { container } = render(<ChatConnectionStatusLine state="offline" />)
    expect(screen.getByText(D84_OFFLINE)).toBeTruthy()
    expect(container.textContent).not.toContain('keep working')
    expect(screen.getByText('Try again')).toBeTruthy()
  })

  it('resolved reads Up to date (control — green today and at GREEN)', () => {
    render(<ChatConnectionStatusLine state="back" />)
    expect(screen.getByText('Up to date')).toBeTruthy()
  })
})
