// SecuritySection.r8.test.tsx — R8 RED: V-2's Protection notice link
// (ST-24) and F56's Credential Vault header (Mac audit audit2.txt F56).
//
// V-2 (ST-24, "the notice opens Skills & Tools"): the moved-permissions
// notice's link must reach Skills & Tools through the hash route — the app
// mounts its router on createHashHistory (src/main.tsx), so the current
// plain `/skills` href leaves the app wherever it was. The existing
// uatU5.inline-touch.test.tsx pins the broken plain href and is listed in
// the round-8 report for the first test author to move.
//
// F56 (Medium): beside the two Credential Vault buttons the text keeps a
// readable width — at 375 the buttons go BELOW the text, no column narrower
// than about 200px. jsdom cannot measure layout, so this pins the class
// rule the fix must apply to the header row (stack below the small
// breakpoint, row only from it): the container's classes must stack at the
// base breakpoint and only become a row from a breakpoint prefix. The
// physical widths at 375/768/1280 stay with the frontend visual pass —
// listed as "needs visual check" in the round-8 report.
//
// RED today: the notice href is the plain `/skills` and the Credential
// Vault header is `flex items-center justify-between` at every width.
import { describe, it, expect, afterEach, vi } from 'vitest'
import { cleanup, screen, within } from '@testing-library/react'
import { sectionG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

function renderProtectionSection() {
  const t = transportG1()
  sectionG1('protection')
  return t
}

// The Credential Vault (its stored-keys view) renders only in the section's
// `keys` view — `SecuritySection.tsx::showKeys` hides it in `protection`.
function renderKeysSection() {
  const t = transportG1()
  sectionG1('keys')
  return t
}

describe('V-2 (ST-24) — the Protection moved-permissions notice link', () => {
  it('reaches Skills & Tools through the hash route', async () => {
    renderProtectionSection()
    const notice = await screen.findByTestId('protection-moved-permissions', {}, { timeout: 5000 })
    const link = within(notice).getByRole('link', { name: 'Skills & Tools' })
    expect(link.tagName, 'the notice keeps a real anchor').toBe('A')
    expect(link).toHaveAttribute(
      'href',
      '/#/skills',
      'ST-24: the notice must open Skills & Tools; under createHashHistory a plain /skills href never navigates there',
    )
  })
})

describe('F56 — the Credential Vault text keeps a readable width beside its buttons', () => {
  it('the header stacks the buttons below the text below the sm breakpoint', async () => {
    renderKeysSection()
    const rotate = await screen.findByTestId('rotate-master-key', {}, { timeout: 5000 })
    // The squeezed container is the smallest ancestor that carries the
    // heading and its two action buttons (the header row of the section).
    let container: HTMLElement | null = rotate.closest('section') ?? rotate.parentElement
    expect(container, 'the Credential Vault section renders').not.toBeNull()
    const header = container!.querySelector('.flex.items-center.justify-between')
    expect(
      header,
      'instrument: the Credential Vault header row exists beside the two buttons',
    ).not.toBeNull()
    const classes = (header as HTMLElement).className

    const stacksBelowSm = /(?:^|\s)flex-col(?:\s|$)/.test(classes)
    const rowOnlyFromBreakpoint = /(?:^|\s)(?:sm|md):flex-row(?:\s|$)/.test(classes)
    expect(
      stacksBelowSm,
      `F56: the Credential Vault text and its buttons must stack below sm so the text keeps a readable column (no ~150px squeeze at 375/768), got classes: ${classes}`,
    ).toBe(true)
    expect(
      rowOnlyFromBreakpoint,
      `F56: the row layout returns only from a breakpoint (sm/md:flex-row), got classes: ${classes}`,
    ).toBe(true)
  })
})
