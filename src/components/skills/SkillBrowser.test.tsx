/**
 * SkillBrowser.test.tsx
 *
 * Covers two flows:
 *
 * A. ClawHub search + install-by-slug (v0.1.0):
 *    - a query renders results (display_name + summary)
 *    - clicking Install hands the slug to the install review (skills-tools
 *      spec FR-042 / C-13; #2051 ST-16) — the browser never direct-installs
 *    - a 502 search error shows the "registry is unavailable" message (no crash)
 *    - an empty result set shows the no-results state
 *
 * B. Local SKILL.md file install (US-E4, #340) — retained as a secondary path:
 *    - selecting a file shows the confirm dialog with the unverified notice
 *    - capabilities from frontmatter are listed
 *    - confirming calls installSkillFromFile
 *    - a non-hash error toasts (not silent); a 409 hash-mismatch shows the dialog
 */

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, waitFor, fireEvent } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { ReactElement } from 'react'

const addToast = vi.fn()
// C-13 / FR-042: catalog Install hands off to the page's install review.
// The browser unit pins the handoff; the review itself is pinned in
// SkillsToolsPage.catalogInstallReview.test.tsx.
const onReviewCatalogInstall = vi.fn()

vi.mock('@/store/ui', () => ({
  useUiStore: () => ({ addToast }),
}))

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    installSkillFromFile: vi.fn(),
    installSkillBySlug: vi.fn(),
    searchSkills: vi.fn(),
    fetchSkillMarketplaceStatus: vi.fn(),
    fetchSkills: vi.fn(),
  }
})

import {
  installSkillFromFile,
  installSkillBySlug,
  searchSkills,
  fetchSkillMarketplaceStatus,
  fetchSkills,
  ApiError,
} from '@/lib/api'
import type { SkillSearchResult, SkillMarketplaceStatus } from '@/lib/api'
import { SkillBrowser } from './SkillBrowser'

const MARKETPLACE_ENABLED: SkillMarketplaceStatus = {
  enabled: true,
  registries: [{ name: 'clawhub', enabled: true }],
}

const MARKETPLACE_DISABLED: SkillMarketplaceStatus = {
  enabled: false,
  registries: [{ name: 'clawhub', enabled: false }],
}

const SKILL_MD_WITH_CAPS = `---
name: Test Skill
version: 1.0.0
capabilities:
  - Read files from the workspace
  - Execute shell commands
  - Access the web
---
# Test Skill
This is a test skill.
`

const SKILL_MD_NO_CAPS = `---
name: Simple Skill
version: 0.1.0
---
# Simple Skill
`

const RESULTS: SkillSearchResult[] = [
  {
    slug: 'web-search',
    display_name: 'Web Search',
    summary: 'Search the web and summarize results.',
    version: '1.4.0',
    score: 0.98,
    registry_name: 'clawhub',
    owner_handle: 'acme',
  },
  {
    slug: 'pdf-reader',
    display_name: 'PDF Reader',
    summary: 'Extract text from PDF files.',
    version: '0.2.1',
    owner_handle: 'tools',
  },
]

let queryClient: QueryClient

function makeQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: { retry: false, staleTime: 0 },
      mutations: { retry: false },
    },
  })
}

function withClient(ui: ReactElement): ReactElement {
  return <QueryClientProvider client={queryClient}>{ui}</QueryClientProvider>
}

function renderBrowser(open = true) {
  const onOpenChange = vi.fn()
  render(withClient(<SkillBrowser open={open} onOpenChange={onOpenChange} onReviewCatalogInstall={onReviewCatalogInstall} />))
  return { onOpenChange }
}

/** Helper: create a File object from text content. */
function makeFile(name: string, content: string): File {
  return new File([content], name, { type: 'text/markdown' })
}

function installedSkill(id: string, skillRevision = 'a'.repeat(64)) {
  return {
    has_local_changes: false,
    revision: skillRevision,
    id,
    name: id,
    version: '1.0.0',
    status: 'active' as const,
    verified: false,
    category: 'tools' as const, // C-5 required
    trust_approved: false, // C-24 required
  }
}

