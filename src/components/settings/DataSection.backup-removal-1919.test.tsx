/**
 * DataSection.backup-removal-1919.test.tsx — re-aimed for Export & Import
 * #1094 slice B7 (founder Q109 A, 3 Dec 2026; Chief Architect overengineering
 * review F1 and ruling point 10; Settings spec FR-061 amendment of
 * 2026-12-03, FR-003 amendment of 2026-12-03).
 *
 * History: issue #1919 (founder P-Q3b B, 2026-11-19) removed the old Backup
 * and Restore feature (its own routes, list, Create backup button and
 * "Restore backup?" dialog). Founder Q109 A brings back two buttons only:
 * Backup = the Export page with the Everything scope, Restore = the Import
 * page. They have no route, request or code path of their own.
 *
 * The truth pinned here (B7 spec, "Settings spec and test amendments" §2):
 *   1. Self-hosted (local) edition: the group "Backup and restore" shows the
 *      two buttons "Back up everything" and "Restore from a backup", with the
 *      B7 help text, between Storage and the Danger zone, carrying the
 *      setting row "backup-and-restore". No "Create backup" button, no
 *      "Restore backup?" dialog, no other backup or restore control: the
 *      old feature stays gone.
 *   2. No request to /api/v1/backups, /api/v1/backup or /api/v1/restore, and
 *      pressing either button sends no request at all.
 *   3. Back up everything navigates to /export-import with search
 *      {wizard: 'export', step: 'choose', scope: 'everything'}; Restore from
 *      a backup navigates to /export-import with {wizard: 'import',
 *      mode: 'replace'} (B7 r3 B7S-01; founder Q126 B, 3 Dec 10:54Z: the
 *      Import page starts with Replace chosen, a front-end default only, CA;
 *      router spy, exact objects).
 *   4. Platform edition and unknown edition: neither button, no group, no
 *      backup request.
 *   5. B7S-07 (grill B7-11): while the storage counts load or fail, the
 *      group is visible and usable; "Loading storage…" shows inside the
 *      storage section only. (Old links and search: FR-003 amended, pinned
 *      in settingsRoute.legacyTabs.test.tsx and settingsSearch.test.tsx.)
 *   6. CONTROLS (unchanged): storage stats, retention fields, Danger zone.
 *
 * Oracle note: every expected value comes from the B7 spec (B7S-01 to
 * B7S-03, "Screen text", the re-aim table) and Settings FR-061/FR-108, not
 * from the implementation. The real '@/lib/api' module is loaded (only the
 * reads this section makes are stubbed) and global fetch is stubbed at the
 * process edge: it records every URL and rejects with the TypeError
 * src/test/setup.ts's guard produces.
 *
 * Harness: the real section body, DataRetentionSection, which embeds
 * DataSection (storage counts, Backup and restore, Danger zone). The
 * edition is set through the same seam the app uses
 * (rememberIdentityMode, read by currentIdentityMode).
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, waitFor, fireEvent, act } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'

const { navigateSpy } = vi.hoisted(() => ({ navigateSpy: vi.fn() }))

vi.mock('@tanstack/react-router', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@tanstack/react-router')>()),
  useNavigate: () => navigateSpy,
}))

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchStorageStats: vi.fn(),
    fetchAppState: vi.fn(),
    clearAllSessions: vi.fn(),
    // The retention read of the Data & retention section (FR-041 shape).
    fetchRetentionSettings: vi.fn(async () => ({
      session_days: 90,
      memory_retros_days: 180,
      memory_retros_forever: false,
      keep_everything_forever: false,
    })),
    updateRetentionSettings: vi.fn(),
    fetchConfig: vi.fn(),
  }
})

const mockAddToast = vi.fn()
vi.mock('@/store/ui', () => ({
  useUiStore: vi.fn(() => ({ addToast: mockAddToast })),
}))

import { fetchStorageStats } from '@/lib/api'
import { rememberIdentityMode } from '@/lib/api/identityMode'
import { DataRetentionSection } from './DataRetentionSection'

// ── Fetch edge: the network instrument ───────────────────────────────────────

const fetchCalls: string[] = []
const fetchSpy = vi.fn(async (input: RequestInfo | URL) => {
  const url =
    typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url
  fetchCalls.push(url)
  return Promise.reject(new TypeError(`Failed to parse URL from ${url}`))
})

const backupEndpointPattern = /\/api\/v1\/(backups?|restore)(\?|\/|$)/

function backupFetchCalls(): string[] {
  return fetchCalls.filter((u) => backupEndpointPattern.test(u))
}

async function renderSettled() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  const utils = render(
    <QueryClientProvider client={client}>
      <DataRetentionSection />
    </QueryClientProvider>,
  )
  await waitFor(() => {
    expect(client.isFetching()).toBe(0)
  })
  // The storage section renders after its read settles.
  await screen.findByText('Workspace')
  return { ...utils, client }
}

// ── Fixtures (B7 spec, "Screen text") ────────────────────────────────────────

const GROUP_HEADING = 'Backup and restore'
// B7 r7 "Screen text" (grill B7-01: the no-keys promise names the stored
// carriers and states the free-text exception beside it, ADR D-E4; r5: the
// text no longer promises a complete copy).
const GROUP_TEXT =
  'Save your agents, workspaces, skills, MCP servers, memory and files to one file, or restore them from one. The file holds no stored keys, passwords or sign-ins. Text you wrote, such as instructions, notes and files, is copied as it is, so a key pasted into it goes too. This file is not a complete copy of the install. For a complete copy, stop Omnipus, then copy the data folder and any key file or channel database that is kept somewhere else. The steps are in Backup and restore in the Docker guide.'
const BACKUP_BUTTON = 'Back up everything'
const RESTORE_BUTTON = 'Restore from a backup'

const baseStats = {
  workspace_size_bytes: 1024,
  session_count: 3,
  memory_entry_count: 10,
}

beforeEach(() => {
  vi.clearAllMocks()
  navigateSpy.mockReset()
  fetchCalls.length = 0
  vi.stubGlobal('fetch', fetchSpy)
  vi.mocked(fetchStorageStats).mockResolvedValue(baseStats)
  rememberIdentityMode('local')
})

afterEach(() => {
  vi.unstubAllGlobals()
  rememberIdentityMode(undefined)
})

// ── Self-hosted: the two buttons, and nothing of the old feature ────────────

describe('Data & retention — Backup and restore buttons (B7S-01, FR-061 amended by Q109 A)', () => {
  it('local mode: the group shows its heading, the help text and exactly the two buttons; the old feature stays gone', async () => {
    await renderSettled()

    expect(screen.getByRole('heading', { name: GROUP_HEADING })).toBeInTheDocument()
    const text = screen.getByText(GROUP_TEXT)
    expect(text).toBeInTheDocument()
    // B7 r7 test row: the caveats a person needs before trusting the file.
    for (const caveat of ['stop Omnipus', 'data folder', 'key file', 'is copied as it is', 'holds no stored keys']) {
      expect(text.textContent, caveat).toContain(caveat)
    }
    expect(screen.getByRole('button', { name: BACKUP_BUTTON })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: RESTORE_BUTTON })).toBeInTheDocument()

    // The old #1919 feature: no Create backup, no bare Restore, no dialog.
    expect(screen.queryByText('Data & Backup')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /create backup/i })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /^restore$/i })).not.toBeInTheDocument()
    expect(screen.queryByText('Restore backup?')).not.toBeInTheDocument()
    // No other backup or restore control: the only buttons naming backup or
    // restore are the two above.
    const backupButtons = screen
      .getAllByRole('button')
      .map((b) => b.textContent?.trim() ?? '')
      .filter((name) => /backup|back up|restore/i.test(name))
    expect(backupButtons).toEqual([BACKUP_BUTTON, RESTORE_BUTTON])
  })

  it('local mode: the group carries the setting row "backup-and-restore" and sits between Storage and the Danger zone', async () => {
    const { container } = await renderSettled()

    const group = container.querySelector('[data-settings-row="backup-and-restore"]')
    expect(group, 'settingsRow("Backup and restore") on the group').not.toBeNull()
    expect(group).toContainElement(screen.getByRole('button', { name: BACKUP_BUTTON }))
    expect(group).toContainElement(screen.getByRole('button', { name: RESTORE_BUTTON }))

    const storageStat = screen.getByText('Memory entries')
    const dangerZone = screen.getByText('Danger Zone')
    // Storage stats come before the group; the group comes before the Danger zone.
    expect(storageStat.compareDocumentPosition(group!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(group!.compareDocumentPosition(dangerZone) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })

  it('Back up everything opens the Export page with the Everything scope (exact address)', async () => {
    await renderSettled()
    fireEvent.click(screen.getByRole('button', { name: BACKUP_BUTTON }))
    expect(navigateSpy).toHaveBeenCalledTimes(1)
    expect(navigateSpy.mock.calls[0]).toEqual([
      { to: '/export-import', search: { wizard: 'export', step: 'choose', scope: 'everything' } },
    ])
  })

  it('Restore from a backup opens the Import page with Replace pre-chosen (exact address, Q126 B)', async () => {
    await renderSettled()
    fireEvent.click(screen.getByRole('button', { name: RESTORE_BUTTON }))
    expect(navigateSpy).toHaveBeenCalledTimes(1)
    expect(navigateSpy.mock.calls[0]).toEqual([
      { to: '/export-import', search: { wizard: 'import', mode: 'replace' } },
    ])
  })

  it('local mode: no request to a backup endpoint, and pressing either button sends no request at all (B7S-03)', async () => {
    await renderSettled()
    expect(backupFetchCalls()).toEqual([])

    const before = [...fetchCalls]
    fireEvent.click(screen.getByRole('button', { name: BACKUP_BUTTON }))
    fireEvent.click(screen.getByRole('button', { name: RESTORE_BUTTON }))
    // Let any request a click might start reach the fetch edge.
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 0))
    })
    expect(fetchCalls).toEqual(before)
    expect(backupFetchCalls()).toEqual([])
  })

  // ── Storage read not settled (grill B7-11) ────────────────────────────────

  it('local mode: while the storage counts are still loading, the two buttons are already there', async () => {
    vi.mocked(fetchStorageStats).mockReturnValue(new Promise(() => {}))
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <QueryClientProvider client={client}>
        <DataRetentionSection />
      </QueryClientProvider>,
    )
    expect(await screen.findByRole('button', { name: BACKUP_BUTTON })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: RESTORE_BUTTON })).toBeInTheDocument()
    // The loading line sits inside the storage section, not instead of the page.
    const loading = screen.getByText('Loading storage…')
    expect(loading).toHaveAttribute('role', 'status')
    expect(loading.closest('section')).toContainElement(screen.getByText('Memory entries'))
    expect(screen.getByRole('button', { name: /clear all chat history/i })).toBeInTheDocument()
  })

  it('local mode: when the storage counts fail to load, the two buttons still work', async () => {
    vi.mocked(fetchStorageStats).mockRejectedValue(new Error('boom'))
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <QueryClientProvider client={client}>
        <DataRetentionSection />
      </QueryClientProvider>,
    )
    expect(await screen.findByText('Failed to load the storage counts')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: RESTORE_BUTTON }))
    expect(navigateSpy.mock.calls).toEqual([[{ to: '/export-import', search: { wizard: 'import', mode: 'replace' } }]])
  })

  it('unknown edition while the storage counts are loading: no group', async () => {
    rememberIdentityMode(undefined)
    vi.mocked(fetchStorageStats).mockReturnValue(new Promise(() => {}))
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <QueryClientProvider client={client}>
        <DataRetentionSection />
      </QueryClientProvider>,
    )
    expect(await screen.findByText('Loading storage…')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: BACKUP_BUTTON })).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: GROUP_HEADING })).not.toBeInTheDocument()
  })

  // ── Other editions (B7S-02) ───────────────────────────────────────────────

  for (const mode of ['platform', undefined] as const) {
    it(`${mode ?? 'unknown'} edition: no Backup and restore group, neither button, no backup request`, async () => {
      rememberIdentityMode(mode)
      const { container } = await renderSettled()

      expect(screen.queryByRole('heading', { name: GROUP_HEADING })).not.toBeInTheDocument()
      expect(screen.queryByRole('button', { name: BACKUP_BUTTON })).not.toBeInTheDocument()
      expect(screen.queryByRole('button', { name: RESTORE_BUTTON })).not.toBeInTheDocument()
      expect(container.querySelector('[data-settings-row="backup-and-restore"]')).toBeNull()
      expect(backupFetchCalls()).toEqual([])
      // Control: the section itself did render.
      expect(screen.getByRole('button', { name: /clear all chat history/i })).toBeInTheDocument()
    })
  }

  // ── CONTROLS: pass today, must keep passing ────────────────────────────────

  it('CONTROL: the neighbouring Data & retention controls still render — storage stats, retention fields, the FR-108 danger zone', async () => {
    await renderSettled()

    expect(screen.getByText('Workspace')).toBeInTheDocument()
    expect(screen.getByText('1.0 KB')).toBeInTheDocument()
    expect(screen.getByText('Sessions')).toBeInTheDocument()
    expect(screen.getByText('3')).toBeInTheDocument()
    expect(screen.getByText('Memory entries')).toBeInTheDocument()
    expect(screen.getByText('10')).toBeInTheDocument()
    expect(screen.getByLabelText(/^keep chat history for/i)).toBeInTheDocument()
    expect(screen.getByRole('switch', { name: /keep.*forever/i })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /clear all chat history/i })).toBeInTheDocument()
  })
})
