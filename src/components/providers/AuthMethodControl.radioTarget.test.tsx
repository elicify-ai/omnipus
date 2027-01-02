/*
 * U8-A / FR-070, RE-AIMED for the kit RadioGroup (issue #2083 R2 re-aim,
 * CHECK conditions C1-C3 + W1-W5 applied; CA yes 14:35Z on the
 * matchedRules=0 exception):
 *
 * The sign-in option card IS the radio now — a kit RadioGroupItem rendered
 * through the Button primitive — so the coarse-pointer tap target is the
 * radio element itself. The REQUIREMENT is unchanged: under a coarse pointer
 * every option's tap area is at least the touch minimum (--target-touch-
 * minimum — the independent 44px of US-9 AS5 / FR-070, never inferred from
 * the token name) and never reaches into the neighbouring option card.
 *
 * MEASUREMENT, not class presence (CA condition 07:50Z). jsdom has no layout
 * engine, no hit testing, no media-query evaluation and no pseudo-element
 * boxes — a rendered 44px box cannot be measured here; that was equally true
 * of the release file. What IS measured, all from the app stylesheet the app
 * actually loads (src/main.tsx:9 imports src/styles/globals.css):
 *
 *   1. SIZE (W1) — each item class that declares a coarse floor is compiled
 *      as its own candidate (one at a time) against globals.css, and the
 *      emitted (pointer: coarse) rule's declarations are attributed to that
 *      class: EVERY min-height/min-width declaration must resolve to
 *      >= 44px through the stylesheet tokens; `w-full` must compile to a
 *      width rule of exactly 100%. A class with no compiled rule is class
 *      text, not CSS, and refuses.
 *   2. TAP AREA — pinned app-today state (C3): the app stylesheet ships the
 *      [data-ds-action] expander for [role=switch] ONLY (globals.css
 *      "Switch hit region (FR-070, U1-5)" at :195-214: other kit controls
 *      size themselves explicitly in the app), so a radio item ships NO
 *      region rule: matchedRules must be 0 — a rule appearing later fails
 *      here and the re-aim is revisited, never silently measured. The
 *      reader's "(missing)" refusals fire only when a rule matched (C1).
 *   3. FINE POINTER (C2) — no non-coarse ::before rule may match the item
 *      either: the release file's fineBeforeU47 guarantee ("fine pointer
 *      adds no tap region"), carried over. nonCoarseRules is a strict
 *      SUBSET of matchedRules (documented; no extra detection power beyond
 *      the pin — it names the release guarantee in the failure message).
 *   4. NON-OVERLAP — with no region rule, reach is 0 by construction; the
 *      stacking gap is compiled from the group's own gap class(es) (W4) and
 *      every gap declaration must resolve positive (a zero-gap candidate
 *      means the cards touch). KNOWN GAP (W-c): a NEGATIVE item margin or an
 *      unusually small (but positive) gap value is not caught — jsdom cannot
 *      measure rendered boxes, and no margin utility ships on the items
 *      today; the physical spacing stays with the design-system browser
 *      pointer/browser checks and the hands-on UI lane.
 *   5. THE CARD IS THE TARGET (W3) — clicking the Codex label TEXT selects
 *      Codex; then clicking the ChatGPT ITEM selects ChatGPT and unchecks
 *      Codex: both selection paths asserted, neither clicked twice.
 *
 * W2: the candidate-built output (tests/helpers/compiled-candidates-2083.ts)
 * is used ONLY for part 1's attribute-bound declarations and the gap. The
 * hit-region reader consumes stylesheetU2() — never the candidate build.
 *
 * Where a RENDERED box is measured: the design-system browser checks
 * (design-system/manifests/radio-group.json `radio-group-pointer` /
 * `radio-group-browser`, generated into tests/design-system/browser.spec.ts
 * against the built Storybook) plus the hands-on UI lane for this screen.
 * jsdom cannot and must not fake them.
 *
 * Written RED against release/v0.1.1 152a094e72d94a868190514c0088043ef171b2bd
 * (first evidence /workspace/logs/2083/red/heavy-b.log; re-run under red2
 * after W1-W5): the RED failure is the right reason — the kit RadioGroupItem
 * (which carries the Button base's coarse tap minimum) is absent. Per RED,
 * the mutation proof is CHECK's; the M1-M4 mutant runs are logged under
 * /workspace/logs/2083/mutants/.
 */
