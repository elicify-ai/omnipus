// packages.ts — landing 1 (epic #1094) calls and answer sorting, FE1.
//
// Oracles (final snapshots r-fix5):
// - base 2.3: replanPackageImport (POST …/preview {mode, decisions} → preview
//   with plan_digest), applyPackageImport with plan_digest, undoPackageImport
//   (POST …/undo, no body), getPackageImport
//   (GET readback, PackageImportState).
// - CA ruling 55 (4 Dec, founder v2.2 feedback): no password step on Confirm
//   or Undo, so the page never sends X-Reauth-Token on apply or undo.
// - base 2.4 error table, GBR2-09 and Part 3 refusal rows: reauth_required,
//   plan_digest_required, plan_digest_mismatch, target_ambiguous and
//   target_not_allowed are refused before any write; target_changed shows the
//   undone result; import_rollback_incomplete is cleanup pending; network,
//   timeout, uncoded 5xx and an uncoded 403 stay unknown (BASE-S-34, S-43).
// - B8R-22: undo answers 403 reauth_required, 404 import_not_found, 409
//   import_in_progress / import_already_undone, 500 import_rollback_incomplete;
//   a lost undo answer is read back with GET, never resent.
// - B1 rule kept: no package call is resent automatically.
//
// The real transport runs over a mocked global fetch; success fixtures are
// parsed with the real generated schemas.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '@/lib/api-error'
import { ApiSchemaError } from './http'
import * as Schemas from './generated/schemas'
import { importErrorText } from '@/components/export-import/importErrors'
import {
  applyAnswerKind,
  applyPackageImport,
  classifyApplyOutcome,
  getPackageImport,
  isReauthRequired,
  listPackageImports,
  packageBaseErrorText,
  packageErrorText,
  replanPackageImport,
  undoAnswerKind,
  undoPackageImport,
  type PackageImportList,
  type PackageImportPreview,
  type PackageImportState,
  type PackageImportUndoResult,
} from './packages'

beforeEach(() => {
  document.cookie = 'csrf=fe1-packages-r7; path=/'
})

afterEach(() => {
  vi.restoreAllMocks()
  document.cookie = 'csrf=; max-age=0; path=/'
})

function mockFetch(impl: (url: string, init?: RequestInit) => Response | Promise<Response>) {
  return vi.spyOn(globalThis, 'fetch').mockImplementation(impl as never)
}

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } })
}

function calls(): Array<[string, RequestInit | undefined]> {
  return (globalThis.fetch as ReturnType<typeof vi.fn>).mock.calls.map(
    ([url, init]) => [String(url), init as RequestInit | undefined],
  )
}

function header(init: RequestInit | undefined, name: string): string | null {
  return new Headers(init?.headers).get(name)
}

const DIGEST = 'a'.repeat(64)

function preview(): PackageImportPreview {
  const p: PackageImportPreview = {
    staging_id: 'S1',
    expires_at: new Date(Date.now() + 30 * 60_000).toISOString(),
    manifest: {
      format: 'omnpkg',
      format_version: 1,
      scope: 'custom',
      elements: [{ type: 'agent', schema: 1, source_id: 'a-writer', name: 'Writer', files: ['agent.json'] }],
      counts: {},
      files: {},
      source_build: 'v0.1.1',
      created_at: new Date(Date.now() - 60_000).toISOString(),
      includes_sessions: false,
      needs_secrets: [],
    },
    will_add: [],
    skipped_elements: [],
    warnings: [],
    needs_secrets: [],
    plan_digest: DIGEST,
    items: [
      {
        ref: 'agent:a-writer',
        kind: 'agent',
        kind_label: 'Agents',
        source_id: 'a-writer',
        name: 'Writer',
        action: 'replace',
        target_id: 'a-old',
        target_name: 'Writer',
      },
    ],
  } as PackageImportPreview
  Schemas.PackageImportPreview.parse(p)
  return p
}

function undoResult(): PackageImportUndoResult {
  const r: PackageImportUndoResult = {
    staging_id: 'S1',
    removed_items: [
      { ref: 'agent:a-new', kind: 'agent', kind_label: 'Agents', source_id: 'a-writer', name: 'Writer', action: 'removed' },
    ],
    kept_items: [{ ref: 'skill:pdf', kind: 'skill', name: 'pdf', reason: 'changed_since_import' }],
  }
  Schemas.PackageImportUndoResult.parse(r)
  return r
}

