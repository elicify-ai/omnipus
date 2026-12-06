// Oracle: CA rulings 55, 64 and 64a in
// /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md.
// Replace, Merge and Undo ask no password, call no reAuth and send no
// X-Reauth-Token. Retirement table cases 1, 3–6:
// /workspace/logs/1094/fe2/base-reauth-refusal-retirement.md.
//
// Boundary: real screens, controls, router, queries and package transport;
// only fetch is faked. Both reAuth exports have call-through spies.
// The write answer is held so absence is checked before, during and after it.
// Fixture names, IDs and successful answers below are chosen inputs, not
// values copied from a product run. Counts describe the one fixture skill;
// 64 hex characters are the contract's SHA-256 digest/revision shape.
//
// OPEN (no test): injected 403 reauth_required on apply/undo. The retirement
// note describes stale text, not an expected screen. CA 81 deletes that branch
// and excludes older servers, but specifies no replacement screen outcome.
// Source-branch removal is FE1's work, not an oracle for this file.
// Query API oracle: @testing-library/dom ByRoleOptions / matches: a string
// name matches exactly; role queries have no `exact` option. The role-query
// corrections below preserve exact names; text queries keep their options.
import { act, type ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRoute, createRouter, Outlet, RouterProvider } from '@tanstack/react-router'
import * as api from '@/lib/api'
import * as auth from '@/lib/api/auth'
import { rememberIdentityMode } from '@/lib/api/identityMode'
import type { PackageImportList, PackageImportPreview, PackageImportResult, PackageImportUndoResult, PackageItemRow, ReAuthResponse, Workspace } from '@/lib/api/generated/openapi-types'
import { listPackageImports, undoPackageImport } from '@/lib/api/packages'
import { EarlierImportsBox } from '../EarlierImportsBox'
import { ImportConfirmStep } from '../ImportConfirmStep'
import { ImportFileStep } from '../ImportFileStep'
import { ExportReviewStep } from '../ExportReviewStep'
import { ImportWizard } from '../ImportWizard'
import { ImportResultWithUndo } from '../ImportResultUndo'
import { clearImportRecord, writeImportRecord } from '../importRecord'

type Mode = 'new' | 'replace' | 'merge'
// not-wire-format: observations at the test's fetch boundary, not API payloads.
type SentRequest = { path: string; method: string; headers: Headers; body: BodyInit | null }

const STAGING_ID = 'no-reauth-import'
const IMPORT_PATH = `/api/v1/packages/import/${STAGING_ID}`
const NOW = new Date()
// CA 64 keeps the existing Undo window; these dates keep the fixture inside it.
const UNDO_UNTIL = new Date(NOW.getTime() + 7 * 24 * 60 * 60_000).toISOString()
const DIGESTS = { new: 'a'.repeat(64), replace: 'b'.repeat(64), merge: 'c'.repeat(64) }
const WORKSPACE = {
  revision: 'd'.repeat(64), id: 'ws-no-reauth', name: 'Main workspace',
  status: 'active', pinned: false, pin_order: 0, task_count: 0, is_default: true,
  created_at: NOW.toISOString(), updated_at: NOW.toISOString(),
} satisfies Workspace

function skill(action: PackageItemRow['action']): PackageItemRow {
  return {
    ref: 'skill:notes', kind: 'skill', kind_label: 'Skills', source_id: 'notes',
    name: 'Notes', action,
    ...(action === 'replace' || action === 'merge' ? { target_id: 'notes-existing', target_name: 'Notes' } : {}),
  }
}

function preview(mode: Mode): PackageImportPreview {
  return {
    staging_id: STAGING_ID,
    // PackageImportPreview: ready uploads last 30 minutes.
    expires_at: new Date(NOW.getTime() + 30 * 60_000).toISOString(),
    manifest: {
      format: 'omnpkg', format_version: 3, scope: 'pick',
      elements: [{ type: 'skill', schema: 1, source_id: 'notes', ref: 'skill:notes', name: 'Notes', files: [] }],
      counts: { skill: 1 }, files: {}, source_build: 'v0.1.1',
      created_at: NOW.toISOString(), includes_sessions: false, needs_secrets: [],
    },
    will_add: [], skipped_elements: [], warnings: [], needs_secrets: [],
    mode, plan_digest: DIGESTS[mode], items: [skill(mode === 'new' ? 'add' : mode)],
  }
}

function imported(mode: Mode): PackageImportResult {
  return {
    mode, created: [], warnings: [], needs_secrets: [], activation: 'active',
    undo_until: UNDO_UNTIL, items: [skill(mode === 'new' ? 'add' : mode)],
  }
}

const UNDONE = {
  staging_id: STAGING_ID, removed_items: [skill('restore')], kept_items: [],
} satisfies PackageImportUndoResult

function json(body: unknown): Response {
  return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
}

function heldAnswer() {
  let resolve!: (answer: Response) => void
  const promise = new Promise<Response>((complete) => { resolve = complete })
  return { promise, resolve }
}

function network(reply: (request: SentRequest) => Response | Promise<Response>): SentRequest[] {
  const sent: SentRequest[] = []
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const request = input instanceof Request ? input : undefined
    const url = new URL(request?.url ?? String(input), window.location.href)
    const observed: SentRequest = {
      path: url.pathname + url.search,
      method: init?.method ?? request?.method ?? 'GET',
      headers: new Headers(init?.headers ?? request?.headers),
      body: init?.body ?? (request ? await request.text() : null),
    }
    sent.push(observed)
    return reply(observed)
  })
  return sent
}

