/**
 * Finding-F60.audit.test.tsx — visual audit part 2, F60 (controls of one
 * kind look different between sections).
 *
 * Oracle sources (never the implementation):
 *   - audit2.txt F60 (Verified): switch position differs (right edge in four
 *     sections, under the label on the left in Gateway and Data); radios are
 *     outlined circles in Protection but solid native circles in Sandbox;
 *     selects are native browser selects in Gateway and custom pickers
 *     elsewhere; "Add key" has three looks; "Advanced (custom list)" looks
 *     like plain bold text.
 *   - settings-redesign-spec.md design rules: every element uses a catalogued
 *     component (line 556); radio groups have one Tab stop and arrow keys,
 *     switches are role="switch" with aria-checked, collapsible groups use
 *     aria-expanded (line 545).
 *   - omnipus-design-system rules 1 and 14: never hand-build a control; the
 *     catalogued kit component is the look a control repeats across screens.
 *
 * The canonical switch row (label left, switch on the right edge) is the
 * layout the audit reports for four of six sections — flex + justify-between
 * on the row that holds both the label and the switch. jsdom cannot see
 * geometry, so these are actual-DOM and shipped-class contracts; the visual
 * sameness itself stays a browser check.
 */

import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { SettingsSectionId } from './settingsSections'
import { catalogG1, jsonG1, providersG1, sectionG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'

afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.restoreAllMocks() })

function hasToken(el: Element, token: string) {
  return Array.from(el.classList).includes(token)
}

/**
 * F60 right-edge-row oracle (round 3, checker F4). Finds the row that
 * actually OWNS the control and its label — the nearest flex justify-between
 * ancestor — and requires that row itself to be horizontal, to lead with its
 * label block and to hold the control in its own right slot. Returns null
 * when the control sits on such a row's right edge, else the breach reason.
 *
 * `justify-between` alone decides nothing about direction: the saved checker
 * mutant added an unprefixed `flex-col` to the SettingRow and kept every
 * queried token while stacking the switch under its label, so direction is
 * judged on the owning row, never on any flex ancestor. Vertical direction
 * (flex-col / flex-col-reverse) and the REVERSED horizontal direction
 * (flex-row-reverse — the switch would render on the LEFT edge while the DOM
 * order still reads label-first) are rejected unprefixed (applies at every
 * width) and behind a max-width container prefix (applies exactly at the
 * narrow widths); a min-width prefix (sm:…/xl:/@min-*:) never applies at the
 * tested narrow width and is not a direction change there. The
 * flex-row-reverse rejection was added after the committed one-look ChatGPT
 * diff review (round-3 brief item d) caught the hole. jsdom cannot measure
 * geometry — the shipped-class contract is the proxy, the pixel-level check
 * stays a browser check.
 */
function rightEdgeRowBreach(control: Element): string | null {
  let el: Element | null = control
  while (el) {
    if (hasToken(el, 'flex') && hasToken(el, 'justify-between')) {
      // `while (el)` narrows el, but a closure capturing a `let` loses that
      // narrowing (tsc TS18047) — bind the narrowed row to a const first.
      const row: Element = el
      const scoped = (suffix: string) =>
        Array.from(row.classList).filter((token) =>
          new RegExp(`(?:^|@max-[a-z0-9-]+:)${suffix}$`).test(token),
        )
      const vertical = scoped('(?:flex-col|flex-col-reverse)')
      if (vertical.length > 0) {
        return `the owning row also carries a vertical direction (${vertical.join(', ')}) — the switch stacks under (or below-reversed from) its label`
      }
      const reversedRow = scoped('flex-row-reverse')
      if (reversedRow.length > 0) {
        return `the owning row carries a reversed horizontal direction (${reversedRow.join(', ')}) — the switch would render on the LEFT edge of the row, not the right`
      }
      const first = el.firstElementChild
      const last = el.lastElementChild
      if (!first || !last) {
        return 'the owning row has no element children to separate the label from the control'
      }
      if ((first.textContent ?? '').trim() === '') {
        return 'the owning row does not lead with its label block'
      }
      if (!last.contains(control)) {
        return 'the control does not sit in the owning row’s last (right) slot'
      }
      return null
    }
    el = el.parentElement
  }
  return 'no flex justify-between row owns this control at all'
}

