// RED pack for epic #2082 (the Library shows only the active workspace) —
// the pure workspace resolver behind US-6 (empty active workspace) and US-7
// (a link to a workspace that does not exist, #2085).
//
// Oracle: docs/internal/specs/2082-library-active-workspace-only.md —
//   US-6 AS-1..AS-4 (BS-7, BS-10, BS-24, BS-25, BS-26, BS-27) and
//   US-7 AS-1..AS-5 (BS-28, BS-30), dataset D-1 rows 1..10, FR-003, FR-012,
//   FR-013. Every expected value below comes from that spec's tables, never
//   from any implementation. The resolution ORDER (is_default, then the
//   first workspace) is pinned by US-6 to the order of
//   DefaultWorkspaceRedirect.tsx; the Library must NOT change the active
//   workspace by itself (FR-003), which is why this helper is pure: it only
//   ANSWERS which workspace the Library shows, it never writes the store.
//
// The module is NEW (the spec's parallel map has the developer create
// resolveLibraryWorkspace.ts). Per the repo's RED convention for missing
// implementations (open-in-library.handler.test.ts::loadDecide), every test
// loads it dynamically and fails BLOCKED — naming what is missing and the
// spec that requires it — instead of dying in a collection error, so the
// failure is loud, attributed and never a silent skip.
import { describe, expect, it } from 'vitest'
import type { Workspace } from '@/lib/api'

type WorkspaceList = Workspace[]

interface Resolution {
  /** The workspace the Library must show; null only for the empty state. */
  workspaceId: string | null
  /** True when the requested id is not in the list (US-7): nothing may switch. */
  unknown: boolean
  /** The id that could not be found — set only when unknown (US-7 AS-2 names it). */
  requestedId?: string
}

type Resolver = (activeWorkspaceId: string | null, workspaces: WorkspaceList) => Resolution

// A VARIABLE specifier (never a literal): Vite would resolve a literal
// missing path at transform time and kill the whole file as a collection
// error before any test runs. With a variable the failure happens inside the
// test, where the BLOCKED error below can name it — the same pattern as
// panelShell.registry.test.ts (MODULE_PATH).
const MODULE_PATH = './resolveLibraryWorkspace'

async function loadResolve(): Promise<Resolver> {
  try {
    const mod = (await import(/* @vite-ignore */ MODULE_PATH)) as {
      resolveLibraryWorkspace?: Resolver
    }
    if (typeof mod.resolveLibraryWorkspace !== 'function') throw new Error('missing export resolveLibraryWorkspace')
    return mod.resolveLibraryWorkspace
  } catch (err) {
    throw new Error(
      `BLOCKED: resolveLibraryWorkspace not implemented — required by the #2082 spec section 10.1 (T-U-01..06), FR-003/FR-012/FR-013 (import of ${MODULE_PATH} failed: ${err instanceof Error ? err.message : String(err)})`,
      { cause: err },
    )
  }
}

function ws(id: string, over: Partial<Workspace> = {}): Workspace {
  return { id, name: `WS ${id}`, ...over } as Workspace
}

describe('resolveLibraryWorkspace', () => {
  // D-1 row 1 / BS-1, BS-4.
  it('returns the active workspace when it is in the list', async () => {
    const resolve = await loadResolve()
    const resolution = resolve('ws-1', [ws('ws-1'), ws('ws-2')])
    expect(resolution.unknown).toBe(false)
    expect(resolution.workspaceId).toBe('ws-1')
  })

  // D-1 row 9 (edge): a unicode id resolves like any other id when it is in the list.
  it('returns a unicode active workspace when it is in the list (D-1 row 9)', async () => {
    const resolve = await loadResolve()
    const resolution = resolve('ws-é', [ws('ws-é'), ws('ws-1')])
    expect(resolution.unknown).toBe(false)
    expect(resolution.workspaceId).toBe('ws-é')
  })

  // D-1 row 2 / BS-7, BS-24: null active gives the DEFAULT workspace.
  it('null active gives the default workspace', async () => {
    const resolve = await loadResolve()
    const resolution = resolve(null, [ws('ws-1'), ws('ws-D', { is_default: true })])
    expect(resolution.unknown).toBe(false)
    expect(resolution.workspaceId).toBe('ws-D')
  })

  // D-1 row 3 / BS-25: null active and no default gives the FIRST workspace.
  it('null active and no default gives the first workspace', async () => {
    const resolve = await loadResolve()
    const resolution = resolve(null, [ws('ws-1'), ws('ws-2')])
    expect(resolution.unknown).toBe(false)
    expect(resolution.workspaceId).toBe('ws-1')
  })

  // D-1 row 7 (edge): an empty-string active id is treated as absent — the
  // same resolution as null, not "unknown": '' cannot be a real id, so the
  // default/first rule applies (US-6), never the unknown state (US-7).
  it('treats an empty-string active id as absent, not unknown (D-1 row 7)', async () => {
    const resolve = await loadResolve()
    const resolution = resolve('', [ws('ws-1'), ws('ws-D', { is_default: true })])
    expect(resolution.unknown).toBe(false)
    expect(resolution.workspaceId).toBe('ws-D')
  })

  // D-1 row 4 / BS-10: no workspaces gives none — the plain empty state, no
  // error, no fallback id.
  it('no workspaces gives none', async () => {
    const resolve = await loadResolve()
    const resolution = resolve(null, [])
    expect(resolution.unknown).toBe(false)
    expect(resolution.workspaceId).toBeNull()
  })

  // D-1 row 5 / BS-28: an active id that is not in the list is reported
  // unknown WITH the id, and no fallback replaces it (US-7 AS-1: nothing
  // switches; AS-2: the state names the id from the link).
  it('an active id not in the list is reported unknown with the id, no fallback', async () => {
    const resolve = await loadResolve()
    const resolution = resolve('ws-ghost', [ws('ws-1')])
    expect(resolution.unknown).toBe(true)
    expect(resolution.requestedId).toBe('ws-ghost')
    // No silent fallback: the resolver must not hand back ws-1 (or anything
    // else) as if the link had asked for it — US-7's whole point.
    expect(resolution.workspaceId).not.toBe('ws-1')
  })

  // D-1 row 6 / BS-30 (FR-013): a near-miss id is never matched — ids are
  // exact (05:20Z ruling: no auto-repair, no render-time check).
  it('a near-miss id is never matched', async () => {
    const resolve = await loadResolve()
    const nearMiss = resolve('ws-1x', [ws('ws-1')])
    expect(nearMiss.unknown).toBe(true)
    expect(nearMiss.requestedId).toBe('ws-1x')
    expect(nearMiss.workspaceId).not.toBe('ws-1')
  })

  // D-1 row 8 (edge): ids are case-exact — 'WS-1' is not 'ws-1' (BS-30's
  // family: no repair of a near-miss covers case too).
  it('a case-different id is never matched (D-1 row 8)', async () => {
    const resolve = await loadResolve()
    const resolution = resolve('WS-1', [ws('ws-1')])
    expect(resolution.unknown).toBe(true)
    expect(resolution.requestedId).toBe('WS-1')
    expect(resolution.workspaceId).not.toBe('ws-1')
  })
})