function watchReauth() {
  return { barrel: vi.spyOn(api, 'reAuth'), source: vi.spyOn(auth, 'reAuth') }
}

let reauth: ReturnType<typeof watchReauth>
let queryClient: QueryClient | undefined

function expectNoPassword() {
  expect(
    document.querySelectorAll('input[type="password"], input[autocomplete="current-password"], [data-testid="reauth-password-input"]'),
    'CA55/64: no password field, including hidden fields or portalled dialogs',
  ).toHaveLength(0)
  expect(screen.queryAllByLabelText(/password/i, { selector: 'input' }), 'CA55/64: no password-labelled input').toHaveLength(0)
}

function expectNoReauthCalls() {
  expect(reauth.barrel, 'CA55/64: reAuth API export is never called').toHaveBeenCalledTimes(0)
  expect(reauth.source, 'CA55/64: reAuth source export is never called').toHaveBeenCalledTimes(0)
}

function expectNoReauthHeader(sent: SentRequest[]) {
  expect(sent.length, 'positive control: real requests reached fetch').toBeGreaterThan(0)
  for (const request of sent) {
    expect(request.headers.get('X-Reauth-Token'), `CA64: no X-Reauth-Token on ${request.method} ${request.path}`).toBeNull()
  }
}

function expectNoPasswordOrReauth() {
  expectNoPassword()
  expectNoReauthCalls()
}

async function show(children: ReactNode, path = '/') {
  queryClient = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 }, mutations: { retry: false } } })
  const root = createRootRoute({ component: Outlet })
  const route = createRoute({ getParentRoute: () => root, path, component: () => children })
  const router = createRouter({ routeTree: root.addChildren([route]), history: createMemoryHistory({ initialEntries: [path] }), defaultPendingMinMs: 0 })
  await act(async () => { await router.load() })
  render(<QueryClientProvider client={queryClient}><RouterProvider router={router} /></QueryClientProvider>)
}

beforeEach(() => {
  rememberIdentityMode('local')
  document.cookie = 'csrf=author-b-no-reauth; path=/'
  clearImportRecord()
  reauth = watchReauth()
})

afterEach(() => {
  cleanup()
  queryClient?.clear()
  queryClient = undefined
  vi.restoreAllMocks()
  clearImportRecord()
  rememberIdentityMode(undefined)
  document.cookie = 'csrf=; max-age=0; path=/'
})

