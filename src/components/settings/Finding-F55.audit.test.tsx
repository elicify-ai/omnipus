/**
 * Finding-F55.audit.test.tsx — visual audit part 2, F55 (Settings restart
 * banner on a phone).
 *
 * Oracle sources (never the implementation):
 *   - audit2.txt F55 (Verified): at 375 the notice "1 saved change waits for a
 *     gateway restart" is squeezed into a ~90 px column with two buttons
 *     beside it; opened, the list shows the raw line
 *     "running false, after the restart true".
 *   - settings-redesign-spec.md FR-035: Show changes lists each entry's label,
 *     running value ("unknown" when null) and saved value.
 *   - omnipus-voice rules 6/8/12: no raw codes or JSON on a person-facing
 *     line; dynamic parts are real values; plain specific words.
 *   - Main decision 2026-12-04 (1): the stacking re-aim is the wrap OUTCOME —
 *     the actions sit under the text at 375 px — never the flex-col idiom.
 *     jsdom cannot measure the wrap, so the shipped wrap contract is pinned
 *     (the banner allows wrapping and the actions row breaks onto its own
 *     full-width line at the narrow breakpoint) and the 375 px geometry stays
 *     a browser check (FE evidence after2-375-f55-banner.png: actions 317 px
 *     wide below the text).
 *   - Coordinator F55 decision (steer-2, 3 Dec): booleans print On or Off, an
 *     empty list prints none, an empty text prints "not set", only null
 *     prints unknown.
 */

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import {
  RestartBanner,
  type RestartBannerEntry,
} from './RestartBanner'

const BOOLEAN_ENTRY: RestartBannerEntry = {
  // A real restart-gated boolean key (spec RestartGatedKeys; banner label map).
  key: 'sandbox.workspace_path_guard',
  label: 'Shell workspace limit',
  appliedValue: false,
  persistedValue: true,
  reason: 'restart_required',
}

const NULL_RUNNING_ENTRY: RestartBannerEntry = {
  key: 'sandbox.prompt_injection_level',
  label: 'Defense level',
  appliedValue: null,
  persistedValue: 'high',
  reason: 'apply_failed',
}

const STRING_ENTRY: RestartBannerEntry = {
  key: 'gateway.port',
  label: 'Port',
  appliedValue: 8080,
  persistedValue: 8081,
  reason: 'restart_required',
}

function renderBanner(entries: RestartBannerEntry[]) {
  return render(
    <RestartBanner entries={entries} onRetry={vi.fn()} onRestartNow={vi.fn()} />,
  )
}

/**
 * F55 narrow full-basis oracle (round 3, checker F3). Returns null when the
 * class list takes the full width UNCONDITIONALLY at the phone-narrow Settings
 * column; otherwise a reason naming every rejected token.
 *   accepted: `basis-full` (unprefixed), `@max-<name>:basis-full` — a
 *   max-width container query applies at every width up to its bound, which
 *   includes the narrow side (the shipped break is `@max-xl:basis-full`).
 *   rejected: every other prefixed `basis-full` — hover:/focus:/active:/dark:
 *   only apply while their condition holds, and @min-*:/sm:/md:/lg:/xl: only
 *   apply on WIDE screens; none of them breaks the actions row at 375 px, so
 *   accepting them on their suffix alone is the checker-F3 hole (the saved
 *   wrong implementation ships `hover:basis-full`).
 */
function narrowFullBasisBreach(tokens: Iterable<string>): string | null {
  const list = Array.from(tokens).filter((token) => /(?:^|:)basis-full$/.test(token))
  if (list.length === 0) return 'no basis-full token at all: the actions row never takes the full width'
  const rejected = list.filter(
    (token) => token !== 'basis-full' && !/^@max-[a-z0-9-]+:basis-full$/.test(token),
  )
  return rejected.length === 0
    ? null
    : `the full-basis break sits only behind a conditional/wide-only prefix: ${rejected.join(', ')}`
}

async function openList() {
  await userEvent.click(screen.getByRole('button', { name: /show changes/i }))
  await waitFor(() => expect(document.getElementById('settings-pending-list')).not.toBeNull())
}

afterEach(() => { cleanup(); vi.restoreAllMocks() })
beforeEach(() => { vi.clearAllMocks() })