import { describe, expect, it } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { AtRule, Document, Root, Rule } from 'postcss'
import { AuthMethodControl, type SignInOption } from './AuthMethodControl'
import { emittedFor } from '../../../tests/helpers/compiled-candidates-2083'
import { stylesheetU2 } from '../../../tests/helpers/settings-u2-css'
import { pixelsU43 } from '../../../tests/helpers/settings-u43-css'
import { CATALOG_PROVIDERS } from '@/test/fixtures/providersCatalog'
import type { CatalogProvider } from '@/lib/api/generated/openapi-types'

function catalogRow(id: string): CatalogProvider {
  const row = CATALOG_PROVIDERS.find((p) => p.id === id)
  if (!row) throw new Error(`fixture is missing provider ${id}`)
  return row
}

/**
 * Two sign-in rows for one company, catalog order (FR-006). Today's real
 * catalog offers at most one sign-in row per company (WU-24), so the group
 * only renders on caller-supplied options; the first label is the fixture
 * row's own name.
 */
const SIGN_IN_METHODS: SignInOption[] = [
  { providerId: 'openai-chatgpt', label: catalogRow('openai-chatgpt').name },
  { providerId: 'openai-codex', label: 'Codex' },
]

/** FR-070's independent minimum — the number the model asserts against. */
const FR070_MINIMUM_PX = 44

/** The same exactly-neutral universal resets radioBoxU47 exempts. */
const NEUTRAL_RESET: Record<string, string> = {
  'box-sizing': 'border-box',
  margin: '0',
  padding: '0',
  border: '0 solid',
}

interface DsActionBox {
  declarations: Record<string, string>
  /** Matching non-exempt ::before box rules on the item (any media). */
  matchedRules: number
  /** The non-coarse subset of matchedRules — see the C2 assertion. */
  nonCoarseRules: number
  refusals: string[]
}

/**
 * Bounded reader for the [data-ds-action]::before rules matching `item`,
 * over stylesheetU2() (the app stylesheet) — never over a candidate build
 * (W2). Universal neutral Preflight resets are exempt; non-declaration
 * children or unsupported properties refuse the model with reasons; with no
 * rule matched there is nothing to read and NO refusal is pushed (C1). When
 * a rule matched but its box declarations are unreadable, it refuses — the
 * cascade is never guessed.
 */
function dsActionBox(css: Root, item: Element): DsActionBox {
  const supported = ['content', 'position', 'left', 'top', 'width', 'height', 'transform', 'pointer-events']
  const base: Record<string, string> = {}
  const coarse: Record<string, string> = {}
  const refusals: string[] = []
  let matchedRules = 0
  let nonCoarseRules = 0
  let unreadable = false
  css.walkRules((rule: Rule) => {
    if (unreadable) return
    const selectors = rule.selector
      .split(',')
      .filter((part) => /::?before\b/.test(part))
      .map((part) => part.replace(/::?before\b/g, '').trim() || '*')
    if (!selectors.some((selector) => item.matches(selector))) return
    const child = rule.nodes.find((node) => node.type !== 'decl')
    if (child) {
      const description =
        child.type === 'atrule'
          ? `@${(child as AtRule).name} ${(child as AtRule).params}`
          : child.type === 'rule'
            ? `rule ${(child as Rule).selector}`
            : child.type
      refusals.push(`rule ${rule.selector}: non-declaration child ${description}`)
      unreadable = true
      return
    }
    const declarations = rule.nodes.filter((node) => node.type === 'decl') as Array<{ prop: string; value: string }>
    if (declarations.length === 0) return
    // Universal, exactly neutral Preflight resets draw no region of their own.
    if (
      selectors.every((selector) => selector === '*') &&
      declarations.every((decl) => NEUTRAL_RESET[decl.prop] === decl.value.trim())
    ) {
      return
    }
    const unsupported = declarations.find((decl) => !supported.includes(decl.prop))
    if (unsupported) {
      refusals.push(`rule ${rule.selector}: unsupported property ${unsupported.prop}: ${unsupported.value}`)
      unreadable = true
      return
    }
    let coarseOnly = false
    for (let parent: Root | Rule | AtRule | Document | undefined = rule.parent; parent; parent = parent.parent) {
      if (parent.type !== 'atrule') continue
      const at = parent as AtRule
      if (at.name === 'media' && at.params.replace(/\s+/g, '') === '(pointer:coarse)') coarseOnly = true
    }
    if (!coarseOnly) nonCoarseRules += 1
    matchedRules += 1
    const target = coarseOnly ? coarse : base
    for (const decl of declarations) target[decl.prop] = decl.value
  })
  if (unreadable) {
    return { declarations: {}, matchedRules, nonCoarseRules, refusals }
  }
  // C1: with zero matching rules there is nothing to read — no refusals.
  // The box fields stay empty; the caller's matchedRules pin decides.
  if (matchedRules === 0) {
    return { declarations: {}, matchedRules: 0, nonCoarseRules: 0, refusals }
  }
  const effective = { ...base, ...coarse }
  const tokenOf = (value: string | undefined): string | undefined =>
    /^max\(100%,\s*(.+)\)$/.exec(value ?? '')?.[1]
  const heightTokenRaw = tokenOf(effective.height)
  const widthTokenRaw = tokenOf(effective.width)
  if (!heightTokenRaw) refusals.push(`unreadable hit-region height: ${effective.height || '(missing)'}`)
  if (!widthTokenRaw) refusals.push(`unreadable hit-region width: ${effective.width || '(missing)'}`)
  return { declarations: effective, matchedRules, nonCoarseRules, refusals }
}

