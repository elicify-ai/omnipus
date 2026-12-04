/*
 * AuthMethodControl.kitRadio.test.tsx — task #2083: the sign-in methods move
 * to the kit RadioGroup (founder Q3 answer A; plan §3, §4c cases 1-5 and 7;
 * pattern: Sandbox commit 86c744d7e). Written RED against release b760381b4,
 * where the group is a hand-made role="radiogroup" of native
 * <input type="radio"> cards: every native input is a Tab stop, arrow keys
 * do nothing, the accessible name is the whole card text, and the option
 * test ids sit on <label> wrappers.
 *
 * Oracle: the plan and ADR-068 FR-006 (catalog order, FIRST option
 * pre-selected), never the current implementation. Every expected string is
 * exact: the group is named by the visible "Sign-in method" heading, each
 * radio is named by the catalog row's name, the helper line is the radio's
 * description, the selection is exposed through aria-checked, and the test
 * ids stay on the kit radio elements themselves.
 *
 * Not covered here, on purpose: the FR-070 coarse-pointer tokens (the
 * re-aimed AuthMethodControl.radioTarget.test.tsx owns plan case 6 — not
 * both files), the kit's own Home/End/wrap/Space keyboard contract
 * (src/components/ui/radio-group.test.tsx), an option with no helper line
 * (behaviour unchanged by this task), and the physical 44 px box on a touch
 * viewport (plan §5 keeps that a browser check, hands-on row H1). Two
 * sign-in rows need a test catalog: today's real catalog offers at most one
 * sign-in row per company (WU-24), so the group never renders on real data
 * (plan §1).
 */
import { describe, expect, it, vi } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { AuthMethodControl, type SignInOption } from './AuthMethodControl'

/**
 * `name` of provider id openai-chatgpt in
 * pkg/providers/catalog/data/providers_catalog.json. The SPA test fixture
 * spells this row "ChatGPT (sign in)"; that spelling is not the catalog name
 * (review N3). The fixture and the name assertions both use this string.
 */
const CHATGPT_CATALOG_NAME = 'ChatGPT (subscription)'
/** Spec-owned helper copy for the one real sign-in row (FR-006 / §5 item 2). */
const CHATGPT_HELPER = "Uses your ChatGPT plan's included usage"
/** Test-only helper copy for the second row, passed through the option prop. */
const CODEX_HELPER = 'Uses Codex with your ChatGPT account'

/** Two sign-in rows for one company, catalog order (FR-006), both with a helper line. */
const TWO_SIGN_IN_ROWS: SignInOption[] = [
  { providerId: 'openai-chatgpt', label: CHATGPT_CATALOG_NAME },
  { providerId: 'openai-codex', label: 'Codex', helper: CODEX_HELPER },
]

/**
 * Same rows without the explicit helper on the second one: U4-C4 locates the
 * radio by its accessible name, which must be the catalog name alone.
 */
const TWO_ROWS_NO_EXPLICIT_HELPER: SignInOption[] = [
  { providerId: 'openai-chatgpt', label: CHATGPT_CATALOG_NAME },
  { providerId: 'openai-codex', label: 'Codex' },
]

