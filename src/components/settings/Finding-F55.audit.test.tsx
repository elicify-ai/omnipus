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
 *   - House responsive idiom (ui/dialog.tsx DialogFooter, SandboxSection,
 *     IntegrationsSection): a row that must stack on a phone carries the
 *     base `flex-col` class, with any wider-row layout restored behind a
 *     responsive prefix (`sm:flex-row`). jsdom cannot measure the 375 px
 *     geometry, so the stacking contract is asserted on the shipped class
 *     tokens — needs visual check at 375 px.
 *
 * Gap flagged for CHECK: the audit says "booleans read as words" but no spec
 * names the exact word pair. The test asserts the two states render as
 * distinct alphabetic words and never as JSON literals; it does not pin
 * "on"/"off" (recommended to the developer, house word for switch states).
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
  it('the banner (or its actions row) carries a base column-layout class so the notice is not squeezed beside the buttons', async () => {
    renderBanner([STRING_ENTRY])
    expect(await screen.findByTestId('settings-restart-banner')).toBeInTheDocument()
    const actions = document.querySelector('[data-testid="settings-restart-banner"] [data-slot="callout-actions"]')
    expect(actions, 'banner actions row missing').not.toBeNull()
    const candidates = [
      actions as HTMLElement,
      document.querySelector('[data-testid="settings-restart-banner"]') as HTMLElement,
    ]
    const stacksSomewhere = candidates.some((el) =>
      Array.from(el.classList).some((token) => token.split(':').pop() === 'flex-col'),
    )
    expect(
      stacksSomewhere,
      'F55: at 375 the notice text and its buttons must stack (a base flex-col on the banner or its actions row); the audit measured a ~90 px squeezed column with buttons beside the text',
    ).toBe(true)
  })
})
