// notificationTarget.kb-gone.test.ts — gate round 1 U9's user-visible half
// (code-reviewer F4 / architect F6), re-aimed in red10: §7.6 knowledge_base
// row —
//   "the destination loads `getKnowledgeBaseInfo`
//    (GET /library/{workspace_id}/knowledge?path={root_path}); a 404,
//    `is_knowledge_base: false` or a different `collection_id` →
//    'This knowledge base is no longer available here.'"
// The observable outcome is what this file pins — the exact §7.6 text, the
// screen stays put, and the Library does NOT open — driven through the one
// entry point the centre and the pop-up host call
// (`openNotificationTarget`). RED10 NOTE: the round-9 file pinned the check
// at the `openLibraryAt` seam with the carried id in its signature; the
// round-6 fix performs the check in `openNotificationTarget` itself (the
// opener) and hands the plain {workspaceId, path} to the Library. The seam
// is not the oracle — the outcome is identical, so the file was re-aimed,
// not weakened: it now covers all three §7.6 refusal causes plus the
// same-collection open.
//
// MOCK BOUNDARY: only the network edge (global fetch answering the KB info
// endpoint — the real @/lib/api layer and its schema validation run on top
// of it). The opener chain (notificationTargets → openLibraryAt → leave
// gate → panel store) and the ui store are real.

import { beforeEach, describe, expect, it, vi } from 'vitest'

import { openNotificationTarget } from '@/components/notifications/notificationTargets'
import { useUiStore } from '@/store/ui'
// #2082 setup edit (CA-ordered, CA 05:06Z): the opener now reads the chat
// draft state, which the chat store binds when it loads (see the note in
// openLibraryAt.ts); the app has the store loaded, so the test loads it too.
import '@/store/chat'
import type { NotificationTarget } from '@/lib/api/generated/asyncapi-types'

function kbTarget(): NotificationTarget {
  return {
    screen: 'knowledge_base',
    workspace_id: 'ws-1',
    root_path: 'kb-folder',
    collection_id: 'collection-A',
  }
}

/** Answers only the KB identity endpoint for ws-1/kb-folder; anything else is
 * an unexpected edge the test records. Pass a status to model a 404. */
function stubKnowledgeInfo(options: { info?: Record<string, unknown>; status?: number }, seen: { calls: string[] }): void {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = new URL(
        typeof input === 'string' ? input : input instanceof URL ? input.href : input.url,
        'http://localhost',
      )
      seen.calls.push(`${url.pathname}?${url.searchParams}`)
      if (url.pathname === '/api/v1/library/ws-1/knowledge') {
        const body = options.status
          ? { error: 'not found' }
          : (options.info ?? {})
        return new Response(JSON.stringify(body), {
          status: options.status ?? 200,
          headers: { 'Content-Type': 'application/json' },
        })
      }
      // #2082 setup edit (CA-ordered, CA 05:06Z, release test from landing B):
      // a real session has the workspace list loaded; a link to a workspace that
      // is not the active one now waits for that list (openLibraryAt.ts, CA
      // wait rule 16 Dec). The list holds ws-1, as it would in the app.
      if (url.pathname === '/api/v1/workspaces') {
        const row = {
          id: 'ws-1',
          name: 'Website API',
          status: 'active',
          pinned: false,
          pin_order: 0,
          task_count: 0,
          is_default: false,
          revision: 'a'.repeat(64),
          created_at: '2026-12-01T00:00:00Z',
          updated_at: '2026-12-01T00:00:00Z',
        }
        return new Response(JSON.stringify([row]), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        })
      }
      return new Response(JSON.stringify({ error: 'unexpected' }), { status: 500, headers: { 'Content-Type': 'application/json' } })
    }),
  )
}

/** The stored record the endpoint answers for the collection tests. */
function kbInfo(collectionId: string): Record<string, unknown> {
  return {
    workspace_id: 'ws-1',
    root_path: 'kb-folder',
    is_knowledge_base: true,
    marker: 'omnipus_vault',
    collection_id: collectionId,
  }
}

beforeEach(() => {
  vi.unstubAllGlobals()
  useUiStore.setState({ activePanel: null, toasts: [], notificationTaskFocus: null })
})

