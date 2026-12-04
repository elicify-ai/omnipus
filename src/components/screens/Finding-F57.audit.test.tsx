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
import { act, cleanup, screen, waitFor } from '@testing-library/react'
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
})