async function mountSection(section: SettingsSectionId) {
  transportG1()
  const view = sectionG1(section)
  return { ...view, container: view.container }
}

describe('F60 — switches sit on the same right-edge row in every section', () => {
  it('Memory, Gateway and Data switches all render the kit Switch on a label-left, switch-right row', async () => {
    const found: string[] = []
    for (const section of ['memory', 'gateway', 'data'] as SettingsSectionId[]) {
      await mountSection(section)
      await waitFor(() => expect(screen.getAllByRole('switch').length).toBeGreaterThan(0), { timeout: 10_000 })
      const switches = screen.getAllByRole('switch')
      for (const sw of switches) {
        // Kit Switch signature: 36x20 track inside the catalogued component.
        expect(
          sw.getAttribute('data-ds-action'),
          `F60: the ${section} switch must be the catalogued kit Switch`,
        ).not.toBeNull()
        expect(
          rightEdgeRowBreach(sw),
          `F60: audit — switches sit on the right edge in four sections but under the label on the left in Gateway and Data; every switch must be owned by a HORIZONTAL label-left, switch-right row (round 3: vertical direction on the owning row is a breach, not a pass)`,
        ).toBeNull()
        found.push(`${section}:${sw.getAttribute('id') ?? sw.getAttribute('aria-label')}`)
      }
      cleanup()
    }
    expect(found.length, 'instrument: the fixture must surface switches in all three sections').toBeGreaterThanOrEqual(3)
  })
})

describe('F60 — radios are the kit RadioGroup everywhere', () => {
  it('Sandbox renders its mode choice as a kit radio group, with no native radio inputs', async () => {
    await mountSection('sandbox')
    await screen.findAllByText('Sandbox mode')
    expect(
      document.querySelector('input[type="radio"]'),
      'F60: audit — Sandbox radios are solid native circles while Protection uses the kit RadioGroup; every radio must be the kit RadioGroup, never a native input',
    ).toBeNull()
    await waitFor(() => expect(screen.getAllByRole('radio').length).toBeGreaterThanOrEqual(2))
  })
})

