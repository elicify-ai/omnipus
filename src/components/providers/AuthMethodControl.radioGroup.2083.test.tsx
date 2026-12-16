/*
 * AuthMethodControl.radioGroup.2083.test.tsx — RED tests for issue #2083
 * "Providers sign-in method: move native radios to the kit RadioGroup"
 * (sub-issue of the low-priority UI fix epic #2056).
 *
 * Oracle sources, in order — never the implementation under test:
 *   • Issue #2083 and the Chief Architect ruling of 4 Dec 2026
 *     (decisions/2026-12-03-ca-1519-r8-v1-v7.md, F60 part, founder "Q3 A"):
 *     the sign-in methods move from the hand-made role="radiogroup" of native
 *     <input type="radio"> cards to the kit RadioGroup; RED test first.
 *   • The kit RadioGroup's documented contract
 *     (src/components/ui/radio-group.tsx, file header): a labelled
 *     role="radiogroup" of role="radio" items built on the Button primitive
 *     (never native inputs), controlled value/onValueChange, roving tabindex
 *     (exactly one Tab stop — the checked item), arrow keys that move focus
 *     AND immediately select (ArrowRight/ArrowDown forward, ArrowLeft/ArrowUp
 *     back), named via aria-label or aria-labelledby.
 *   • ADR-068 FR-005/FR-006/FR-028 as pinned by the existing
 *     AuthMethodControl.test.tsx: sign-in options in catalog order with the
 *     FIRST pre-selected, the helper line from the spec-owned copy table,
 *     the single-provider case rendering no radio group at all.
 *
 * Written RED against release/v0.1.1 152a094e72d94a868190514c0088043ef171b2bd,
 * where the group is native <input type="radio"> elements: the RED failure
 * lines are (a) native inputs present / kit RadioGroup absent, (b) every
 * native input carrying tabIndex 0 instead of the roving one-Tab-stop, and
 * (c) no arrow-key focus+selection movement. RED proof: the saved runner log
 * of the one narrow local run, /workspace/logs/2083/red/.
 *
 * Deliberately NOT covered here (and why):
 *   • The kit's own Home/End/wrap/Space key contract — owned by
 *     src/components/ui/radio-group.test.tsx; this file pins the call site,
 *     not the primitive. Wrap/loop orientation is not pinned: the APG radio
 *     pattern allows both and the kit default is loop.
 *   • The FR-070 coarse-pointer tap area — owned by the re-aimed
 *     AuthMethodControl.radioTarget.test.tsx (U8-A / FR-070 requirement kept,
 *     target-finding moved to the kit RadioGroupItem).
 *   • "A provider with no helper entry renders no helper line": no
 *     shape-neutral DOM oracle exists for it (helper text may live inside the
 *     kit item or beside it, associated via aria-describedby — both satisfy
 *     the brief), and the spec-owned copy table itself is already pinned by
 *     the existing AuthMethodControl.test.tsx.
 *   • Per-option data-testid placement — not part of this task's oracle; the
 *     existing suite pins only the test ids it actually uses.
 *
 * Per the RED phase of elicify-test-writing, step 4 stops at "see it red for
 * the right reason": the green run and the mutation proof belong to CHECK,
 * a different instance.
 */
import { describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { CATALOG_PROVIDERS } from '@/test/fixtures/providersCatalog'
import type { CatalogProvider } from '@/lib/api/generated/openapi-types'
import { AuthMethodControl, signInHelperCopy, type SignInOption } from './AuthMethodControl'

function catalogRow(id: string): CatalogProvider {
  const row = CATALOG_PROVIDERS.find((p) => p.id === id)
  if (!row) throw new Error(`fixture is missing provider ${id}`)
  return row
}

/** Sign-in options exactly as `ProviderDetailPanel` derives them: catalog order. */
function signInOptionsFor(...ids: string[]): SignInOption[] {
  return ids
    .map(catalogRow)
    .filter((row) => row.auth_methods.includes('sign_in'))
    .map((row) => ({ providerId: row.id, label: row.name }))
}

/**
 * Two sign-in rows for one company, catalog order (FR-006). Today's real
 * catalog offers at most ONE sign-in row per company (WU-24: openai-chatgpt),
 * so the multi-option group only renders on caller-supplied options — the
 * labels are the fixture row's own name and a plain test label, not
 * hand-copied strings.
 */
const FIRST_PROVIDER: SignInOption = {
  providerId: 'openai-chatgpt',
  label: catalogRow('openai-chatgpt').name,
}
const SECOND_PROVIDER: SignInOption = {
  providerId: 'openai-codex',
  label: 'Codex',
  helper: 'Uses Codex with your ChatGPT account',
}
const TWO_PROVIDERS: SignInOption[] = [FIRST_PROVIDER, SECOND_PROVIDER]

/**
 * Accessible-name prefix match: the radio is named by its provider's label
 * (FR-006 — the label, with any helper text coming after it, whatever shape
 * the implementer renders). Escaped so the parentheses in catalog names stay
 * literal.
 */
function nameStartsWith(label: string): RegExp {
  return new RegExp(`^${label.replace(/[.*+?${}()|[\]\\]/g, '\\$&')}`)
}

/** The kit RadioGroup of the sign-in block, named "Sign-in method". */
function signinGroup() {
  return screen.getByRole('radiogroup', { name: 'Sign-in method' })
}

describe('AuthMethodControl — sign-in methods are the kit RadioGroup (issue #2083)', () => {
  it('renders the group named "Sign-in method" with kit radio items — no native radio inputs remain', () => {
    render(<AuthMethodControl companyName="OpenAI" signInOptions={TWO_PROVIDERS} />)

    const group = signinGroup()
    expect(
      group.querySelectorAll('input[type="radio"]'),
      'issue #2083: the sign-in choice must be the kit RadioGroup, not native <input type="radio"> elements',
    ).toHaveLength(0)

    const radios = within(group).getAllByRole('radio')
    expect(radios, 'one radio item per sign-in provider (FR-006)').toHaveLength(2)
    for (const radio of radios) {
      expect(
        radio,
        'the kit RadioGroupItem is built on the Button primitive (radio-group.tsx header) — a native input is the old shape this task replaces',
      ).toBeInstanceOf(HTMLButtonElement)
    }
  })

  it('names each item with its provider label and shows the provider helper text with it', () => {
    render(<AuthMethodControl companyName="OpenAI" signInOptions={TWO_PROVIDERS} />)

    const group = signinGroup()
    // FR-006: the label itself is the provider row's name; the helper line
    // follows it. Accessible-name PREFIX match keeps this shape-neutral — it
    // holds whether the helper renders inside the kit item or beside it.
    const chatgpt = within(group).getByRole('radio', { name: nameStartsWith(FIRST_PROVIDER.label) })
    const codex = within(group).getByRole('radio', { name: nameStartsWith(SECOND_PROVIDER.label) })
    expect(chatgpt).toBeInTheDocument()
    expect(codex).toBeInTheDocument()

    // Each provider's helper text renders and belongs to that provider's item:
    // inside the item, or referenced from it via aria-describedby — both are
    // the kit-shape ways to attach a description to a radio.
    const chatgptHelper = screen.getByText(signInHelperCopy(FIRST_PROVIDER.providerId)!)
    expect(
      chatgpt.contains(chatgptHelper) ||
        (chatgpt.getAttribute('aria-describedby') ?? '').split(/\s+/).includes(chatgptHelper.id),
      'the openai-chatgpt helper line (the spec copy) is associated with its radio item',
    ).toBe(true)
    const codexHelper = screen.getByText(SECOND_PROVIDER.helper!)
    expect(
      codex.contains(codexHelper) ||
        (codex.getAttribute('aria-describedby') ?? '').split(/\s+/).includes(codexHelper.id),
      'the explicit-option helper line is associated with its radio item',
    ).toBe(true)
  })

  it('checks the FIRST catalog provider (FR-006) and leaves the other unchecked', () => {
    render(<AuthMethodControl companyName="OpenAI" signInOptions={TWO_PROVIDERS} />)

    const chatgpt = within(signinGroup()).getByRole('radio', {
      name: nameStartsWith(FIRST_PROVIDER.label),
    })
    const codex = within(signinGroup()).getByRole('radio', { name: nameStartsWith(SECOND_PROVIDER.label) })
    expect(chatgpt, 'FR-006: the first catalog option is the default').toBeChecked()
    expect(codex).not.toBeChecked()
  })

  it('gives the group exactly one Tab stop: the checked item tabindex 0, the other -1', () => {
    render(<AuthMethodControl companyName="OpenAI" signInOptions={TWO_PROVIDERS} />)

    const radios = within(signinGroup()).getAllByRole('radio')
    expect(radios[0], 'the checked option is the group one Tab stop').toHaveAttribute('tabindex', '0')
    expect(
      radios[1],
      'roving tabindex (radio-group.tsx header): the unchecked option is not a second Tab stop — today every native input carries tabIndex 0',
    ).toHaveAttribute('tabindex', '-1')
    expect(
      radios.filter((radio) => radio.getAttribute('tabindex') === '0'),
      'exactly one Tab stop in the group',
    ).toHaveLength(1)
  })

  it('ArrowDown moves focus and selection to the next provider and reports it', () => {
    const onSignInProviderChange = vi.fn()
    render(
      <AuthMethodControl
        companyName="OpenAI"
        signInOptions={TWO_PROVIDERS}
        onSignInProviderChange={onSignInProviderChange}
      />,
    )

    const chatgpt = within(signinGroup()).getByRole('radio', {
      name: nameStartsWith(FIRST_PROVIDER.label),
    })
    chatgpt.focus()
    fireEvent.keyDown(chatgpt, { key: 'ArrowDown' })

    const codex = within(signinGroup()).getByRole('radio', { name: nameStartsWith(SECOND_PROVIDER.label) })
    expect(codex, 'WAI-ARIA radio pattern: the arrow moves focus to the next option').toHaveFocus()
    expect(codex, '…and immediately selects it').toBeChecked()
    expect(chatgpt).not.toBeChecked()
    expect(
      onSignInProviderChange,
      'once on mount with the resolved default, then once for the arrow selection — the same change path',
    ).toHaveBeenNthCalledWith(1, FIRST_PROVIDER.providerId)
    expect(onSignInProviderChange).toHaveBeenNthCalledWith(2, SECOND_PROVIDER.providerId)
    expect(onSignInProviderChange).toHaveBeenCalledTimes(2)
  })

  it('ArrowUp on the second provider moves focus and selection back to the first', async () => {
    const user = userEvent.setup()
    const onSignInProviderChange = vi.fn()
    render(
      <AuthMethodControl
        companyName="OpenAI"
        signInOptions={TWO_PROVIDERS}
        onSignInProviderChange={onSignInProviderChange}
      />,
    )

    const chatgpt = within(signinGroup()).getByRole('radio', {
      name: nameStartsWith(FIRST_PROVIDER.label),
    })
    const codex = within(signinGroup()).getByRole('radio', { name: nameStartsWith(SECOND_PROVIDER.label) })
    await user.click(codex)
    expect(codex).toBeChecked()

    fireEvent.keyDown(codex, { key: 'ArrowUp' })
    expect(chatgpt, 'WAI-ARIA radio pattern: the arrow moves focus to the previous option').toHaveFocus()
    expect(chatgpt, '…and immediately selects it').toBeChecked()
    expect(onSignInProviderChange).toHaveBeenLastCalledWith(FIRST_PROVIDER.providerId)
  })

  it('clicking another provider selects it, reports it, and Sign in signs in with it', async () => {
    const user = userEvent.setup()
    const onSignInProviderChange = vi.fn()
    const onSignIn = vi.fn()
    render(
      <AuthMethodControl
        companyName="OpenAI"
        signInOptions={TWO_PROVIDERS}
        onSignInProviderChange={onSignInProviderChange}
        onSignIn={onSignIn}
      />,
    )

    const codex = within(signinGroup()).getByRole('radio', { name: nameStartsWith(SECOND_PROVIDER.label) })
    await user.click(codex)
    expect(codex).toBeChecked()
    expect(
      within(signinGroup()).getByRole('radio', { name: nameStartsWith(FIRST_PROVIDER.label) }),
    ).not.toBeChecked()
    expect(onSignInProviderChange).toHaveBeenCalledTimes(2)
    expect(onSignInProviderChange).toHaveBeenLastCalledWith(SECOND_PROVIDER.providerId)

    await user.click(screen.getByTestId('auth-method-control-signin-start'))
    expect(onSignIn, 'ADR-068: the Sign in seam receives the SELECTED provider id').toHaveBeenCalledTimes(1)
    expect(onSignIn).toHaveBeenCalledWith(SECOND_PROVIDER.providerId)
  })

  it('a single provider still shows no radio group at all (FR-005/FR-006)', () => {
    render(
      <AuthMethodControl
        companyName="OpenAI"
        signInOptions={signInOptionsFor('openai-chatgpt')}
      />,
    )

    expect(
      screen.queryByRole('radiogroup'),
      'one sign-in option means the choice is already made — no radio group',
    ).not.toBeInTheDocument()
    expect(screen.queryByRole('radio')).not.toBeInTheDocument()
    expect(screen.getByText(signInHelperCopy('openai-chatgpt')!)).toBeInTheDocument()
    expect(screen.getByTestId('auth-method-control-signin-start')).toBeInTheDocument()
  })
})
