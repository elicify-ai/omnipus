// r15 §5.6/§13, FR-052/070, S-9.3. Real browser component and slug install
// HTTP adapter; only fetch and the other API edges are replaced. File upload
// is a separate API edge here. These tests do not claim server history proof.
// C-1 is present (2038b3bff): list fixtures carry the required generated
// has_local_changes field; no parallel wire type or generated-type edits.

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'

const { addToast, onReviewCatalogInstall } = vi.hoisted(() => ({
  addToast: vi.fn(),
  // C-13 / FR-042: catalog Install hands off to the page's install review.
  onReviewCatalogInstall: vi.fn(),
}))
vi.mock('@/store/ui', () => ({ useUiStore: () => ({ addToast }) }))
vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchSkills: vi.fn(),
    fetchSkillMarketplaceStatus: vi.fn(),
    searchSkills: vi.fn(),
    installSkillFromFile: vi.fn(),
  }
})

import { fetchSkills, fetchSkillMarketplaceStatus, searchSkills, installSkillFromFile } from '@/lib/api'
import { SkillBrowser } from './SkillBrowser'

const revision = 'a'.repeat(64)
const confirmationCode = 'LOCAL_CHANGES_CONFIRMATION_REQUIRED'
const question = (slug: string) => `'${slug}' has local changes. Reinstalling replaces them; they stay in the version history.`
const refusal = (slug: string) => `'${slug}' has local changes that this install would replace. They stay in the version history. Confirm with replace_local_changes to continue.`

function installed(slug: string, changed: boolean) {
  return {
    id: slug, name: slug, source: 'global' as const, version: '1.0.0',
    status: 'active' as const, verified: false, revision, has_local_changes: changed,
    category: 'tools' as const, trust_approved: false, // C-5/C-24 required
  }
}

function response(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

let client: QueryClient
let network: ReturnType<typeof vi.fn<typeof fetch>>

beforeEach(() => {
  vi.clearAllMocks()
  document.cookie = 'csrf=skills-round4; path=/'
  client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 }, mutations: { retry: false } } })
  vi.mocked(fetchSkills).mockResolvedValue([])
  vi.mocked(fetchSkillMarketplaceStatus).mockResolvedValue({ enabled: true, registries: [{ name: 'clawhub', enabled: true }] })
  vi.mocked(installSkillFromFile).mockResolvedValue(installed('web-search', false))
  network = vi.fn<typeof fetch>().mockResolvedValue(response({
    ...installed('web-search', false), revision: 'b'.repeat(64),
    persistence_status: 'complete', activation_status: 'active', changed_fields: ['skill'],
  }))
  vi.stubGlobal('fetch', network)
})

afterEach(() => {
  cleanup()
  client.clear()
  vi.unstubAllGlobals()
  document.cookie = 'csrf=; Max-Age=0; path=/'
})

function renderBrowser() {
  render(<QueryClientProvider client={client}><SkillBrowser open onOpenChange={vi.fn()} onReviewCatalogInstall={onReviewCatalogInstall} /></QueryClientProvider>)
}

async function chooseSlug(slug = 'web-search', changed = true) {
  vi.mocked(fetchSkills).mockResolvedValue([installed(slug, changed)])
  vi.mocked(searchSkills).mockResolvedValue([{ slug, display_name: slug, version: '2.0.0' }])
  renderBrowser()
  const user = userEvent.setup()
  await user.type(await screen.findByTestId('skill-search-input'), slug)
  await user.click(await screen.findByTestId(`skill-install-${slug}`))
  return user
}

async function confirmation(slug: string) {
  // §13 fixes the question and buttons, not a dialog title or ARIA role.
  expect(await screen.findByText(question(slug), { exact: true })).toBeVisible()
  expect(screen.getByRole('button', { name: 'Replace' })).toBeEnabled()
  expect(screen.getByRole('button', { name: 'Cancel' })).toBeEnabled()
  return screen
}

