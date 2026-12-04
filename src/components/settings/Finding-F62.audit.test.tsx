/**
 * Finding-F62.audit.test.tsx — visual audit part 2, F62 (Memory model list
 * opens over its own labels).
 *
 * Oracle sources (never the implementation):
 *   - audit2.txt F62 (Verified): at 1280 the Memory model list opens upward
 *     over "Primary model", the card heading and part of the subtitle.
 *   - Observable outcome under test: the Memory model list never opens over
 *     its own labels — the picker opens downward (side=bottom), so the
 *     popover cannot cover the "Primary model" label and the card heading
 *     above it.
 *   - plan.md lane B: the fix lives in MemorySection using the picker's
 *     existing side/placement contract — never a local re-implementation.
 *
 * jsdom has no layout, so the trigger-near-the-viewport-bottom geometry that
 * makes the popover flip upward is simulated at the layout boundary
 * (getBoundingClientRect / window.innerHeight stubs — the process edge), and
 * the assertion is the placement Radix actually computes from that geometry
 * (data-side). The audit's own visual fact stays a browser check.
 */

import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { sectionG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'

afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.restoreAllMocks() })

/** The recap picker trigger sits low in the viewport and the open list is
 *  tall — the geometry the audit measured at 1280. */
function stubLowTriggerLayout() {
  vi.spyOn(window, 'innerHeight', 'get').mockReturnValue(768)
  const original = HTMLElement.prototype.getBoundingClientRect
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
    const rect = original.call(this)
    if (this.getAttribute('data-testid') === 'recap-model-trigger') {
      return { ...rect, top: 600, bottom: 636, height: 36, width: 200, left: 10, right: 210, x: 10, y: 600, toJSON: () => ({}) } as DOMRect
    }
    if (this.getAttribute('role') === 'dialog') {
      return { ...rect, top: 0, bottom: 400, height: 400, width: 288, left: 10, right: 298, x: 10, y: 0, toJSON: () => ({}) } as DOMRect
    }
    return rect
  })
}

async function openRecapPicker() {
  transportG1()
  sectionG1('memory')
  const trigger = await screen.findByTestId('recap-model-trigger', {}, { timeout: 10_000 })
  await userEvent.click(trigger)
  return trigger
}

describe('F62 — the Memory model list never opens over its own labels', () => {
  it('with the trigger near the viewport bottom, the open list stays anchored below (side=bottom)', async () => {
    stubLowTriggerLayout()
    await openRecapPicker()
    const popover = await screen.findByRole('dialog', {}, { timeout: 10_000 })
    // Radix sets data-side only after the popper's first position pass (a
    // rAF in jsdom); wait for the attribute so the oracle below can never
    // fail on a not-yet-positioned popover.
    await waitFor(() => expect(popover).toHaveAttribute('data-side'), { timeout: 10_000 })
    expect(
      popover.getAttribute('data-side'),
      'F62: audit — the model list opened upward over the "Primary model" label, the card heading and the subtitle; with the trigger near the viewport bottom the list must still open downward (side=bottom), never flip over its own labels',
    ).toBe('bottom')
  })
})
