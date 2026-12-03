/**
 * base-backup-buttons.test.tsx — BASE-T19 (spec-base.md BASE-18, Part 3
 * "Backup and Restore (FE2; F1, rulings 10 and 11)"). Oracles:
 *   - "Two buttons in `DataSection.tsx` that only navigate: 'Back up
 *     everything' → /export-import?wizard=export&step=choose&scope=everything;
 *     'Restore from a backup' → /export-import?wizard=import."
 *   - CA F1: "two buttons that only navigate" — no own code path, so no
 *     network request and no second side effect per click.
 *   - "There is no /backup, /backups or /restore path." — no route file of
 *     that name exists in the router.
 *   - No own component: the buttons render inside the existing DataSection,
 *     not in a new file (this test renders only DataSection and finds them).
 *
 * BASE-18's other half — the #1919 tests re-aimed (the removal notice goes,
 * `settingsSections.ts`/`settingsMap.test.tsx` search words point here,
 * `docs/settings.md` updated) — is FE2's re-point, not this file.
 *
 * Oracle note (test-writing skill: oracle independence): every expected URL
 * and label is quoted from spec-base.md, not observed. DataSection.tsx is
 * REAL — imported directly — so until FE2 adds the buttons the tests fail
 * with "unable to find" on the exact button names: the behavioural RED this
 * lane requires, never a compile error.
 *
 * The navigation edge is the mocked process boundary: @tanstack/react-router's
 * useNavigate and Link both record their target through one spy, so a Link or
 * an onClick+navigate implementation both satisfy the same oracle. Param
 * values, the param set (no extra, none missing) and the path are asserted
 * exactly; the serialization ORDER of the query string is not the spec's
 * claim, so it is not pinned.
 */
import type { ComponentType, ReactNode } from 'react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'

// ── The navigation edge: one recorder behind useNavigate and Link ────────────

interface RecordedTarget {
  to?: string
  search?: unknown
}

const navTargets: RecordedTarget[] = []

function record(target: RecordedTarget) {
  navTargets.push({ to: target.to, search: target.search })
}

const navSpy = vi.fn((target: RecordedTarget = {}) => {
  record(target)
})

// eslint-disable-next-line @typescript-eslint/no-explicit-any
const LinkStub: ComponentType<any> = ({ to, search, children, onClick, ...rest }) => {
  const href = targetHref({ to, search })
  return (
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
    <a
      href={href}
      onClick={(e) => {
        e.preventDefault()
        onClick?.(e)
        record({ to, search })
      }}
      {...rest}
    >
      {children as ReactNode}
    </a>
  )
}

vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return {
    ...actual,
    useNavigate: () => navSpy,
    Link: LinkStub,
  }
})

// ── The network edge: no click may touch it (CA F1: only navigate) ───────────

const fetchCalls: string[] = []
const fetchSpy = vi.fn(async (input: RequestInfo | URL) => {
  const url =
    typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url
  fetchCalls.push(url)
  return Promise.reject(new TypeError(`Failed to parse URL from ${url}`))
})

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchStorageStats: vi.fn(),
    clearAllSessions: vi.fn(),
  }
})

const mockAddToast = vi.fn()
vi.mock('@/store/ui', () => ({
  useUiStore: vi.fn(() => ({ addToast: mockAddToast })),
}))

import { fetchStorageStats } from '@/lib/api'
import { DataSection } from '../DataSection'
import type { StorageStats } from '@/lib/api'

// ── Target normalisation ─────────────────────────────────────────────────────

function searchObject(search: unknown): Record<string, string> {
  if (search == null) return {}
  if (typeof search === 'object') return search as Record<string, string>
  if (typeof search === 'function') {
    // tanstack's search-as-function form receives the previous search.
    const resolved = (search as (prev: Record<string, unknown>) => unknown)({})
    return searchObject(resolved)
  }
  throw new Error(`BASE-18: unreadable search value ${typeof search}`)
}

function targetHref(target: RecordedTarget): string {
  const to = typeof target.to === 'string' ? target.to : ''
  const qs = new URLSearchParams(searchObject(target.search)).toString()
  if (!qs) return to
  return to.includes('?') ? `${to}&${qs}` : `${to}?${qs}`
}

// Assert the recorded target is exactly the spec's URL: the path exact, the
// param set exactly the named keys (no extra, none missing), every value the
// spec's value. Serialization order is deliberately not pinned.
function wantOnlyTarget(target: RecordedTarget, path: string, entries: [string, string][]) {
  const to = typeof target.to === 'string' ? target.to : ''
  const [toPath, toQuery = ''] = to.split('?')
  expect(toPath, 'the target path').toBe(path)
  const params = new URLSearchParams(searchObject(target.search))
  if (toQuery) for (const [k, v] of new URLSearchParams(toQuery)) params.append(k, v)
  const keys = [...params.keys()].sort()
  const wantKeys = entries.map(([k]) => k).sort()
  expect(keys, `the ${path} target's parameter set (no extra, none missing)`).toEqual(wantKeys)
  for (const [k, v] of entries) {
    expect(params.get(k), `the ${path} target's ${k} parameter`).toBe(v)
  }
}