describe('Import never asks for a password or calls reAuth', () => {
  // Oracle: CA 55, 64/64a; retirement cases 1, 3–5. The same invariant
  // applies separately to Replace and Merge, not only to Add as new.
  it.each(['replace', 'merge'] as const)('[CA55/64] %s completes once without a password, reAuth or X-Reauth-Token', async (mode) => {
    const answer = heldAnswer()
    const expected = imported(mode)
    const sent = network((request) => {
      if (request.path === '/api/v1/workspaces?status=active') return json([WORKSPACE])
      if (request.path === `${IMPORT_PATH}/preview`) return json(preview(mode))
      if (request.path === `${IMPORT_PATH}/apply`) return answer.promise
      throw new Error(`Unexpected request: ${request.method} ${request.path}`)
    })
    const onApplied = vi.fn()
    writeImportRecord({ staging_id: STAGING_ID, phase: 'previewed' })
    await show(<ImportConfirmStep stagingId={STAGING_ID} preview={preview('new')} onApplied={onApplied} onBack={vi.fn()} />)
    fireEvent.click(await screen.findByRole('radio', { name: mode === 'replace' ? /Replace/ : /Merge/ }))
    // Oracle: wireframe v2.6 Confirmation, 6f9979c51 and lead's 5 Dec label
    // ruling: this one-item Replace is "Replace 1"; Merge keeps "Import".
    const applyButtonName = mode === 'replace' ? 'Replace 1' : 'Import'
    await waitFor(() => expect(screen.getByRole('button', { name: applyButtonName })).toBeEnabled())
    expectNoPasswordOrReauth()
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(screen.queryByRole('alertdialog')).toBeNull()
    expect(onApplied).toHaveBeenCalledTimes(0)
    expect(sent.filter((request) => request.path.endsWith('/apply'))).toHaveLength(0)

    fireEvent.click(screen.getByRole('button', { name: applyButtonName }))
    await waitFor(() => expect(sent.filter((request) => request.path.endsWith('/apply'))).toHaveLength(1))
    expectNoPasswordOrReauth()
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(screen.queryByRole('alertdialog')).toBeNull()
    expect(onApplied).toHaveBeenCalledTimes(0)
    expectNoReauthHeader(sent)

    await act(async () => { answer.resolve(json(expected)) })
    await waitFor(() => expect(onApplied.mock.calls).toEqual([[expected, WORKSPACE.name]]))
    expectNoPasswordOrReauth()
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(screen.queryByRole('alertdialog')).toBeNull()
    expect(sent.map(({ method, path }) => [method, path]).sort()).toEqual([
      ['GET', '/api/v1/workspaces?status=active'],
      ['POST', `${IMPORT_PATH}/apply`],
      ['POST', `${IMPORT_PATH}/preview`],
    ].sort())
    expect(sent.filter((request) => request.path.endsWith('/preview')).map(({ body }) => JSON.parse(String(body)))).toEqual([{ mode }])
    expect(sent.filter((request) => request.path.endsWith('/apply')).map(({ body }) => JSON.parse(String(body)))).toEqual([
      { mode, workspace_id: WORKSPACE.id, plan_digest: DIGESTS[mode] },
    ])
    expectNoReauthHeader(sent)
  })

  // Oracle: CA 55, 64/64a; retirement cases 1 and 3. Undo's ordinary
  // confirmation is allowed, but must never become a password confirmation.
  it('[CA55/64] Undo from Result completes once with no password, reAuth or X-Reauth-Token', async () => {
    const answer = heldAnswer()
    const sent = network((request) => {
      if (request.path === `${IMPORT_PATH}/undo`) return answer.promise
      throw new Error(`Unexpected request: ${request.method} ${request.path}`)
    })
    const onUndone = vi.fn()
    await show(
      <ImportResultWithUndo result={imported('replace')} stagingId={STAGING_ID} workspaceName={WORKSPACE.name}
        onOpenTeam={vi.fn()} onImportAnother={vi.fn()} onOpenChat={vi.fn()} onStartOver={vi.fn()} onUndone={onUndone} />,
    )
    fireEvent.click(await screen.findByRole('button', { name: 'Undo this import' }))
    const confirm = await screen.findByRole('alertdialog', { name: 'Undo this import?' })
    expectNoPasswordOrReauth()
    expect(sent).toHaveLength(0)
    fireEvent.click(within(confirm).getByRole('button', { name: 'Undo 1 item' }))
    await waitFor(() => expect(sent).toHaveLength(1))
    expectNoPasswordOrReauth()
    expect(onUndone).toHaveBeenCalledTimes(0)
    expectNoReauthHeader(sent)

    await act(async () => { answer.resolve(json(UNDONE)) })
    expect(await screen.findByRole('heading', { name: 'Import undone' })).toBeInTheDocument()
    expect(onUndone.mock.calls).toEqual([[]])
    expectNoPasswordOrReauth()
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(screen.queryByRole('alertdialog')).toBeNull()
    expect(sent.map(({ method, path, body }) => [method, path, body])).toEqual([['POST', `${IMPORT_PATH}/undo`, null]])
    expectNoReauthHeader(sent)
  })

  // Oracle: CA 55, 64/64a; retirement cases 1 and 3 also name this second
  // Undo entry. Pass the real list/undo request functions, not fake props.
  it('[CA55/64] Undo from Earlier imports completes once with no password, reAuth or X-Reauth-Token', async () => {
    const answer = heldAnswer()
    let completed = false
    const sent = network((request) => {
      if (request.path === '/api/v1/packages/imports') {
        return json({ imports: [{ id: STAGING_ID, imported_at: NOW.toISOString(), undo_until: UNDO_UNTIL, state: completed ? 'undone' : 'committed', counts: { skill: 1 } }] } satisfies PackageImportList)
      }
      if (request.path === `${IMPORT_PATH}/undo`) return answer.promise
      throw new Error(`Unexpected request: ${request.method} ${request.path}`)
    })
    const onUndone = vi.fn()
    await show(<EarlierImportsBox listImports={listPackageImports} undoImport={undoPackageImport} onUndone={onUndone} now={() => NOW} />)
    fireEvent.click(await screen.findByRole('button', { name: 'Undo this import' }))
    const confirm = await screen.findByRole('alertdialog', { name: 'Undo this import?' })
    expectNoPasswordOrReauth()
    expect(sent.map(({ method, path }) => [method, path])).toEqual([['GET', '/api/v1/packages/imports']])
    fireEvent.click(within(confirm).getByRole('button', { name: 'Undo 1 item' }))
    await waitFor(() => expect(sent.filter((request) => request.path.endsWith('/undo'))).toHaveLength(1))
    expectNoPasswordOrReauth()
    expect(onUndone).toHaveBeenCalledTimes(0)
    expectNoReauthHeader(sent)

    completed = true
    await act(async () => { answer.resolve(json(UNDONE)) })
    await waitFor(() => expect(onUndone.mock.calls).toEqual([[UNDONE]]))
    expect(await screen.findByText('This import was undone.')).toBeInTheDocument()
    expectNoPasswordOrReauth()
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(screen.queryByRole('alertdialog')).toBeNull()
    expect(sent.map(({ method, path }) => [method, path])).toEqual([
      ['GET', '/api/v1/packages/imports'], ['POST', `${IMPORT_PATH}/undo`], ['GET', '/api/v1/packages/imports'],
    ])
    expect(sent.filter((request) => request.path.endsWith('/undo')).map(({ body }) => body)).toEqual([null])
    expectNoReauthHeader(sent)
  })

  // Oracle instrument control only, not a product workflow: CA 55/64's
  // zero-call/no-field/no-header assertions must reject deliberate violations.
  // No production source mutation and no scenario's spy history is cleared.
  it('[CA55/64 instrument] guards detect real reAuth calls, a hidden password field and a mixed-case token header', async () => {
    const token = { verified: true, token: 'instrument-only', expires_in: 300 } satisfies ReAuthResponse
    const sent = network((request) => {
      if (request.path === '/api/v1/auth/reauth') return json(token)
      throw new Error(`Unexpected request: ${request.method} ${request.path}`)
    })
    await api.reAuth('instrument-only')
    await auth.reAuth('instrument-only')
    expect(reauth.barrel).toHaveBeenCalledWith('instrument-only')
    expect(reauth.source).toHaveBeenCalledWith('instrument-only')
    expect(sent.map(({ method, path }) => [method, path])).toEqual([
      ['POST', '/api/v1/auth/reauth'], ['POST', '/api/v1/auth/reauth'],
    ])
    expect(() => expectNoReauthCalls()).toThrow(/CA55\/64: reAuth API export is never called/)

    const password = document.createElement('input')
    password.type = 'password'
    password.hidden = true
    document.body.appendChild(password)
    expect(() => expectNoPassword()).toThrow(/CA55\/64: no password field/)
    password.remove()
    expectNoPassword()

    expect(() => expectNoReauthHeader([{
      path: `${IMPORT_PATH}/apply`, method: 'POST', body: null,
      headers: new Headers({ 'x-ReAuTh-ToKeN': 'instrument-only' }),
    }])).toThrow(/CA64: no X-Reauth-Token/)
  })
})