function importState(): PackageImportState {
  const s: PackageImportState = { state: 'committed', undo_until: '2026-12-10T12:00:00Z' }
  Schemas.PackageImportState.parse(s)
  return s
}

const CSRF_403 = { error: 'csrf token mismatch' }

describe('replanPackageImport — POST …/preview with mode and decisions (base 2.3, I15)', () => {
  it('sends the exact {mode, decisions} body to the staging preview URL and returns the parsed preview with its digest', async () => {
    mockFetch(() => jsonResponse(200, preview()))
    const body = { mode: 'replace' as const, decisions: [{ ref: 'agent:a-writer', action: 'replace' as const, target_id: 'a-old' }] }
    const out = await replanPackageImport('S 1', body)
    expect(out.plan_digest).toBe(DIGEST)
    const [[url, init]] = calls()
    expect(url.endsWith('/api/v1/packages/import/S%201/preview')).toBe(true)
    expect(init?.method).toBe('POST')
    expect(JSON.parse(String(init?.body))).toEqual(body)
    expect(header(init, 'X-Reauth-Token')).toBeNull()
  })

  it('a 200 that is not a preview rejects', async () => {
    mockFetch(() => jsonResponse(200, { nope: true }))
    await expect(replanPackageImport('S1', { mode: 'new' })).rejects.toBeInstanceOf(ApiSchemaError)
    expect(calls()).toHaveLength(1)
  })

  it('a session refusal is sent once, never resent', async () => {
    mockFetch(() => jsonResponse(403, CSRF_403))
    await expect(replanPackageImport('S1', { mode: 'merge', decisions: [] })).rejects.toMatchObject({ status: 403 })
    expect(calls().filter(([u]) => u.includes('/packages/'))).toHaveLength(1)
  })
})

describe('applyPackageImport — plan_digest, no X-Reauth-Token (D8-4, base S18, CA ruling 55)', () => {
  it('sends plan_digest and decisions in the body and no X-Reauth-Token', async () => {
    mockFetch(() => jsonResponse(200, { mode: 'replace', created: [], warnings: [], needs_secrets: [], activation: 'active' }))
    const body = {
      mode: 'replace' as const,
      plan_digest: DIGEST,
      decisions: [{ ref: 'agent:a-writer', action: 'replace' as const, target_id: 'a-old' }],
    }
    await applyPackageImport('S1', body)
    const [[url, init]] = calls()
    expect(url.endsWith('/api/v1/packages/import/S1/apply')).toBe(true)
    expect(JSON.parse(String(init?.body))).toEqual(body)
    expect(header(init, 'X-Reauth-Token')).toBeNull()
  })

  it('mode new sends no X-Reauth-Token header', async () => {
    mockFetch(() => jsonResponse(200, { mode: 'new', created: [], warnings: [], needs_secrets: [], activation: 'active' }))
    await applyPackageImport('S1', { mode: 'new' })
    expect(header(calls()[0][1], 'X-Reauth-Token')).toBeNull()
  })

  // CA ruling 81: no password (ruling 55), so the server never answers 403
  // reauth_required; if one came, it is an unknown answer like any other 403.
  it('a 403 reauth_required is sent once, never resent, and is an unknown answer (CA ruling 81)', async () => {
    mockFetch(() => jsonResponse(403, { code: 'reauth_required', error: 'password confirmation required' }))
    const err = await applyPackageImport('S1', { mode: 'replace', plan_digest: DIGEST }).catch((e: unknown) => e)
    expect(calls()).toHaveLength(1)
    expect(classifyApplyOutcome(err)).toBe('unknown')
    expect(applyAnswerKind(err)).toBe('unknown')
  })
})

describe('undoPackageImport — POST …/undo, no body, no X-Reauth-Token (B8R-22, base 2.3, CA ruling 55)', () => {
  it('sends POST with no body and no token, and returns the parsed undo result', async () => {
    mockFetch(() => jsonResponse(200, undoResult()))
    const out = await undoPackageImport('S1')
    expect(out.kept_items[0]?.reason).toBe('changed_since_import')
    const [[url, init]] = calls()
    expect(url.endsWith('/api/v1/packages/import/S1/undo')).toBe(true)
    expect(init?.method).toBe('POST')
    expect(init?.body ?? null).toBeNull()
    expect(header(init, 'X-Reauth-Token')).toBeNull()
  })

  it.each([
    [jsonResponse(500, { error: 'boom' })],
    [jsonResponse(403, CSRF_403)],
    [jsonResponse(502, { error: 'proxy' })],
  ])('a failed undo is never resent (%#)', async (res) => {
    mockFetch(() => res)
    await expect(undoPackageImport('S1')).rejects.toBeTruthy()
    expect(calls()).toHaveLength(1)
  })

  it('a 200 that is not an undo result rejects', async () => {
    mockFetch(() => jsonResponse(200, { staging_id: 'S1' }))
    await expect(undoPackageImport('S1')).rejects.toBeInstanceOf(ApiSchemaError)
    expect(calls()).toHaveLength(1)
  })
})

