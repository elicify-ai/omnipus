// skillsRoute.toolFocus.r8.test.tsx — R8 RED (V-2 second half, FR-023 /
// ST-07): the Skills & Tools page opens the row named by the ?tool= value.
//
// Oracle: FR-023 — the "Change the global setting" link "opens that row on
// Skills & Tools"; ST-07 — "the link opens that row"; UI states (spec line
// 1011) — the link "opens `/skills` at that row". "At that row" means the
// page must open the tool's tab with that row in view and focused, not open
// the page top on the Skills tab. Today nothing reads `tool` on the route
// (src/routes/_app/skills.tsx has no validateSearch and the page never sees
// the value), so every leg below is RED for that reason.
//
// Harness: the REAL routeTree in a REAL router (memory history) — the
// settingsRoute.legacyTabs.test.tsx pattern — with the API boundary mocked
// at the transport only (the G1 fixture). Expected values are the spec's:
// which tab opens (the row lives under Omnipus tools), that the focus lands
// inside the named row, and that an unknown tool leaves the page usable on
// its normal first tab.
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createRouter, createMemoryHistory, RouterProvider } from '@tanstack/react-router'
import { routeTree } from '@/routeTree.gen'
import { useUiStore } from '@/store/ui'
import { jsonG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'

// The read model a fixed server answers (V-1's complete `policies`), so the
// row renders an active choice. Values are the fixture's stored state, not
// derived from any component output.
const PERMISSIONS = {
  policies: { send_email: 'ask' },
  skill_policies: {},
  visibility: {},
  skill_visibility: {},
  skill_trust: 'ask',
}

const REGISTRY_TOOLS = [
  {
    name: 'send_email',
    description: 'Send an email.',
    scope: 'core',
    category: 'messaging',
    source: 'builtin',
    visibility: 'full',
    visibility_locked: false,
    permission_fixed: false,
  },
]

async function openSkillsPage(search: string) {
  const t = transportG1()
  t.on('GET', '/tools', () => jsonG1(REGISTRY_TOOLS))
  t.on('GET', '/skills', () => jsonG1([]))
  t.on('GET', '/security/permissions', () => jsonG1(PERMISSIONS))
  const router = createRouter({
    routeTree,
    history: createMemoryHistory({ initialEntries: [`/skills${search}`] }),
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

beforeEach(() => {
  window.localStorage.setItem('omnipus_auth_username', 'skills-focus-tester')
})

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

describe('V-2 second half — /skills?tool=<name> opens that row (FR-023, ST-07)', () => {
  it('opens the Omnipus tools tab for a built-in tool', async () => {
    await openSkillsPage('?tool=send_email')

    const toolsTab = await screen.findByRole('tab', { name: /Omnipus tools/i }, { timeout: 5000 })
    expect(
      toolsTab,
      'FR-023/ST-07: the named tool lives under Omnipus tools, so that tab opens — today the page always opens on Skills and never reads ?tool=',
    ).toHaveAttribute('aria-selected', 'true')
  })

  it('puts keyboard focus inside the named row', async () => {
    await openSkillsPage('?tool=send_email')

    const row = await screen.findByTestId('tool-row-send_email', {}, { timeout: 5000 })
    await waitFor(
      () => {
        const active = document.activeElement
        expect(
          active && row.contains(active) && (active.tagName === 'BUTTON' || active.tagName === 'A'),
          `ST-07: the row named by ?tool= must be focused ("with that row in view and focused"); active element is ${active?.tagName}:${(active as HTMLElement | null)?.textContent ?? 'none'}`,
        ).toBe(true)
      },
      { timeout: 5000 },
    )
  })

  it('an unknown tool opens the page normally on its first tab', async () => {
    await openSkillsPage('?tool=uninstalled-tool')

    const skillsTab = await screen.findByRole('tab', { name: /^Skills/i }, { timeout: 5000 })
    expect(skillsTab, 'a stale link must not break the page; it opens normally').toHaveAttribute(
      'aria-selected',
      'true',
    )
    expect(screen.queryByText(/something went wrong/i)).not.toBeInTheDocument()
  })
})