// Oracle: CA 81 addendum, coordination commit 5d1be131, plus
// export-import-b1-spec.md FR-029 / UI text map and FR-024 / FR-025a
// (R2-MIN-001): an unknown apply answer shows the server error, is never
// replayed, and keeps apply_sent. 403 reauth_required is the example, not a
// special password workflow. This supersedes the apply-side OPEN comment
// above without changing any baseline line. The injected Undo outcome stays
// OPEN: the addendum does not prescribe that screen's outcome/state.
it('[CA81 addendum/FR-029] unknown-code apply answer (403 reauth_required) shows server text without reauth or retry and keeps apply_sent', async () => {
  const { readImportRecord } = await import('../importRecord')
  const answer = heldAnswer()
  // Deliberately neutral and unique: FR-029 requires the response's exact
  // error value, not any local password/refusal message.
  const serverError = 'The import could not be completed. Reference: server-canary-81.'
  let phaseAtDispatch: string | undefined
  const sent = network((request) => {
    if (request.path === '/api/v1/workspaces?status=active') return json([WORKSPACE])
    if (request.path === `${IMPORT_PATH}/preview`) return json(preview('replace'))
    if (request.path === `${IMPORT_PATH}/apply`) {
      phaseAtDispatch = readImportRecord()?.phase
      return answer.promise
    }
    throw new Error(`Unexpected request: ${request.method} ${request.path}`)
  })
  const applyPosts = () => sent.filter(({ method, path }) => method === 'POST' && path === `${IMPORT_PATH}/apply`)
  const onApplied = vi.fn()
  writeImportRecord({ staging_id: STAGING_ID, phase: 'previewed' })
  await show(<ImportConfirmStep stagingId={STAGING_ID} preview={preview('new')} onApplied={onApplied} onBack={vi.fn()} />)
  fireEvent.click(await screen.findByRole('radio', { name: /Replace/ }))
  // Oracle: wireframe v2.6 Confirmation, 6f9979c51 and lead's 5 Dec label
  // ruling: the single replaced fixture item makes the exact name "Replace 1".
  await waitFor(() => expect(screen.getByRole('button', { name: 'Replace 1' })).toBeEnabled())
  expect(screen.queryByText(serverError)).toBeNull()
  expect(applyPosts()).toHaveLength(0)
  expect(readImportRecord()?.phase, 'positive control: a real previewed record exists').toBe('previewed')
  expectNoPasswordOrReauth()

  fireEvent.click(screen.getByRole('button', { name: 'Replace 1' }))
  await waitFor(() => expect(applyPosts()).toHaveLength(1))
  expect(phaseAtDispatch, 'FR-025a: apply_sent is recorded before the POST leaves').toBe('apply_sent')
  expect(readImportRecord()?.phase).toBe('apply_sent')
  expect(applyPosts().map(({ body }) => JSON.parse(String(body)))).toEqual([
    { mode: 'replace', workspace_id: WORKSPACE.id, plan_digest: DIGESTS.replace },
  ])
  expect(onApplied).toHaveBeenCalledTimes(0)
  expectNoPasswordOrReauth()
  expect(screen.queryByRole('dialog')).toBeNull()
  expect(screen.queryByRole('alertdialog')).toBeNull()
  expectNoReauthHeader(sent)

  await act(async () => {
    answer.resolve(new Response(JSON.stringify({ code: 'reauth_required', error: serverError }), {
      status: 403, headers: { 'Content-Type': 'application/json' },
    }))
  })
  // The exact server canary and retained record are the settlement oracle;
  // the existing Replace warning cannot satisfy this positive control.
  await waitFor(() => expect({
    errorText: screen.queryByText(serverError, { exact: true })?.textContent ?? null,
    reauthText: screen.queryAllByText(/password|re[\s-]?auth|type it again/i).map((node) => node.textContent),
    dialogs: screen.queryAllByRole('dialog').length,
    alertdialogs: screen.queryAllByRole('alertdialog').length,
    passwordFields: document.querySelectorAll('input[type="password"], input[autocomplete="current-password"], [data-testid="reauth-password-input"]').length,
    reAuthCalls: [reauth.barrel.mock.calls.length, reauth.source.mock.calls.length],
    applyPosts: applyPosts().length,
    recordPhase: readImportRecord()?.phase,
  }, 'CA81/FR-029: unknown code shows the server text without reauth/replay and preserves apply_sent').toEqual({
    errorText: serverError, reauthText: [], dialogs: 0, alertdialogs: 0,
    passwordFields: 0, reAuthCalls: [0, 0], applyPosts: 1, recordPhase: 'apply_sent',
  }))
  expect(screen.getByText(serverError, { exact: true })).toBeVisible()
  expect(screen.getByText(serverError, { exact: true }).closest('[role="alert"]'), 'FR-028: the displayed error is an alert').not.toBeNull()
  expectNoPasswordOrReauth()
  expect(onApplied).toHaveBeenCalledTimes(0)
  expectNoReauthHeader(sent)
})

