/**
 * Finding-F62.audit.test.tsx — visual audit part 2, F62 (Memory model list
 * opens over its own labels).
 *
 * Oracle sources (never the implementation):
 *   - audit2.txt F62 (Verified): at 1280 the Memory model list opens upward
 *     over "Primary model", the card heading and part of the subtitle. At 768
 *     and 375 the checker could not open it (click timed out; cause unknown).
 *   - Observable outcome under test: the Memory model list never opens over
 *     its own labels.
 *   - Main decision 2026-12-04 (3), option (b): the shared
 *     ui/model-selector.tsx stays unchanged (a kit component other teams
 *     use); the fix is the scroll-plus-spacer contract in MemorySection — the
 *     section makes room below while a list is open, so the list opens
 *     downward in a real browser instead of flipping over its own labels.
 *     Pinned here: the jsdom-expressible half — while a recap list is open
 *     the section renders extra list room below (aria-hidden spacer), and it
 *     goes away when the list closes. Paired browser check (needs a real
 *     browser; jsdom has no layout): at 1280, 768 and 375 the open list's top
 *     stays below the trigger's bottom — it never covers the "Primary model"
 *     label or the card heading.
 */

import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { sectionG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'

afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.restoreAllMocks() })

async function openRecapPicker() {
  transportG1()
  sectionG1('memory')
  const trigger = await screen.findByTestId('recap-model-trigger', {}, { timeout: 10_000 })
  await userEvent.click(trigger)
  return trigger
}

describe('F62 — the Memory model list never opens over its own labels', () => {
  it('while a recap list is open the section renders list room below it, and the room goes away when the list closes', async () => {
    const trigger = await openRecapPicker()
    await screen.findByRole('dialog', {}, { timeout: 10_000 })
    // Main decision 3 (b): the section makes room below the open list — the
    // spacer is the jsdom-visible half of the scroll-plus-spacer outcome
    // that keeps the list below its labels in a real browser.
    const room = document.querySelector('[data-testid="recap-model-list-room"]')
    expect(
      room,
      'F62: audit — the model list opened upward over the "Primary model" label, the card heading and the subtitle; while the list is open the Memory section must make room below it so the list opens downward, never over its own labels',
    ).not.toBeNull()
    expect(
      room!.getAttribute('aria-hidden'),
      'F62: the list room is empty spacer — it must be hidden from assistive tech',
    ).toBe('true')

    await userEvent.click(trigger) // close the list
    expect(
      document.querySelector('[data-testid="recap-model-list-room"]'),
      'F62: the list room exists only while a list is open — it must not linger after the list closes',
    ).toBeNull()
  })
})