describe('F55 — the banner never prints raw JSON values', () => {
  it('a boolean change reads as words: no "true"/"false" JSON literals anywhere in the open list', async () => {
    renderBanner([BOOLEAN_ENTRY])
    await openList()
    const list = document.getElementById('settings-pending-list')
    expect(list, 'FR-035: Show changes opens the waiting list').not.toBeNull()
    const text = list!.textContent ?? ''
    expect(text, 'F55: the open list showed raw JSON booleans (audit: "running false, after the restart true")')
      .not.toMatch(/\btrue\b/)
    expect(text, 'F55: the open list showed raw JSON booleans (audit: "running false, after the restart true")')
      .not.toMatch(/\bfalse\b/)
  })

  it('the off state and the on state render as two visibly different words (shape-agnostic)', async () => {
    const OFF_ENTRY: RestartBannerEntry = { ...BOOLEAN_ENTRY, key: 'sandbox.audit_log', label: 'Audit log', appliedValue: false, persistedValue: true }
    const ON_ENTRY: RestartBannerEntry = { ...BOOLEAN_ENTRY, key: 'gateway.preview_enabled', label: 'Preview server', appliedValue: true, persistedValue: false }
    renderBanner([OFF_ENTRY, ON_ENTRY])
    await openList()
    const list = document.getElementById('settings-pending-list')
    const items = Array.from(list!.querySelectorAll('li'))
    expect(items.length, 'FR-035: both waiting changes are listed').toBe(2)
    // Remove each label, leaving only the phrase skeleton plus the two state
    // words. The skeletons are identical, so any difference between the two
    // lines is the words the states render as — and the first test already
    // bans the JSON literals, so the differing words are real words.
    const skeleton = (li: Element) =>
      (li.textContent ?? '').replace(OFF_ENTRY.label, '').replace(ON_ENTRY.label, '').replace(/\s+/g, ' ').trim()
    expect(skeleton(items[0]), 'F55: the saved/off state must read differently from the running/on state').not.toBe(skeleton(items[1]))
  })

  it('a null running value still reads "unknown" (FR-035), and string values render verbatim', async () => {
    renderBanner([NULL_RUNNING_ENTRY, STRING_ENTRY])
    await userEvent.click(screen.getByRole('button', { name: /show changes/i }))
    expect(await screen.findByText(/unknown/i)).toBeInTheDocument()
    expect(screen.getByText('8080')).toBeInTheDocument()
    expect(screen.getByText('8081')).toBeInTheDocument()
  })
})

describe('F55 — the banner stacks on a phone (buttons not beside the notice)', () => {
  it('the banner lets its content wrap and the actions row breaks onto its own full-width line, so the buttons sit under the text at 375 px (not beside it)', async () => {
    // Main decision 2026-12-04 (1): pin the wrap OUTCOME's shipped contract,
    // not the flex-col idiom. The banner must allow wrapping, and the actions
    // row must carry a full-basis break at the narrow breakpoint — that is
    // the contract that puts the buttons under the text when the Settings
    // column is phone-narrow. The measured 375 px outcome stays a browser
    // check (needs visual check).
    renderBanner([STRING_ENTRY])
    const banner = await screen.findByTestId('settings-restart-banner')
    const actions = banner.querySelector('[data-slot="callout-actions"]') as HTMLElement | null
    expect(actions, 'banner actions row missing').not.toBeNull()
    // W3 (FE second look, round 3b): the prefix must matter. Wrap must be the
    // UNPREFIXED flex-wrap (a hover:/min-width-prefixed wrap never helps at
    // 375 px), and the full-basis break must sit at the narrow side —
    // unprefixed or behind a max-width container prefix (@max-xl:) — never
    // behind a min-width prefix (@min-xl:, sm:, md:, lg:, xl:), which breaks
    // only on WIDE screens and is the opposite of the fix.
    expect(
      Array.from(banner.classList).some((token) => token === 'flex-wrap'),
      'F55: audit — the notice was squeezed into a ~90 px column beside the buttons; the banner must let its rows wrap (an unprefixed flex-wrap) so the buttons fall under the text when the column is narrow',
    ).toBe(true)
    // Round 3 (checker F3): the break must be unconditional at the narrow
    // width — the suffix test alone accepted `hover:basis-full` (the saved
    // wrong implementation), which never applies without a pointer hovering.
    expect(
      narrowFullBasisBreach(actions!.classList),
      'F55 (round 3): the actions row must take the full width unconditionally at the narrow breakpoint (an unprefixed basis-full, or a max-width container prefix such as @max-xl:) — hover:/focus:/active:/dark: and min-width prefixes never apply (or apply only on wide screens) at 375 px, so they do not fix the squeeze',
    ).toBeNull()
  })
})