// CA150 Q-B1: separate body/detail slots of the existing alert, not a second
// alert, a single concatenated paragraph, or a new message component. The
// existing kit exposes callout-title / callout-description, not CSS-dependent selectors.
function expectTwoLineAnswer(body: string, detail: string) {
  const bodyNode = screen.getByText(body, { exact: true })
  const alert = bodyNode.closest<HTMLElement>('[role="alert"]')
  expect(alert, 'CA150: the first line belongs to the existing alert').not.toBeNull()
  expect(alert).toHaveAttribute('data-slot', 'callout')
  const detailNode = within(alert!).getByText(detail, { exact: true })
  const slot = '[data-slot="callout-title"], [data-slot="callout-description"]'
  const bodySlot = bodyNode.closest(slot)
  const detailSlot = detailNode.closest(slot)
  expect(bodySlot, 'CA150: body has its own existing text slot').not.toBeNull()
  expect(detailSlot, 'CA150: detail has its own existing text slot').not.toBeNull()
  expect(bodySlot).not.toBe(detailSlot)
  expect(bodySlot?.textContent).toBe(body)
  expect(detailSlot?.textContent).toBe(detail)
  expect(alert?.textContent, 'CA150: exactly the body then detail, without a third sentence').toBe(body + detail)
  expect(bodyNode).toBeVisible()
  expect(detailNode).toBeVisible()
  expect(within(alert!).queryAllByRole('alert'), 'CA150: no nested new alert').toHaveLength(0)
}

// Traces to: /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md lines 561–563, 582–587, 634–639, 701–703.
// Founder Q1 A: /workspace/omnipus-coordination/decisions/2026-12-06-founder-1094-wording-q1-q2.md line 6.
// BDD: Given an unknown-code answer without text, When Import answers,
// Then the two lines precede the unchanged warning; apply_sent stays and nothing is replayed.
it.each([
  [403, 'Status 403.'],
  [503, 'Status 503.'],
  [418, 'Status 418.'],
] as const)('[CA150 Import] an unknown-code %i with no error text keeps apply_sent and shows the two lines then the outcome-unknown warning without reauth or replay', async (status, statusLine) => {
  const { readImportRecord } = await import('../importRecord')
  const firstSentence = 'The answer did not say what went wrong.'
  const secondSentence = 'The import may have finished: check the workspace Team before importing again.'
  const answer = heldAnswer()
  let phaseAtDispatch: string | undefined
  const sent = network((request) => {
    if (request.path === '/api/v1/workspaces?status=active') return json([WORKSPACE])
    if (request.method === 'POST' && request.path === `${IMPORT_PATH}/apply`) {
      phaseAtDispatch = readImportRecord()?.phase
      return answer.promise
    }
    // A readback that gives no outcome must not turn this answer into a result.
    if (request.method === 'GET' && request.path === IMPORT_PATH) return new Response(null, { status: 503 })
    throw new Error(`Unexpected request: ${request.method} ${request.path}`)
  })
  const applyPosts = () => sent.filter(({ method, path }) => method === 'POST' && path === `${IMPORT_PATH}/apply`)
  const onApplied = vi.fn()
  writeImportRecord({ staging_id: STAGING_ID, phase: 'previewed' })
  await show(<ImportConfirmStep stagingId={STAGING_ID} preview={preview('new')} onApplied={onApplied} onBack={vi.fn()} />)
  await waitFor(() => expect(screen.getByRole('button', { name: 'Import' })).toBeEnabled())
  expect(applyPosts()).toHaveLength(0)
  expect(readImportRecord()?.phase, 'positive control: a real previewed record exists').toBe('previewed')
  expectNoPasswordOrReauth()

  fireEvent.click(screen.getByRole('button', { name: 'Import' }))
  await waitFor(() => expect(applyPosts()).toHaveLength(1))
  expect(phaseAtDispatch, 'FR-025a: apply_sent is recorded before the POST leaves').toBe('apply_sent')
  expect(applyPosts().map(({ body }) => JSON.parse(String(body)))).toEqual([
    { mode: 'new', workspace_id: WORKSPACE.id, plan_digest: DIGESTS.new },
  ])
  expectNoPasswordOrReauth()
  expectNoReauthHeader(sent)

  await act(async () => { answer.resolve(new Response(JSON.stringify({ code: 'not_a_known_code' }), { status, headers: { 'Content-Type': 'application/json' } })) })
  await waitFor(() => expect(screen.queryByText(firstSentence, { exact: true })?.textContent ?? null,
    'CA150: Import shows the approved first sentence in its body slot').toBe(firstSentence))
  expectTwoLineAnswer(firstSentence, statusLine)
  const text = document.body.textContent ?? ''
  expect(text, 'CA128: the outcome warning is unchanged').toContain(secondSentence)
  expect(text.indexOf(secondSentence), 'CA150: both lines precede the unchanged outcome warning').toBeGreaterThan(text.indexOf(statusLine))
  expect(text).not.toContain('Omnipus answered with an error it did not explain')
  expect(text).not.toContain('The connection dropped before Omnipus answered')
  expect(text).not.toMatch(/password|re[\s-]?auth|type it again/i)
  expect(screen.getByRole('button', { name: 'Open Team' })).toBeVisible()
  expect(screen.getByRole('button', { name: 'Start over' })).toBeVisible()
  expect(screen.queryByRole('button', { name: 'Import' })).toBeNull()
  expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull()
  expect(screen.queryByRole('button', { name: 'Cancel' })).toBeNull()
  expect(screen.queryByRole('dialog')).toBeNull()
  expect(screen.queryByRole('alertdialog')).toBeNull()
  expect(readImportRecord()?.phase, 'CA128: an unknown answer cannot reset the record').toBe('apply_sent')
  expect(onApplied).toHaveBeenCalledTimes(0)
  expect(applyPosts(), 'CA128: exactly one apply, never automatically re-sent').toHaveLength(1)
  expect(sent.filter(({ method }) => method !== 'GET').map(({ method, path }) => [method, path])).toEqual([
    ['POST', `${IMPORT_PATH}/apply`],
  ])
  expectNoPasswordOrReauth()
  expectNoReauthHeader(sent)
})

