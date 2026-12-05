// PermissionRow.unverified.r8.test.tsx — R8 RED (V-7 screen part).
//
// Oracle: the lead's steer (Mac hands-on V-7): an installed unverified
// skill's row has no "Unverified" word today — SkillFacts prints
// "Verified" when verified and nothing otherwise. FR-031/C-5 make
// verified a real fact (built-ins and checksum-clean registry installs
// only), so an unverified row must say so; the word is "Unverified", which
// S-34's /\bVerified\b/ pin keeps reading as its own word.
//
// RED today: an unverified skill row shows "Never used" but no
// "Unverified" word.
import { describe, it, expect, vi } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import { QueryClient } from '@tanstack/react-query'
import { PermissionRow } from './PermissionRow'
import { permissionQueueFor } from '@/lib/permissionSaveQueue'
import type { CatalogItem } from './skillsToolsModel'

function skillRow(verified: boolean): CatalogItem {
  return {
    key: 'notes-helper',
    label: 'Notes helper',
    description: 'A helper skill.',
    group: { id: 'uncategorised', label: 'Uncategorised' },
    policySection: 'skill_policies',
    levelSection: 'skill_visibility',
    levelLocked: false,
    defaultLevel: 'name_and_description',
    refused: [],
    skill: { verified, lastInvoked: null },
  }
}

function mountRow(verified: boolean) {
  const queue = permissionQueueFor(new QueryClient({ defaultOptions: { queries: { retry: false } } }))
  render(
    <PermissionRow
      item={skillRow(verified)}
      queue={queue}
      disabled={false}
      testIdPrefix="skill"
      onPolicy={vi.fn()}
      onLevel={vi.fn()}
      onRowFocus={vi.fn()}
    />,
  )
  return screen.getByTestId('skill-row-notes-helper')
}

describe('V-7 — an unverified skill row says Unverified', () => {
  it('shows the word Unverified on an unverified skill row', () => {
    const row = mountRow(false)
    expect(
      within(row).getByText(/^Unverified$/),
      'V-7: an unverified skill must say so on its row; today the row prints nothing where the Verified mark would be',
    ).toBeInTheDocument()
  })

  it('control: a verified row says Verified and never Unverified', () => {
    const row = mountRow(true)
    expect(within(row).getByText(/^Verified$/)).toBeInTheDocument()
    expect(within(row).queryByText(/^Unverified$/)).toBeNull()
  })
})
