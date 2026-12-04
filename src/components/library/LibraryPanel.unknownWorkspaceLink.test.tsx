/**
 * #2085: a chat file link whose workspace id does not exist (an agent
 * mis-typed it) opens the docked Library on that id. Both the folder listing
 * and the knowledge-base check answer 404 "workspace not found".
 *
 * Oracle: issue #2085 "Expected", and the Chief Architect ruling
 * (omnipus-coordination decisions/2026-12-04-ca-library-workspace-bound.md,
 * 05:20Z addendum): flag only, no id repair; an unknown id switches nothing
 * (the active workspace stays); one plain state names the id from the link;
 * the way back opens the ACTIVE workspace's Library (the all-workspaces root
 * is disabled). The "could not check, the answer is unknown" wording stays
 * for failures that really are unknown (network, 5xx).
 *
 * Real: LibraryPanel, LibraryExplorer, KnowledgePanel, the chat link renderer
 * and its open path. Stand-ins: the network (the @/lib/api fetchers).
 */
import { act } from 'react'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createLinkRenderer } from '@/components/chat/markdown-shared'
import type { LibraryEntry, LibraryWorkspaceNode } from '@/lib/api'
import { ApiError } from '@/lib/api-error'
import { useUiStore } from '@/store/ui'
import { useWorkspacesStore } from '@/store/workspacesStore'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchLibraryWorkspaces: vi.fn(),
    fetchLibraryEntries: vi.fn(),
    fetchLibraryContent: vi.fn(),
    fetchLibraryContentVersioned: vi.fn(),
    fetchKnowledgeBaseInfo: vi.fn(),
    fetchKnowledgeOutline: vi.fn(),
    fetchKnowledgeGraph: vi.fn(),
    searchVault: vi.fn(),
    searchFiles: vi.fn(),
  }
})

import {
  fetchKnowledgeBaseInfo,
  fetchLibraryContent,
  fetchLibraryContentVersioned,
  fetchLibraryEntries,
  fetchLibraryWorkspaces,
} from '@/lib/api'
import { LibraryPanel } from './LibraryPanel'

const MarkdownLink = createLinkRenderer(null, { chatLinks: true })

/** The active workspace (real). */
const ACTIVE = 'ws-active-01'
/** The id from the link: two characters swapped, no such workspace. */
const UNKNOWN = 'ws-ac1tive-0'
const LINK = `omnipus://file/${UNKNOWN}/notes/sub/plan.md`

const notFound = () => new ApiError(404, undefined, { body: '{"error":"workspace not found"}' })

function entry(name: string, path: string, over: Partial<LibraryEntry> = {}): LibraryEntry {
  return { name, path, is_dir: false, is_hidden: false, size: 12, modified_at: '2026-12-04T00:00:00Z', is_text_editable: true, ...over }
}

const ACTIVE_ROOT_FOLDER = 'active-notes'

function callsFor(fn: typeof fetchLibraryEntries | typeof fetchKnowledgeBaseInfo, workspaceId: string): number {
  return vi.mocked(fn).mock.calls.filter((call) => call[0] === workspaceId).length
}

beforeEach(() => {
  vi.clearAllMocks()
  useUiStore.getState().closePanel()
  act(() => useWorkspacesStore.setState({ activeWorkspaceId: ACTIVE }))
  vi.mocked(fetchLibraryWorkspaces).mockResolvedValue([
    { id: ACTIVE, name: 'Active workspace', entry_count: 1 } satisfies LibraryWorkspaceNode,
  ])
  vi.mocked(fetchKnowledgeBaseInfo).mockImplementation(async (workspaceId: string) => {
    if (workspaceId === UNKNOWN) throw notFound()
    return { workspace_id: workspaceId, root_path: '', is_knowledge_base: false, marker: 'none' }
  })
  vi.mocked(fetchLibraryEntries).mockImplementation(async (workspaceId: string) => {
    if (workspaceId === UNKNOWN) throw notFound()
    return [entry(ACTIVE_ROOT_FOLDER, ACTIVE_ROOT_FOLDER, { is_dir: true, is_text_editable: false, size: 0 })]
  })
  vi.mocked(fetchLibraryContent).mockResolvedValue({ path: '', content: '', size: 0, is_text: true, too_large: false })
  vi.mocked(fetchLibraryContentVersioned).mockResolvedValue({ version: 'v', data: { path: '', content: '', size: 0, is_text: true, too_large: false } })
})

/** The Library is open on the active workspace; the person clicks the bad link. */
async function clickTheBadLink(): Promise<void> {
  useUiStore.getState().openPanel('library', { workspaceId: ACTIVE })
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={client}>
      <LibraryPanel />
      <MarkdownLink href={LINK}>plan</MarkdownLink>
    </QueryClientProvider>,
  )
  expect(await screen.findByText(ACTIVE_ROOT_FOLDER), 'instrument: the active Library is open').toBeInTheDocument()
  act(() => { fireEvent.click(screen.getByTestId('markdown-link')) })
  await waitFor(() => expect(callsFor(fetchLibraryEntries, UNKNOWN), 'instrument: the click asked for the unknown workspace').toBeGreaterThanOrEqual(1))
  // Let the 404 answers settle into the screen.
  await waitFor(() => expect(screen.queryByText(ACTIVE_ROOT_FOLDER)).toBeNull())
}