// Traces to: /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md lines 582–587, 637, 701–703.
// Founder Q2 A: /workspace/omnipus-coordination/decisions/2026-12-06-founder-1094-wording-q1-q2.md line 7.
// BDD: Given an unknown-code upload answer with empty text, When it arrives,
// Then the same alert has the approved body, file-choice sentence and detail, with no expiry note.
it.each([
  [503, 'Status 503.'],
  [403, 'Status 403.'],
  [418, 'Status 418.'],
] as const)('[CA150 Upload] an unknown-code %i with empty error text shows the file-choice body and status detail, with no import-outcome claim', async (status, statusLine) => {
  const { readImportRecord } = await import('../importRecord')
  const firstSentence = 'The answer did not say what went wrong. Choose the file again.'
  const answer = heldAnswer()
  const sent = network((request) => {
    if (request.method === 'POST' && request.path === '/api/v1/packages/import') return answer.promise
    throw new Error(`Unexpected request: ${request.method} ${request.path}`)
  })
  const onUploaded = vi.fn()
  await show(<ImportFileStep onUploaded={onUploaded} />)
  const input = document.querySelector<HTMLInputElement>('input[type="file"]')
  expect(input, 'positive control: the real File step renders its input before dispatch').not.toBeNull()
  const file = new File(['bundle-fixture'], 'unknown-answer.omnpkg', { type: 'application/octet-stream' })
  expect(sent).toHaveLength(0)
  expectNoPasswordOrReauth()

  await act(async () => { fireEvent.change(input!, { target: { files: [file] } }) })
  await waitFor(() => expect(sent.map(({ method, path }) => [method, path])).toEqual([
    ['POST', '/api/v1/packages/import'],
  ]))
  expectNoPasswordOrReauth()
  expect(onUploaded).toHaveBeenCalledTimes(0)

  await act(async () => { answer.resolve(new Response(JSON.stringify({ code: 'not_a_known_code', error: '' }), { status, headers: { 'Content-Type': 'application/json' } })) })
  await waitFor(() => expect(screen.queryByRole('alert')?.textContent ?? null, 'CA150: upload shows exactly the approved body and actual status detail').toBe(firstSentence + statusLine))
  expectTwoLineAnswer(firstSentence, statusLine)
  expect(screen.getByRole('alert')).toBeVisible()
  expect(screen.queryAllByRole('alert')).toHaveLength(1)
  expect(document.body.textContent).not.toContain('30 minutes')
  expect(document.body.textContent).not.toContain('Omnipus answered with an error it did not explain')
  expect(document.body.textContent).not.toContain('The import may have finished')
  expect(document.body.textContent).not.toContain('The connection dropped before Omnipus answered')
  expect(screen.queryByRole('button', { name: 'Open Team' })).toBeNull()
  expect(screen.queryByRole('button', { name: 'Start over' })).toBeNull()
  expect(screen.getByRole('button', { name: 'Choose a bundle file' })).toBeEnabled()
  expect(readImportRecord()).toBeNull()
  expect(onUploaded).toHaveBeenCalledTimes(0)
  expect(sent.map(({ method, path }) => [method, path]), 'CA128: the upload is sent once, not retried').toEqual([
    ['POST', '/api/v1/packages/import'],
  ])
  expectNoPasswordOrReauth()
  expectNoReauthHeader(sent)
})

// Traces to: /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md lines 637–639, 701–703.
// BDD: Given an unknown-code Review answer with empty text, When it is read,
// Then the alert contains only the approved first sentence and actual status detail.
it.each([
  [403, 'Status 403.'],
  [503, 'Status 503.'],
  [418, 'Status 418.'],
] as const)('[CA150 Review] unknown-code %i shows exactly two lines without a next step or outcome claim', async (status, statusLine) => {
  const answer = heldAnswer()
  const path = '/api/v1/packages/export/plan/wording-review'
  const sent = network((request) => {
    if (request.method === 'GET' && request.path === path) return answer.promise
    throw new Error(`Unexpected request: ${request.method} ${request.path}`)
  })
  const onExpired = vi.fn()
  const onDownload = vi.fn()
  await show(<ExportReviewStep planId="wording-review" onBack={vi.fn()} onDownload={onDownload} onExpired={onExpired} />)
  await waitFor(() => expect(sent.map(({ method, path }) => [method, path])).toEqual([['GET', path]]))
  expect(screen.queryAllByRole('alert')).toHaveLength(0)

  await act(async () => { answer.resolve(new Response(JSON.stringify({ code: 'not_a_known_code', error: '' }), { status, headers: { 'Content-Type': 'application/json' } })) })
  await waitFor(() => expect(screen.queryByRole('alert')?.textContent ?? null,
    'CA150/128: a Review error is never empty, generic, or an invented outcome').toBe('The answer did not say what went wrong.' + statusLine))
  expectTwoLineAnswer('The answer did not say what went wrong.', statusLine)
  expect(screen.getAllByRole('alert')).toHaveLength(1)
  expect(onExpired).toHaveBeenCalledTimes(0)
  expect(onDownload).toHaveBeenCalledTimes(0)
  expect(sent.map(({ method, path }) => [method, path])).toEqual([['GET', path]])
})

