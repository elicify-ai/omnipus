// SkillsToolsPage.coarsePointer.r8.test.tsx — R8 RED (V-5, ST-18 / ST-31).
//
// Oracle: FR-051 — "At 390 × 844 every control MUST be at least 44 × 44 px";
// ST-18 measures the tabs on the phone width; ST-31 adds the same rule to
// the locked badge's link. The Mac hands-on fail: with a coarse pointer the
// three tab triggers are 28px high, and the agent tool row clips the
// "Change the global setting" link at 390px.
//
// jsdom cannot measure layout, so this pins the class RULES the fix must
// apply (the steer's allowance): each tab trigger carries a coarse-pointer
// minimum-size rule sized by the touch token, and the tool row may wrap so
// the controls take their own line at narrow widths. The measured 44×44
// facts stay with the frontend visual pass — both legs are listed as
// "needs visual check" in the round-8 report.
//
// RED today: the kit TabsList is h-9 with py-1 triggers (no coarse-pointer
// rule on this page) and the tool row is a non-wrapping justify-between.
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ComponentType } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { useSkillPermissionNetwork } from '../../../tests/helpers/skill-permission-network'

// The pack's BLOCKED seam (skillRows pattern): a missing page is a named,
// loud failure and the file still compiles on a tree without the page.
const pageModules = import.meta.glob<Record<string, unknown>>(['/src/components/skills/SkillsToolsPage.tsx'])
async function requireSkillsToolsPage(): Promise<ComponentType> {
  expect(
    Object.keys(pageModules),
    'BLOCKED: SkillsToolsPage is not implemented — required by skills-tools-redesign-spec FR-051, ST-18',
  ).toContain('/src/components/skills/SkillsToolsPage.tsx')
  const mod = (await pageModules['/src/components/skills/SkillsToolsPage.tsx']()) as Record<string, unknown>
  expect(typeof mod.SkillsToolsPage, 'BLOCKED: SkillsToolsPage public export').toBe('function')
  return mod.SkillsToolsPage as ComponentType
}

let SkillsToolsPage: ComponentType
beforeEach(async () => {
  SkillsToolsPage = await requireSkillsToolsPage()
})

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchSkills: vi.fn(),
    fetchRegistryTools: vi.fn(),
    fetchBuiltinTools: vi.fn(),
    fetchProviders: vi.fn(),
    fetchSkillMarketplaceStatus: vi.fn(),
    searchSkills: vi.fn(),
    fetchMcpServers: vi.fn(),
    copySkill: vi.fn(),
    deleteSkill: vi.fn(),
  }
})
vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return { ...actual, useNavigate: () => vi.fn(), useParams: () => ({}) }
})

import * as api from '@/lib/api'

useSkillPermissionNetwork(() => ({
  policies: { send_email: 'ask' },
  skill_policies: {},
  visibility: {},
  skill_visibility: {},
  skill_trust: 'ask',
}))

const SEND_EMAIL = {
  name: 'send_email',
  description: 'Send an email.',
  scope: 'core',
  category: 'messaging',
  source: 'builtin',
  visibility: 'full',
  visibility_locked: false,
  permission_fixed: false,
}

async function mountPage() {
  vi.mocked(api.fetchSkills).mockResolvedValue([])
  vi.mocked(api.fetchRegistryTools).mockResolvedValue([SEND_EMAIL as never])
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  render(
    <QueryClientProvider client={client}>
      <SkillsToolsPage />
    </QueryClientProvider>,
  )
  return { user: userEvent.setup() }
}

const TOUCH_RULE = /pointer-coarse:(?:[^ ]*:)?min-(?:h|w)-\[var\(--target-touch-minimum\)\]/

describe('V-5 — 44px coarse-pointer targets and no clipped row (FR-051, ST-18, ST-31)', () => {
  it('every tab trigger carries a coarse-pointer touch-minimum size rule', async () => {
    const { user } = await mountPage()
    const names = [/^Skills/i, /External tools/i, /Omnipus tools/i]
    for (const name of names) {
      const tab = await screen.findByRole('tab', { name }, { timeout: 5000 })
      // Keep every trigger reachable through its own click for later legs.
      if (tab.getAttribute('aria-selected') !== 'true') {
        await user.click(tab)
      }
      expect(
        TOUCH_RULE.test(tab.className),
        `FR-051/ST-18: the "${name}" trigger must carry a coarse-pointer minimum rule sized by the touch token (--target-touch-minimum); got class list: ${tab.className}`,
      ).toBe(true)
    }
  })

  it('the agent tool row wraps so the controls can take their own line at 390px', async () => {
    // The fail row's "agent tool row" is the agent editor's permission row —
    // ToolPolicyEditor's `tool-row-<name>` (the row that carries the
    // "Change the global setting" link pinned in the hashLinks file) — not a
    // row of this page's Omnipus tools tab.
    const { ToolPolicyEditor } = await import('../../shared/ToolPolicyEditor')
    const { default: userEvent } = await import('@testing-library/user-event')
    const user = userEvent.setup()
    render(
      <ToolPolicyEditor
        tools={[
          {
            name: 'bash',
            description: 'Run a shell command.',
            scope: 'core',
            category: 'shell',
            source: 'builtin',
            visibility: 'full',
            visibility_locked: false,
            permission_fixed: false,
          },
        ]}
        value={{ policies: { bash: 'allow' } }}
        globalPolicies={{ policies: { bash: 'ask' } }}
        onChange={() => {}}
      />,
    )
    const trigger = screen
      .getAllByRole('button', { name: /shell/i })
      .find((b) => b.getAttribute('aria-expanded') !== undefined)
    if (trigger && trigger.getAttribute('aria-expanded') === 'false') {
      await user.click(trigger)
    }
    const row = await screen.findByTestId('tool-row-bash', {}, { timeout: 5000 })
    const rowClasses = row.className
    expect(
      /(?:^|\s)(?:max-sm:)?flex-wrap(?:\s|$)/.test(rowClasses),
      `V-5/ST-18: the agent tool row must wrap at narrow widths so the link is not clipped at 390px (needs visual check for the measured fact), got: ${rowClasses}`,
    ).toBe(true)
  })
})