describe('F55 — the narrow full-basis oracle rejects conditional breaks (negative controls, round 3)', () => {
  it('hover:basis-full, a wide-only break, a dark-only break and a missing break all fail the oracle while the narrow forms pass it', () => {
    // Committed negative controls for the checker-F3 hole: each rejected form
    // is a layout a developer could ship that keeps the `basis-full` suffix
    // but never breaks the actions row at 375 px.
    expect(
      narrowFullBasisBreach(['@max-xl:ml-0', '@max-xl:basis-full']),
      'control: the shipped @max-xl: container break is unconditional at the narrow side and passes',
    ).toBeNull()
    expect(
      narrowFullBasisBreach(['ml-auto', 'basis-full']),
      'control: an unprefixed break passes at every width',
    ).toBeNull()
    expect(
      narrowFullBasisBreach(['@max-xl:ml-0', 'hover:basis-full']),
      'negative control (the saved checker-F3 mutant): a HOVER-ONLY break never applies at 375 px without a pointer hovering — it must not satisfy the narrow-break contract',
    ).not.toBeNull()
    expect(
      narrowFullBasisBreach(['sm:basis-full']),
      'negative control: an sm: (min-width) break takes the full width only on WIDE screens — the opposite of the fix',
    ).not.toBeNull()
    expect(
      narrowFullBasisBreach(['@min-xl:basis-full']),
      'negative control: a @min-xl: container break is wide-only, exactly the W3 hole',
    ).not.toBeNull()
    expect(
      narrowFullBasisBreach(['dark:basis-full']),
      'negative control: a dark:-only break never applies in the light narrow column',
    ).not.toBeNull()
    expect(
      narrowFullBasisBreach(['@max-xl:ml-0']),
      'negative control: no full-basis break at all is the original ~90 px squeeze',
    ).not.toBeNull()
  })
})

describe('F55 — values read as the decided words (steer-2 F55 decision)', () => {
  it('a boolean prints On or Off', async () => {
    const OFF_ENTRY: RestartBannerEntry = { ...BOOLEAN_ENTRY, appliedValue: false, persistedValue: true }
    const ON_ENTRY: RestartBannerEntry = { ...BOOLEAN_ENTRY, appliedValue: true, persistedValue: false }
    renderBanner([OFF_ENTRY, ON_ENTRY])
    await openList()
    const list = document.getElementById('settings-pending-list')
    const text = list!.textContent ?? ''
    expect(text, 'F55 decision: a boolean prints On or Off (running Off, after the restart On)')
      .toContain('Now: Off. After the restart: On.')
    expect(text, 'F55 decision: a boolean prints On or Off (running On, after the restart Off)')
      .toContain('Now: On. After the restart: Off.')
  })

  it('an empty list prints none (and a non-empty one names its items)', async () => {
    const NONE_ENTRY: RestartBannerEntry = {
      key: 'sandbox.allowed_paths', label: 'Allowed paths',
      appliedValue: [], persistedValue: ['/srv/data'], reason: 'restart_required',
    }
    renderBanner([NONE_ENTRY])
    await openList()
    const list = document.getElementById('settings-pending-list')
    const text = list!.textContent ?? ''
    expect(text, 'F55 decision: an empty list prints none').toContain('Now: none.')
    expect(text, 'F55 decision: a non-empty list names its items in words').toContain('After the restart: /srv/data.')
  })

  it('an empty text prints "not set" (and a set text renders verbatim)', async () => {
    const URL_ENTRY: RestartBannerEntry = {
      key: 'gateway.public_url', label: 'Public URL',
      appliedValue: 'https://gw.example.com', persistedValue: '', reason: 'restart_required',
    }
    renderBanner([URL_ENTRY])
    await openList()
    const list = document.getElementById('settings-pending-list')
    const text = list!.textContent ?? ''
    expect(text, 'F55 decision: a cleared text prints "not set", never an empty slot').toContain('After the restart: not set.')
    expect(text, 'F55 decision: a set text renders verbatim').toContain('Now: https://gw.example.com.')
  })

  it('a duration prints its unit for two distinct values (F55 units table), so a numbers-only formatter fails', async () => {
    // Round 3 (checker F5): the carried numeric fixture is a port, which
    // rightly has no unit, so a formatter that drops every unit passed all
    // carried cases (the saved wrong implementation returns String(v) for
    // every number). F55 carries units for unit-bearing numbers (map
    // stream-2132: "values shown in words (On/Off, units, choice names,
    // \"not set\", unknown only for null)"); the decided unit for the warm-up
    // time limit is seconds. Two distinct values keep a formatter that echoes
    // only the number, or only one value, from passing by accident. The
    // oracle is the F55 units wording, not the implementation's table.
    const WARMUP_ENTRY: RestartBannerEntry = {
      key: 'tools.run_in_workspace.warmup_timeout_seconds', label: 'Warm-up time limit',
      appliedValue: 30, persistedValue: 60, reason: 'restart_required',
    }
    renderBanner([WARMUP_ENTRY])
    await openList()
    const list = document.getElementById('settings-pending-list')
    const text = list!.textContent ?? ''
    expect(text, 'F55 units: the running 30-second limit reads with its unit in words').toContain('Now: 30 seconds.')
    expect(text, 'F55 units: the saved 60-second limit reads with its unit in words').toContain('After the restart: 60 seconds.')
  })
})