/** The deepest element whose text matches (so a container does not count). */
function deepestText(matcher: RegExp): HTMLElement | null {
  const all = Array.from(document.body.querySelectorAll<HTMLElement>('*')).filter((el) => matcher.test(el.textContent ?? ''))
  return all.find((el) => !Array.from(el.children).some((child) => matcher.test(child.textContent ?? ''))) ?? null
}

describe('#2085 a chat link to a workspace that does not exist', () => {
  it('RED: says plainly the link points to a workspace that does not exist, naming the id from the link', async () => {
    await clickTheBadLink()
    // One message (one element, at most 400 characters, so the whole panel's
    // text cannot pass by joining unrelated pieces) that names the id from the
    // link AND says that workspace does not exist.
    await waitFor(() => {
      const statement = deepestText(new RegExp(UNKNOWN))
      const candidates = Array.from(document.body.querySelectorAll<HTMLElement>('*')).filter((el) => {
        const text = el.textContent ?? ''
        return text.length <= 400 && text.includes(UNKNOWN) && /workspace/i.test(text) &&
          /(does not exist|doesn't exist|no longer exists|not found|no such workspace)/i.test(text)
      })
      expect(
        candidates.length,
        `a plain message naming ${UNKNOWN} and saying the workspace does not exist; deepest element naming the id: ${JSON.stringify(statement?.textContent ?? null)}`,
      ).toBeGreaterThanOrEqual(1)
    })
  })

  it('RED: does not show "the answer is unknown" (the 404 is a definite answer)', async () => {
    await clickTheBadLink()
    // Wait until both 404s have been answered.
    await waitFor(() => expect(callsFor(fetchKnowledgeBaseInfo, UNKNOWN) + callsFor(fetchLibraryEntries, UNKNOWN)).toBeGreaterThanOrEqual(1))
    await act(async () => { await new Promise((resolve) => setTimeout(resolve, 50)) })
    expect(screen.queryByText(/the answer is unknown/i), 'no "unknown" wording for a workspace that does not exist').toBeNull()
  })

  it('RED: offers no Retry or Check again that re-requests the missing workspace', async () => {
    await clickTheBadLink()
    await act(async () => { await new Promise((resolve) => setTimeout(resolve, 50)) })
    const before = callsFor(fetchLibraryEntries, UNKNOWN) + callsFor(fetchKnowledgeBaseInfo, UNKNOWN)
    const retries = screen.queryAllByRole('button', { name: /retry|try again|check again/i })
    for (const button of retries) act(() => { fireEvent.click(button) })
    await act(async () => { await new Promise((resolve) => setTimeout(resolve, 50)) })
    const after = callsFor(fetchLibraryEntries, UNKNOWN) + callsFor(fetchKnowledgeBaseInfo, UNKNOWN)
    expect(after, `no control re-requests the missing workspace (${retries.length} retry-like button(s) found)`).toBe(before)
  })

  it('the active workspace does not change: an unknown id switches nothing', async () => {
    await clickTheBadLink()
    expect(useWorkspacesStore.getState().activeWorkspaceId, 'the active workspace stays').toBe(ACTIVE)
  })

  it("RED: the way back opens the ACTIVE workspace's Library", async () => {
    await clickTheBadLink()
    // Not "Open Library in a new tab" (an existing header button): the way back
    // is a control that says it goes back / returns.
    const back = await screen.findByRole('button', { name: /\b(back|return)\b/i })
    const unknownCalls = callsFor(fetchLibraryEntries, UNKNOWN)
    act(() => { fireEvent.click(back) })
    expect(await screen.findByText(ACTIVE_ROOT_FOLDER), "the active workspace's Library is shown again").toBeInTheDocument()
    expect(callsFor(fetchLibraryEntries, UNKNOWN), 'the way back does not ask for the missing workspace again').toBe(unknownCalls)
    expect(useWorkspacesStore.getState().activeWorkspaceId, 'still the active workspace').toBe(ACTIVE)
    const panel = useUiStore.getState().activePanel as { id: string; context?: { workspaceId?: string } } | null
    expect(panel?.context?.workspaceId, 'the Library panel is on the active workspace').toBe(ACTIVE)
  })
})

describe('#2085 guard: a failure that really is unknown keeps the "unknown" wording', () => {
  it('a network or 5xx failure of the knowledge-base check still says the answer is unknown', async () => {
    vi.mocked(fetchKnowledgeBaseInfo).mockRejectedValue(new ApiError(503, undefined, { body: '{"error":"service unavailable"}' }))
    useUiStore.getState().openPanel('library', { workspaceId: ACTIVE, path: ACTIVE_ROOT_FOLDER })
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <QueryClientProvider client={client}>
        <LibraryPanel />
      </QueryClientProvider>,
    )
    expect(await screen.findByText(/the answer is unknown/i), 'a 5xx is a real unknown').toBeInTheDocument()
  })
})