describe('§7.6 knowledge_base destination — the carried collection identity is checked (gate1 U9)', () => {
  it('a collection_id different from the collection now at the path is refused: no Library open, the exact §7.6 text, nothing navigates', async () => {
    const seen = { calls: [] as string[] }
    // The path now holds a REPLACED collection (new id at the same root).
    stubKnowledgeInfo({ info: kbInfo('collection-B') }, seen)
    const navigate = vi.fn()

    const opened = openNotificationTarget(kbTarget(), navigate)
    expect(opened, '§7.6: the target carries every required id, so the opener takes it').toBe(true)

    // Wait for the refusal's POSITIVE signal (the exact text) — the panel
    // assertion below is stable only once the async check has landed.
    await vi.waitFor(() => {
      expect(
        useUiStore.getState().toasts.some((toast) => toast.message === 'This knowledge base is no longer available here.'),
        '§7.6 KB row: the exact "no longer available here." text is shown',
      ).toBe(true)
    })
    expect(
      useUiStore.getState().activePanel?.id,
      '§7.6 line 697: a replaced collection at the same path does not open the Library',
    ).not.toBe('library')
    expect(navigate, '§7.6: the screen stays put — nothing navigates').not.toHaveBeenCalled()
    expect(
      seen.calls.some((call) => call.startsWith('/api/v1/library/ws-1/knowledge')),
      '§7.6: the check loads the identity through the normal authenticated REST call',
    ).toBe(true)
  })

  it('a 404 at the path is refused the same way (§7.6: "a 404 … →" the text)', async () => {
    const seen = { calls: [] as string[] }
    stubKnowledgeInfo({ status: 404 }, seen)
    const navigate = vi.fn()

    const opened = openNotificationTarget(kbTarget(), navigate)
    expect(opened, '§7.6: the target carries every required id, so the opener takes it').toBe(true)

    await vi.waitFor(() => {
      expect(
        useUiStore.getState().toasts.some((toast) => toast.message === 'This knowledge base is no longer available here.'),
        '§7.6 KB row: the exact text for the 404 case too',
      ).toBe(true)
    })
    expect(
      useUiStore.getState().activePanel?.id,
      '§7.6 line 697: a 404 knowledge base does not open the Library',
    ).not.toBe('library')
    expect(navigate, '§7.6: the screen stays put on a 404').not.toHaveBeenCalled()
  })

  it('an ordinary folder at the path (is_knowledge_base false) is refused the same way (§7.6)', async () => {
    const seen = { calls: [] as string[] }
    stubKnowledgeInfo({ info: { workspace_id: 'ws-1', root_path: 'kb-folder', is_knowledge_base: false, marker: 'none' } }, seen)
    const navigate = vi.fn()

    const opened = openNotificationTarget(kbTarget(), navigate)
    expect(opened, '§7.6: the target carries every required id, so the opener takes it').toBe(true)

    await vi.waitFor(() => {
      expect(
        useUiStore.getState().toasts.some((toast) => toast.message === 'This knowledge base is no longer available here.'),
        '§7.6 KB row: the exact text for the not-a-KB case too',
      ).toBe(true)
    })
    expect(
      useUiStore.getState().activePanel?.id,
      '§7.6 line 697: an ordinary folder does not open the Library',
    ).not.toBe('library')
    expect(navigate, '§7.6: the screen stays put for an ordinary folder').not.toHaveBeenCalled()
  })

  it('CONTROL: the collection the entry named still opens the Library at that path', async () => {
    const seen = { calls: [] as string[] }
    stubKnowledgeInfo({ info: kbInfo('collection-A') }, seen)
    const navigate = vi.fn()

    const opened = openNotificationTarget(kbTarget(), navigate)
    expect(opened, '§7.6: the target carries every required id, so it opens').toBe(true)

    // The survivor pin: the identity check must not refuse the matching
    // collection — the ordinary knowledge_drift open keeps working.
    await vi.waitFor(() => {
      expect(useUiStore.getState().activePanel?.id, '§7.6: the matching collection opens the Library').toBe('library')
    })
    const context = useUiStore.getState().activePanel?.context as { workspaceId?: string; path?: string }
    expect(context, 'the open carries the workspace and path').toEqual({ workspaceId: 'ws-1', path: 'kb-folder' })
    expect(navigate, 'the ordinary open moves to the workspace screen').toHaveBeenCalled()
    expect(
      useUiStore.getState().toasts.some((toast) => toast.message.includes('no longer available')),
      'the matching collection shows no gone-text',
    ).toBe(false)
  })
})