// Real upload -> Preview -> deliberate Cancel. Only fetch is faked, never
// sendCancel, its decoder or the wizard's uncertain/unknown-code branch.
async function cancelWithAnswer(answer: Response | Promise<Response>) {
  const sent = network((request) => {
    if (request.method === 'GET' && request.path === '/api/v1/packages/imports') return json({ imports: [] })
    if (request.method === 'POST' && request.path === '/api/v1/packages/import') return json(preview('new'))
    if (request.method === 'DELETE' && request.path === IMPORT_PATH) return answer
    throw new Error(`Unexpected request: ${request.method} ${request.path}`)
  })
  await show(<ImportWizard search={{ wizard: 'import', step: 'file' }} />, '/export-import')
  const input = document.querySelector<HTMLInputElement>('input[type="file"]')
  expect(input, 'positive control: reach Cancel through the real file picker').not.toBeNull()
  await act(async () => { fireEvent.change(input!, { target: { files: [new File(['bundle-fixture'], 'cancel-wording.omnpkg')] } }) })
  expect(await screen.findByText('Notes', { exact: true })).toBeVisible()
  fireEvent.click(await screen.findByRole('button', { name: 'Cancel' }))
  await waitFor(() => expect(sent.filter(({ method, path }) => method === 'DELETE' && path === IMPORT_PATH)).toHaveLength(1))
  return sent
}

// Traces to: /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md lines 561–563, 637–639, 701–703.
// BDD: Given an unknown-code Cancel answer with empty text, When Cancel answers,
// Then show only the two approved lines, never the Uncertain outcome claim or an empty message.
it.each([
  [403, 'Status 403.'],
  [503, 'Status 503.'],
  [418, 'Status 418.'],
] as const)('[CA150 Cancel] unknown-code %i shows exactly two lines without a next step or outcome claim', async (status, statusLine) => {
  const answer = heldAnswer()
  const sent = await cancelWithAnswer(answer.promise)
  await act(async () => { answer.resolve(new Response(JSON.stringify({ code: 'not_a_known_code', error: '' }), { status, headers: { 'Content-Type': 'application/json' } })) })
  await waitFor(() => expect(screen.queryByRole('alert')?.textContent ?? null,
    'CA150/128: a coded Cancel answer does not justify the Uncertain outcome claim').toBe('The answer did not say what went wrong.' + statusLine))
  expectTwoLineAnswer('The answer did not say what went wrong.', statusLine)
  expect(screen.getAllByRole('alert')).toHaveLength(1)
  expect(document.body.textContent).not.toContain('It may have been imported')
  expect(document.body.textContent).not.toContain('Choose the file again.')
  expect(document.body.textContent).not.toContain('The import may have finished')
  expect(sent.filter(({ method }) => method !== 'GET').map(({ method, path }) => [method, path])).toEqual([
    ['POST', '/api/v1/packages/import'], ['DELETE', IMPORT_PATH],
  ])
  expectNoPasswordOrReauth()
  expectNoReauthHeader(sent)
})

// Ruling 132 names all four uncoded answer classes; identical status 503
// deliberately appears both here and in the coded cases above.
const NO_CODE_ANSWERS = [
  { name: 'proxy 502', status: 502, body: '<html>Bad Gateway</html>' },
  { name: 'proxy 503', status: 503, body: '<html>Service Unavailable</html>' },
  { name: 'proxy 504', status: 504, body: '' },
  { name: 'uncoded bypass 503', status: 503, body: JSON.stringify({ error: 'Endpoint unavailable in dev mode bypass.' }) },
] as const

// Traces to: /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md lines 582–587, 637, 703.
// Traces to: /workspace/wt/a-1094-authorWording/docs/internal/specs/export-import-b1-spec.md lines 250, 423, 632; scenario line 1019.
// BDD: Given an uncoded proxy/bypass answer, When Import answers,
// Then the original Unknown text, no resend, and apply_sent remain; CA150 is NOT selected.
it.each(NO_CODE_ANSWERS)('[CA132 Import] $name keeps the spec Unknown text, not the new wording', async ({ status, body }) => {
  const { readImportRecord } = await import('../importRecord')
  const sent = network((request) => {
    if (request.path === '/api/v1/workspaces?status=active') return json([WORKSPACE])
    if (request.method === 'POST' && request.path === `${IMPORT_PATH}/apply`) return new Response(body, { status })
    if (request.method === 'GET' && request.path === IMPORT_PATH) return new Response(null, { status: 503 })
    throw new Error(`Unexpected request: ${request.method} ${request.path}`)
  })
  const onApplied = vi.fn()
  writeImportRecord({ staging_id: STAGING_ID, phase: 'previewed' })
  await show(<ImportConfirmStep stagingId={STAGING_ID} preview={preview('new')} onApplied={onApplied} onBack={vi.fn()} />)
  await waitFor(() => expect(screen.getByRole('button', { name: 'Import' })).toBeEnabled())
  fireEvent.click(screen.getByRole('button', { name: 'Import' }))
  const expected = 'The connection dropped before Omnipus answered. The import may have finished: check the workspace Team before importing again.'
  expect(await screen.findByText(expected, { exact: true }), 'CA132: the original spec text is not replaced for a no-code answer').toBeVisible()
  expect(document.body.textContent).not.toContain('The answer did not say what went wrong.')
  expect(document.body.textContent).not.toContain('Status ')
  expect(screen.getByRole('button', { name: 'Open Team' })).toBeVisible()
  expect(screen.getByRole('button', { name: 'Start over' })).toBeVisible()
  expect(screen.queryByRole('button', { name: 'Import' })).toBeNull()
  expect(readImportRecord()?.phase).toBe('apply_sent')
  expect(onApplied).toHaveBeenCalledTimes(0)
  expect(sent.filter(({ method }) => method !== 'GET').map(({ method, path }) => [method, path])).toEqual([
    ['POST', `${IMPORT_PATH}/apply`],
  ])
})

