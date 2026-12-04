/*
 * U8-A / FR-070 — re-aimed to the decided behaviour (F60 radios B, FE
 * 86c744d7e): the Sandbox choices use the catalogued RadioGroup. Each option
 * is a whole card that IS the radio (kit RadioGroupItem on the catalogued
 * Button primitive), so the coarse-pointer tap area is the card's own
 * pointer-coarse touch-minimum box — inside its own option, with no separate
 * wrapper and no [data-radio-target] hit-area expander. A fine pointer gets
 * no such box: the tokens are pointer-coarse-prefixed (coarse-only).
 * jsdom has no hit testing: the contract is the exact shipped kit tokens plus
 * the compiled-CSS reading of those tokens (touchContractU2, the same reading
 * the sweep uses); the physical elementFromPoint grid stays a browser check.
 */
import { afterEach, expect, it, vi } from 'vitest'
import { cleanup, waitFor } from '@testing-library/react'
import { jsonG1, sectionG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'
import { touchContractU2 } from '../../../tests/helpers/settings-u2-css'

afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.restoreAllMocks() })

// The catalogued Button base's coarse-only touch box (src/components/ui/
// button.tsx base classes) — a RadioGroupItem is that Button, so every
// Sandbox option card ships exactly these tokens on itself.
const KIT_RADIO_COARSE_BOX = [
  'pointer-coarse:min-h-[var(--target-touch-minimum)]',
  'pointer-coarse:min-w-[var(--target-touch-minimum)]',
] as const

it('U8-A: every Sandbox radio has a coarse-only touch-sized tap area inside its own option', async () => {
  const t = transportG1()
  t.on('GET', '/security/sandbox-config', () => jsonG1({
    ...t.defaults['/security/sandbox-config'] as object, workspace_path_guard: true,
  }))
  const { client } = sectionG1('sandbox')
  await waitFor(() => expect(t.calls.some((call) => call.path === '/security/sandbox-config')).toBe(true))
  await waitFor(() => expect(client.isFetching()).toBe(0))
  // F60 radios B: no native radio inputs remain anywhere in the section.
  expect(
    document.querySelector('input[type="radio"]'),
    'U8-A: the Sandbox choices are the kit RadioGroup — a native radio input must not remain',
  ).toBeNull()
  // The groups are the decided structure: named kit radio groups, one per
  // Sandbox boundary (mode, filesystem model, shell workspace limit).
  const groups = [...document.querySelectorAll('[role="radiogroup"]')]
  const groupNames = groups.map((group) => group.getAttribute('aria-label'))
  expect(
    groupNames,
    'U8-A: the Sandbox choices sit in their own named kit radio groups — Sandbox mode, Filesystem model, Shell workspace limit',
  ).toEqual(expect.arrayContaining(['Sandbox mode', 'Filesystem model', 'Shell workspace limit']))
  for (const group of groups) {
    const name = group.getAttribute('aria-label') ?? ''
    const cards = group.querySelectorAll('[role="radio"]')
    expect(
      cards.length,
      `${name}: a radio group renders its option cards (the cards ARE the radios)`,
    ).toBeGreaterThanOrEqual(2)
    for (const radio of [...cards] as HTMLElement[]) {
      const label = radio.getAttribute('aria-label') ?? radio.getAttribute('data-testid') ?? ''
      // The card is the radio: it carries its own checked state and name.
      expect(
        radio.getAttribute('aria-checked'),
        `${label}: the option card carries its own checked state (aria-checked)`,
      ).not.toBeNull()
      // Coarse-only, touch-sized, ON the option itself — the kit Button box.
      const classes = Array.from(radio.classList)
      for (const token of KIT_RADIO_COARSE_BOX) {
        expect(
          classes,
          `U8-A: ${label} — the coarse tap area lives inside its own option card; missing ${token}`,
        ).toContain(token)
      }
      expect(
        classes.some((c) => /^(?:min-[hw]|size)-\[var\(--target-touch-minimum\)\]$/.test(c)),
        `U8-A: ${label} — coarse-only: the touch-minimum box must not apply to a fine pointer (unprefixed token found)`,
      ).toBe(false)
      const contract = await touchContractU2(radio)
      expect(
        contract.height,
        `U8-A: ${label} — the card's own coarse box reaches the touch minimum in height`,
      ).toBe(true)
      expect(
        contract.width,
        `U8-A: ${label} — the card's own coarse box reaches the touch minimum in width`,
      ).toBe(true)
    }
  }
  // The workspace-limit cards keep their stable identities (U4-C4 sweeps them).
  for (const id of ['sandbox-workspace-limit-on', 'sandbox-workspace-limit-off']) {
    expect(
      document.querySelector(`[data-testid="${id}"]`),
      `U4-C4: ${id} keeps its stable identity on the option card`,
    ).not.toBeNull()
  }
})