beforeEach(() => {
  vi.clearAllMocks()
  queryClient = makeQueryClient()
  vi.mocked(installSkillFromFile).mockResolvedValue({
    ...installedSkill('my-skill', 'b'.repeat(64)),
    persistence_status: 'complete',
    activation_status: 'active',
    changed_fields: ['skill'],
  })
  vi.mocked(installSkillBySlug).mockResolvedValue({
    has_local_changes: false,
    revision: 'b'.repeat(64),
    persistence_status: 'complete',
    activation_status: 'active',
    changed_fields: ['skill'],
    id: 'web-search',
    name: 'web-search',
    version: '1.4.0',
    status: 'active',
    verified: false,
    category: 'tools',
    trust_approved: false,
  })
  vi.mocked(fetchSkills).mockResolvedValue([])
  vi.mocked(searchSkills).mockResolvedValue(RESULTS)
  // Default: a marketplace is enabled so the existing search tests render the
  // browse UI. Gating tests override this per-case.
  vi.mocked(fetchSkillMarketplaceStatus).mockResolvedValue(MARKETPLACE_ENABLED)
})

// ── A. ClawHub search + install-by-slug ──────────────────────────────────────

describe('SkillBrowser — ClawHub search', () => {
  it('shows the empty-query hint before any search', async () => {
    renderBrowser()
    expect(
      await screen.findByText(/Type to search the ClawHub registry/i),
    ).toBeInTheDocument()
    expect(vi.mocked(searchSkills)).not.toHaveBeenCalled()
  })

  it('renders results (display_name + summary) for a query', async () => {
    renderBrowser()
    await userEvent.type(await screen.findByTestId('skill-search-input'), 'web')
    await waitFor(() => {
      expect(vi.mocked(searchSkills)).toHaveBeenCalledWith('web')
    })
    expect(await screen.findByText('Web Search')).toBeInTheDocument()
    expect(screen.getByText('Search the web and summarize results.')).toBeInTheDocument()
    expect(screen.getByText('PDF Reader')).toBeInTheDocument()
    // version chip + owner handle
    expect(screen.getByText('v1.4.0')).toBeInTheDocument()
    expect(screen.getByText('by acme')).toBeInTheDocument()
  })

  // Re-aimed to the spec (old: direct installSkillBySlug + ['skills']
  // invalidation): FR-042 (spec :3143) — "Every install (catalog and file)
  // MUST pass a review of the staged files (C-13)"; C-13 (spec :321) — the
  // review stages, asks the required category and publishes exactly the
  // reviewed revision. As strict as before: exact handoff arguments, and the
  // direct-install call, its success toast and its Installed marker are each
  // pinned absent.
  it('clicking Install hands the slug to the install review; nothing installs directly (FR-042, C-13)', async () => {
    renderBrowser()
    await userEvent.type(await screen.findByTestId('skill-search-input'), 'web')
    await screen.findByText('Web Search')

    await userEvent.click(screen.getByTestId('skill-install-web-search'))

    // #2051 CA ruling 2026-12-06 08:57Z, Ruling 1: the picked row's publisher
    // (fixture owner_handle 'acme') goes with the handoff whenever the row has one.
    expect(onReviewCatalogInstall).toHaveBeenCalledExactlyOnceWith('web-search', '1.4.0', 'acme')
    expect(vi.mocked(installSkillBySlug)).not.toHaveBeenCalled()
    expect(addToast).not.toHaveBeenCalled()
    expect(screen.queryByText('Installed')).not.toBeInTheDocument()
  })

  // Re-aimed to the spec (old: direct replace carrying the installed
  // revision): under FR-042/C-13 the replacement facts live in the review
  // (SkillInstallReview replaces_existing / has_local_changes_to_replace,
  // spec C-13 table) — the browser hands slug and version to it unchanged
  // and never installs directly. As strict as before on the browser's own
  // surface: exact handoff, no direct install call, no toast.
  it('hands a replacement install to the review with slug and version (C-13 carries the replacement facts)', async () => {
    vi.mocked(fetchSkills).mockResolvedValue([{
      has_local_changes: false,
      revision: 'a'.repeat(64), id: 'web-search', name: 'Web Search', version: '1.3.0',
      status: 'active', verified: true,
      category: 'tools',
      trust_approved: false,
    }])
    renderBrowser()
    await userEvent.type(await screen.findByTestId('skill-search-input'), 'web')
    await screen.findByText('Web Search')
    await userEvent.click(screen.getByTestId('skill-install-web-search'))

    // #2051 CA ruling 2026-12-06 08:57Z, Ruling 1: the picked row's publisher
    // (fixture owner_handle 'acme') goes with the handoff whenever the row has one.
    expect(onReviewCatalogInstall).toHaveBeenCalledExactlyOnceWith('web-search', '1.4.0', 'acme')
    expect(vi.mocked(installSkillBySlug)).not.toHaveBeenCalled()
    expect(addToast).not.toHaveBeenCalled()
  })

  it('shows the "registry unavailable" message on a 502 search error (no crash)', async () => {
    vi.mocked(searchSkills).mockRejectedValue(
      new ApiError(502, 'Bad gateway — skill registry is unreachable.'),
    )
    renderBrowser()
    await userEvent.type(await screen.findByTestId('skill-search-input'), 'web')
    expect(
      await screen.findByText(/Skill registry is unavailable, try again/i),
    ).toBeInTheDocument()
    // search results container still rendered — component did not crash
    expect(screen.getByTestId('skill-search-results')).toBeInTheDocument()
  })

  it('shows the no-results state when the registry returns an empty array', async () => {
    vi.mocked(searchSkills).mockResolvedValue([])
    renderBrowser()
    await userEvent.type(await screen.findByTestId('skill-search-input'), 'nope')
    expect(await screen.findByText(/No skills found for/i)).toBeInTheDocument()
  })

  // Re-aimed to the spec (old: a direct-install 409 toast "already
  // installed"): FR-042 removes the direct catalog install that 409 belonged
  // to; "already installed" is a review/publish outcome now (C-13; the
  // review's own pins are ST-16 in SkillsToolsPage.catalogInstallReview).
  // As strict as before: the installed row still hands off, with no install
  // call and no toast from the browser.
  it('an already-installed result goes to the review — no direct-install 409 path (FR-042)', async () => {
    vi.mocked(fetchSkills).mockResolvedValue([installedSkill('web-search')])
    renderBrowser()
    await userEvent.type(await screen.findByTestId('skill-search-input'), 'web')
    await screen.findByText('Web Search')
    await userEvent.click(screen.getByTestId('skill-install-web-search'))

    // #2051 CA ruling 2026-12-06 08:57Z, Ruling 1: the picked row's publisher
    // (fixture owner_handle 'acme') goes with the handoff whenever the row has one.
    expect(onReviewCatalogInstall).toHaveBeenCalledExactlyOnceWith('web-search', '1.4.0', 'acme')
    expect(vi.mocked(installSkillBySlug)).not.toHaveBeenCalled()
    expect(addToast).not.toHaveBeenCalled()
  })
})