function wantNavigations(path: string, entries: [string, string][], count: number) {
  expect(navTargets, 'each navigation the buttons fired').toHaveLength(count)
  for (const target of navTargets) wantOnlyTarget(target, path, entries)
}

// ── Harness ──────────────────────────────────────────────────────────────────

const baseStats: StorageStats = {
  workspace_size_bytes: 1024,
  session_count: 3,
  memory_entry_count: 10,
}

function makeClient() {
  return new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
}

async function renderSection() {
  const client = makeClient()
  const utils = render(
    <QueryClientProvider client={client}>
      <DataSection />
    </QueryClientProvider>,
  )
  await waitFor(() => expect(client.isFetching()).toBe(0))
  return utils
}

beforeEach(() => {
  vi.clearAllMocks()
  navTargets.length = 0
  fetchCalls.length = 0
  vi.stubGlobal('fetch', fetchSpy)
  vi.mocked(fetchStorageStats).mockResolvedValue(baseStats)
})

afterEach(() => {
  vi.unstubAllGlobals()
})

// ── The two buttons (BASE-18) ────────────────────────────────────────────────

describe('BASE-18: the two backup buttons in DataSection.tsx', () => {
  it('both buttons render inside DataSection — no own component, the exact spec labels', async () => {
    await renderSection()
    // The exact accessible names, quoted from spec-base.md Part 3.
    expect(
      screen.getByRole('button', { name: 'Back up everything' }),
      'BLOCKED RED (BASE-18): "Back up everything" is missing from DataSection.tsx',
    ).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Restore from a backup' }),
      'BLOCKED RED (BASE-18): "Restore from a backup" is missing from DataSection.tsx',
    ).toBeInTheDocument()
    // This render mounted ONLY DataSection — the buttons live in it, there
    // is no separate backup component between the test and the section.
  })

  it('"Back up everything" navigates to /export-import?wizard=export&step=choose&scope=everything', async () => {
    await renderSection()
    fireEvent.click(screen.getByRole('button', { name: 'Back up everything' }))
    wantNavigations('/export-import', [
      ['wizard', 'export'],
      ['step', 'choose'],
      ['scope', 'everything'],
    ], 1)
  })

  it('"Restore from a backup" navigates to /export-import?wizard=import', async () => {
    await renderSection()
    fireEvent.click(screen.getByRole('button', { name: 'Restore from a backup' }))
    wantNavigations('/export-import', [['wizard', 'import']], 1)
  })

  it('CA F1: the buttons only navigate — no fetch, no toast, exactly one navigation per click', async () => {
    await renderSection()
    fireEvent.click(screen.getByRole('button', { name: 'Back up everything' }))
    expect(navTargets).toHaveLength(1)
    wantOnlyTarget(navTargets[0], '/export-import', [
      ['wizard', 'export'],
      ['step', 'choose'],
      ['scope', 'everything'],
    ])
    fireEvent.click(screen.getByRole('button', { name: 'Restore from a backup' }))
    expect(navTargets).toHaveLength(2)
    wantOnlyTarget(navTargets[1], '/export-import', [['wizard', 'import']])
    // Only navigate: zero network requests, zero toasts from the clicks.
    expect(fetchCalls, 'no click may hit the network edge').toEqual([])
    expect(mockAddToast, 'no click may toast').not.toHaveBeenCalled()
  })

  it('no /backup, /backups or /restore route exists in the router', () => {
    // Route paths come from route file names (tanstack file routing); keys
    // only — the glob never executes a route module.
    const modules = import.meta.glob<{ default: ComponentType }>('../../../routes/_app/*.tsx')
    const offenders = Object.keys(modules).filter((file) =>
      /(^|\/)(backup|backups|restore)(\.|$)/.test(file),
    )
    expect(
      offenders,
      'spec-base.md Part 3: "There is no /backup, /backups or /restore path."',
    ).toEqual([])
  })

  // ── CONTROL (passes today, must keep passing) ─────────────────────────────

  it('CONTROL: the landed Data & retention body still renders around the new buttons', async () => {
    await renderSection()
    expect(screen.getByText('Workspace')).toBeInTheDocument()
    expect(screen.getByText('1.0 KB')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /clear all chat history/i })).toBeInTheDocument()
  })
})
