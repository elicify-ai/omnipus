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
import type { SettingsSectionId } from './settingsSections'
import { jsonG1, sectionG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'

afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.restoreAllMocks() })

function hasToken(el: Element, token: string) {
  return Array.from(el.classList).includes(token)
}

/** Walks up from the control to the row that also holds the label. */
function sitsOnRightEdgeRow(control: Element) {
  let el: Element | null = control
  while (el) {
    if (hasToken(el, 'flex') && hasToken(el, 'justify-between')) return true
    el = el.parentElement
  }
  return false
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
          sitsOnRightEdgeRow(sw),
          `F60: audit — switches sit on the right edge in four sections but under the label on the left in Gateway and Data; every switch must sit on the same right-edge row (flex justify-between)`,
        ).toBe(true)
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

describe('F60 — selects are the kit picker everywhere', () => {
  it('Gateway renders no native <select>; its settings pickers are kit comboboxes', async () => {
    await mountSection('gateway')
    await screen.findByRole('spinbutton', { name: 'Port' })
    expect(
      document.querySelector('select'),
      'F60: audit — Gateway uses native browser selects while other sections use the custom picker; every select must be the catalogued kit Select',
    ).toBeNull()
    expect(
      screen.getAllByRole('combobox').length,
      'F60: the bind-address and log-level pickers must render as the kit Select (combobox pattern)',
    ).toBeGreaterThanOrEqual(1)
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
  it('the disclosure trigger carries aria-expanded and the kit Button sizing (no link flattening)', async () => {
    await mountSection('sandbox')
    const trigger = await screen.findByRole('button', { name: 'Advanced (custom list)' })
    expect(trigger).toHaveAttribute('aria-expanded')
    const flattened = hasToken(trigger, 'p-0') && hasToken(trigger, 'h-auto')
    expect(
      flattened,
      'F60: audit — "Advanced (custom list)" reads as plain bold text; the disclosure trigger must keep the kit Button look (padding and height), not a p-0/h-auto link flattening',
    ).toBe(false)
  })
})