describe('U8-A sign-in method options in the Connect sheet (kit RadioGroup, issue #2083)', () => {
  it('every option radio compiles to a coarse 44px floor of its own, ships no hit region, and both click paths select', async () => {
    render(<AuthMethodControl companyName="OpenAI" signInOptions={SIGN_IN_METHODS} />)

    const group = screen.getByRole('radiogroup', { name: 'Sign-in method' })
    const radios = within(group).getAllByRole('radio')
    expect(radios, 'one option radio per sign-in provider (FR-006)').toHaveLength(2)

    const css = await stylesheetU2()

    // W4: the gap between the option cards, compiled from the group's OWN
    // gap class(es). Every gap candidate's declarations must resolve
    // positive — a zero-gap class on the group means the cards touch.
    const gapCandidates = [...group.classList].filter((candidate) => /^gap(-[xy])?-/.test(candidate))
    expect(gapCandidates.length, 'the option cards are stacked with a gap class').toBeGreaterThanOrEqual(1)
    for (const candidate of gapCandidates) {
      const emitted = await emittedFor(candidate)
      const values = [
        ...(emitted.plain['gap'] ?? []),
        ...(emitted.plain['row-gap'] ?? []),
        ...(emitted.plain['column-gap'] ?? []),
      ]
      expect(
        values.length,
        `${candidate}: the gap class compiles to a gap rule (class text without a compiled rule refuses)`,
      ).toBeGreaterThanOrEqual(1)
      for (const value of values) {
        const px = pixelsU43(css, value)
        expect(px, `${candidate}: gap declaration ${value} resolves through the stylesheet tokens`).not.toBeNull()
        expect(
          px as number,
          `${candidate}: every gap declaration resolves positive — ${value} = ${px}px (cards must not touch)`,
        ).toBeGreaterThan(0)
      }
    }

    for (const radio of radios) {
      const name = radio.textContent?.trim() || 'option radio'

      // 1. SIZE (W1) — one candidate at a time, declarations attributed to
      // the class that emitted them; EVERY declaration must clear 44px.
      for (const axis of ['min-h', 'min-w'] as const) {
        const candidates = [...radio.classList].filter((candidate) =>
          candidate.startsWith(`pointer-coarse:${axis}-`),
        )
        expect(
          candidates.length,
          `${name}: the item declares a pointer-coarse:${axis}- class (FR-070) — a native <input type="radio"> carries no classes and refuses here`,
        ).toBeGreaterThanOrEqual(1)
        for (const candidate of candidates) {
          const emitted = await emittedFor(candidate)
          const values = emitted.coarse[axis === 'min-h' ? 'min-height' : 'min-width'] ?? []
          expect(
            values.length,
            `${candidate}: compiles to a (pointer: coarse) ${axis === 'min-h' ? 'min-height' : 'min-width'} rule — class text without a compiled rule is not CSS`,
          ).toBeGreaterThanOrEqual(1)
          for (const value of values) {
            const px = pixelsU43(css, value)
            expect(px, `${candidate}: ${value} resolves through the stylesheet tokens`).not.toBeNull()
            expect(
              px as number,
              `${candidate}: ${value} = ${px}px must be >= ${FR070_MINIMUM_PX}px (FR-070)`,
            ).toBeGreaterThanOrEqual(FR070_MINIMUM_PX)
          }
        }
      }
      // Width: `w-full` compiles to a plain width rule of exactly 100% (W1).
      expect(radio.classList.contains('w-full'), `${name}: the option card spans the row`).toBe(true)
      const widthEmitted = await emittedFor('w-full')
      const widths = widthEmitted.plain['width'] ?? []
      expect(widths.length, 'w-full compiles to a width rule').toBeGreaterThanOrEqual(1)
      for (const value of widths) {
        expect(value, `w-full compiles to width: 100% (got ${value})`).toBe('100%')
      }

      // 2+3. TAP AREA — pinned app-today state (C3). The reader consumes
      // stylesheetU2() ONLY, never the candidate build (W2). The app ships
      // the [data-ds-action] expander for [role=switch] ONLY (globals.css
      // :195-214), so a radio item ships no region rule; one appearing
      // later fails here and the re-aim is revisited — never silently
      // measured.
      const box = dsActionBox(css, radio)
      expect(
        box.refusals,
        `${name}: any shipped hit-region rule must be readable (${box.refusals.join('; ')})`,
      ).toEqual([])
      expect(
        box.matchedRules,
        `${name}: the app ships no ::before hit region for a radio item (globals.css :195-214 is [role=switch]-scoped) — if an expander appears, re-aim this test`,
      ).toBe(0)
      // C2: no non-coarse region either — the release fineBeforeU47
      // guarantee. nonCoarseRules is a strict SUBSET of matchedRules, so
      // this adds no detection power beyond the pin above; it exists to
      // name the fine-pointer guarantee in the failure message.
      expect(
        box.nonCoarseRules,
        `${name}: no fine-pointer/unscoped tap region is drawn for the radio item (release's fineBeforeU47 guarantee, adapted)`,
      ).toBe(0)
    }

    // 4. NON-OVERLAP — with no region rule the reach is 0 by construction
    // (the assertions above pin that); the compiled gap assertions at the
    // top of this test pin that the cards do not touch.

    // 5. THE CARD IS THE TARGET (W3) — alternate the two selection paths.
    const user = userEvent.setup()
    const codex = within(group).getByRole('radio', { name: /^Codex/ })
    // Path A: the visible label text inside the card.
    await user.click(within(codex).getByText('Codex'))
    expect(codex, 'clicking the option card’s label text selects it').toBeChecked()
    // Path B: the item itself — selecting the OTHER option must uncheck Codex.
    const chatgptPattern = new RegExp(
      `^${SIGN_IN_METHODS[0]!.label.replace(/[.*+?${}()|[\]\\]/g, '\\$&')}`,
    )
    const chatgpt = within(group).getByRole('radio', { name: chatgptPattern })
    await user.click(chatgpt)
    expect(chatgpt, 'clicking the option item selects it').toBeChecked()
    expect(codex, 'the previously selected option is unchecked').not.toBeChecked()
  })

  // W5: unit probe of the candidate helper — it reads EMITTED values, not
  // the 44px constant, and a candidate with no compiled rule refuses.
  it('probe: emittedFor compiles a candidate to its own declared value', async () => {
    const css = await stylesheetU2()
    const tiny = await emittedFor('pointer-coarse:min-h-[13px]')
    const values = tiny.coarse['min-height'] ?? []
    expect(
      values.length,
      'the synthetic candidate compiles to a coarse min-height rule',
    ).toBeGreaterThanOrEqual(1)
    for (const value of values) {
      expect(pixelsU43(css, value), `the emitted ${value} resolves to its own 13px, not the FR-070 constant`).toBe(13)
    }
  })
})