describe('F60 — selects are one shared control with the catalogued look (main decision: selects A, SettingsSelect)', () => {
  // SettingsSelect is the shared settings drop-down: a native <select> wearing
  // the catalogued Select field-trigger look (same border, fill, padding,
  // height and caret), fixed by the component — it takes no className, so no
  // caller can restyle it. The trigger-look tokens below are that contract.
  const TRIGGER_LOOK = [
    'appearance-none',
    'h-9',
    'border-[var(--color-border)]',
    'bg-[var(--color-surface-1)]',
    'pl-[var(--space-2-5)]',
    'pr-[var(--space-6)]',
    'pointer-coarse:min-h-[var(--target-touch-minimum)]',
  ] as const

  function assertSettingsSelectLook(select: Element, where: string) {
    const classes = Array.from(select.classList)
    for (const token of TRIGGER_LOOK) {
      expect(
        classes,
        `F60 (selects A): the ${where} drop-down must wear the catalogued SettingsSelect trigger look — missing ${token}`,
      ).toContain(token)
    }
    return classes.sort()
  }

  it('the Gateway bind address and the Active transcriber drop-downs share the same SettingsSelect look', async () => {
    const signatures: string[][] = []
    await mountSection('gateway')
    const bindAddress = await screen.findByRole('combobox', { name: 'Bind address' })
    signatures.push(assertSettingsSelectLook(bindAddress, 'Gateway bind address'))
    cleanup()

    await mountSection('providers')
    const transcriber = await screen.findByTestId('active-transcriber')
    signatures.push(assertSettingsSelectLook(transcriber, 'Active transcriber'))
    cleanup()

    // steer-4 lines 26–29: Providers' own AWS picker shares this same look.
    const { catalogG1, providersG1 } = await import('../../../tests/helpers/settings-gate-g1')
    const userEvent = (await import('@testing-library/user-event')).default
    const t = transportG1()
    t.on('GET', '/providers', () => jsonG1([{ ...providersG1[0], id: 'amazon-bedrock', name: 'amazon-bedrock', display_name: 'Amazon Bedrock' }]))
    t.on('GET', '/providers/catalog', () => jsonG1({ ...catalogG1, providers: [{ ...catalogG1.providers[0],
      id: 'amazon-bedrock', name: 'Amazon Bedrock', company: 'Amazon Bedrock', region: 'us-east-1',
      regions: [{ id: 'us-east-1', group: 'us' }, { id: 'eu-central-1', group: 'eu' }],
    }] }))
    sectionG1('providers')
    await userEvent.click(await screen.findByTestId('configure-btn-amazon-bedrock'))
    const awsRegion = await screen.findByTestId('aws-region-input-amazon-bedrock')
    signatures.push(assertSettingsSelectLook(awsRegion, 'AWS region (Providers key entry)'))
    cleanup()

    const [first, ...rest] = signatures
    for (const other of rest) {
      expect(
        other,
        'F60 (selects A): audit — "Selects: native browser selects in Gateway" looked different from the pickers elsewhere; every settings drop-down is the shared SettingsSelect with one catalogued look',
      ).toEqual(first)
    }
  })
  it('the AWS region drop-down in the provider key-entry flow wears the same SettingsSelect look (PM 6a — plain pin)', async () => {
    // PLAIN PIN, not a fix pin: on the backup branch this mount already
    // rendered the shared SettingsSelect (selects A had shipped there), so
    // there was no fixing commit and no red proof on that branch. Carried onto
    // the release head (23 Dec 2026) the AWS region select is still a
    // hand-styled native <select> without the catalogued trigger look (no
    // appearance-none, bg-transparent, px-based padding — ProvidersSection.tsx
    // key-entry flow), so this pin is RED here for the same F60 selects-A
    // reason and goes green with the carried select fix.
    // Own fixture (round-2 scope note, PM condition 6a): a catalog provider
    // carrying `regions`, opened key-entry flow.
    const t = transportG1()
    t.on('GET', '/providers', () => jsonG1([{ ...providersG1[0], id: 'amazon-bedrock', name: 'amazon-bedrock', display_name: 'Amazon Bedrock' }]))
    t.on('GET', '/providers/catalog', () => jsonG1({ ...catalogG1, providers: [{ ...catalogG1.providers[0],
      id: 'amazon-bedrock', name: 'Amazon Bedrock', company: 'Amazon Bedrock', region: 'us-east-1',
      regions: [{ id: 'us-east-1', group: 'us' }, { id: 'eu-central-1', group: 'eu' }],
    }] }))
    sectionG1('providers')
    await userEvent.click(await screen.findByTestId('configure-btn-amazon-bedrock'))
    const awsRegion = await screen.findByTestId('aws-region-input-amazon-bedrock')
    assertSettingsSelectLook(awsRegion, 'AWS region (Providers key entry)')
    // The AWS region options are the catalog rows themselves (exact strings).
    const options = Array.from(awsRegion.querySelectorAll('option'))
    expect(options.map((option) => option.textContent)).toEqual(['us-east-1', 'eu-central-1'])
  })
})

