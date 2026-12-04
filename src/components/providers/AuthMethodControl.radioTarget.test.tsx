/*
 * U8-A follow-up / FR-070, re-aimed for the kit RadioGroup (task #2083, plan
 * §4a): the sign-in option card IS the radio now — a kit RadioGroupItem
 * rendered through the Button primitive — so the coarse-pointer 44 px minimum
 * comes from the radio element's OWN classes: the Button base's
 * pointer-coarse min-height/min-width tokens (src/components/ui/button.tsx,
 * the FR-070 / design-system rule 12 base class). This file no longer reads
 * the retired tap-area wrapper, its pseudo-element rule or the U47 reach
 * model; the retired rule itself stays in globals.css untouched, and the
 * instruments that still read it are not this file's concern.
 *
 * jsdom has no layout, so the token VALUE is grounded against the shipped
 * compiled stylesheet (stylesheetU2): --target-touch-minimum must resolve to
 * at least the FR-070 44 px minimum. The physical 44 px box on a real touch
 * viewport stays a browser check (plan §5, hands-on row H1). Containment is
 * the model check that replaces the old tap-reach bound: one card per
 * option, and no option sits inside another option.
 */
import { describe, expect, it } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import { AuthMethodControl, type SignInOption } from './AuthMethodControl'
import { atLeastTouchU2, stylesheetU2 } from '../../../tests/helpers/settings-u2-css'

/**
 * Two sign-in rows for one company, catalog order. Today's real catalog has
 * at most one sign-in row per company (WU-24), so the group only renders on
 * a test catalog with two rows (plan §1).
 */
/** `name` of openai-chatgpt in pkg/providers/catalog/data/providers_catalog.json. */
const CHATGPT_CATALOG_NAME = 'ChatGPT (subscription)'

const SIGN_IN_METHODS: SignInOption[] = [
  { providerId: 'openai-chatgpt', label: CHATGPT_CATALOG_NAME },
  { providerId: 'openai-codex', label: 'Codex' },
]

describe('U8-A sign-in method radios in the Connect sheet', () => {
  it('every radio element itself carries the coarse-pointer 44 px minimum (FR-070), and no option sits inside another option', async () => {
    render(<AuthMethodControl companyName="OpenAI" signInOptions={SIGN_IN_METHODS} />)

    const group = screen.getByRole('radiogroup', { name: 'Sign-in method' })
    const radios = within(group).getAllByRole('radio')
    expect(radios).toHaveLength(2)

    const css = await stylesheetU2()
    expect(
      atLeastTouchU2('var(--target-touch-minimum)', css),
      'FR-070: the touch-minimum token the radios carry must resolve to at least 44px in the shipped stylesheet',
    ).toBe(true)

    for (const radio of radios) {
      const name = radio.getAttribute('aria-label') ?? radio.id
      expect(
        radio.classList.contains('pointer-coarse:min-h-[var(--target-touch-minimum)]'),
        `${name}: the radio element itself carries the coarse-pointer minimum-height token (FR-070, Button base) — a native <input type="radio"> carries no classes`,
      ).toBe(true)
      expect(
        radio.classList.contains('pointer-coarse:min-w-[var(--target-touch-minimum)]'),
        `${name}: the radio element itself carries the coarse-pointer minimum-width token (FR-070, Button base)`,
      ).toBe(true)
    }

    for (const radio of radios) {
      for (const other of radios) {
        if (radio === other) continue
        expect(
          radio.contains(other),
          `${radio.getAttribute('aria-label')}: no option sits inside another option`,
        ).toBe(false)
      }
    }
  })
})
