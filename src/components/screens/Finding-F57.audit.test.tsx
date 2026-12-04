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
 * Tab stop, so the keyboard ring never needs to appear on it. jsdom cannot
 * compute :focus-visible matching, so the DOM contract asserted here is the
 * attribute that keeps the global ring off the heading — needs visual check
 * in a browser (mouse-open shows no outline; keyboard use elsewhere
 * unaffected).
 */

import { afterEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { appG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'

afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.restoreAllMocks() })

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
})
