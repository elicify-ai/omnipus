// Oracles: CA128/132 at
// /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md;
// base Part 3 "Outcome unknown" (GB-14/GBR2-08); B1 FR-029 and record rules.
// New rows for independent CHECK survivors M7b/C1/C5/F4 and the unasserted
// coded-server-text second sentence. Existing tests are not imported or edited.
// Boundary: real components, router, queries and package transport; fake fetch
// only. Callback spies are output observations, not component replacements.
import { act, type ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRoute, createRouter, Outlet, RouterProvider } from '@tanstack/react-router'
import type { PackageImportPreview, Workspace } from '@/lib/api/generated/openapi-types'
import { rememberIdentityMode } from '@/lib/api/identityMode'
import { ImportConfirmStep } from '../ImportConfirmStep'
import { ImportFileStep } from '../ImportFileStep'
import { clearImportRecord, readImportRecord, writeImportRecord } from '../importRecord'

const STAGING_ID = 'ca132-reconciliation'
const IMPORT_PATH = `/api/v1/packages/import/${STAGING_ID}`
// Independent literals: base Part 3's generic-place fallback and CA128's suffix.
const UNKNOWN_TEXT = 'The result is not known. Do not import the file again yet. Check Agents, Skills and Workspaces to see whether the items arrived.'
const SECOND_SENTENCE = 'The import may have finished: check the workspace Team before importing again.'
const NOW = new Date()
const DIGEST = 'a'.repeat(64) // The generated contract's SHA-256 digest shape.
const WORKSPACE = {
  revision: 'b'.repeat(64), id: 'ws-reconciliation', name: 'Main workspace',
  status: 'active', pinned: false, pin_order: 0, task_count: 0, is_default: true,
  created_at: NOW.toISOString(), updated_at: NOW.toISOString(),
} satisfies Workspace
const PREVIEW = {
  staging_id: STAGING_ID,
  expires_at: new Date(NOW.getTime() + 30 * 60_000).toISOString(),
  manifest: {
    format: 'omnpkg', format_version: 3, scope: 'pick',
    elements: [{ type: 'skill', schema: 1, source_id: 'notes', ref: 'skill:notes', name: 'Notes', files: [] }],
    counts: { skill: 1 }, files: {}, source_build: 'v0.1.1',
    created_at: NOW.toISOString(), includes_sessions: false, needs_secrets: [],
  },
  will_add: [], skipped_elements: [], warnings: [], needs_secrets: [],
  mode: 'new', plan_digest: DIGEST,
  // No open_target: base GB-14 explicitly requires the safe generic places.
  items: [{ ref: 'skill:notes', kind: 'skill', kind_label: 'Skills', source_id: 'notes', name: 'Notes', action: 'add' }],
} satisfies PackageImportPreview

// not-wire-format: observations at fetch, not request/response definitions.
type SentRequest = { path: string; method: string; headers: Headers; body: BodyInit | null }

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

function network(reply: (request: SentRequest) => Response): SentRequest[] {
  const sent: SentRequest[] = []
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const request = input instanceof Request ? input : undefined
    const observed: SentRequest = {
      path: new URL(request?.url ?? String(input), window.location.href).pathname,
      method: init?.method ?? request?.method ?? 'GET',
      headers: new Headers(init?.headers ?? request?.headers),
      body: init?.body ?? (request ? await request.text() : null),
    }
    sent.push(observed)
    return reply(observed)
  })
  return sent
}

let queryClient: QueryClient | undefined
async function show(children: ReactNode) {
  queryClient = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 }, mutations: { retry: false } } })
  const root = createRootRoute({ component: Outlet })
  const route = createRoute({ getParentRoute: () => root, path: '/', component: () => children })
  const router = createRouter({ routeTree: root.addChildren([route]), history: createMemoryHistory({ initialEntries: ['/'] }), defaultPendingMinMs: 0 })
  await act(async () => { await router.load() })
  render(<QueryClientProvider client={queryClient}><RouterProvider router={router} /></QueryClientProvider>)
}

