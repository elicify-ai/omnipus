// PermissionRow.skill-meta.test.tsx — #2051 Q2 A RED (founder decision
// 2026-12-05 16:26Z, decisions/2026-12-05-founder-inbox-q1-q7.md): "Frontend
// adds back the Built-in badge, the by-author text and the version chip; the
// 4 tests return."
//
// Oracle (never the implementation):
// - The four deleted tests, kept verbatim, from
//   deleted-SkillsScreenToolsTab.test.tsx (4974dc1b8c^) lines 204-215,
//   249-254, 256-261, 263-268, 270-275 (saved copy:
//   /workspace/logs/skills-tools-2051-q2/deleted-SkillsScreenToolsTab.test.tsx):
//   "Built-in · read-only" badge with no delete button, no "by " text when
//   the author is empty, "by {author}" when it is not, no placeholder
//   "0.0.0" chip, and the real "v{version}" chip.
// - Wireframe design-notes.md line 189: "Built-in badge kept (with a lock
//   icon)" · "version, author ... kept on one meta line"
//   (/workspace/omnipus-coordination/handoffs/ui-redesign/skills-tools-wireframe/design-notes.md).
//
// RED today (0eb0a8fa0): SkillFacts renders Verified/Unverified, Last used
// and the Full size only — no source badge, no author text, no version chip.
// The three presence tests fail naming the missing item; the two absence
// tests pass vacuously until their element exists (they are kept verbatim
// from the deleted suite as regression guards, and gain their power the
// moment the feature lands).
//
// Unit boundary: the real PermissionRow over the real skillItems() mapping
// (SkillsToolsPage.tsx:90) with the real SkillRowActions wired as the page
// wires it (SkillsToolsPage.tsx:258); only the row's callbacks are vi.fn().
import { describe, it, expect, vi } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { PermissionRow } from './PermissionRow'
import { SkillRowActions } from './SkillRowActions'
import { skillItems } from './skillsToolsModel'
import { permissionQueueFor } from '@/lib/permissionSaveQueue'
import type { Skill } from '@/lib/api'

// Fixtures verbatim from the deleted oracle (lines 36-64).
const builtinSkill: Skill = {
  has_local_changes: false,
  revision: '0'.repeat(64),
  id: 'builtin-1',
  name: 'system-skill',
  version: '0.0.0',
  description: 'A built-in skill',
  author: '',
  source: 'builtin',
  verified: true,
  status: 'active',
  category: 'tools',
  trust_approved: false,
}

const communitySkill: Skill = {
  has_local_changes: false,
  revision: '0'.repeat(64),
  id: 'community-1',
  name: 'community-skill',
  version: '1.2.3',
  description: 'A community skill',
  author: 'Jane Dev',
  source: 'global',
  verified: false,
  status: 'active',
  category: 'tools',
  trust_approved: false,
}

/** Mounts one skill row exactly as SkillsToolsPage composes it. */
function mountRow(skill: Skill) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const item = skillItems([skill])[0]
  if (!item) throw new Error('skillItems returned no row for the fixture')
  render(
    <QueryClientProvider client={client}>
      <PermissionRow
        item={item}
        queue={permissionQueueFor(client)}
        disabled={false}
        testIdPrefix="skill"
        onPolicy={vi.fn()}
        onLevel={vi.fn()}
        onRowFocus={vi.fn()}
        actions={<SkillRowActions skill={skill} skills={[skill]} trust={undefined} disabled={false} />}
      />
    </QueryClientProvider>,
  )
  return screen.getByTestId(`skill-row-${skill.id.toLowerCase()}`)
}

describe('SkillsScreen skill row — Built-in badge, author, version chip (#2051 Q2 A)', () => {
  it('built-in skill shows the exact "Built-in · read-only" badge and NO delete button', () => {
    const row = mountRow(builtinSkill)
    expect(
      within(row).getByText('Built-in · read-only', { exact: true }),
      '#2051 Q2 A: the Built-in badge is missing from the skill row (wireframe design-notes line 189: Built-in badge kept)',
    ).toBeInTheDocument()
    expect(within(row).queryByText('Community')).not.toBeInTheDocument()
    // No delete button for built-in skills.
    expect(
      within(row).queryByRole('button', { name: /Remove system-skill/i }),
    ).not.toBeInTheDocument()
  })

  it('hides the "by" author text when author is empty', () => {
    const row = mountRow(builtinSkill)
    expect(within(row).queryByText(/^by /)).not.toBeInTheDocument()
  })

  it('shows the "by {author}" text when author is non-empty', () => {
    const row = mountRow(communitySkill)
    expect(
      within(row).getByText('by Jane Dev'),
      '#2051 Q2 A: the by-author text is missing from the skill row (wireframe design-notes line 189: author kept on the meta line)',
    ).toBeInTheDocument()
  })

  it('hides the placeholder "0.0.0" version chip', () => {
    const row = mountRow(builtinSkill)
    expect(within(row).queryByText('v0.0.0')).not.toBeInTheDocument()
  })

  it('shows a real version chip for community skills', () => {
    const row = mountRow(communitySkill)
    expect(
      within(row).getByText('v1.2.3'),
      '#2051 Q2 A: the version chip is missing from the skill row (wireframe design-notes line 189: version kept on the meta line)',
    ).toBeInTheDocument()
  })
})