// Traces to: /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md lines 582–587, 637, 703.
// Traces to: /workspace/wt/a-1094-authorWording/docs/internal/specs/export-import-b1-spec.md lines 252, 616; scenario line 1039.
// BDD: Given an uncoded proxy/bypass answer, When Upload answers,
// Then the original did-not-confirm text including the 30-minute note remains, never CA150.
it.each(NO_CODE_ANSWERS)('[CA132 Upload] $name keeps the spec upload text and 30-minute note', async ({ status, body }) => {
  const { readImportRecord } = await import('../importRecord')
  const sent = network((request) => {
    if (request.method === 'POST' && request.path === '/api/v1/packages/import') return new Response(body, { status })
    throw new Error(`Unexpected request: ${request.method} ${request.path}`)
  })
  const onUploaded = vi.fn()
  await show(<ImportFileStep onUploaded={onUploaded} />)
  const input = document.querySelector<HTMLInputElement>('input[type="file"]')
  expect(input).not.toBeNull()
  await act(async () => { fireEvent.change(input!, { target: { files: [new File(['fixture'], 'uncoded.omnpkg')] } }) })
  const expected = 'Omnipus did not confirm the upload. Choose the file again. If the upload did arrive, it can no longer be used after 30 minutes, and Omnipus will try to remove its temporary files at a later upload.'
  await waitFor(() => expect(screen.queryByRole('alert')?.textContent ?? null).toBe(expected))
  expect(screen.getAllByRole('alert')).toHaveLength(1)
  expect(screen.getByRole('alert')).toBeVisible()
  expect(document.body.textContent).not.toContain('The answer did not say what went wrong.')
  expect(document.body.textContent).not.toContain('Status ')
  expect(screen.getByRole('button', { name: 'Choose a bundle file' })).toBeEnabled()
  expect(onUploaded).toHaveBeenCalledTimes(0)
  expect(readImportRecord()).toBeNull()
  expect(sent.map(({ method, path }) => [method, path])).toEqual([['POST', '/api/v1/packages/import']])
})

// Traces to: /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md lines 582–587, 637, 703.
// Traces to: /workspace/wt/a-1094-authorWording/docs/internal/specs/export-import-b1-spec.md lines 417, 633.
// BDD: Given an uncoded Review answer, When the review cannot be read,
// Then its original read-failed message remains instead of the coded-answer fallback.
it.each(NO_CODE_ANSWERS)('[CA132 Review] $name keeps the read-failed text, not the new wording', async ({ status, body }) => {
  const path = '/api/v1/packages/export/plan/uncoded-review'
  const sent = network((request) => {
    if (request.method === 'GET' && request.path === path) return new Response(body, { status })
    throw new Error(`Unexpected request: ${request.method} ${request.path}`)
  })
  const onExpired = vi.fn()
  const onDownload = vi.fn()
  await show(<ExportReviewStep planId="uncoded-review" onBack={vi.fn()} onDownload={onDownload} onExpired={onExpired} />)
  const expected = 'Omnipus could not be reached. Check the connection and try again.'
  await waitFor(() => expect(screen.queryByRole('alert')?.textContent ?? null).toBe(expected))
  expect(screen.getAllByRole('alert')).toHaveLength(1)
  expect(screen.getByRole('alert')).toBeVisible()
  expect(document.body.textContent).not.toContain('The answer did not say what went wrong.')
  expect(document.body.textContent).not.toContain('Status ')
  expect(onExpired).toHaveBeenCalledTimes(0)
  expect(onDownload).toHaveBeenCalledTimes(0)
  expect(sent.map(({ method, path }) => [method, path])).toEqual([['GET', path]])
})

// Traces to: /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md lines 582–587, 637, 703.
// Traces to: /workspace/wt/a-1094-authorWording/docs/internal/specs/export-import-b1-spec.md lines 271–280, 424; FR-026 line 1606.
// BDD: Given an uncoded Cancel answer, When Cancel proves nothing,
// Then the original Uncertain screen remains, not the coded-answer fallback.
it.each(NO_CODE_ANSWERS)('[CA132 Cancel] $name keeps the spec Uncertain text, not the new wording', async ({ status, body }) => {
  const { readImportRecord } = await import('../importRecord')
  const sent = await cancelWithAnswer(new Response(body, { status }))
  const expected = 'Omnipus could not confirm what happened to this upload. It may have been imported, for example from another tab. Check the workspace Team before importing again.'
  await waitFor(() => expect(screen.queryByRole('alert')?.textContent ?? null).toBe(expected))
  expect(screen.getAllByRole('alert')).toHaveLength(1)
  expect(screen.getByRole('alert')).toBeVisible()
  expect(document.body.textContent).not.toContain('The answer did not say what went wrong.')
  expect(document.body.textContent).not.toContain('Status ')
  expect(readImportRecord()?.phase).toBe('previewed')
  expect(sent.filter(({ method }) => method !== 'GET').map(({ method, path }) => [method, path])).toEqual([
    ['POST', '/api/v1/packages/import'], ['DELETE', IMPORT_PATH],
  ])
})