describe('F60 — SettingRow puts its switch at the right edge of the row (steer-3 PM decision)', () => {
  it('the Preview server and Keep forever rows show the label left and the switch on the right edge', async () => {
    // Oracle: audit2.txt F60 — "Switch position … under the label on the left
    // in Gateway and Data"; SettingRow (SaveBar) is fixed in one place, and
    // the same SettingRow backs Gateway's Preview server and Data & retention's
    // Keep forever rows. Security Auto-approve is a hand-built Card that
    // already sits right — not part of this test.
    for (const [section, label] of [
      ['gateway', 'Preview server'],
      ['data', 'Keep forever'],
    ] as const) {
      await mountSection(section)
      const labelEl = await screen.findByText(label)
      // The SettingField row: one flex justify-between line whose first child
      // is the label block and whose last child is the control slot — the
      // switch sits on the row's right edge. A stacked (under-the-label)
      // layout has no such row at all.
      const rowDiv = labelEl.closest('div.flex.items-start.justify-between') as Element | null
      expect(
        rowDiv,
        `F60: audit — the ${label} switch hung under its label on the left; SettingRow must show the label left and the switch on the right edge of one row`,
      ).not.toBeNull()
      const switchEl = rowDiv!.querySelector('[role="switch"]')
      expect(switchEl, `instrument: the ${section} ${label} row must render a kit Switch`).not.toBeNull()
      expect(
        rowDiv!.firstElementChild!.textContent ?? '',
        `F60: the ${label} row must lead with its label`,
      ).toContain(label)
      expect(
        rowDiv!.lastElementChild!.contains(switchEl!),
        `F60: the ${label} switch must sit in the row's right slot`,
      ).toBe(true)
      // Round 3 (checker F4): the row found above is only a token match — an
      // unprefixed flex-col keeps every token above while stacking the switch
      // under its label. The shared owning-row oracle rejects vertical and
      // reversed direction on the row that actually holds this label and this
      // switch.
      expect(
        rightEdgeRowBreach(switchEl!),
        `F60 (round 3): the ${label} row must be HORIZONTAL on the row that owns the label and the switch — a flex-col/flex-col-reverse SettingRow stacks the switch under its label even though every token still matches`,
      ).toBeNull()
      cleanup()
    }
  })
})

describe('F60 — the right-edge-row oracle rejects a stacked SettingRow (negative controls, round 3)', () => {
  it('the horizontal label-left, switch-right row passes; the same row with a vertical or reversed direction fails', () => {
    // Committed negative control for the checker-F4 mutant: the synthetic row
    // mirrors the SettingRow inline shape; adding the vertical direction must
    // flip the oracle even though every queried token is unchanged.
    document.body.innerHTML = `
      <div class="flex items-start justify-between gap-[var(--space-3)]" data-testid="setting-row">
        <div class="min-w-0 flex-1 space-y-[var(--space-2)]"><span>Preview server</span></div>
        <div class="shrink-0"><button type="button" role="switch" aria-checked="true"></button></div>
      </div>`
    const control = document.querySelector('[role="switch"]') as Element
    expect(
      rightEdgeRowBreach(control),
      'control: the horizontal label-left, switch-right row passes the owning-row oracle',
    ).toBeNull()
    const row = document.querySelector('[data-testid="setting-row"]') as HTMLElement
    row.classList.add('flex-col')
    expect(
      rightEdgeRowBreach(control),
      'negative control (the saved checker-F4 mutant): the same row with flex-col stacks the switch under its label and must fail the oracle',
    ).not.toBeNull()
    row.classList.remove('flex-col')
    row.classList.add('flex-col-reverse')
    expect(
      rightEdgeRowBreach(control),
      'negative control: flex-col-reverse is also a vertical direction and must fail',
    ).not.toBeNull()
    row.classList.remove('flex-col-reverse')
    row.classList.add('flex-row-reverse')
    expect(
      rightEdgeRowBreach(control),
      'negative control (ChatGPT diff look, round 3): flex-row-reverse keeps the DOM order label-first but renders the switch on the LEFT edge — the reversed direction must fail',
    ).not.toBeNull()
    row.classList.remove('flex-row-reverse')
    row.classList.add('@max-md:flex-col')
    expect(
      rightEdgeRowBreach(control),
      'negative control: a max-width-scoped flex-col applies exactly at the narrow widths and must fail there',
    ).not.toBeNull()
    row.classList.remove('@max-md:flex-col')
    expect(
      rightEdgeRowBreach(control),
      'control: with every direction breach removed the row passes again',
    ).toBeNull()
    document.body.innerHTML = ''
  })
})

