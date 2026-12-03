// openLibraryAt.kb-identity.test.ts — gate round 1 U9's destination half
// (code-reviewer F4 / architect F6): §7.6 knowledge_base row —
//   "the destination loads `getKnowledgeBaseInfo`
//    (GET /library/{workspace_id}/knowledge?path={root_path}); a 404,
//    `is_knowledge_base: false` or a different `collection_id` →
//    'This knowledge base is no longer available here.'"
// A notification target carries the collection identity the entry was made
// under; a collection REPLACED at the same path (new collection_id) must not
// open — the reader asked for the collection they were notified about, not
// whatever now lives at that path.
//
// MISSING IMPLEMENTATION, stated loudly by the red run: `fetchKnowledgeBaseInfo`
// (src/lib/api/library.ts) has no caller in src/ — nothing checks the carried
// identity today, so a replaced collection opens. This test fails on that
// gap (BLOCKED message names it) and passes once the opener refuses a
// mismatched collection — mirroring the chat/agent `openAfterCheck`
// pre-checks, which is the codebase's own §7.6 implementation pattern. If the
// fix instead lands the check inside the Library panel, this seam fails red
// until then and the difference is a design question for team-lead, not a
// silent pass.
//
// MOCK BOUNDARY: only the network edge (global fetch answering the KB info
// endpoint). The opener, the leave gate and the ui store are real.

import { beforeEach, describe, expect, it, vi } from 'vitest'

import { openLibraryAt } from '@/components/library/openLibraryAt'
import { useUiStore } from '@/store/ui'

/** Answers only the KB identity endpoint for ws-1/kb-folder; anything else is
 * an unexpected edge the test records. */
function stubKnowledgeInfo(info: Record<string, unknown>, seen: { calls: string[] }): void {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = new URL(
        typeof input === 'string' ? input : input instanceof URL ? input.href : input.url,
        'http://localhost',
      )
      seen.calls.push(`${new URL(url, 'http://localhost').pathname}?${url.searchParams}`)
      if (url.pathname === '/api/v1/library/ws-1/knowledge') {
        return new Response(JSON.stringify(info), { status: 200, headers: { 'Content-Type': 'application/json' } })
      }
      return new Response(JSON.stringify({ error: 'unexpected' }), { status: 500, headers: { 'Content-Type': 'application/json' } })
    }),
  )
}

/** The Library open request with the §7.6-required collection identity
 * attached. The extra property is deliberate: `LibraryOpenTarget` has no
 * room for it yet — that IS the finding (the identity is discarded today),
 * and structural typing passes the variable without a cast. */
function kbRequest(collectionId: string): { workspaceId: string; path: string; collectionId: string } {
  return { workspaceId: 'ws-1', path: 'kb-folder', collectionId }
}

beforeEach(() => {
  vi.unstubAllGlobals()
  useUiStore.setState({ activePanel: null, toasts: [], notificationTaskFocus: null })
})

describe('§7.6 knowledge_base destination — the carried collection identity is checked (gate1 U9)', () => {
  it('a collection_id different from the collection now at the path is refused: no Library open, the exact §7.6 text', async () => {
    const seen = { calls: [] as string[] }
    // The path now holds a REPLACED collection (new id at the same root).
    stubKnowledgeInfo(
      { workspace_id: 'ws-1', root_path: 'kb-folder', is_knowledge_base: true, marker: 'omnipus_vault', collection_id: 'collection-B' },
      seen,
    )

    openLibraryAt(kbRequest('collection-A'))

    await vi.waitFor(() => {
      expect(
        useUiStore.getState().activePanel?.id,
        'BLOCKED: gate1 U9 not implemented — the carried collection_id is never checked, so a replaced collection at the same path opens (fetchKnowledgeBaseInfo has no caller in src/)',
      ).not.toBe('library')
    })
    expect(
      useUiStore.getState().toasts.some((toast) => toast.message === 'This knowledge base is no longer available here.'),
      '§7.6 KB row: the exact "no longer available here." text is shown instead',
    ).toBe(true)
    expect(
      seen.calls.some((call) => call.startsWith('/api/v1/library/ws-1/knowledge')),
      '§7.6: the check loads the identity through the normal authenticated REST call',
    ).toBe(true)
  })

  it('CONTROL: a collection_id matching the collection at the path still opens the Library at that path', async () => {
    const seen = { calls: [] as string[] }
    stubKnowledgeInfo(
      { workspace_id: 'ws-1', root_path: 'kb-folder', is_knowledge_base: true, marker: 'omnipus_vault', collection_id: 'collection-A' },
      seen,
    )

    openLibraryAt(kbRequest('collection-A'))

    // The survivor pin: the identity check must not refuse the matching
    // collection — the ordinary knowledge_drift open keeps working.
    await vi.waitFor(() => {
      expect(useUiStore.getState().activePanel?.id, '§7.6: the matching collection opens').toBe('library')
    })
    const context = useUiStore.getState().activePanel?.context as { workspaceId?: string; path?: string }
    expect(context, 'the open carries the workspace and path').toEqual({ workspaceId: 'ws-1', path: 'kb-folder' })
  })
})