describe('SkillBrowser — local changes confirmation, r15 S-9.3', () => {
  // Re-aimed to the spec (old: the browser's own local-changes question on a
  // direct slug install): FR-042 (spec :3143) routes EVERY catalog install
  // through the staged review (C-13), where the replacement facts
  // (has_local_changes_to_replace, spec C-13 table) and the consent live.
  // As strict as before: the installed-with-local-changes row hands off with
  // exact arguments and the browser itself sends no install request, shows
  // no replace question and touches no file install.
  it('known local changes: Install hands off to the review — the browser sends no install request and asks nothing itself', async () => {
    await chooseSlug('web-search')
    expect(onReviewCatalogInstall).toHaveBeenCalledExactlyOnceWith('web-search', '2.0.0')
    expect(network).not.toHaveBeenCalled()
    expect(screen.queryByText(question('web-search'), { exact: true })).not.toBeInTheDocument()
    expect(installSkillFromFile).not.toHaveBeenCalled()
  })

  // Re-aimed to the spec (old: Replace submitted the exact consented body
  // {slug, version, revision, replace_local_changes}): FR-042/C-13 move that
  // consent into the review; at the browser unit the strict pin is the exact
  // handoff for a clean installed row and zero direct install traffic.
  it('clean installed row: Install hands off with slug and version — no direct POST, no success toast', async () => {
    await chooseSlug('pdf-reader', false)
    expect(onReviewCatalogInstall).toHaveBeenCalledExactlyOnceWith('pdf-reader', '2.0.0')
    expect(network).not.toHaveBeenCalled()
    expect(addToast).not.toHaveBeenCalled()
  })

  // Re-aimed to the spec (old: a real LOCAL_CHANGES_CONFIRMATION_REQUIRED
  // 409 from the direct install waited for Cancel/Replace and retried with
  // replace_local_changes:true): FR-042/C-13 remove the direct install, so
  // that 409 is unreachable from the browser. The strict equivalent: no
  // request leaves the browser at all, in either installed state, and the
  // handoff still happens with exact arguments.
  it.each(['with known local changes', 'looking clean'] as const)('a LOCAL_CHANGES_CONFIRMATION_REQUIRED 409 is unreachable from the browser (%s): no request, handoff only', async (state) => {
    network.mockResolvedValueOnce(response({ code: confirmationCode, error: refusal('web-search') }, 409))
    await chooseSlug('web-search', state === 'with known local changes')
    expect(onReviewCatalogInstall).toHaveBeenCalledExactlyOnceWith('web-search', '2.0.0')
    expect(network).not.toHaveBeenCalled()
    expect(addToast).not.toHaveBeenCalled()
  })

  // Re-aimed to the spec (old: the exact BUILTIN_NAME_RESERVED toast from a
  // direct install, r15 §5.10): that refusal belonged to an install the
  // browser no longer sends; the reserved-name outcome is a review/publish
  // concern now (C-13). Strict browser pin: zero requests, no toast, exact
  // handoff.
  it('a reserved built-in name cannot be refused from the browser: Install sends nothing and hands off', async () => {
    const message = "'plan' is the name of a built-in skill and cannot be used for another skill. Choose a different name."
    network.mockResolvedValueOnce(response({ code: 'BUILTIN_NAME_RESERVED', error: message }, 409))
    await chooseSlug('plan', false)
    expect(onReviewCatalogInstall).toHaveBeenCalledExactlyOnceWith('plan', '2.0.0')
    expect(network).not.toHaveBeenCalled()
    expect(addToast).not.toHaveBeenCalled()
  })

  it.each(['Cancel', 'Replace'] as const)('file reinstall: local-change question requires %s after package review', async (action) => {
    vi.mocked(fetchSkills).mockResolvedValue([installed('web-search', true)])
    renderBrowser()
    const user = userEvent.setup()
    await screen.findByText('Install from file', { exact: true })
    const input = document.querySelector('input[type="file"]')
    expect(input).toBeInstanceOf(HTMLInputElement)
    const file = new File([new Uint8Array([0x50, 0x4b])], 'web-search.zip', { type: 'application/zip' })
    fireEvent.change(input!, { target: { files: [file] } })
    await user.click(await screen.findByTestId('confirm-install-btn'))
    const dialog = await confirmation('web-search')
    expect(installSkillFromFile).not.toHaveBeenCalled()
    expect(network).not.toHaveBeenCalled()
    await user.click(dialog.getByRole('button', { name: action }))
    await waitFor(() => expect(screen.queryByText(question('web-search'), { exact: true })).not.toBeInTheDocument())
    if (action === 'Cancel') {
      expect(installSkillFromFile).not.toHaveBeenCalled()
      expect(screen.getByTestId('skill-install-confirm-dialog')).toBeInTheDocument()
    } else {
      await waitFor(() => expect(installSkillFromFile).toHaveBeenCalledExactlyOnceWith(
        file, expect.any(String), revision, expect.any(AbortSignal), true,
      ))
      await waitFor(() => expect(screen.queryByTestId('skill-install-confirm-dialog')).not.toBeInTheDocument())
      expect(addToast).toHaveBeenCalledExactlyOnceWith({ message: 'Skill "web-search.zip" installed successfully.', variant: 'success' })
    }
  })
})
