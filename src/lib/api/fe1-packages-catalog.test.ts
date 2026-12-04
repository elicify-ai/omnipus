// packages.ts — the export catalog read and the plan file link (FE1, epic
// #1094 landing 1, one-screen export step 1).
//
// Oracles (frozen contract, r-fix5):
// - base 2.1 / I32: GET /packages/catalog (operationId getPackageCatalog)
//   answers PackageCatalog {scopes, kinds, items, options}; writes nothing.
// - base BASE-24, Part 3 Download step, K27, B7U-09: the page downloads with a
//   plain link to GET /packages/export/plan/{plan_id}/file; no body is sent
//   for a file and no scripted file request is made.
// - B1 rule kept: a read is not resent automatically.
//
// The real transport runs over a mocked global fetch; success fixtures are
// parsed with the real generated schema.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '@/lib/api-error'
import { ApiSchemaError, BASE_URL } from './http'
import * as Schemas from './generated/schemas'
import { exportPlanFileUrl, getPackageCatalog, type PackageCatalog } from './packages'

beforeEach(() => {
  document.cookie = 'csrf=fe1-packages-catalog; path=/'
})

afterEach(() => {
  vi.restoreAllMocks()
  document.cookie = 'csrf=; max-age=0; path=/'
})

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } })
}

const CATALOG: PackageCatalog = {
  scopes: [
    { scope: 'pick', label: 'Pick items', available: true },
    { scope: 'everything', label: 'Everything', available: true, default_types: ['memory', 'knowledge', 'files'] },
  ],
  kinds: [
    { kind: 'agent', label_one: 'Agent', label_many: 'Agents', available: true, root_eligible: true },
    { kind: 'skill', label_one: 'Skill', label_many: 'Skills', available: true, root_eligible: true },
    { kind: 'agent_memory', label_one: 'Memory', label_many: 'Memory', available: true, include_option: 'memory' },
  ],
  items: [
    { ref: 'agent:writer', kind: 'agent', id: 'writer', name: 'Writer', exportable: true, agent_kind: 'main', requires: ['skill:pdf'] },
    { ref: 'skill:pdf', kind: 'skill', id: 'pdf', name: 'pdf', exportable: true, requires: [] },
    {
      ref: 'agent_memory:agent:writer',
      kind: 'agent_memory',
      id: 'agent:writer',
      name: 'Memory of Writer',
      exportable: true,
      requires: [],
      owner: 'agent:writer',
    },
  ],
  options: [
    { type: 'memory', label: 'Memory', description: 'Notes the agent keeps.', available: true, owner_kinds: ['agent', 'workspace'] },
  ],
}

describe('getPackageCatalog — GET /packages/catalog (base 2.1, I32)', () => {
  it('is a plain GET with no body, parsed with the generated schema', async () => {
    expect(Schemas.PackageCatalog.safeParse(CATALOG).success, 'the fixture is a valid PackageCatalog').toBe(true)
    const calls: Array<{ url: string; init?: RequestInit }> = []
    vi.spyOn(globalThis, 'fetch').mockImplementation((async (url: string, init?: RequestInit) => {
      calls.push({ url: String(url), init })
      return jsonResponse(200, CATALOG)
    }) as never)
    await expect(getPackageCatalog()).resolves.toEqual(CATALOG)
    expect(calls).toHaveLength(1)
    expect(calls[0].url).toBe(`${BASE_URL}/api/v1/packages/catalog`)
    expect(String(calls[0].init?.method ?? 'GET').toUpperCase()).toBe('GET')
    expect(calls[0].init?.body ?? undefined).toBeUndefined()
  })

  it('an answer that is not a catalog is a schema error, not a catalog', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation((async () => jsonResponse(200, { scopes: [] })) as never)
    await expect(getPackageCatalog()).rejects.toBeInstanceOf(ApiSchemaError)
  })

  it('a refusal is an ApiError with its status, sent once', async () => {
    const spy = vi.spyOn(globalThis, 'fetch').mockImplementation((async () =>
      jsonResponse(503, { error: 'unavailable', code: 'local_mode_only' })) as never)
    const err = await getPackageCatalog().catch((e: unknown) => e)
    expect(err).toBeInstanceOf(ApiError)
    expect((err as ApiError).status).toBe(503)
    expect(spy).toHaveBeenCalledTimes(1)
  })
})

describe('exportPlanFileUrl — the plain download link (BASE-24, K27, B7U-09)', () => {
  it('names GET /packages/export/plan/{plan_id}/file under the API base, with the id escaped', () => {
    expect(exportPlanFileUrl('p-1')).toBe(`${BASE_URL}/api/v1/packages/export/plan/p-1/file`)
    expect(exportPlanFileUrl('a/b c')).toBe(`${BASE_URL}/api/v1/packages/export/plan/a%2Fb%20c/file`)
  })

  it('makes no request', () => {
    const spy = vi.spyOn(globalThis, 'fetch')
    exportPlanFileUrl('p-1')
    expect(spy).not.toHaveBeenCalled()
  })
})
