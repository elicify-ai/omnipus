/**
 * settingsSearch.test.tsx — Settings redesign #1519, RED.
 *
 * Test Implementation Order row 26 (spec order; brief row 27: Search
 * scenarios, Dataset D-13, FR-006, FR-007; BDD "Searching for a moved
 * setting says where it went", "Search with no match shows an empty state").
 *
 * Oracles (spec, never code):
 *   - FR-006: search matches case-insensitively as a plain substring over
 *     each setting's label AND description, lists results with their
 *     section, announces the count in a polite live region, shows the kit
 *     Empty state "No settings match" with the typed text when nothing
 *     matches, and treats typed markup as text.
 *   - D-13: "port" → Gateway → Port; "PORT" → same; "web search" / "Tool
 *     permissions" / "Skill trust" → "Moved to Skills & Tools." with a
 *     /skills link, and "load tools on demand" → "Replaced by levels in
 *     Skills & Tools." — Skills & Tools C-22 row 5 (spec line 538, ruling
 *     Q-FR060 A) supersedes the Settings package's D-13 row 3 and the Q1 A
 *     interim answers (founder 2026-11-23) now that the update has landed.
 *     "backup"/"restore" → "Backup and restore were removed.";
 *     "pair" → "Device pairing is not available in Settings
 *     at the moment."; "retention" → Data & retention → both settings;
 *     "zzqx" → empty "No settings match"; whitespace → full section list, no
 *     results panel; "<script>" → treated as text, no match.
 *   - FR-103 (signed-in-browsers-spec.md, "Changes to the Settings package"):
 *     "browsers" → the entries "Signed-in browsers" and "Sign out other
 *     browsers", both opening Sign-in (?tab=signin); the old note
 *     "Signed-in browsers are not in Settings yet." is REMOVED. The
 *     device-pairing notice of row 5 stays unchanged.
 *
 * Harness: the REAL routeTree in a REAL router (the row-18 pattern), so the
 * screen that search lives in is the one production renders. RED today: the
 * current Settings screen has no search box at all — every test fails at the
 * search-box lookup, naming the FR.
 */

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, cleanup, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createRouter, createMemoryHistory, RouterProvider } from '@tanstack/react-router'
import userEvent from '@testing-library/user-event'
import { routeTree } from '@/routeTree.gen'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchAppState: vi.fn(async () => ({ onboarding_complete: true })),
    validateToken: vi.fn(async () => ({})),
    fetchNotifications: vi.fn(async () => ({ notifications: [], unread_count: 0 })),
    fetchTasks: vi.fn(async () => []),
    fetchAgents: vi.fn(async () => []),
    fetchVersion: vi.fn(async () => ({ version: 'test', build_sha: 'test' })),
    fetchWorkspaces: vi.fn(async () => [
      { id: 'ws-1', name: 'UAT Build', status: 'active', is_default: true },
    ]),
    fetchSessions: vi.fn(async () => []),
    fetchKnowledgeBaseInfo: vi.fn(async () => ({
      workspace_id: 'ws-1',
      root_path: '',
      is_knowledge_base: false,
      marker: 'none',
    })),
  }
})

