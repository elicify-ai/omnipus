// S-03 announcement oracles: skills-tools-redesign-spec C-16 / FR-007 and
// /workspace/omnipus-coordination/decisions/2026-12-04-ca-2051-s03-s68-readings.md,
// addenda 13:36Z and 13:46Z. One click has one announcing owner (trust or the
// first changed row). Its status element exists empty before the click; quiet
// Set all rows show the same progress words as plain text, not live content.
// This is DOM-semantics coverage, not a claim that jsdom speaks announcements.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { McpServer, RegistryTool, Skill } from '@/lib/api'
import { SkillsToolsPage } from './SkillsToolsPage'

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
  }
})
vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return { ...actual, useNavigate: () => vi.fn() }
})

import * as api from '@/lib/api'
import { expectPermissionPatches, useSkillPermissionNetwork } from '../../../tests/helpers/skill-permission-network'

// S-03's five github tools all start at Ask. Their order is the fixture's
// displayed order, so the first changed row is unambiguous (13:46Z ruling).
const GITHUB_NAMES = ['search', 'read_issue', 'create_issue', 'list_pulls', 'read_pull'] as const
const GITHUB_TOOLS: RegistryTool[] = GITHUB_NAMES.map((name) => ({
  name: `mcp_github_${name}`,
  description: `GitHub ${name}`,
  scope: 'general',
  category: 'development',
  source: 'mcp',
  server_id: 'github',
  visibility: 'full',
  visibility_locked: false,
  permission_fixed: false,
}))
const GITHUB: McpServer = {
  id: 'github', name: 'github', transport: 'sse', status: 'connected', enabled: true,
  tool_count: GITHUB_TOOLS.length, tools: GITHUB_TOOLS.map(({ name }) => name),
}
const PLAN: Skill = {
  id: 'plan', name: 'plan', description: 'Plan work.', source: 'global',
  status: 'active', verified: true, trust_approved: false, has_local_changes: false,
  version: '1.0.0', revision: 'a'.repeat(64), category: 'tools',
}
const permissions = useSkillPermissionNetwork(() => ({
  policies: Object.fromEntries(GITHUB_TOOLS.map(({ name }) => [name, 'ask'])),
  skill_policies: { plan: 'ask' },
  visibility: Object.fromEntries(GITHUB_TOOLS.map(({ name }) => [name, 'full'])),
  skill_visibility: { plan: 'name_and_description' },
  skill_trust: 'ask',
}))

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(api.fetchSkills).mockResolvedValue([PLAN])
  vi.mocked(api.fetchRegistryTools).mockResolvedValue(GITHUB_TOOLS)
  vi.mocked(api.fetchBuiltinTools).mockResolvedValue([])
  vi.mocked(api.fetchProviders).mockResolvedValue([])
  vi.mocked(api.fetchSkillMarketplaceStatus).mockResolvedValue({} as never)
  vi.mocked(api.searchSkills).mockResolvedValue([])
  vi.mocked(api.fetchMcpServers).mockResolvedValue([GITHUB])
})

function renderPage(focusSkill?: string) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } })
  render(
    <QueryClientProvider client={client}>
      <SkillsToolsPage focusSkill={focusSkill} />
    </QueryClientProvider>,
  )
}

function announcingStatuses(text: 'Saving…' | 'Saved') {
  return screen.getAllByRole('status').filter((element) => element.textContent?.includes(text))
}

// A second announcer need not use role=status. Query the union once so an
// element with both a role and aria-live is counted once, not twice.
function liveAnnouncements(text: 'Saving…' | 'Saved') {
  return Array.from(document.querySelectorAll<HTMLElement>(
    '[role="status"], [role="alert"], [aria-live="polite"], [aria-live="assertive"]',
  )).filter((element) => element.textContent?.includes(text))
}

async function readyTrust() {
  const block = await screen.findByTestId('trust-block')
  await waitFor(() => expect(within(block).getByRole('radio', { name: 'Deny' })).toBeEnabled())
  return block
}