describe('getPackageImport — GET readback (I33)', () => {
  it('reads the state of one import and parses it', async () => {
    mockFetch(() => jsonResponse(200, importState()))
    const out = await getPackageImport('S1')
    expect(out).toEqual(importState())
    const [[url, init]] = calls()
    expect(url.endsWith('/api/v1/packages/import/S1')).toBe(true)
    expect(String(init?.method ?? 'GET').toUpperCase()).toBe('GET')
  })

  it('a 200 with an unknown state rejects', async () => {
    mockFetch(() => jsonResponse(200, { state: 'gone' }))
    await expect(getPackageImport('S1')).rejects.toBeInstanceOf(ApiSchemaError)
    expect(calls()).toHaveLength(1)
  })
})

// Additive contract 093d3dd87 (CA ruling on wireframe Q2): GET /packages/imports,
// operationId listPackageImports, PackageImportList. Writes nothing.
function importList(): PackageImportList {
  return {
    imports: [
      {
        id: 'S2',
        imported_at: '2026-12-03T10:00:00Z',
        undo_until: '2026-12-10T10:00:00Z',
        state: 'committed',
        counts: { agent: 2, skill: 1 },
      },
      {
        id: 'S1',
        imported_at: '2026-12-02T10:00:00Z',
        undo_until: '2026-12-09T10:00:00Z',
        state: 'undone',
        counts: {},
      },
    ],
  }
}

describe('listPackageImports — GET /packages/imports (contract 093d3dd87)', () => {
  it('reads the list with GET, no body, and returns it parsed in server order', async () => {
    mockFetch(() => jsonResponse(200, importList()))
    const out = await listPackageImports()
    expect(out).toEqual(importList())
    const [[url, init]] = calls()
    expect(url.endsWith('/api/v1/packages/imports')).toBe(true)
    expect(String(init?.method ?? 'GET').toUpperCase()).toBe('GET')
    expect(init?.body ?? null).toBeNull()
  })

  it('an empty list is a valid answer', async () => {
    mockFetch(() => jsonResponse(200, { imports: [] }))
    await expect(listPackageImports()).resolves.toEqual({ imports: [] })
  })

  it.each([
    ['an unknown state', { imports: [{ ...importList().imports[0], state: 'gone' }] }],
    ['a missing id', { imports: [{ ...importList().imports[0], id: undefined }] }],
    ['a negative count', { imports: [{ ...importList().imports[0], counts: { agent: -1 } }] }],
    ['no imports field', {}],
  ])('a 200 with %s rejects with ApiSchemaError after one request', async (_name, body) => {
    mockFetch(() => jsonResponse(200, body))
    await expect(listPackageImports()).rejects.toBeInstanceOf(ApiSchemaError)
    expect(calls()).toHaveLength(1)
  })

  it.each([
    [501, 'not_built'],
    [503, 'dev_bypass'],
  ])('a %i answer rejects as an ApiError with its status', async (status, code) => {
    mockFetch(() => jsonResponse(status, { error: 'server text', code }))
    const err = await listPackageImports().catch((e: unknown) => e)
    expect(err).toBeInstanceOf(ApiError)
    expect((err as ApiError).status).toBe(status)
  })
})

const coded = (status: number, code?: string, body?: string) => new ApiError(status, 'server text', { code, body })

describe('classifyApplyOutcome — the landing 1 codes are refusals, not unknown (GBR2-09, BASE-S-43)', () => {
  it.each([
    [400, 'plan_digest_required'],
    [409, 'plan_digest_mismatch'],
    [422, 'target_ambiguous'],
    [422, 'target_not_allowed'],
    [409, 'target_changed'],
    [409, 'staging_busy'],
    [507, 'insufficient_disk'],
  ])('%i %s → known_refusal', (status, code) => {
    expect(classifyApplyOutcome(coded(status, code))).toBe('known_refusal')
  })

  it.each([
    [coded(403)], // an uncoded 403 (a proxy answer)
    [coded(403, 'reauth_required')], // CA ruling 81: no password, so no known 403 on apply
    [coded(403, 'something_else')],
    [coded(507)], // uncoded 507
    [coded(409, 'something_else')],
    [coded(502)],
  ])('stays unknown: %o', (err) => {
    expect(classifyApplyOutcome(err)).toBe('unknown')
  })
})