beforeEach(() => {
  rememberIdentityMode('local')
  document.cookie = 'csrf=ca132-reconciliation; path=/'
  clearImportRecord()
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

async function driveApply(answer: Response) {
  let phaseAtDispatch: string | undefined
  const sent = network((request) => {
    if (request.method === 'GET' && request.path === '/api/v1/workspaces') return json([WORKSPACE])
    if (request.method === 'POST' && request.path === `${IMPORT_PATH}/apply`) {
      phaseAtDispatch = readImportRecord()?.phase
      return answer
    }
    // No result can be inferred from this readback; use the Unknown guidance.
    if (request.method === 'GET' && request.path === IMPORT_PATH) return new Response(null, { status: 503 })
    throw new Error(`Unexpected request: ${request.method} ${request.path}`)
  })
  const onApplied = vi.fn()
  writeImportRecord({ staging_id: STAGING_ID, phase: 'previewed' })
  await show(<ImportConfirmStep stagingId={STAGING_ID} preview={PREVIEW} onApplied={onApplied} onBack={vi.fn()} />)
  await waitFor(() => expect(screen.getByRole('button', { name: 'Import' })).toBeEnabled())
  expect(readImportRecord()?.phase, 'positive control: ready record before deliberate Import').toBe('previewed')
  await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Import' })) })
  // Check again appears only after the actual apply and outcome readback settle.
  expect(await screen.findByRole('button', { name: 'Check again' })).toBeVisible()
  expect(screen.getByText(UNKNOWN_TEXT, { exact: true }).textContent, 'base GB-14 generic Unknown guidance').toBe(UNKNOWN_TEXT)
  expect(phaseAtDispatch, 'B1: apply_sent precedes the request').toBe('apply_sent')
  expect(readImportRecord()?.phase, 'CA128/132: an unknown outcome keeps the record').toBe('apply_sent')
  expect(onApplied).toHaveBeenCalledTimes(0)
  expect(sent.filter(({ method }) => method !== 'GET').map(({ method, path, body }) => [method, path, JSON.parse(String(body))]), 'one apply, no reauth, cancel or replay').toEqual([
    ['POST', `${IMPORT_PATH}/apply`, { mode: 'new', workspace_id: WORKSPACE.id, plan_digest: DIGEST }],
  ])
  expect(document.querySelectorAll('input[type="password"], input[autocomplete="current-password"]')).toHaveLength(0)
  expect(screen.queryByRole('button', { name: 'Import' })).toBeNull()
  expect(screen.queryByRole('button', { name: 'Cancel' })).toBeNull()
  expect(screen.getByRole('button', { name: 'Open Team' })).toBeVisible()
  expect(screen.getByRole('button', { name: 'Start over' })).toBeVisible()
  for (const request of sent) expect(request.headers.get('X-Reauth-Token')).toBeNull()
}

function expectNoInventedSentences() {
  const text = document.body.textContent ?? ''
  expect(text, 'CA132(2): uncoded answers never acquire the CA128 suffix').not.toContain(SECOND_SENTENCE)
  expect(text, 'CA132(2): status alone is not proof Omnipus answered').not.toContain('Omnipus answered with an error it did not explain')
  expect(text, 'M7b: never invent the call-site fallback').not.toContain('The import could not be completed.')
}

describe('CA132 reconciliation — uncoded apply keeps the existing Unknown screen', () => {
  // M7b: serverText: packageServerErrorText(...) => the same call ??
  // 'The import could not be completed.'; this would add an invented alert.
  it('[R132-2c/M7b] uncoded 503 with an empty body adds no first or second sentence', async () => {
    await driveApply(new Response(null, { status: 503 }))
    expect(screen.getAllByRole('alert').map((alert) => alert.textContent), 'only the existing Unknown warning, no fabricated error alert').toEqual([UNKNOWN_TEXT])
    expectNoInventedSentences()
  })

  // C1: outcome.unknownCode && outcome.serverText => outcome.serverText.
  // C5: unknownCode: hasUnknownPackageCode(err) => unknownCode: true.
  // Nonempty uncoded server text is essential: it makes both mutants visible.
  it('[R132-2c/C1/C5] uncoded 403 with server text never gains the coded-answer second sentence', async () => {
    const serverText = 'The proxy declined this request. Reference: uncoded-403-canary.'
    await driveApply(json({ error: serverText }, 403))
    expect(screen.getAllByRole('alert').map((alert) => alert.textContent), 'FR-029 server text and existing Unknown guidance, nothing invented').toEqual([serverText, UNKNOWN_TEXT])
    expectNoInventedSentences()
  })
})

describe('CA128 reconciliation — upload preserves the exact unknown-code server text', () => {
  // F4: replace packageServerErrorText(...) with an unconditional status sentence.
  it.each([503, 400])('[F4] unknown-code upload status %i shows exactly the server text alone', async (status) => {
    const serverText = `The server declined this bundle. Reference: upload-text-canary-${status}.`
    const sent = network((request) => {
      if (request.method === 'POST' && request.path === '/api/v1/packages/import') return json({ code: 'not_a_known_code', error: serverText }, status)
      throw new Error(`Unexpected request: ${request.method} ${request.path}`)
    })
    const onUploaded = vi.fn()
    await show(<ImportFileStep onUploaded={onUploaded} />)
    const input = document.querySelector<HTMLInputElement>('input[type="file"]')
    expect(input, 'positive control: real upload input exists before dispatch').not.toBeNull()
    const file = new File(['bundle-fixture'], 'server-text.omnpkg', { type: 'application/octet-stream' })
    await act(async () => { fireEvent.change(input!, { target: { files: [file] } }) })
    expect((await screen.findByRole('alert')).textContent, 'CA128: server text is the entire upload alert').toBe(serverText)
    expect(screen.getAllByRole('alert')).toHaveLength(1)
    expect(document.body.textContent).not.toContain(SECOND_SENTENCE)
    expect(document.body.textContent).not.toContain('Omnipus answered with an error it did not explain')
    expect(screen.getByRole('button', { name: 'Choose a bundle file' })).toBeEnabled()
    expect(readImportRecord()).toBeNull()
    expect(onUploaded).toHaveBeenCalledTimes(0)
    expect(sent.map(({ method, path }) => [method, path]), 'one upload, no retry or reauth').toEqual([['POST', '/api/v1/packages/import']])
  })
})

// A3 mutant: unknownCode: hasUnknownPackageCode(err) =>
// unknownCode: hasUnknownPackageCode(err) && (!isApiError(err) || err.code !== 'reauth_required').
// Unlike the preserved CA81 case, this row requires the exact second sentence.
it('[CA128/CA81 suffix] coded 403 reauth_required shows the second sentence after server text', async () => {
  const serverText = 'The server declined this request. Reference: coded-403-canary.'
  await driveApply(json({ code: 'reauth_required', error: serverText }, 403))
  expect(screen.getAllByRole('alert').map((alert) => alert.textContent)).toEqual([serverText, UNKNOWN_TEXT])
  expect(screen.getAllByText(SECOND_SENTENCE, { exact: true }).map((node) => node.textContent), 'CA128 exact suffix appears once').toEqual([SECOND_SENTENCE])
  const text = document.body.textContent ?? ''
  expect(text.indexOf(SECOND_SENTENCE), 'CA128 suffix must follow, never precede, the server text').toBeGreaterThan(text.indexOf(serverText))
  expect(text).not.toContain('Omnipus answered with an error it did not explain')
  expect(text).not.toContain('The connection dropped before Omnipus answered')
})