async function acknowledgeSave() {
  // releasePatch throws if no PATCH was sent; the tests wait for its exact
  // body before answering it, rather than relying on a delay or fake queue.
  await act(async () => { permissions().releasePatch() })
}

describe('SkillsToolsPage — S-03 announcement ownership', () => {
  it('trust Deny announces Saving… then Saved exactly once, only in its own block', async () => {
    const user = userEvent.setup()
    permissions().holdPatches()
    renderPage()
    const block = await readyTrust()

    await user.click(within(block).getByRole('radio', { name: 'Deny' }))

    const saving = announcingStatuses('Saving…')
    expect(saving, 'one trust click must have exactly one Saving… announcer on the whole page').toHaveLength(1)
    expect(liveAnnouncements('Saving…'), 'aria-live or alert cannot duplicate the trust Saving… announcement').toEqual(saving)
    expect(saving[0].textContent).toBe('Saving…')
    expect(block.contains(saving[0]), 'the trust block, not a page save region, must announce its own click').toBe(true)
    expect(announcingStatuses('Saved'), 'an unanswered PATCH is not Saved').toHaveLength(0)
    await waitFor(() => expectPermissionPatches(permissions(), { skill_trust: 'deny' }))
    await acknowledgeSave()

    await waitFor(() => expect(announcingStatuses('Saved'), 'one trust outcome must have exactly one Saved announcer').toHaveLength(1))
    const saved = announcingStatuses('Saved')
    expect(liveAnnouncements('Saved'), 'aria-live or alert cannot duplicate the trust Saved announcement').toEqual(saved)
    expect(saved[0].textContent).toBe('Saved')
    expect(block.contains(saved[0]), 'no second page region may announce the trust save').toBe(true)
    expect(announcingStatuses('Saving…'), 'Saving… must end when this PATCH is acknowledged').toHaveLength(0)
    expect(within(block).getByRole('radio', { name: 'Deny' })).toHaveAttribute('aria-checked', 'true')
  })

  it('row and trust status roles exist empty before any interaction; the same row node becomes Saved', async () => {
    const user = userEvent.setup()
    permissions().holdPatches()
    // The documented linked-skill entry opens the row without any click.
    renderPage('plan')
    const block = await readyTrust()
    const row = await screen.findByTestId('skill-row-plan')
    await waitFor(() => expect(within(row).getByRole('button', { name: 'Deny' })).toBeEnabled())

    // Capture roles BEFORE any user interaction. A later mount or a role
    // added with its text cannot satisfy these preconditions (13:46Z ruling).
    const before = screen.getAllByRole('status')
    const trustStatuses = within(block).queryAllByRole('status')
    const rowStatuses = within(row).queryAllByRole('status')
    expect(trustStatuses, 'trust status must already exist before the first click').toHaveLength(1)
    expect(rowStatuses, 'row status must already exist before the first click').toHaveLength(1)
    const trustStatus = trustStatuses[0]
    const rowStatus = rowStatuses[0]
    for (const status of [trustStatus, rowStatus]) {
      expect(before).toContain(status)
      expect(status).toHaveAttribute('role', 'status')
      expect(status.textContent, 'a pre-mounted save status starts EMPTY').toBe('')
    }

    await user.click(within(row).getByRole('button', { name: 'Deny' }))

    expect(within(row).getByRole('status'), 'Saving… uses the original node').toBe(rowStatus)
    expect(rowStatus.textContent).toBe('Saving…')
    expect(liveAnnouncements('Saving…'), 'the row is the only Saving… live announcer, including aria-live and alerts').toEqual([rowStatus])
    await waitFor(() => expectPermissionPatches(permissions(), { skill_policies: { plan: 'deny' } }))
    await acknowledgeSave()
    await waitFor(() => expect(rowStatus.textContent).toBe('Saved'))
    expect(liveAnnouncements('Saved'), 'the row is the only Saved live announcer, including aria-live and alerts').toEqual([rowStatus])
    expect(within(row).getByRole('status'), 'Saved uses the SAME pre-click node, not a replacement').toBe(rowStatus)
    expect(rowStatus).toHaveAttribute('role', 'status')
    expect(rowStatus.isConnected, 'the captured node must still be in the page').toBe(true)
    expect(within(block).getByRole('status'), 'the untouched trust status also stays mounted').toBe(trustStatus)
    expect(trustStatus.textContent, 'a row save is not a trust save').toBe('')
  })

  it('Set all Allow saves five github keys with one announcer; the other rows show plain text', async () => {
    const user = userEvent.setup()
    permissions().holdPatches()
    renderPage()
    await readyTrust()
    await user.click(screen.getByRole('tab', { name: /external tools/i }))
    const header = await screen.findByRole('button', { name: /^github/i })
    await user.click(header)
    const rows = await Promise.all(GITHUB_TOOLS.map(({ name }) => screen.findByTestId(`tool-row-${name}`)))
    const firstStatus = within(rows[0]).getByRole('status')
    expect(firstStatus, 'the first Set all row has role=status BEFORE the click').toHaveAttribute('role', 'status')
    expect(firstStatus.textContent, 'the first Set all status is already mounted and EMPTY').toBe('')
    await user.click(screen.getByRole('button', { name: 'Set all 5' }))
    await user.click(screen.getByRole('menuitem', { name: 'Allow' }))

    expect(announcingStatuses('Saving…'), 'one multi-key click must not announce once per key').toHaveLength(1)
    expect(liveAnnouncements('Saving…'), 'Set all has one Saving… announcer, including aria-live and alerts').toEqual([firstStatus])
    expect(within(rows[0]).getByRole('status'), 'Set all Saving… uses the SAME pre-click node').toBe(firstStatus)
    expect(firstStatus.textContent).toBe('Saving…')
    expect(rows[0].contains(announcingStatuses('Saving…')[0]), 'the FIRST changed row announces Set all').toBe(true)
    expect(announcingStatuses('Saving…')[0].textContent).toBe('Saving…')
    for (const row of rows.slice(1)) {
      const saving = within(row).getByText('Saving…', { exact: true })
      expect(saving.closest('[role="status"]'), 'quiet rows show Saving… as plain text too').toBeNull()
    }
    expect(announcingStatuses('Saved'), 'Set all is not Saved before its response').toHaveLength(0)
    await waitFor(() => expectPermissionPatches(permissions(), {
      policies: Object.fromEntries(GITHUB_TOOLS.map(({ name }) => [name, 'allow'])),
    }))
    await acknowledgeSave()

    await waitFor(() => expect(announcingStatuses('Saved'), 'five saved keys still have only ONE Saved announcer').toHaveLength(1))
    expect(liveAnnouncements('Saved'), 'Set all has one Saved announcer, including aria-live and alerts').toEqual([firstStatus])
    expect(within(rows[0]).getByRole('status'), 'Set all Saved uses the SAME pre-click node').toBe(firstStatus)
    expect(firstStatus.textContent).toBe('Saved')
    expect(rows[0].contains(announcingStatuses('Saved')[0]), 'the first changed row owns the Saved outcome').toBe(true)
    for (const [index, row] of rows.entries()) {
      expect(within(row).getByRole('button', { name: 'Allow' })).toHaveAttribute('aria-pressed', 'true')
      const saved = within(row).getByText('Saved', { exact: true })
      expect(saved.textContent).toBe('Saved')
      if (index !== 0) {
        expect(saved.closest('[role="status"]'), 'other Set all rows show Saved as plain text, not a live region').toBeNull()
        expect(within(row).queryAllByRole('status').map((status) => status.textContent), 'quiet row roles carry no announcement').toEqual([''])
      }
    }
  })
})