// ── B. Local SKILL.md file install (US-E4, #340) ─────────────────────────────

describe('SkillBrowser — install confirm flow (US-E4, #340)', () => {
  it('shows the install-from-file button', async () => {
    renderBrowser()
    expect(await screen.findByText(/Install from file/i)).toBeInTheDocument()
  })

  it('shows the confirm dialog with unverified notice after file selection', async () => {
    renderBrowser()
    const file = makeFile('my-skill.md', SKILL_MD_WITH_CAPS)
    await screen.findByText(/Install from file/i)
    const input = document.querySelector('input[type="file"]') as HTMLInputElement
    fireEvent.change(input, { target: { files: [file] } })
    await waitFor(() => {
      expect(screen.getByTestId('skill-install-confirm-dialog')).toBeInTheDocument()
      expect(screen.getByTestId('unverified-notice')).toBeInTheDocument()
    })
  })

  it('shows declared capabilities from SKILL.md frontmatter', async () => {
    renderBrowser()
    const file = makeFile('my-skill.md', SKILL_MD_WITH_CAPS)
    await screen.findByText(/Install from file/i)
    const input = document.querySelector('input[type="file"]') as HTMLInputElement
    fireEvent.change(input, { target: { files: [file] } })
    await waitFor(() => {
      expect(screen.getByText('Read files from the workspace')).toBeInTheDocument()
      expect(screen.getByText('Execute shell commands')).toBeInTheDocument()
      expect(screen.getByText('Access the web')).toBeInTheDocument()
    })
  })

  it('shows "no capabilities declared" when frontmatter has none', async () => {
    renderBrowser()
    const file = makeFile('simple.md', SKILL_MD_NO_CAPS)
    await screen.findByText(/Install from file/i)
    const input = document.querySelector('input[type="file"]') as HTMLInputElement
    fireEvent.change(input, { target: { files: [file] } })
    await waitFor(() => {
      expect(screen.getByText(/No capabilities declared/i)).toBeInTheDocument()
    })
  })

  it('cancelling the confirm dialog does not call installSkillFromFile', async () => {
    renderBrowser()
    const file = makeFile('my-skill.md', SKILL_MD_WITH_CAPS)
    await screen.findByText(/Install from file/i)
    const input = document.querySelector('input[type="file"]') as HTMLInputElement
    fireEvent.change(input, { target: { files: [file] } })
    await waitFor(() => screen.getByTestId('skill-install-confirm-dialog'))
    await userEvent.click(screen.getByText('Cancel'))
    await waitFor(() => {
      expect(vi.mocked(installSkillFromFile)).not.toHaveBeenCalled()
    })
  })

  it('confirming Markdown uploads the original File with a generated upload context', async () => {
    renderBrowser()
    const file = makeFile('my-skill.md', SKILL_MD_WITH_CAPS)
    await screen.findByText(/Install from file/i)
    const input = document.querySelector('input[type="file"]') as HTMLInputElement
    fireEvent.change(input, { target: { files: [file] } })
    await waitFor(() => screen.getByTestId('skill-install-confirm-dialog'))
    await userEvent.click(screen.getByTestId('confirm-install-btn'))
    await waitFor(() => {
      expect(vi.mocked(installSkillFromFile)).toHaveBeenCalledWith(
        file,
        expect.any(String),
        undefined,
        expect.any(AbortSignal),
      )
    })
  })

  it('preserves ZIP binary without calling File.text()', async () => {
    renderBrowser()
    const file = new File([new Uint8Array([0x50, 0x4b, 0x03, 0x04, 0xff])], 'archive.zip', {
      type: 'application/zip',
    })
    const textSpy = vi.spyOn(file, 'text')
    await screen.findByText(/Install from file/i)
    fireEvent.change(document.querySelector('input[type="file"]') as HTMLInputElement, {
      target: { files: [file] },
    })

    expect(await screen.findByTestId('skill-install-confirm-dialog')).toBeInTheDocument()
    expect(screen.getByText(/Capabilities will be inspected by the server/i)).toBeInTheDocument()
    expect(textSpy).not.toHaveBeenCalled()
    await userEvent.click(screen.getByTestId('confirm-install-btn'))
    await waitFor(() => expect(vi.mocked(installSkillFromFile)).toHaveBeenCalledWith(
      file, expect.any(String), undefined, expect.any(AbortSignal),
    ))
  })

  it('rejects unsupported JSON clearly without opening confirmation or installing', async () => {
    renderBrowser()
    const file = new File(['{}'], 'legacy.json', { type: 'application/json' })
    await screen.findByText(/Install from file/i)
    fireEvent.change(document.querySelector('input[type="file"]') as HTMLInputElement, {
      target: { files: [file] },
    })

    await waitFor(() => expect(addToast).toHaveBeenCalledWith({
      message: 'Unsupported skill file. Choose a Markdown (.md) or ZIP (.zip) package.',
      variant: 'error',
    }))
    expect(screen.queryByTestId('skill-install-confirm-dialog')).not.toBeInTheDocument()
    expect(vi.mocked(installSkillFromFile)).not.toHaveBeenCalled()
  })

  it('uses the revision of the reviewed installed skill with the exact filename identity', async () => {
    vi.mocked(fetchSkills).mockResolvedValue([installedSkill('my-skill')])
    renderBrowser()
    const file = makeFile('my-skill.md', SKILL_MD_WITH_CAPS)
    await screen.findByText(/Install from file/i)
    fireEvent.change(document.querySelector('input[type="file"]') as HTMLInputElement, {
      target: { files: [file] },
    })
    const confirm = await screen.findByTestId('confirm-install-btn')
    queryClient.setQueryData(['skills'], [installedSkill('my-skill', 'c'.repeat(64))])
    await userEvent.click(confirm)

    await waitFor(() => expect(vi.mocked(installSkillFromFile)).toHaveBeenCalledWith(
      file, expect.any(String), 'a'.repeat(64), expect.any(AbortSignal),
    ))
  })

  it('keeps the latest file selection when an earlier Markdown read finishes late', async () => {
    renderBrowser()
    let resolveFirstRead: (text: string) => void = () => {}
    const first = makeFile('first.md', SKILL_MD_WITH_CAPS)
    vi.spyOn(first, 'text').mockReturnValue(new Promise((resolve) => { resolveFirstRead = resolve }))
    const second = new File([new Uint8Array([0x50, 0x4b])], 'second.zip', { type: 'application/zip' })
    await screen.findByText(/Install from file/i)
    const input = document.querySelector('input[type="file"]') as HTMLInputElement
    fireEvent.change(input, { target: { files: [first] } })
    fireEvent.change(input, { target: { files: [second] } })

    expect(await screen.findByText('second.zip')).toBeInTheDocument()
    resolveFirstRead(SKILL_MD_WITH_CAPS)
    await Promise.resolve()
    expect(screen.getByText('second.zip')).toBeInTheDocument()
    expect(screen.queryByText('first.md')).not.toBeInTheDocument()
  })

  it('aborts an in-flight install and ignores its stale success after cancellation', async () => {
    let resolveInstall: (value: Awaited<ReturnType<typeof installSkillFromFile>>) => void = () => {}
    vi.mocked(installSkillFromFile).mockImplementation((_file, _context, _revision, signal) => (
      new Promise((resolve) => {
        resolveInstall = resolve
        signal?.addEventListener('abort', () => {})
      })
    ))
    renderBrowser()
    const file = makeFile('my-skill.md', SKILL_MD_WITH_CAPS)
    await screen.findByText(/Install from file/i)
    fireEvent.change(document.querySelector('input[type="file"]') as HTMLInputElement, {
      target: { files: [file] },
    })
    await userEvent.click(await screen.findByTestId('confirm-install-btn'))
    const signal = vi.mocked(installSkillFromFile).mock.calls[0][3]
    await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(signal?.aborted).toBe(true)

    resolveInstall({
      ...installedSkill('my-skill', 'b'.repeat(64)),
      persistence_status: 'complete', activation_status: 'active', changed_fields: ['skill'],
    })
    await Promise.resolve()
    expect(addToast).not.toHaveBeenCalledWith(expect.objectContaining({ variant: 'success' }))
  })

  it('shows a success toast after successful file install', async () => {
    renderBrowser()
    const file = makeFile('my-skill.md', SKILL_MD_WITH_CAPS)
    await screen.findByText(/Install from file/i)
    const input = document.querySelector('input[type="file"]') as HTMLInputElement
    fireEvent.change(input, { target: { files: [file] } })
    await waitFor(() => screen.getByTestId('skill-install-confirm-dialog'))
    await userEvent.click(screen.getByTestId('confirm-install-btn'))
    await waitFor(() => {
      expect(addToast).toHaveBeenCalledWith(expect.objectContaining({ variant: 'success' }))
    })
  })
})