describe('AuthMethodControl — sign-in options are the kit RadioGroup (task #2083, plan §4c)', () => {
  it('renders the group named "Sign-in method" with both rows as kit radios in catalog order, the first aria-checked (FR-006)', () => {
    render(<AuthMethodControl companyName="OpenAI" signInOptions={TWO_SIGN_IN_ROWS} />)

    const signin = screen.getByTestId('auth-method-control-signin')
    expect(
      signin.querySelectorAll('input[type="radio"]'),
      'plan §3 / R1: no native <input type="radio"> remains — the kit RadioGroupItem IS the radio',
    ).toHaveLength(0)

    const group = screen.getByRole('radiogroup', { name: 'Sign-in method' })
    const radios = within(group).getAllByRole('radio')
    for (const radio of radios) {
      expect(
        radio,
        'plan §3: the accessible role is radio on a button, not a native input',
      ).toBeInstanceOf(HTMLButtonElement)
    }
    expect(
      radios.map((radio) => radio.getAttribute('data-testid')),
      'FR-006: catalog order, each option test id on the radio itself',
    ).toEqual([
      'auth-method-control-signin-option-openai-chatgpt',
      'auth-method-control-signin-option-openai-codex',
    ])
    expect(
      radios[0],
      'FR-006: the FIRST catalog option is pre-selected, exposed as aria-checked="true"',
    ).toHaveAttribute('aria-checked', 'true')
    expect(radios[1]).toHaveAttribute('aria-checked', 'false')
  })

  it('names each radio with the catalog name and describes it with the helper line', () => {
    render(<AuthMethodControl companyName="OpenAI" signInOptions={TWO_SIGN_IN_ROWS} />)

    const chatgpt = screen.getByRole('radio', { name: CHATGPT_CATALOG_NAME })
    const codex = screen.getByRole('radio', { name: 'Codex' })
    expect(chatgpt).toHaveAttribute(
      'aria-describedby',
      'auth-method-control-signin-openai-chatgpt-helper',
    )
    expect(codex).toHaveAttribute(
      'aria-describedby',
      'auth-method-control-signin-openai-codex-helper',
    )
    expect(
      within(chatgpt).getByText(CHATGPT_HELPER),
      'plan §3: the helper line renders INSIDE the radio element, carrying the description id',
    ).toHaveAttribute('id', 'auth-method-control-signin-openai-chatgpt-helper')
    expect(
      within(codex).getByText(CODEX_HELPER),
      'plan §3: the explicit-helper option renders its helper line inside its radio too',
    ).toHaveAttribute('id', 'auth-method-control-signin-openai-codex-helper')
  })

  it('gives the group one Tab stop: the checked radio is tabindex 0 and every other radio is tabindex -1', () => {
    render(<AuthMethodControl companyName="OpenAI" signInOptions={TWO_SIGN_IN_ROWS} />)

    const radios = within(screen.getByRole('radiogroup', { name: 'Sign-in method' })).getAllByRole('radio')
    expect(radios, 'plan §4c case 3: two sign-in radios').toHaveLength(2)
    expect(radios[0], 'the checked option is the one Tab stop').toHaveAttribute('tabindex', '0')
    expect(
      radios[1],
      'roving tabindex: the unchecked option is not a second Tab stop (today every native input is tabindex 0)',
    ).toHaveAttribute('tabindex', '-1')
    expect(
      radios.filter((radio) => radio.getAttribute('tabindex') === '0'),
      'exactly one Tab stop in the group',
    ).toHaveLength(1)
  })

  it('selects the next option with ArrowDown, moving focus and reporting the change to the caller', async () => {
    const user = userEvent.setup()
    const onSignInProviderChange = vi.fn()
    render(
      <AuthMethodControl
        companyName="OpenAI"
        signInOptions={TWO_SIGN_IN_ROWS}
        onSignInProviderChange={onSignInProviderChange}
      />,
    )

    await user.tab()
    await user.tab()
    await user.tab()
    expect(within(screen.getByRole('radiogroup', { name: 'Sign-in method' })).getAllByRole('radio')[0])
      .toHaveFocus()

    await user.keyboard('{ArrowDown}')

    const codex = screen.getByTestId('auth-method-control-signin-option-openai-codex')
    expect(
      codex,
      'WAI-ARIA radio group pattern: ArrowDown moves focus AND selects the adjacent option',
    ).toHaveFocus()
    expect(codex).toHaveAttribute('aria-checked', 'true')
    expect(screen.getByTestId('auth-method-control-signin-option-openai-chatgpt')).toHaveAttribute(
      'aria-checked',
      'false',
    )
    expect(
      onSignInProviderChange,
      'once on mount with the resolved default, then once for the arrow selection',
    ).toHaveBeenNthCalledWith(1, 'openai-chatgpt')
    expect(onSignInProviderChange).toHaveBeenNthCalledWith(2, 'openai-codex')
    expect(onSignInProviderChange).toHaveBeenCalledTimes(2)
  })

  it('selects the second row when its card is clicked, and Sign in signs in with that row', async () => {
    const user = userEvent.setup()
    const onSignInProviderChange = vi.fn()
    const onSignIn = vi.fn()
    render(
      <AuthMethodControl
        companyName="OpenAI"
        signInOptions={TWO_SIGN_IN_ROWS}
        onSignInProviderChange={onSignInProviderChange}
        onSignIn={onSignIn}
      />,
    )

    await user.click(screen.getByTestId('auth-method-control-signin-option-openai-codex'))

    expect(
      screen.getByTestId('auth-method-control-signin-option-openai-codex'),
      'clicking the option card selects it, exposed as aria-checked="true"',
    ).toHaveAttribute('aria-checked', 'true')
    expect(screen.getByTestId('auth-method-control-signin-option-openai-chatgpt')).toHaveAttribute(
      'aria-checked',
      'false',
    )
    expect(onSignInProviderChange).toHaveBeenCalledTimes(2)
    expect(onSignInProviderChange).toHaveBeenLastCalledWith('openai-codex')

    await user.click(screen.getByTestId('auth-method-control-signin-start'))
    expect(
      onSignIn,
      'plan §3 point 6: Sign in opens the dialog for the SELECTED option',
    ).toHaveBeenCalledTimes(1)
    expect(onSignIn).toHaveBeenCalledWith('openai-codex')
  })

  it('selects an option when its visible label text is clicked — the label is inside the radio (U4-C4)', async () => {
    const user = userEvent.setup()
    // No explicit helper on the second row: the accessible name must be the
    // catalog name alone, so the radio is located the way an operator reaches it.
    const { container } = render(
      <AuthMethodControl companyName="OpenAI" signInOptions={TWO_ROWS_NO_EXPLICIT_HELPER} />,
    )

    const codex = screen.getByRole('radio', { name: 'Codex' })
    expect(
      codex.contains(screen.getByText('Codex')),
      'U4-C4: the visible label text is INSIDE the radio element — the card is the radio, there is no separate <label>',
    ).toBe(true)

    await user.click(screen.getByText('Codex'))
    expect(codex).toHaveAttribute('aria-checked', 'true')

    expect(
      container.querySelectorAll('label').length,
      'plan §4c case 5: no separate <label> element remains anywhere in the control',
    ).toBe(0)
  })

  it('keeps the group and per-option test ids, on the group element and the radio items themselves', () => {
    render(<AuthMethodControl companyName="OpenAI" signInOptions={TWO_SIGN_IN_ROWS} />)

    expect(
      screen.getByTestId('auth-method-control-signin-options'),
      'plan §3: the group keeps its test id and its role',
    ).toHaveAttribute('role', 'radiogroup')
    expect(
      screen.getByTestId('auth-method-control-signin-option-openai-chatgpt'),
      'plan §4c case 7: the per-option test id sits on the kit radio item itself (role="radio")',
    ).toHaveAttribute('role', 'radio')
    expect(screen.getByTestId('auth-method-control-signin-option-openai-codex')).toHaveAttribute(
      'role',
      'radio',
    )
    expect(screen.getByTestId('auth-method-control-signin-option-openai-chatgpt')).toBe(
      screen.getByRole('radio', { name: CHATGPT_CATALOG_NAME }),
    )
    expect(screen.getByTestId('auth-method-control-signin-option-openai-codex')).toBe(
      screen.getByRole('radio', { name: 'Codex' }),
    )
  })
})
