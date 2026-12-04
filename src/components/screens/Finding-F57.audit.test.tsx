/**
 * Finding-F57.audit.test.tsx — visual audit part 2, F57 (section title
 * focus ring).
 *
 * Oracle sources (never the implementation):
 *   - audit2.txt F57: after opening a section, the big section title shows a
 *     yellow outline "wider than the column" — it looks like a stray
 *     selection box (cause inferred: a focus ring after a mouse click).
 *     Observable outcome under test: after a section opens, the section title
 *     has no visible focus ring unless focus came from the keyboard
 *     (:focus-visible).
 *   - settings-redesign-spec.md design rules: "One focus ring everywhere: the
 *     product's single :focus-visible rule … no component draws its own".
 *   - omnipus-design-system rule 7: the entire product's focus ring comes
 *     from the single globals.css :focus-visible rule; the only per-element
 *     escape is `data-no-focus-ring` (sanctioned for a surface that owns its
 *     focus presentation), and `focus-visible:*` utilities are banned.
 *
 * The section heading is a programmatic focus target (tabIndex -1, spec
 * FR-035: focus moves to the open section's heading after a restart), never a
 * Tab stop. The shipped contract (second look, second-look-r2.md section 4,
 * W5) is input-dependent: after a pointer the heading carries
 * data-no-focus-ring; after a key it does not, including when the section was
 * opened from the keyboard. jsdom cannot compute :focus-visible matching, so
 * the DOM contract asserted here is that attribute.
 */

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useUiStore } from '@/store/ui'
import { appG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'

beforeEach(() => {
  // Focus navigation needs the real shell, not a live chat transport. Keep
  // this process edge unconnected; an unexpected chat send must be loud.
  vi.stubGlobal('WebSocket', class {
    static CONNECTING = 0; static OPEN = 1; static CLOSING = 2; static CLOSED = 3
    readyState = 0
    send() { throw new Error('F57 must not send a chat frame') }
    close() { this.readyState = 3 }
  })
})

afterEach(async () => {
  cleanup()
  await act(async () => {
    await new Promise<void>((resolve) => setTimeout(resolve, 0))
  })
  // Makes addToast run every time, so CHECK's store-timeout mutant executes.
  // Reset only this test-created toast through the real store subscription;
  // leave all other toasts and every unrelated production timeout untouched.
  act(() => {
    const existingIds = new Set(useUiStore.getState().toasts.map((toast) => toast.id))
    useUiStore.getState().addToast({ message: 'F57 fixture teardown', variant: 'default' })
    const created = useUiStore.getState().toasts.filter((toast) => !existingIds.has(toast.id))
    expect(created, 'F57 teardown: the fixture must create exactly one real, test-owned toast').toHaveLength(1)
    useUiStore.setState((state) => ({ toasts: state.toasts.filter((toast) => toast.id !== created[0].id) }))
  })
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

async function openGatewayThenMemory() {
  transportG1()
  await act(async () => { await appG1('/settings?tab=gateway') })
  await screen.findByRole('spinbutton', { name: 'Port' })
  await userEvent.click(screen.getByTestId('settings-nav-memory'))
  const heading = await screen.findByRole('heading', { name: 'Memory & recaps', level: 2 })
  return heading
}

describe('F57 — the section title shows no focus ring after a mouse-driven open', () => {
  it('opening a section moves focus to its title (the focus-target behaviour stays)', async () => {
    const heading = await openGatewayThenMemory()
    await waitFor(() =>
      expect(heading, 'premise: the open section title receives focus (FR-035 focus-target discipline)').toHaveFocus(),
    )
  })

  it('the section title carries data-no-focus-ring, so the single :focus-visible rule does not fire on it', async () => {
    const heading = await openGatewayThenMemory()
    expect(
      heading,
      'F57: the section title showed a focus-ring outline after opening a section by clicking; the heading is a programmatic focus target, not a control, so it must carry data-no-focus-ring and leave the ring keyboard-owned',
    ).toHaveAttribute('data-no-focus-ring')
  })

  it('the section title is never a Tab stop (tabIndex -1), so no keyboard user tabs onto a ring-less heading', async () => {
    const heading = await openGatewayThenMemory()
    expect(heading).toHaveAttribute('tabindex', '-1')
  })

  it('keyboard use keeps the ring: after a keydown the focused title no longer carries data-no-focus-ring', async () => {
    // W5 (FE second look, round 3b): "always ring-less" must fail. The
    // pointer escape is pointer-driven only — the shipped contract is that
    // ANY keydown clears the attribute, so a keyboard user (whose focus ring
    // is the only focus cue, design-system rule 7) always sees the ring. The
    // premise pins the pointer case first: the attribute must BE there after
    // the mouse-driven open (an always-ring-less title fails right here),
    // then a keydown must remove it (an always-ringed... an escape that
    // never clears fails there).
    const heading = await openGatewayThenMemory()
    expect(
      heading,
      'F57 premise (W5): after the mouse-driven open the title carries the pointer escape (data-no-focus-ring) — a title that never carries it shows a pointer-driven ring and fails here',
    ).toHaveAttribute('data-no-focus-ring')
    fireEvent.keyDown(document, { key: 'Tab' })
    expect(
      heading,
      'F57 (W5): after a keydown the focused title must NOT carry data-no-focus-ring — the ring is the keyboard user’s only focus cue, and the pointer escape is pointer-driven only; a title that stays ring-less across keyboard use fails here',
    ).not.toHaveAttribute('data-no-focus-ring')
  })

  it('opening a section with Enter on the nav item leaves the focused title without data-no-focus-ring', async () => {
    // W5 keyboard-open case (second-look-r2.md section 4). The mouse-then-keydown
    // test above stays exactly as strict: it still requires the pointer escape
    // after a click, and it still requires a later keydown to clear it. This
    // test is the case that test misses. A focus handler that puts the
    // attribute back on every focus survives a keydown that clears it, because
    // nothing focuses the title again. Opening from the keyboard focuses the
    // title AFTER the key, so the attribute must still be absent once that
    // focus has landed.
    //
    // jsdom treats only a click as an activation event
    // (jsdom EventTarget-impl isActivationEvent), so Enter on a link does not
    // follow it. A browser fires keydown Enter and then a click with no
    // pointerdown. The test fires that same pair: keydown Enter on the nav
    // item, then click with no pointer event. A pointerdown would be the mouse
    // path and would hide this bug.
    transportG1()
    await act(async () => { await appG1('/settings?tab=gateway') })
    await screen.findByRole('spinbutton', { name: 'Port' })
    const nav = screen.getByTestId('settings-nav-memory')
    nav.focus()
    fireEvent.keyDown(nav, { key: 'Enter', code: 'Enter' })
    fireEvent.click(nav)
    const heading = await screen.findByRole('heading', { name: 'Memory & recaps', level: 2 })
    await waitFor(() =>
      expect(heading, 'premise: Enter on the nav item opened the section and focus landed on its title').toHaveFocus(),
    )
    expect(
      heading,
      'F57 (W5 keyboard open): after Enter on the nav item, once focus has landed on the title, the title must NOT carry data-no-focus-ring — a handler that puts the attribute back on every focus leaves a keyboard user ring-less',
    ).not.toHaveAttribute('data-no-focus-ring')
  })
})