describe('SkillBrowser — file install error handling (US-E4, #340)', () => {
  it('shows a toast for a non-hash install error (not silent)', async () => {
    vi.mocked(installSkillFromFile).mockRejectedValue(new Error('network timeout'))
    renderBrowser()
    const file = makeFile('my-skill.md', SKILL_MD_WITH_CAPS)
    await screen.findByText(/Install from file/i)
    const input = document.querySelector('input[type="file"]') as HTMLInputElement
    fireEvent.change(input, { target: { files: [file] } })
    await waitFor(() => screen.getByTestId('skill-install-confirm-dialog'))
    await userEvent.click(screen.getByTestId('confirm-install-btn'))
    await waitFor(() => {
      expect(addToast).toHaveBeenCalledWith(
        expect.objectContaining({
          variant: 'error',
          message: expect.stringContaining('network timeout'),
        }),
      )
    })
  })

  it('reports a 409 as a stale reviewed replacement without claiming success', async () => {
    const conflict = new ApiError(
      409,
      'This conflicts with the current state. Please refresh and try again.',
    )
    vi.mocked(installSkillFromFile).mockRejectedValue(conflict)
    renderBrowser()
    const file = makeFile('my-skill.md', SKILL_MD_WITH_CAPS)
    await screen.findByText(/Install from file/i)
    const input = document.querySelector('input[type="file"]') as HTMLInputElement
    fireEvent.change(input, { target: { files: [file] } })
    await waitFor(() => screen.getByTestId('skill-install-confirm-dialog'))
    await userEvent.click(screen.getByTestId('confirm-install-btn'))
    await waitFor(() => {
      expect(addToast).toHaveBeenCalledWith({
        message: 'This installed skill changed after you reviewed it. Close and reopen the browser before replacing it.',
        variant: 'error',
      })
    })
    expect(addToast).not.toHaveBeenCalledWith(expect.objectContaining({ variant: 'success' }))
  })
})