describe('applyAnswerKind — where the page goes after a failed apply (base Part 3 rows)', () => {
  it.each([
    [coded(403, 'reauth_required'), 'unknown'], // CA ruling 81: no password step, read back like any unknown answer
    [coded(409, 'plan_digest_mismatch'), 'plan_changed'], // back to mode with a fresh replan and the notice
    [coded(400, 'plan_digest_required'), 'replan'],
    [coded(422, 'target_ambiguous'), 'replan'],
    [coded(422, 'target_not_allowed'), 'replan'],
    [coded(409, 'target_changed'), 'undone'], // the result step with what was undone
    [coded(500, 'import_rolled_back'), 'undone'],
    [coded(500, 'import_rollback_incomplete'), 'cleanup_pending'],
    [coded(404, 'staging_not_found'), 'refused'],
    [coded(409, 'staging_busy'), 'refused'],
    [coded(403, 'csrf_missing'), 'refused'],
    [coded(403, undefined, 'csrf token mismatch'), 'refused'],
    [coded(507, 'insufficient_disk'), 'refused'],
    [coded(409, 'import_in_progress'), 'refused'],
    [coded(403), 'unknown'],
    [coded(502), 'unknown'],
    [coded(0), 'unknown'],
    [new Error('aborted'), 'unknown'],
  ])('%o → %s', (err, kind) => {
    expect(applyAnswerKind(err)).toBe(kind)
  })

  it('agrees with classifyApplyOutcome on every row: unknown only when that is unknown', () => {
    const rows = [
      coded(403, 'reauth_required'),
      coded(409, 'target_changed'),
      coded(500, 'import_rollback_incomplete'),
      coded(403),
      coded(502),
    ]
    for (const err of rows) {
      expect(applyAnswerKind(err) === 'unknown').toBe(classifyApplyOutcome(err) === 'unknown')
    }
  })
})

describe('undoAnswerKind — the undo answers (B8R-22)', () => {
  it.each([
    [coded(403, 'reauth_required'), 'unknown'], // CA ruling 81
    [coded(404, 'import_not_found'), 'refused'],
    [coded(409, 'import_in_progress'), 'refused'],
    [coded(409, 'import_already_undone'), 'refused'],
    [coded(403, 'csrf_missing'), 'refused'],
    [coded(403, 'planted_cookie_cleared'), 'refused'],
    [coded(500, 'import_rollback_incomplete'), 'cleanup_pending'],
    [coded(500), 'unknown'], // read back with GET, never resent
    [coded(403), 'unknown'],
    [coded(404), 'unknown'],
    [coded(0), 'unknown'],
    [new Error('aborted'), 'unknown'],
  ])('%o → %s', (err, kind) => {
    expect(undoAnswerKind(err)).toBe(kind)
  })
})

describe('isReauthRequired — only the coded 403', () => {
  it.each([
    [coded(403, 'reauth_required'), true],
    [coded(401, 'reauth_required'), false],
    [coded(403), false],
    [coded(403, 'csrf_missing'), false],
    [new Error('x'), false],
  ])('%o → %s', (err, expected) => {
    expect(isReauthRequired(err)).toBe(expected)
  })
})

describe('packageErrorText holds the import texts of importErrors.ts (lead, 3 Dec; one table per code)', () => {
  it('every importErrorText code has the same text in packageErrorText', () => {
    for (const [code, text] of Object.entries(importErrorText)) {
      expect(packageErrorText[code], code).toBe(text)
    }
  })

  it('the base table (FE1 codes) and importErrorText share no code, so the spread overrides nothing', () => {
    const overlap = Object.keys(importErrorText).filter((code) => Object.prototype.hasOwnProperty.call(packageBaseErrorText, code))
    expect(overlap).toEqual([])
    for (const [code, text] of Object.entries(packageBaseErrorText)) expect(packageErrorText[code], code).toBe(text)
  })

  it('reauth_required has no import text any more (CA ruling 81)', () => {
    expect(Object.prototype.hasOwnProperty.call(importErrorText, 'reauth_required')).toBe(false)
    expect(Object.prototype.hasOwnProperty.call(packageErrorText, 'reauth_required')).toBe(false)
  })
})