describe('F60 — "Add key" is one control with one look', () => {
  it('every "Add key" button across Providers and Keys & secrets shares the same class signature', async () => {
    const signatures: { where: string; classes: string[] }[] = []
    for (const section of ['providers', 'keys'] as SettingsSectionId[]) {
      const t = transportG1()
      if (section === 'providers') {
        // The shipped G1 fixture marks every voice provider configured, which
        // renders "Edit key"; the audit's finding is about the add-key state,
        // so this mount overrides the transport with one unconfigured
        // requires-key voice provider (fixture data, not an implementation
        // read — the response shape comes from the helper's integrationsG1
        // and must satisfy the endpoint's generated Zod schema, which is why
        // the optional active_voice key is omitted rather than null).
        t.on('GET', '/integrations/providers', () => jsonG1({
          search: [],
          voice: [{ id: 'groq', kind: 'voice', display_name: 'Groq', configured: false, requires_key: true, active: false }],
        }))
      }
      sectionG1(section)
      await waitFor(() => expect(screen.getAllByRole('button', { name: 'Add key' }).length).toBeGreaterThan(0), { timeout: 10_000 })
      for (const button of screen.getAllByRole('button', { name: 'Add key' })) {
        signatures.push({ where: section, classes: Array.from(button.classList).sort() })
      }
      cleanup()
    }
    expect(signatures.length, 'instrument: both sections must surface an Add key button').toBeGreaterThanOrEqual(2)
    const [first, ...rest] = signatures
    for (const other of rest) {
      expect(
        other.classes,
        `F60: audit — "Add key" has three looks; every Add key button must share one catalogued look (${JSON.stringify(first)})`,
      ).toEqual(first.classes)
    }
  })
})

describe('F60 — "Advanced (custom list)" is a real control, not plain bold text', () => {
  it('the disclosure trigger carries aria-expanded and the kit ghost-sm Button look (no link flattening)', async () => {
    // W2 (FE second look, round 3b): the old p-0 AND h-auto check passed a
    // plain variant="link" Button — tailwind-merge drops h-auto when the
    // size's h-8 wins, so only p-0 stayed and the AND was false. The link
    // flattening is therefore caught by OR (p-0, h-auto, or the link
    // variant's underline-offset-4), and the real shipped look is pinned:
    // the kit ghost variant at size sm (the 5e582e6d2d fix).
    await mountSection('sandbox')
    const trigger = await screen.findByRole('button', { name: 'Advanced (custom list)' })
    expect(trigger).toHaveAttribute('aria-expanded')
    const flattened =
      hasToken(trigger, 'p-0') || hasToken(trigger, 'h-auto') || hasToken(trigger, 'underline-offset-4')
    expect(
      flattened,
      'F60: audit — "Advanced (custom list)" reads as plain bold text; the disclosure trigger must keep the kit Button look (padding and height), never the link flattening (p-0, h-auto, or the link variant’s underline-offset-4 — tailwind-merge drops h-auto against the size’s h-8, so a variant="link" Button shows exactly p-0 + underline-offset-4)',
    ).toBe(false)
    // The real ghost-sm look (ui/button.tsx size sm + variant ghost): the sm
    // height and type tokens, and the ghost hover — not the link style.
    expect(hasToken(trigger, 'h-8'), 'F60 (W2): the trigger keeps the kit sm size height (h-8)').toBe(true)
    expect(
      hasToken(trigger, 'text-[length:var(--type-utility-xs-size)]'),
      'F60 (W2): the trigger keeps the kit sm size type token',
    ).toBe(true)
    expect(
      hasToken(trigger, 'hover:bg-[var(--color-surface-2)]'),
      'F60 (W2): the trigger wears the kit ghost variant hover (hover:bg-[var(--color-surface-2)]), not the link variant',
    ).toBe(true)
  })
})