// ── C. Marketplace gating (search hidden when no marketplace is enabled) ──────

describe('SkillBrowser — marketplace gating', () => {
  it('renders the search input when a marketplace is enabled', async () => {
    vi.mocked(fetchSkillMarketplaceStatus).mockResolvedValue(MARKETPLACE_ENABLED)
    renderBrowser()
    expect(await screen.findByTestId('skill-search-input')).toBeInTheDocument()
    // Marketplace wording in the dialog description.
    expect(
      screen.getByText(/Search and install skills from the ClawHub registry/i),
    ).toBeInTheDocument()
  })

  it('hides the search input and shows file-install only when no marketplace is enabled', async () => {
    vi.mocked(fetchSkillMarketplaceStatus).mockResolvedValue(MARKETPLACE_DISABLED)
    renderBrowser()
    // The disabled explainer renders…
    expect(await screen.findByTestId('skill-marketplace-disabled')).toBeInTheDocument()
    expect(
      screen.getByText(/No skill marketplace is enabled/i),
    ).toBeInTheDocument()
    // …the file-install UI is present…
    expect(screen.getByText(/Install from file/i)).toBeInTheDocument()
    expect(document.querySelector('input[type="file"]')).not.toBeNull()
    // …and the search input + results are NOT rendered.
    expect(screen.queryByTestId('skill-search-input')).not.toBeInTheDocument()
    expect(screen.queryByTestId('skill-search-results')).not.toBeInTheDocument()
    // Search is never even attempted.
    expect(vi.mocked(searchSkills)).not.toHaveBeenCalled()
  })

  it('shows a spinner (not the search box) while the marketplace status loads', async () => {
    // A never-resolving status keeps the query in its loading state.
    let resolveStatus: (s: SkillMarketplaceStatus) => void = () => {}
    vi.mocked(fetchSkillMarketplaceStatus).mockReturnValue(
      new Promise<SkillMarketplaceStatus>((resolve) => {
        resolveStatus = resolve
      }),
    )
    renderBrowser()
    expect(await screen.findByTestId('skill-marketplace-loading')).toBeInTheDocument()
    expect(screen.queryByTestId('skill-search-input')).not.toBeInTheDocument()
    // Cleanly resolve so the pending query doesn't leak past the test.
    resolveStatus(MARKETPLACE_ENABLED)
    await waitFor(() => {
      expect(screen.getByTestId('skill-search-input')).toBeInTheDocument()
    })
  })

  it('downgrades to file-only and toasts when search returns a 409 mid-session', async () => {
    vi.mocked(fetchSkillMarketplaceStatus).mockResolvedValue(MARKETPLACE_ENABLED)
    vi.mocked(searchSkills).mockRejectedValue(
      new ApiError(409, 'Conflict', { body: '{"error":"no skill marketplace is enabled"}' }),
    )
    renderBrowser()
    await userEvent.type(await screen.findByTestId('skill-search-input'), 'web')
    await waitFor(() => {
      expect(addToast).toHaveBeenCalledWith(
        expect.objectContaining({
          variant: 'error',
          message: expect.stringContaining('marketplace is not enabled'),
        }),
      )
    })
    // Flipped to file-only — search box gone, file-install present.
    await waitFor(() => {
      expect(screen.queryByTestId('skill-search-input')).not.toBeInTheDocument()
    })
    expect(screen.getByText(/Install from file/i)).toBeInTheDocument()
  })
})