async function openSettings(search = '') {
  const router = createRouter({
    routeTree,
    history: createMemoryHistory({ initialEntries: [`/settings${search}`] }),
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
}

async function typeQuery(q: string) {
  // The router renders the shell asynchronously (FR-065's loading state comes
  // first); a sync getByRole runs before the search box exists. Wait for it,
  // exactly like the keyboard file's passing helper (settingsSearch.keyboard).
  const box = await screen.findByRole('searchbox', { name: /search/i })
  await userEvent.type(box, q)
}

beforeEach(() => {
  window.localStorage.setItem('omnipus_auth_username', 'search-tester')
  Object.defineProperty(window, 'matchMedia', {
    configurable: true,
    writable: true,
    value: (query: string) => ({
      matches: false,
      media: query,
      onchange: null,
      addListener: () => {},
      removeListener: () => {},
      addEventListener: () => {},
      removeEventListener: () => {},
      dispatchEvent: () => false,
    }),
  })
})

describe('D-13 — search answers', () => {
  it('D-13 rows 1-2: "port" and "PORT" find Gateway → Port (case-insensitive, label match)', async () => {
    await openSettings()
    await typeQuery('PORT')
    // Result rows are asserted inside the results panel: the section list in
    // the sidebar always renders the same names, so a screen-wide lookup for
    // "Gateway" matched the nav link too (locator fix; the oracle — the
    // result lists the setting with its section — is unchanged).
    const panel = await screen.findByTestId('settings-search-results')
    expect(within(panel).getByText('Port')).toBeInTheDocument()
    expect(within(panel).getByText('Gateway')).toBeInTheDocument()
  })

  it('Skills & Tools C-22 row 5 (spec line 538): "web search" answers "Moved to Skills & Tools." with a working /skills link', async () => {
    // Start elsewhere so a no-op link cannot pass by leaving the start tab
    // open.
    await openSettings('?tab=gateway')
    expect(await screen.findByRole('heading', { name: 'Gateway', level: 2 })).toBeVisible()
    await typeQuery('web search')
    const panel = await screen.findByTestId('settings-search-results')
    expect(within(panel).getByText('Web search')).toBeVisible()
    expect(
      within(panel).getByText('Moved to Skills & Tools.'),
      'C-22 row 5: the search answer names the move, ending the Q1 A interim "still belongs to Providers"',
    ).toBeVisible()
    const result = within(panel).getByRole('link', { name: /Web search/i })
    const target = new URL(result.getAttribute('href')!, window.location.origin)
    expect(target.pathname).toBe('/skills')
    await userEvent.click(result)
    expect(await screen.findByRole('heading', { name: 'Skills & Tools' }), 'C-22 row 5: activating the actual result opens Skills & Tools').toBeVisible()
  })

  it.each(['Tool permissions', 'Skill trust'])('Skills & Tools C-22 row 5 (spec line 538): %s answers "Moved to Skills & Tools." and links there', async (setting) => {
    await openSettings()
    await typeQuery(setting)
    const panel = await screen.findByTestId('settings-search-results')
    const label = within(panel).getByText(setting, { exact: true })
    expect(label, 'instrument: the real result must exist before testing its move').toBeVisible()
    const row = label.closest('li')!
    expect(row).not.toBeNull()
    expect.soft(within(row).getByText('Moved to Skills & Tools.'), 'C-22 row 5: the entry names the move, ending the Q1 A interim "temporarily unavailable"').toBeVisible()
    const links = within(row).queryAllByRole('link')
    expect.soft(links, 'C-22 row 5: the moved entry has exactly one navigation destination').toHaveLength(1)
    expect.soft(links[0]?.getAttribute('href'), 'C-22 row 5: the destination is /skills, where the grid and trust live (C-22 row 1)').toBe('/skills')
    expect.soft(within(row).queryAllByRole('button'), 'C-22 row 5: the moved entry offers no in-settings action').toHaveLength(0)
  })

  it('D-13 row 4: "backup" and "restore" answer the removal notice', async () => {
    await openSettings()
    await typeQuery('backup')
    // "backup" matches BOTH the Backup and the Restore index rows and the
    // notice is the removal answer under each — assert at least one notice,
    // in the results panel (locator fix; the notice text is D-13's verbatim).
    const panel = await screen.findByTestId('settings-search-results')
    expect(within(panel).getAllByText('Backup and restore were removed.').length).toBeGreaterThan(0)
    cleanup()
    await openSettings()
    await typeQuery('restore')
    // "restore" matches both rows the same way (Backup's description and the
    // Restore label) — same at-least-one notice assertion, panel-scoped.
    const panel2 = await screen.findByTestId('settings-search-results')
    expect(within(panel2).getAllByText('Backup and restore were removed.').length).toBeGreaterThan(0)
  })

  it('D-13 row 5: "pair" answers that device pairing is not available', async () => {
    await openSettings()
    await typeQuery('pair')
    expect(await screen.findByText('Device pairing is not available in Settings at the moment.')).toBeInTheDocument()
  })

  it('D-13 row 6: "retention" finds the Data & retention settings', async () => {
    await openSettings()
    await typeQuery('retention')
    // The retention settings are found, each row carrying its section; the
    // panel is the scope because the sidebar lists "Data & retention" too
    // (locator fix; the oracle is D-13 row 6's answer, unchanged).
    const panel = await screen.findByTestId('settings-search-results')
    expect(within(panel).getByText('Keep chat history for')).toBeInTheDocument()
    expect(within(panel).getByText('Keep memory for')).toBeInTheDocument()
    expect(within(panel).getAllByText('Data & retention').length).toBeGreaterThan(0)
  })

  it('D-13 row 7: a word no setting contains shows the empty state with the typed text', async () => {
    await openSettings()
    await typeQuery('zzqx')
    // The empty state names "No settings match" WITH the typed text (D-13
    // row 7); it renders them as one line: No settings match “zzqx”.
    expect(await screen.findByText('No settings match “zzqx”')).toBeInTheDocument()
  })

  it('D-13 row 8: whitespace-only query shows the full section list and no results panel', async () => {
    await openSettings()
    await typeQuery('   ')
    expect(screen.queryByText('No settings match')).not.toBeInTheDocument()
    // The full list is present (all three group headings per FR-001).
    expect(screen.getByText('AI & agents')).toBeInTheDocument()
    expect(screen.getByText('Security')).toBeInTheDocument()
    expect(screen.getByText('System')).toBeInTheDocument()
  })

  it('D-13 row 9: typed markup is treated as text — no match, no execution', async () => {
    await openSettings()
    await typeQuery('<script>')
    expect(await screen.findByText('No settings match “<script>”')).toBeInTheDocument()
    expect(document.querySelectorAll('script').length).toBe(0)
  })

  it('D-13 row 10 (FR-103): "browsers" finds the Sign-in entries and the old note is gone', async () => {
    await openSettings()
    await typeQuery('browsers')
    const panel = await screen.findByTestId('settings-search-results')
    expect(within(panel).getByText('Signed-in browsers')).toBeInTheDocument()
    expect(
      within(panel).queryByText('Signed-in browsers are not in Settings yet.'),
      'FR-103: the "not in Settings yet" note is removed',
    ).not.toBeInTheDocument()
    // The entry opens Sign-in.
    const result = within(panel).getByRole('link', { name: /Signed-in browsers/i })
    const target = new URL(result.getAttribute('href')!, window.location.origin)
    expect(target.pathname).toBe('/settings')
    expect(target.searchParams.get('tab')).toBe('signin')
    await userEvent.click(result)
    expect(
      await screen.findByRole('heading', { name: 'Sign-in', level: 2 }),
      'FR-103/D-13 row 10: activating the entry opens Sign-in',
    ).toBeVisible()
  })

  it('FR-103: "sign out" finds "Sign out other browsers" and it opens Sign-in', async () => {
    await openSettings()
    await typeQuery('sign out')
    const panel = await screen.findByTestId('settings-search-results')
    expect(within(panel).getByText('Sign out other browsers')).toBeInTheDocument()
    const result = within(panel).getByRole('link', { name: /Sign out other browsers/i })
    const target = new URL(result.getAttribute('href')!, window.location.origin)
    expect(target.pathname).toBe('/settings')
    expect(target.searchParams.get('tab')).toBe('signin')
    await userEvent.click(result)
    expect(
      await screen.findByRole('heading', { name: 'Sign-in', level: 2 }),
      'FR-103: activating the "Sign out other browsers" entry opens Sign-in',
    ).toBeVisible()
  })

  it('FR-006: results announce their count in a polite live region', async () => {
    await openSettings()
    await typeQuery('port')
    // The count live region is aria-live="polite" without a status role, so
    // findByRole('status') could never see it (FR-006 names a polite live
    // region, not a role). The announcement's content is the count itself.
    const live = await screen.findByText(/^\d+ results?$/)
    expect(live).toHaveAttribute('aria-live', 'polite')
  })
})
